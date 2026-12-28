// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2"
	"oras.land/oras-go/v2/content"
	"oras.land/oras-go/v2/errdef"

	"github.com/blairham/stack-fragments/format"
	"github.com/blairham/stack-fragments/source"
	"github.com/blairham/stack-fragments/version"
)

// IndexSchema is the index schema this package writes. Schema 1 (no schema
// field) lists each fragment's versions, latest version and description;
// schema 2 adds [IndexEntry.Releases]. Every addition is a new field, so a
// reader of an older schema reads a newer index and ignores what it does
// not know.
const IndexSchema = 2

// Index lists what a namespace has published, so a registry can be browsed
// without a catalog API. It is the config of the manifest at
// <registry>/<namespace>/index:latest.
type Index struct {
	Fragments     map[string]IndexEntry `json:"fragments"`
	FormatVersion string                `json:"formatVersion"`
	// Schema is the index schema: 0 for an index written before schema 2.
	Schema int `json:"schema,omitempty"`
}

// IndexEntry is one fragment in an index.
type IndexEntry struct {
	// Releases describe each published version, keyed by version. An index
	// of schema 1, or a version an older publisher added, has no entry for
	// it: read the fragment itself then.
	Releases    map[string]Release `json:"releases,omitempty"`
	Description string             `json:"description,omitempty"`
	// Latest is the highest published version.
	Latest string `json:"latest"`
	// Versions are every published version, lowest first.
	Versions []string `json:"versions"`
}

// Release is what an index records of one published version: enough to
// browse it, show its inputs and requirements, and read it by digest,
// without fetching the fragment. It is not signed: a reader that trusts a
// namespace verifies the fragment at Digest, never the index.
type Release struct {
	// Digest is the version's manifest digest.
	Digest      string        `json:"digest"`
	Description string        `json:"description,omitempty"`
	Inputs      []IndexInput  `json:"inputs,omitempty"`
	Requires    []Requirement `json:"requires,omitempty"`
}

