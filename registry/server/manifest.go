// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const (
	mediaManifest = "application/vnd.oci.image.manifest.v1+json"
	mediaIndex    = "application/vnd.oci.image.index.v1+json"
)

// descriptor is the part of an OCI descriptor the server reads and writes.
type descriptor struct {
	Annotations  map[string]string `json:"annotations,omitempty"`
	MediaType    string            `json:"mediaType"`
	Digest       string            `json:"digest"`
	ArtifactType string            `json:"artifactType,omitempty"`
	Size         int64             `json:"size"`
}

// manifestDoc is the part of a manifest the server checks.
type manifestDoc struct {
	Subject      *descriptor       `json:"subject,omitempty"`
	Config       *descriptor       `json:"config,omitempty"`
	Annotations  map[string]string `json:"annotations,omitempty"`
	MediaType    string            `json:"mediaType"`
	ArtifactType string            `json:"artifactType,omitempty"`
	Layers       []descriptor      `json:"layers,omitempty"`
	Manifests    []descriptor      `json:"manifests,omitempty"`
}

func (s *Server) manifest(w http.ResponseWriter, req *http.Request, r route) {
	switch req.Method {
	case http.MethodGet, http.MethodHead:
		s.getManifest(w, req, r)
	case http.MethodPut:
		s.putManifest(w, req, r)
	default:
		apiError(w, http.StatusMethodNotAllowed, "UNSUPPORTED", "manifests are never deleted")
	}
}

// resolve turns a tag or digest into a digest this repository holds.
func (s *Server) resolve(name, ref string) (string, bool) {
	if digestRE.MatchString(ref) {
		_, err := os.Stat(s.repoPath(name, "manifests", strings.TrimPrefix(ref, "sha256:"), ""))
		return ref, err == nil
	}
	if !tagRE.MatchString(ref) {
		return "", false
	}
	b, err := os.ReadFile(s.repoPath(name, "tags", ref, ""))
	if err != nil || !digestRE.Match(b) {
		return "", false
	}
	return string(b), true
}

func (s *Server) getManifest(w http.ResponseWriter, req *http.Request, r route) {
	digest, ok := s.resolve(r.name, r.ref)
	if !ok {
		apiError(w, http.StatusNotFound, "MANIFEST_UNKNOWN", r.ref)
		return
	}
	media, err := os.ReadFile(s.repoPath(r.name, "manifests", strings.TrimPrefix(digest, "sha256:"), ""))
	if err != nil {
		apiError(w, http.StatusNotFound, "MANIFEST_UNKNOWN", r.ref)
		return
	}
	body, err := os.ReadFile(s.blobPath(digest))
	if err != nil {
		apiError(w, http.StatusNotFound, "MANIFEST_UNKNOWN", r.ref)
		return
	}
	w.Header().Set("Content-Type", string(media))
	w.Header().Set("Docker-Content-Digest", digest)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	if req.Method != http.MethodGet {
		return
	}
	if _, err := w.Write(body); err != nil {
		return // the client has gone
	}
}

func (s *Server) putManifest(w http.ResponseWriter, req *http.Request, r route) {
	body, err := io.ReadAll(io.LimitReader(req.Body, s.o.MaxManifestBytes+1))
	if err != nil {
		apiError(w, http.StatusBadRequest, "MANIFEST_INVALID", err.Error())
		return
	}
	if int64(len(body)) > s.o.MaxManifestBytes {
		apiError(w, http.StatusRequestEntityTooLarge, "SIZE_INVALID", "manifest too large")
		return
	}
	sum := sha256.Sum256(body)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	if digestRE.MatchString(r.ref) && r.ref != digest {
		apiError(w, http.StatusBadRequest, "DIGEST_INVALID", "content does not match "+r.ref)
		return
	}
	if !digestRE.MatchString(r.ref) && !tagRE.MatchString(r.ref) {
		apiError(w, http.StatusBadRequest, "TAG_INVALID", r.ref)
		return
	}
	doc, err := s.checkManifest(req.Header.Get("Content-Type"), body)
	if err != nil {
		apiError(w, http.StatusBadRequest, "MANIFEST_INVALID", err.Error())
		return
	}
	if err := s.saveManifest(r, digest, doc, body); err != nil {
		apiError(w, http.StatusInternalServerError, "UNKNOWN", err.Error())
		return
	}
	if doc.Subject != nil {
		w.Header().Set("OCI-Subject", doc.Subject.Digest)
	}
	w.Header().Set("Location", "/v2/"+r.name+"/manifests/"+digest)
	w.Header().Set("Docker-Content-Digest", digest)
	w.WriteHeader(http.StatusCreated)
}

// checkManifest parses a manifest and checks that every blob it names is
// stored.
func (s *Server) checkManifest(contentType string, body []byte) (*manifestDoc, error) {
	var doc manifestDoc
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}
	if doc.MediaType == "" {
		doc.MediaType = contentType
	}
	if doc.MediaType != mediaManifest && doc.MediaType != mediaIndex {
		return nil, errors.New("only OCI image manifests and indexes are stored")
	}
	blobs := slices.Clone(doc.Layers)
	if doc.Config != nil {
		blobs = append(blobs, *doc.Config)
	}
	for _, d := range blobs {
		if !digestRE.MatchString(d.Digest) {
			return nil, errors.New("blob " + d.Digest + " is not a sha256 digest")
		}
		if _, err := os.Stat(s.blobPath(d.Digest)); err != nil {
			return nil, errors.New("blob " + d.Digest + " is not stored")
		}
	}
	return &doc, nil
}

