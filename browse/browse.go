// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package browse reads fragment namespaces with nothing running but the
// registry: their indexes, cached so a namespace browses offline, and a
// view of a registry that answers from that cache, so a fragment last seen
// online still selects, reads and verifies offline.
package browse

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/blairham/stack-fragments/registry"
	"github.com/blairham/stack-fragments/resolve"
	"github.com/blairham/stack-fragments/source"
	"github.com/blairham/stack-fragments/version"
)

// ErrNotCached reports what an offline read found no cached copy of.
var ErrNotCached = registry.ErrNotCached

// Options configure a [Browser].
type Options struct {
	// Client reads the registry, and the cache of fragments and signatures.
	Client *registry.Client
	// CacheDir caches each namespace's index. Required.
	CacheDir string
	// Offline reads only the cache.
	Offline bool
}

// Browser reads namespaces.
type Browser struct {
	o Options
}

// New returns a browser.
func New(o Options) (*Browser, error) {
	if o.Client == nil || o.CacheDir == "" {
		return nil, errors.New("browse: a client and a cache directory are required")
	}
	return &Browser{o: o}, nil
}

// Offline says whether the browser reads only the cache.
func (b *Browser) Offline() bool { return b.o.Offline }

// Index returns namespace's index on reg. Online it is read from the
// registry and cached; offline it is the copy last cached.
func (b *Browser) Index(ctx context.Context, reg, namespace string) (*registry.Index, error) {
	p, err := b.indexPath(reg, namespace)
	if err != nil {
		return nil, err
	}
	if b.o.Offline {
		data, rerr := os.ReadFile(p) //nolint:gosec // under CacheDir, from checked names
		if errors.Is(rerr, os.ErrNotExist) {
			return nil, fmt.Errorf("%w: no index of %s/%s is cached; read it online once", ErrNotCached, reg, namespace)
		}
		if rerr != nil {
			return nil, rerr
		}
		return registry.DecodeIndex(data)
	}
	idx, err := b.o.Client.ReadIndex(ctx, reg, namespace)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(idx)
	if err != nil {
		return nil, err
	}
	if err := writeFile(p, data); err != nil {
		return nil, err
	}
	return idx, nil
}

