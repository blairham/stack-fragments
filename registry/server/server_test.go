// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package server_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/blairham/stack-fragments/registry/server"
)

func digestOf(b []byte) string {
	s := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(s[:])
}

type harness struct {
	t   *testing.T
	url string
}

// result is a response, read whole and closed.
type result struct {
	header http.Header
	what   string
	body   []byte
	status int
}

func start(t *testing.T, dir string) *harness {
	t.Helper()
	srv, err := server.New(server.Options{Dir: dir, MaxBlobBytes: 1 << 10})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	return &harness{t: t, url: ts.URL}
}

func (h *harness) do(method, path string, body []byte) result {
	h.t.Helper()
	target := path
	if !strings.HasPrefix(path, "http") {
		target = h.url + path
	}
	req, err := http.NewRequestWithContext(h.t.Context(), method, target, bytes.NewReader(body))
	if err != nil {
		h.t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	b, err := io.ReadAll(resp.Body)
	if err = errors.Join(err, resp.Body.Close()); err != nil {
		h.t.Fatal(err)
	}
	return result{status: resp.StatusCode, header: resp.Header, body: b, what: method + " " + path}
}

func (h *harness) expect(r result, status int) result {
	h.t.Helper()
	if r.status != status {
		h.t.Fatalf("%s: %d, want %d: %s", r.what, r.status, status, r.body)
	}
	return r
}

func (h *harness) pushBlob(b []byte) string {
	h.t.Helper()
	d := digestOf(b)
	h.expect(h.do(http.MethodPost, "/v2/acme/db/blobs/uploads/?digest="+d, b), http.StatusCreated)
	return d
}

func manifest(cfg, layer string, cfgSize, layerSize int, subject string) []byte {
	m := map[string]any{
		"schemaVersion": 2, "mediaType": "application/vnd.oci.image.manifest.v1+json",
		"artifactType": "application/vnd.example.test",
		"config":       map[string]any{"mediaType": "application/vnd.oci.empty.v1+json", "digest": cfg, "size": cfgSize},
		"layers": []any{
			map[string]any{"mediaType": "application/octet-stream", "digest": layer, "size": layerSize},
		},
	}
	if subject != "" {
		m["subject"] = map[string]any{"mediaType": "application/vnd.oci.image.manifest.v1+json", "digest": subject, "size": 1}
	}
	b, _ := json.Marshal(m)
	return b
}

func TestChunkedUpload(t *testing.T) {
	h := start(t, t.TempDir())
	loc := h.expect(h.do(http.MethodPost, "/v2/acme/db/blobs/uploads/", nil), http.StatusAccepted).header.Get("Location")
	h.expect(h.do(http.MethodPatch, loc, []byte("hello ")), http.StatusAccepted)
	whole := digestOf([]byte("hello world"))
	h.expect(h.do(http.MethodPut, loc+"?digest="+whole, []byte("world")), http.StatusCreated)
	if got := h.expect(
		h.do(http.MethodGet, "/v2/acme/db/blobs/"+whole, nil),
		http.StatusOK,
	); string(
		got.body,
	) != "hello world" {
		t.Fatalf("blob = %q", got.body)
	}
}

func TestRefusals(t *testing.T) {
	h := start(t, t.TempDir())
	wrong := digestOf([]byte("other"))
	big := make([]byte, 2048)
	missing := manifest(digestOf([]byte("{}")), digestOf([]byte("nope")), 2, 4, "")
	for _, c := range []struct {
		method, path string
		body         []byte
		status       int
	}{
		{http.MethodPost, "/v2/acme/db/blobs/uploads/?digest=" + wrong, []byte("x"), http.StatusBadRequest},
		{http.MethodPost, "/v2/acme/db/blobs/uploads/?digest=" + digestOf(big), big, http.StatusRequestEntityTooLarge},
		{http.MethodPut, "/v2/acme/db/manifests/v1", missing, http.StatusBadRequest},
		{http.MethodPut, "/v2/acme/db/manifests/" + wrong, missing, http.StatusBadRequest},
		{http.MethodDelete, "/v2/acme/db/manifests/v1", nil, http.StatusMethodNotAllowed},
		{http.MethodGet, "/v2/Bad_Name/tags/list", nil, http.StatusNotFound},
	} {
		h.expect(h.do(c.method, c.path, c.body), c.status)
	}
}

func TestManifestsTagsReferrersPersist(t *testing.T) {
	dir := t.TempDir()
	h := start(t, dir)
	cfg, layer := h.pushBlob([]byte("{}")), h.pushBlob([]byte("data"))
	m := manifest(cfg, layer, 2, 4, "")
	md := digestOf(m)
	for _, tag := range []string{"1.0.0", "1.1.0", "2.0.0"} {
		h.expect(h.do(http.MethodPut, "/v2/acme/db/manifests/"+tag, m), http.StatusCreated)
	}
	sig := manifest(cfg, layer, 2, 4, md)
	put := h.expect(h.do(http.MethodPut, "/v2/acme/db/manifests/"+digestOf(sig), sig), http.StatusCreated)
	if put.header.Get("OCI-Subject") != md {
		t.Fatalf("OCI-Subject = %q", put.header.Get("OCI-Subject"))
	}

	// A restarted server reads everything back from the directory.
	h = start(t, dir)
	got := h.expect(h.do(http.MethodGet, "/v2/acme/db/manifests/1.1.0", nil), http.StatusOK)
	if got.header.Get("Docker-Content-Digest") != md {
		t.Fatalf("digest = %s", got.header.Get("Docker-Content-Digest"))
	}
	page := h.expect(h.do(http.MethodGet, "/v2/acme/db/tags/list?n=2", nil), http.StatusOK)
	var tags struct{ Tags []string }
	if err := json.Unmarshal(page.body, &tags); err != nil || strings.Join(tags.Tags, ",") != "1.0.0,1.1.0" {
		t.Fatalf("page 1 = %v %v", tags.Tags, err)
	}
	if !strings.Contains(page.header.Get("Link"), "last=1.1.0") {
		t.Fatalf("Link = %q", page.header.Get("Link"))
	}
	refs := h.expect(h.do(http.MethodGet, "/v2/acme/db/referrers/"+md+"?artifactType=application/vnd.example.test", nil),
		http.StatusOK)
	var idx struct{ Manifests []struct{ Digest string } }
	if err := json.Unmarshal(
		refs.body,
		&idx,
	); err != nil || len(idx.Manifests) != 1 ||
		idx.Manifests[0].Digest != digestOf(sig) {
		t.Fatalf("referrers = %+v %v", idx, err)
	}
	none := h.do(http.MethodGet, "/v2/acme/db/referrers/"+md+"?artifactType=application/vnd.example.other", nil)
	if err := json.Unmarshal(none.body, &idx); err != nil || len(idx.Manifests) != 0 {
		t.Fatalf("filtered referrers = %+v %v", idx, err)
	}
}