func (s *Server) saveManifest(r route, digest string, doc *manifestDoc, body []byte) error {
	hexd := strings.TrimPrefix(digest, "sha256:")
	if err := writeAtomic(s.blobPath(digest), body); err != nil {
		return err
	}
	if err := writeAtomic(s.repoPath(r.name, "manifests", hexd, ""), []byte(doc.MediaType)); err != nil {
		return err
	}
	if tagRE.MatchString(r.ref) && !digestRE.MatchString(r.ref) {
		if err := writeAtomic(s.repoPath(r.name, "tags", r.ref, ""), []byte(digest)); err != nil {
			return err
		}
	}
	if doc.Subject == nil || !digestRE.MatchString(doc.Subject.Digest) {
		return nil
	}
	artifactType := doc.ArtifactType
	if artifactType == "" && doc.Config != nil {
		artifactType = doc.Config.MediaType
	}
	ref, err := json.Marshal(descriptor{
		MediaType: doc.MediaType, Digest: digest, Size: int64(len(body)),
		ArtifactType: artifactType, Annotations: doc.Annotations,
	})
	if err != nil {
		return err
	}
	return writeAtomic(s.repoPath(r.name, "referrers", strings.TrimPrefix(doc.Subject.Digest, "sha256:"), hexd), ref)
}

func (s *Server) referrers(w http.ResponseWriter, req *http.Request, r route) {
	if req.Method != http.MethodGet || !digestRE.MatchString(r.ref) {
		apiError(w, http.StatusBadRequest, "UNSUPPORTED", "referrers of a sha256 digest only")
		return
	}
	filter := req.URL.Query().Get("artifactType")
	dir := s.repoPath(r.name, "referrers", strings.TrimPrefix(r.ref, "sha256:"), "")
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		apiError(w, http.StatusInternalServerError, "UNKNOWN", err.Error())
		return
	}
	out := struct {
		MediaType     string       `json:"mediaType"`
		Manifests     []descriptor `json:"manifests"`
		SchemaVersion int          `json:"schemaVersion"`
	}{SchemaVersion: 2, MediaType: mediaIndex, Manifests: []descriptor{}}
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(dir, e.Name())) //nolint:gosec // a listed entry of the server's own directory
		var d descriptor
		if err != nil || json.Unmarshal(b, &d) != nil {
			continue
		}
		if filter == "" || d.ArtifactType == filter {
			out.Manifests = append(out.Manifests, d)
		}
	}
	if filter != "" {
		w.Header().Set("OCI-Filters-Applied", "artifactType")
	}
	writeJSON(w, mediaIndex, out)
}

func (s *Server) tags(w http.ResponseWriter, req *http.Request, r route) {
	if req.Method != http.MethodGet {
		apiError(w, http.StatusMethodNotAllowed, "UNSUPPORTED", "tags are listed with GET")
		return
	}
	entries, err := os.ReadDir(s.repoPath(r.name, "tags", "", ""))
	if err != nil {
		apiError(w, http.StatusNotFound, "NAME_UNKNOWN", r.name)
		return
	}
	tags := make([]string, 0, len(entries))
	for _, e := range entries {
		if tagRE.MatchString(e.Name()) {
			tags = append(tags, e.Name())
		}
	}
	slices.Sort(tags)
	if last := req.URL.Query().Get("last"); last != "" {
		i, _ := slices.BinarySearch(tags, last)
		for i < len(tags) && tags[i] <= last {
			i++
		}
		tags = tags[i:]
	}
	if n, err := strconv.Atoi(req.URL.Query().Get("n")); err == nil && n >= 0 && n < len(tags) {
		tags = tags[:n]
		w.Header().Set("Link", `</v2/`+r.name+`/tags/list?n=`+strconv.Itoa(n)+`&last=`+tags[len(tags)-1]+`>; rel="next"`)
	}
	writeJSON(w, "application/json", map[string]any{"name": r.name, "tags": tags})
}

func writeJSON(w http.ResponseWriter, media string, v any) {
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(v); err != nil {
		apiError(w, http.StatusInternalServerError, "UNKNOWN", err.Error())
		return
	}
	w.Header().Set("Content-Type", media)
	if _, err := w.Write(buf.Bytes()); err != nil {
		return // the client has gone
	}
}

// writeAtomic writes b to p through a temporary file and a rename. p is
// always built from a checked repository name, tag or digest.
func writeAtomic(p string, b []byte) (err error) {
	if merr := os.MkdirAll(filepath.Dir(p), 0o750); merr != nil { //nolint:gosec // see above
		return merr
	}
	f, err := os.CreateTemp(filepath.Dir(p), ".tmp-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			removeQuietly(f.Name())
		}
	}()
	_, werr := f.Write(b)
	if cerr := errors.Join(werr, f.Close()); cerr != nil {
		return cerr
	}
	return os.Rename(f.Name(), p) //nolint:gosec // see above
}