// indexPath is where namespace's index on reg is cached.
func (b *Browser) indexPath(reg, namespace string) (string, error) {
	parts := append([]string{reg}, strings.Split(namespace, "/")...)
	for _, s := range parts {
		if s == "" || s == "." || s == ".." || strings.ContainsAny(s, `\`) {
			return "", fmt.Errorf("browse: %q is not a registry and namespace", reg+"/"+namespace)
		}
	}
	parts[0] = strings.ReplaceAll(parts[0], ":", "_")
	return filepath.Join(append([]string{b.o.CacheDir, "index"}, append(parts, "index.json")...)...), nil
}

// Versions returns the versions s has published: its repository's tags
// online, its index entry offline.
func (b *Browser) Versions(ctx context.Context, s source.Spec) ([]string, error) {
	if !b.o.Offline {
		vs, err := b.o.Client.Versions(ctx, s)
		if err != nil {
			return nil, err
		}
		sortVersions(vs)
		return vs, nil
	}
	idx, err := b.Index(ctx, s.Registry, registry.Namespace(s))
	if err != nil {
		return nil, err
	}
	return idx.Fragments[registry.Name(s)].Versions, nil
}

// OCI returns what resolution reads OCI sources through: the registry
// online; offline, a view that selects versions from the cached index and
// reads fragments and signatures only from the cache. Resolution can then
// run online-mode, selecting what it has not pinned, without the network.
//
// Online, each version selected is recorded with its digest in the cached
// index, so a fragment read once selects offline even when the
// namespace's index is older than schema 2 and records no digests.
func (b *Browser) OCI() resolve.OCI {
	if !b.o.Offline {
		return recordingOCI{Client: b.o.Client, b: b}
	}
	return cachedOCI{b: b}
}

// recordingOCI is the registry, recording each selection in the cached
// index.
type recordingOCI struct {
	*registry.Client
	b *Browser
}

func (r recordingOCI) Select(ctx context.Context, s source.Spec, want string) (string, string, error) {
	v, d, err := r.Client.Select(ctx, s, want)
	if err != nil {
		return "", "", err
	}
	if rerr := r.b.record(s, v, d); rerr != nil {
		return "", "", rerr
	}
	return v, d, nil
}

// record adds version v of s, at digest d, to the cached index of its
// namespace, unless the cache already records that digest.
func (b *Browser) record(s source.Spec, v, d string) error {
	p, err := b.indexPath(s.Registry, registry.Namespace(s))
	if err != nil {
		return err
	}
	idx := &registry.Index{Fragments: map[string]registry.IndexEntry{}}
	if data, rerr := os.ReadFile(p); rerr == nil { //nolint:gosec // under CacheDir, from checked names
		if idx, err = registry.DecodeIndex(data); err != nil {
			return err
		}
	}
	name := registry.Name(s)
	e := idx.Fragments[name]
	if e.Releases[v].Digest == d {
		return nil
	}
	if !slices.Contains(e.Versions, v) {
		e.Versions = append(e.Versions, v)
		sortVersions(e.Versions)
		e.Latest = e.Versions[len(e.Versions)-1]
	}
	if e.Releases == nil {
		e.Releases = map[string]registry.Release{}
	}
	rel := e.Releases[v]
	rel.Digest = d
	e.Releases[v] = rel
	idx.Fragments[name] = e
	data, err := json.Marshal(idx)
	if err != nil {
		return err
	}
	return writeFile(p, data)
}

type cachedOCI struct{ b *Browser }

func (c cachedOCI) Select(ctx context.Context, s source.Spec, want string) (string, string, error) {
	idx, err := c.b.Index(ctx, s.Registry, registry.Namespace(s))
	if err != nil {
		return "", "", err
	}
	e, ok := idx.Fragments[registry.Name(s)]
	if !ok {
		return "", "", fmt.Errorf("%w: the cached index of %s/%s lists no %s", ErrNotCached,
			s.Registry, registry.Namespace(s), registry.Name(s))
	}
	v, err := choose(e.Versions, want)
	if err != nil {
		return "", "", fmt.Errorf("%s: %w", s.Canonical(), err)
	}
	d := e.Releases[v].Digest
	if d == "" {
		return "", "", fmt.Errorf("%w: the cached index records no digest for %s %s (an older index); read it online once",
			ErrNotCached, s.Canonical(), v)
	}
	return v, d, nil
}

func (c cachedOCI) Fetch(ctx context.Context, s source.Spec, digest string, _ bool) ([]byte, error) {
	return c.b.o.Client.Fetch(ctx, s, digest, true)
}

func (c cachedOCI) Verify(
	ctx context.Context, s source.Spec, ver, digest string, trust registry.Trust, _ bool,
) (string, error) {
	return c.b.o.Client.Verify(ctx, s, ver, digest, trust, true)
}

// choose returns the version want selects among vs: one it names exactly,
// else the highest its constraint allows. Empty want allows any release.
func choose(vs []string, want string) (string, error) {
	for _, v := range vs {
		if v == strings.TrimPrefix(want, "v") {
			return v, nil
		}
	}
	c, err := version.ParseConstraint(want)
	if err != nil {
		return "", err
	}
	parsed := make([]version.Version, 0, len(vs))
	for _, v := range vs {
		if p, perr := version.Parse(v); perr == nil {
			parsed = append(parsed, p)
		}
	}
	best, ok := c.Highest(parsed)
	if !ok {
		return "", fmt.Errorf("no published version allows %q (versions: %s)", want, strings.Join(vs, ", "))
	}
	return best.String(), nil
}

// sortVersions sorts vs lowest first, as an index lists them.
func sortVersions(vs []string) {
	slices.SortFunc(vs, func(a, b string) int {
		va, ea := version.Parse(a)
		vb, eb := version.Parse(b)
		if ea == nil && eb == nil {
			if c := version.Compare(va, vb); c != 0 {
				return c
			}
		}
		return strings.Compare(a, b)
	})
}

// writeFile writes data to p through a temporary file and a rename.
func writeFile(p string, data []byte) (err error) {
	if merr := os.MkdirAll(filepath.Dir(p), 0o750); merr != nil {
		return merr
	}
	f, err := os.CreateTemp(filepath.Dir(p), ".tmp-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(f.Name()))
		}
	}()
	_, werr := f.Write(data)
	if cerr := errors.Join(werr, f.Close()); cerr != nil {
		return cerr
	}
	return os.Rename(f.Name(), p)
}
