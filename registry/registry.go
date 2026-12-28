// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package registry is the fragment registry protocol's client: fragments
// as OCI artifacts in any OCI registry, plus a per-namespace index.
//
// One fragment version is one OCI image manifest (version 1.1) with
// artifactType [ArtifactType], a JSON config ([Config], [MediaConfig]) and
// one tar+gzip layer holding fragment.yaml ([MediaLayer]). It lives in the
// repository <registry>/<namespace>/<name> under the tag of its version,
// with + written as _ because a tag cannot hold +. Manifests are built
// deterministically, so the same fragment bytes give the same digest.
//
// The client reads credentials only from its options, and caches fetched
// fragments by manifest digest so a pinned fragment reads offline.
package registry

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/sigstore/sigstore-go/pkg/root"
	"oras.land/oras-go/v2/registry/remote"
	"oras.land/oras-go/v2/registry/remote/auth"
	"oras.land/oras-go/v2/registry/remote/credentials"
	"oras.land/oras-go/v2/registry/remote/retry"

	"github.com/blairham/stack-fragments/source"
)

// Media and artifact types.
const (
	ArtifactType = "application/vnd.stack-fragments.fragment.v1"
	MediaConfig  = "application/vnd.stack-fragments.fragment.config.v1+json"
	MediaLayer   = "application/vnd.stack-fragments.fragment.layer.v1.tar+gzip"

	IndexArtifactType = "application/vnd.stack-fragments.index.v1"
	MediaIndexConfig  = "application/vnd.stack-fragments.index.config.v1+json"
)

// IndexRepository and IndexTag name a namespace's index:
// <registry>/<namespace>/index:latest.
const (
	IndexRepository = "index"
	IndexTag        = "latest"
)

// Errors a caller may test for.
var (
	// ErrNotFragment reports a manifest that is not a fragment.
	ErrNotFragment = errors.New("not a fragment artifact")
	// ErrExists reports a version already published with other bytes:
	// published versions never change.
	ErrExists = errors.New("version already published with different content")
	// ErrNotCached reports a fragment an offline fetch could not read from
	// the cache.
	ErrNotCached = errors.New("fragment not cached")
)

// Options configure a [Client].
type Options struct {
	// HTTPClient carries every request. Nil means a client with retries.
	HTTPClient *http.Client
	// CacheDir caches fetched fragments by digest. Required.
	CacheDir string
	// DockerConfig is the path of a credentials file in the container
	// tools' config.json format. Empty means none.
	DockerConfig string
	// Username and Password, when set, are used for every registry, ahead
	// of DockerConfig.
	Username string
	Password string
	// TrustedMaterial holds the certificate authorities and transparency
	// logs signatures are verified against: the public-good trusted root,
	// or a private one. Nil refuses to verify.
	TrustedMaterial root.TrustedMaterial
	// PlainHTTP talks HTTP instead of HTTPS: for a registry on localhost.
	PlainHTTP bool
}

// Client talks to fragment registries.
type Client struct {
	cred auth.CredentialFunc
	o    Options
}

// New returns a client.
func New(o Options) (*Client, error) {
	if o.CacheDir == "" {
		return nil, errors.New("registry: a cache directory is required")
	}
	if o.HTTPClient == nil {
		o.HTTPClient = retry.DefaultClient
	}
	c := &Client{o: o, cred: auth.StaticCredential("", auth.EmptyCredential)}
	switch {
	case o.Username != "" || o.Password != "":
		cred := auth.Credential{Username: o.Username, Password: o.Password}
		c.cred = func(context.Context, string) (auth.Credential, error) { return cred, nil }
	case o.DockerConfig != "":
		store, err := credentials.NewFileStore(o.DockerConfig)
		if err != nil {
			return nil, fmt.Errorf("registry: %s: %w", o.DockerConfig, err)
		}
		c.cred = credentials.Credential(store)
	}
	return c, nil
}

func (c *Client) repository(registry, repo string) (*remote.Repository, error) {
	r, err := remote.NewRepository(registry + "/" + repo)
	if err != nil {
		return nil, err
	}
	r.PlainHTTP = c.o.PlainHTTP
	r.Client = &auth.Client{Client: c.o.HTTPClient, Cache: auth.NewCache(), Credential: c.cred}
	return r, nil
}

func (c *Client) fragmentRepo(s source.Spec) (*remote.Repository, error) {
	if s.Kind != source.OCI {
		return nil, fmt.Errorf("registry: %s is not an OCI source", s.Canonical())
	}
	return c.repository(s.Registry, s.Repository)
}

// TagOf returns the tag a version is published under: + written as _.
func TagOf(version string) string { return strings.ReplaceAll(version, "+", "_") }

// VersionOf returns the version a tag names.
func VersionOf(tag string) string { return strings.ReplaceAll(tag, "_", "+") }

// Namespace returns the namespace of an OCI source: its repository without
// the last element.
func Namespace(s source.Spec) string {
	i := strings.LastIndexByte(s.Repository, '/')
	if i < 0 {
		return ""
	}
	return s.Repository[:i]
}

// Name returns an OCI source's fragment name: its repository's last element.
func Name(s source.Spec) string {
	return s.Repository[strings.LastIndexByte(s.Repository, '/')+1:]
}