// IndexInput is one input a release declares.
type IndexInput struct {
	// Default is the input's default, as a JSON value; absent when the
	// input has none.
	Default     any    `json:"default,omitempty"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	Description string `json:"description,omitempty"`
	Required    bool   `json:"required,omitempty"`
}

// NewRelease describes frag, published at digest with the requirements
// requires, for an index.
func NewRelease(frag *format.Fragment, digest string, requires []Requirement) Release {
	r := Release{Digest: digest, Description: frag.Description, Requires: requires}
	for _, name := range frag.InputNames() {
		in := frag.Inputs[name]
		ii := IndexInput{Name: name, Type: in.Type, Description: in.Description, Required: in.Required}
		if v, ok := in.DefaultValue(); ok {
			ii.Default = v
		}
		r.Inputs = append(r.Inputs, ii)
	}
	return r
}

const maxIndexBytes = 4 << 20

// ReadIndex returns registry's index for namespace: empty when there is
// none yet.
func (c *Client) ReadIndex(ctx context.Context, registry, namespace string) (*Index, error) {
	empty := &Index{FormatVersion: format.FormatVersion, Fragments: map[string]IndexEntry{}}
	repo, err := c.repository(registry, indexRepo(namespace))
	if err != nil {
		return nil, err
	}
	desc, err := repo.Resolve(ctx, IndexTag)
	if errors.Is(err, errdef.ErrNotFound) {
		return empty, nil
	}
	if err != nil {
		return nil, err
	}
	if desc.Size > maxIndexBytes {
		return nil, fmt.Errorf("registry: index manifest is %d bytes", desc.Size)
	}
	mb, err := content.FetchAll(ctx, repo, desc)
	if err != nil {
		return nil, err
	}
	var m ocispec.Manifest
	if jerr := json.Unmarshal(mb, &m); jerr != nil {
		return nil, jerr
	}
	if m.ArtifactType != IndexArtifactType || m.Config.MediaType != MediaIndexConfig || m.Config.Size > maxIndexBytes {
		return nil, fmt.Errorf("registry: %s/%s:%s is not a fragment index", registry, indexRepo(namespace), IndexTag)
	}
	cb, err := content.FetchAll(ctx, repo, m.Config)
	if err != nil {
		return nil, err
	}
	return DecodeIndex(cb)
}

// DecodeIndex reads an index config, of any schema.
func DecodeIndex(b []byte) (*Index, error) {
	idx := &Index{}
	if err := json.Unmarshal(b, idx); err != nil {
		return nil, fmt.Errorf("registry: index: %w", err)
	}
	if idx.Fragments == nil {
		idx.Fragments = map[string]IndexEntry{}
	}
	return idx, nil
}

// AddToIndex records version ver of s, described by rel, in its namespace's
// index and returns the index manifest's digest. Two publishers updating
// one index at once can lose an entry: publishers that may run at once
// should publish without updating the index and leave it to one
// serialized [Client.RebuildIndex].
func (c *Client) AddToIndex(ctx context.Context, s source.Spec, ver string, rel Release) (string, error) {
	ns := Namespace(s)
	idx, err := c.ReadIndex(ctx, s.Registry, ns)
	if err != nil {
		return "", err
	}
	idx.Fragments[Name(s)] = withRelease(idx.Fragments[Name(s)], ver, rel)
	return c.writeIndex(ctx, s.Registry, ns, idx)
}

// withRelease returns e with version ver, described by rel, added.
func withRelease(e IndexEntry, ver string, rel Release) IndexEntry {
	if !slices.Contains(e.Versions, ver) {
		e.Versions = append(e.Versions, ver)
	}
	sortVersions(e.Versions)
	e.Latest = e.Versions[len(e.Versions)-1]
	if e.Releases == nil {
		e.Releases = map[string]Release{}
	}
	e.Releases[ver] = rel
	if d := e.Releases[e.Latest].Description; d != "" {
		e.Description = d
	} else if ver == e.Latest && rel.Description != "" {
		e.Description = rel.Description
	}
	return e
}

// RebuildIndex rebuilds namespace's index from what the registry holds:
// every fragment the index already lists plus those names, each with
// every version its repository has tagged, read from the fragments
// themselves. A fragment with no published version is left out. It
// returns the index written and its manifest's digest.
//
// A registry gives no portable way to list repositories, so a fragment the
// index has lost must be named.
func (c *Client) RebuildIndex(ctx context.Context, registry, namespace string, names []string) (*Index, string, error) {
	old, err := c.ReadIndex(ctx, registry, namespace)
	if err != nil {
		return nil, "", err
	}
	all := map[string]bool{}
	for n := range old.Fragments {
		all[n] = true
	}
	for _, n := range names {
		all[n] = true
	}
	idx := &Index{FormatVersion: format.FormatVersion, Fragments: map[string]IndexEntry{}}
	for _, name := range slices.Sorted(maps.Keys(all)) {
		e, rerr := c.rebuildEntry(ctx, registry, namespace, name)
		if rerr != nil {
			return nil, "", rerr
		}
		if len(e.Versions) > 0 {
			idx.Fragments[name] = e
		}
	}
	d, err := c.writeIndex(ctx, registry, namespace, idx)
	if err != nil {
		return nil, "", err
	}
	return idx, d, nil
}

func (c *Client) rebuildEntry(ctx context.Context, registry, namespace, name string) (IndexEntry, error) {
	repo := name
	if namespace != "" {
		repo = namespace + "/" + name
	}
	s, err := source.Parse("oci://"+registry+"/"+repo, "", nil)
	if err != nil {
		return IndexEntry{}, err
	}
	vs, err := c.Versions(ctx, s)
	if err != nil {
		return IndexEntry{}, fmt.Errorf("%s: %w", s.Canonical(), err)
	}
	var e IndexEntry
	for _, v := range vs {
		rel, err := c.ReadRelease(ctx, s, v)
		if err != nil {
			return IndexEntry{}, fmt.Errorf("%s %s: %w", s.Canonical(), v, err)
		}
		e = withRelease(e, v, rel)
	}
	return e, nil
}

// ReadRelease reads version ver of s from the registry and describes it as
// an index would.
func (c *Client) ReadRelease(ctx context.Context, s source.Spec, ver string) (Release, error) {
	repo, err := c.fragmentRepo(s)
	if err != nil {
		return Release{}, err
	}
	desc, err := repo.Resolve(ctx, TagOf(ver))
	if err != nil {
		return Release{}, err
	}
	digest := desc.Digest.String()
	if desc.Size > maxFragmentBytes {
		return Release{}, fmt.Errorf("manifest is %d bytes", desc.Size)
	}
	mb, err := content.FetchAll(ctx, repo, desc)
	if err != nil {
		return Release{}, err
	}
	m, err := decodeManifest(mb)
	if err != nil {
		return Release{}, err
	}
	if m.ArtifactType != ArtifactType || m.Config.MediaType != MediaConfig || m.Config.Size > maxFragmentBytes {
		return Release{}, ErrNotFragment
	}
	cb, err := content.FetchAll(ctx, repo, m.Config)
	if err != nil {
		return Release{}, err
	}
	var cfg Config
	if jerr := json.Unmarshal(cb, &cfg); jerr != nil {
		return Release{}, fmt.Errorf("config: %w", jerr)
	}
	data, err := c.Fetch(ctx, s, digest, false)
	if err != nil {
		return Release{}, err
	}
	frag, err := format.Decode(s.Canonical()+"@"+ver, data, format.Limits{})
	if err != nil {
		return Release{}, err
	}
	return NewRelease(frag, digest, cfg.Requires), nil
}

func (c *Client) writeIndex(ctx context.Context, registry, namespace string, idx *Index) (string, error) {
	repo, err := c.repository(registry, indexRepo(namespace))
	if err != nil {
		return "", err
	}
	idx.Schema = IndexSchema
	b, err := json.Marshal(idx)
	if err != nil {
		return "", err
	}
	if len(b) > maxIndexBytes {
		return "", fmt.Errorf("registry: the index would be %d bytes, more than %d", len(b), maxIndexBytes)
	}
	cfg, err := oras.PushBytes(ctx, repo, MediaIndexConfig, b)
	if err != nil {
		return "", err
	}
	desc, err := oras.PackManifest(ctx, repo, oras.PackManifestVersion1_1, IndexArtifactType, oras.PackManifestOptions{
		ConfigDescriptor:    &cfg,
		ManifestAnnotations: map[string]string{ocispec.AnnotationCreated: fixedCreated},
	})
	if err != nil {
		return "", err
	}
	if err := repo.Tag(ctx, desc, IndexTag); err != nil {
		return "", err
	}
	return desc.Digest.String(), nil
}

func indexRepo(namespace string) string {
	if namespace == "" {
		return IndexRepository
	}
	return namespace + "/" + IndexRepository
}

func sortVersions(vs []string) {
	slices.SortFunc(vs, func(a, b string) int {
		va, ea := version.Parse(a)
		vb, eb := version.Parse(b)
		if ea != nil || eb != nil {
			return compareStrings(a, b)
		}
		if c := version.Compare(va, vb); c != 0 {
			return c
		}
		return compareStrings(a, b)
	})
}

func compareStrings(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}
