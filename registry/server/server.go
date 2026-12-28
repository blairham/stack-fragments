// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package server is the reference fragment registry: the subset of the OCI
// distribution API a fragment registry needs (blobs, manifests, tags and
// referrers), stored under one directory. Any OCI registry serves fragments
// as well; this one exists so that hosting a registry needs nothing but a
// directory, and it is the registry the tests start in-process.
//
// Reads are public. Writes need the token in [Options.WriteToken], as a
// bearer token or a basic-auth password, when one is set. Nothing is ever
// deleted.
package server

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Limits on what a client may store.
const (
	DefaultMaxBlobBytes     = 64 << 20
	DefaultMaxManifestBytes = 4 << 20
)

// Options configure a server.
type Options struct {
	// Dir holds everything the server stores. Required.
	Dir string
	// WriteToken, when set, is required to push.
	WriteToken string
	// MaxBlobBytes and MaxManifestBytes bound one upload. Zero means the
	// defaults.
	MaxBlobBytes     int64
	MaxManifestBytes int64
}

// Server is an http.Handler serving the registry.
type Server struct {
	o Options
}

// New returns a server storing under o.Dir, creating it if needed.
func New(o Options) (*Server, error) {
	if o.Dir == "" {
		return nil, errors.New("server: a directory is required")
	}
	if o.MaxBlobBytes <= 0 {
		o.MaxBlobBytes = DefaultMaxBlobBytes
	}
	if o.MaxManifestBytes <= 0 {
		o.MaxManifestBytes = DefaultMaxManifestBytes
	}
	for _, d := range []string{"blobs", "uploads", "repositories"} {
		if err := os.MkdirAll(filepath.Join(o.Dir, d), 0o750); err != nil {
			return nil, err
		}
	}
	return &Server{o: o}, nil
}

