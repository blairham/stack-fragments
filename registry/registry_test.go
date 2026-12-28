// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package registry_test

import (
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/blairham/stack-fragments/registry"
	"github.com/blairham/stack-fragments/registry/server"
	"github.com/blairham/stack-fragments/source"
)

const token = "write-secret"

// start runs the reference server in-process and returns its host.
func start(t *testing.T) string {
	t.Helper()
	srv, err := server.New(server.Options{Dir: t.TempDir(), WriteToken: token})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	return strings.TrimPrefix(ts.URL, "http://")
}

func client(t *testing.T, write bool) *registry.Client {
	t.Helper()
	o := registry.Options{CacheDir: t.TempDir(), PlainHTTP: true}
	if write {
		o.Username, o.Password = "publisher", token
	}
	c, err := registry.New(o)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func spec(t *testing.T, host, repo string) source.Spec {
	t.Helper()
	s, err := source.Parse("oci://"+host+"/"+repo, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func frag(v string) []byte {
	return []byte(
		"apiVersion: stack-fragments/v1alpha1\nkind: Fragment\nname: db\nstack:\n  services:\n    db: {image: example.dev/db:" + v + "}\n",
	)
}

func TestPublishSelectFetch(t *testing.T) {
	host := start(t)
	pub, s := client(t, true), spec(t, host, "acme/db")
	digests := map[string]string{}
	for _, v := range []string{"1.0.0", "1.2.0", "2.0.0", "1.3.0+arm"} {
		d, err := pub.Publish(t.Context(), s, v, frag(v), registry.Config{Description: "a database"})
		if err != nil {
			t.Fatalf("publish %s: %v", v, err)
		}
		digests[v] = d
	}
	again, aerr := pub.Publish(t.Context(), s, "1.0.0", frag("1.0.0"), registry.Config{Description: "a database"})
	if aerr != nil || again != digests["1.0.0"] {
		t.Fatalf("republishing the same bytes: %s %v (want %s)", again, aerr, digests["1.0.0"])
	}
	if _, err := pub.Publish(
		t.Context(),
		s,
		"1.0.0",
		frag("other"),
		registry.Config{},
	); !errors.Is(
		err,
		registry.ErrExists,
	) {
		t.Fatalf("overwriting a version: err = %v", err)
	}

	read := client(t, false)
	for want, exp := range map[string]string{"^1": "1.2.0", "": "2.0.0", "^1+arm": "1.3.0+arm", "1.0.0": "1.0.0"} {
		v, d, err := read.Select(t.Context(), s, want)
		if err != nil || v != exp || d != digests[exp] {
			t.Errorf("select %q = %s %s %v, want %s %s", want, v, d, err, exp, digests[exp])
		}
	}
	if _, _, err := read.Select(t.Context(), s, "^9"); err == nil || !strings.Contains(err.Error(), "1.0.0, ") {
		t.Errorf("select ^9: %v", err)
	}
	b, ferr := read.Fetch(t.Context(), s, digests["1.2.0"], false)
	if ferr != nil || string(b) != string(frag("1.2.0")) {
		t.Fatalf("fetch: %q %v", b, ferr)
	}
	if b, err := read.Fetch(t.Context(), s, digests["1.2.0"], true); err != nil || string(b) != string(frag("1.2.0")) {
		t.Fatalf("offline fetch of a cached digest: %v", err)
	}
	if _, err := read.Fetch(t.Context(), s, digests["2.0.0"], true); !errors.Is(err, registry.ErrNotCached) {
		t.Fatalf("offline fetch of an uncached digest: %v", err)
	}
}

func TestPublishNeedsTheWriteToken(t *testing.T) {
	host := start(t)
	if _, err := client(
		t,
		false,
	).Publish(t.Context(), spec(t, host, "acme/db"), "1.0.0", frag("1"), registry.Config{}); err == nil {
		t.Fatal("an anonymous publish succeeded")
	}
}

func TestDeterministicDigest(t *testing.T) {
	a, b := start(t), start(t)
	da, err := client(t, true).Publish(t.Context(), spec(t, a, "acme/db"), "1.0.0", frag("1"), registry.Config{})
	if err != nil {
		t.Fatal(err)
	}
	db, err := client(t, true).Publish(t.Context(), spec(t, b, "acme/db"), "1.0.0", frag("1"), registry.Config{})
	if err != nil || da != db {
		t.Fatalf("%s != %s (%v)", da, db, err)
	}
}

func TestIndex(t *testing.T) {
	host := start(t)
	pub := client(t, true)
	for _, p := range []struct{ repo, v, desc string }{
		{"acme/db", "1.10.0", "a database"},
		{"acme/db", "1.9.0", ""},
		{"acme/web", "0.1.0", "a web server"},
	} {
		if _, err := pub.AddToIndex(t.Context(), spec(t, host, p.repo), p.v, p.desc); err != nil {
			t.Fatal(err)
		}
	}
	idx, err := client(t, false).ReadIndex(t.Context(), host, "acme")
	if err != nil {
		t.Fatal(err)
	}
	db := idx.Fragments["db"]
	if db.Latest != "1.10.0" || strings.Join(db.Versions, ",") != "1.9.0,1.10.0" || db.Description != "a database" {
		t.Fatalf("db = %+v", db)
	}
	if idx.Fragments["web"].Latest != "0.1.0" {
		t.Fatalf("web = %+v", idx.Fragments["web"])
	}
	empty, err := client(t, false).ReadIndex(t.Context(), host, "nobody")
	if err != nil || len(empty.Fragments) != 0 {
		t.Fatalf("empty index: %+v %v", empty, err)
	}
}