var (
	nameRE   = regexp.MustCompile(`^[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*(?:/[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*)*$`)
	tagRE    = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$`)
	digestRE = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
	uploadRE = regexp.MustCompile(`^[a-f0-9]{32}$`)
)

// route is a parsed /v2/<name>/<kind>/<ref> path.
type route struct {
	name string
	kind string
	ref  string
}

func parse(p string) (route, bool) {
	rest, ok := strings.CutPrefix(p, "/v2/")
	if !ok {
		return route{}, false
	}
	for _, kind := range []string{"/blobs/uploads/", "/blobs/", "/manifests/", "/referrers/", "/tags/list"} {
		i := strings.LastIndex(rest, kind)
		if i <= 0 {
			continue
		}
		r := route{name: rest[:i], kind: strings.Trim(kind, "/"), ref: rest[i+len(kind):]}
		if !nameRE.MatchString(r.name) {
			return route{}, false
		}
		return r, true
	}
	return route{}, false
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Docker-Distribution-API-Version", "registry/2.0")
	if req.URL.Path == "/v2/" || req.URL.Path == "/v2" {
		w.WriteHeader(http.StatusOK)
		return
	}
	r, ok := parse(req.URL.Path)
	if !ok {
		apiError(w, http.StatusNotFound, "NAME_UNKNOWN", "no such route")
		return
	}
	write := req.Method != http.MethodGet && req.Method != http.MethodHead
	if write && !s.authorized(req) {
		w.Header().Set("WWW-Authenticate", `Basic realm="stack-fragments"`)
		apiError(w, http.StatusUnauthorized, "UNAUTHORIZED", "pushing needs the write token")
		return
	}
	switch r.kind {
	case "blobs/uploads":
		s.upload(w, req, r)
	case "blobs":
		s.blob(w, req, r)
	case "manifests":
		s.manifest(w, req, r)
	case "referrers":
		s.referrers(w, req, r)
	case "tags/list":
		s.tags(w, req, r)
	default:
		apiError(w, http.StatusNotFound, "NAME_UNKNOWN", "no such route")
	}
}

func (s *Server) authorized(req *http.Request) bool {
	if s.o.WriteToken == "" {
		return true
	}
	got := ""
	if _, pass, ok := req.BasicAuth(); ok {
		got = pass
	} else if b, ok := strings.CutPrefix(req.Header.Get("Authorization"), "Bearer "); ok {
		got = b
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(s.o.WriteToken)) == 1
}

func apiError(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	type apiErr struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	b, err := json.Marshal(map[string][]apiErr{"errors": {{Code: code, Message: msg}}})
	if err != nil {
		return
	}
	if _, err := w.Write(b); err != nil {
		return // the client has gone
	}
}

// The path builders below take values the request routing has already
// matched against strict patterns. Each refuses "..", too, so no path they
// build can leave the server's directory even if a pattern were loosened;
// a refused value maps to a name nothing is ever stored under.

const invalidPath = "invalid"

func (s *Server) blobPath(digest string) string {
	hexd := strings.TrimPrefix(digest, "sha256:")
	if strings.Contains(hexd, "..") {
		return filepath.Join(s.o.Dir, "blobs", invalidPath)
	}
	return filepath.Join(s.o.Dir, "blobs", "sha256", hexd)
}

// repoPath is a repository's directory, or kind's directory in it, or
// entry a (and b) under that.
func (s *Server) repoPath(name, kind, a, b string) string {
	if strings.Contains(name, "..") || strings.Contains(a, "..") || strings.Contains(b, "..") {
		return filepath.Join(s.o.Dir, "repositories", invalidPath)
	}
	return filepath.Join(s.o.Dir, "repositories", filepath.FromSlash(name), kind, a, b)
}

func (s *Server) blob(w http.ResponseWriter, req *http.Request, r route) {
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		apiError(w, http.StatusMethodNotAllowed, "UNSUPPORTED", "blobs are never deleted")
		return
	}
	if !digestRE.MatchString(r.ref) {
		apiError(w, http.StatusBadRequest, "DIGEST_INVALID", "only sha256 digests are stored")
		return
	}
	f, err := os.Open(s.blobPath(r.ref))
	if err != nil {
		apiError(w, http.StatusNotFound, "BLOB_UNKNOWN", r.ref)
		return
	}
	defer closeQuietly(f)
	w.Header().Set("Docker-Content-Digest", r.ref)
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeContent(w, req, "", modTime(f), f)
}

// upload handles POST (start, or a monolithic push with ?digest=), PATCH
// (append a chunk) and PUT (finish with ?digest=).
func (s *Server) upload(w http.ResponseWriter, req *http.Request, r route) {
	switch {
	case req.Method == http.MethodPost && r.ref == "":
		if d := req.URL.Query().Get("digest"); d != "" {
			s.finish(w, req, r.name, "", d)
			return
		}
		id, err := s.newUpload()
		if err != nil {
			apiError(w, http.StatusInternalServerError, "UNKNOWN", err.Error())
			return
		}
		w.Header().Set("Location", "/v2/"+r.name+"/blobs/uploads/"+id)
		w.Header().Set("Range", "0-0")
		w.WriteHeader(http.StatusAccepted)
	case req.Method == http.MethodPatch && uploadRE.MatchString(r.ref):
		s.appendChunk(w, req, r)
	case req.Method == http.MethodPut && uploadRE.MatchString(r.ref):
		s.finish(w, req, r.name, r.ref, req.URL.Query().Get("digest"))
	default:
		apiError(w, http.StatusMethodNotAllowed, "UNSUPPORTED", "unsupported upload request")
	}
}

func (s *Server) newUpload() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	id := hex.EncodeToString(b)
	f, err := os.OpenFile(s.uploadPath(id), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	return id, f.Close()
}

func (s *Server) uploadPath(id string) string {
	if strings.Contains(id, "..") {
		return filepath.Join(s.o.Dir, "uploads", invalidPath)
	}
	return filepath.Join(s.o.Dir, "uploads", id)
}

func (s *Server) appendChunk(w http.ResponseWriter, req *http.Request, r route) {
	f, err := os.OpenFile(s.uploadPath(r.ref), os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		apiError(w, http.StatusNotFound, "BLOB_UPLOAD_UNKNOWN", r.ref)
		return
	}
	st, err := f.Stat()
	if err == nil {
		_, err = io.Copy(f, io.LimitReader(req.Body, s.o.MaxBlobBytes-st.Size()+1))
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		apiError(w, http.StatusInternalServerError, "UNKNOWN", err.Error())
		return
	}
	size := fileSize(s.uploadPath(r.ref))
	if size > s.o.MaxBlobBytes {
		apiError(w, http.StatusRequestEntityTooLarge, "SIZE_INVALID", "blob too large")
		return
	}
	w.Header().Set("Location", "/v2/"+r.name+"/blobs/uploads/"+r.ref)
	w.Header().Set("Range", fmt.Sprintf("0-%d", max(size-1, 0)))
	w.WriteHeader(http.StatusAccepted)
}

// finish appends the request body to upload id (none for a monolithic
// push), checks digest, and moves the result into the blob store.
func (s *Server) finish(w http.ResponseWriter, req *http.Request, name, id, digest string) {
	if !digestRE.MatchString(digest) {
		apiError(w, http.StatusBadRequest, "DIGEST_INVALID", "a sha256 digest is required")
		return
	}
	tmp, err := os.CreateTemp(filepath.Join(s.o.Dir, "uploads"), ".blob-*")
	if err != nil {
		apiError(w, http.StatusInternalServerError, "UNKNOWN", err.Error())
		return
	}
	defer removeQuietly(tmp.Name())
	got, size, err := s.assemble(tmp, id, req.Body)
	err = errors.Join(err, tmp.Close())
	switch {
	case err != nil:
		apiError(w, http.StatusInternalServerError, "UNKNOWN", err.Error())
		return
	case size > s.o.MaxBlobBytes:
		apiError(w, http.StatusRequestEntityTooLarge, "SIZE_INVALID", "blob too large")
		return
	case got != digest:
		apiError(w, http.StatusBadRequest, "DIGEST_INVALID", "content does not match "+digest)
		return
	}
	if err := s.store(tmp.Name(), s.blobPath(digest)); err != nil {
		apiError(w, http.StatusInternalServerError, "UNKNOWN", err.Error())
		return
	}
	if id != "" {
		removeQuietly(s.uploadPath(id))
	}
	w.Header().Set("Location", "/v2/"+name+"/blobs/"+digest)
	w.Header().Set("Docker-Content-Digest", digest)
	w.WriteHeader(http.StatusCreated)
}

// assemble writes upload id's bytes and then body into dst, returning the
// digest and size of the whole.
func (s *Server) assemble(dst io.Writer, id string, body io.Reader) (string, int64, error) {
	h := sha256.New()
	out := io.MultiWriter(dst, h)
	var size int64
	if id != "" {
		f, err := os.Open(s.uploadPath(id))
		if err != nil {
			return "", 0, err
		}
		n, cerr := io.Copy(out, f)
		size += n
		if jerr := errors.Join(cerr, f.Close()); jerr != nil {
			return "", 0, jerr
		}
	}
	n, err := io.Copy(out, io.LimitReader(body, s.o.MaxBlobBytes-size+1))
	size += n
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), size, err
}

// store moves tmp to dst, unless dst exists: content-addressed files never
// change.
func (s *Server) store(tmp, dst string) error {
	if _, err := os.Stat(dst); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

func modTime(f *os.File) (t time.Time) {
	if st, err := f.Stat(); err == nil {
		return st.ModTime()
	}
	return t
}

func fileSize(p string) int64 {
	st, err := os.Stat(p)
	if err != nil {
		return 0
	}
	return st.Size()
}

func closeQuietly(c io.Closer) {
	if err := c.Close(); err != nil {
		return
	}
}

// removeQuietly removes a file the server itself named under its directory.
func removeQuietly(p string) {
	if err := os.Remove(p); err != nil { //nolint:gosec // see above
		return
	}
}
