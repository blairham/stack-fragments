// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2"
	"oras.land/oras-go/v2/content"
	"oras.land/oras-go/v2/errdef"

	"github.com/blairham/stack-fragments/format"
	"github.com/blairham/stack-fragments/source"
	"github.com/blairham/stack-fragments/version"
)

// Index lists what a namespace has published, so a registry can be browsed
// without a catalog API. It is the config of the manifest at
// <registry>/<namespace>/index:latest.
type Index struct {
	Fragments     map[string]IndexEntry `json:"fragments"`
	FormatVersion string                `json:"formatVersion"`
}

// IndexEntry is one fragment in an index.
type IndexEntry struct {
	Description string `json:"description,omitempty"`
	// Latest is the highest published version.
	Latest string `json:"latest"`
	// Versions are every published version, lowest first.
	Versions []string `json:"versions"`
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
	idx := empty
	if err := json.Unmarshal(cb, idx); err != nil {
		return nil, err
	}
	if idx.Fragments == nil {
		idx.Fragments = map[string]IndexEntry{}
	}
	return idx, nil
}

// AddToIndex records version of s in its namespace's index and returns the
// index manifest's digest. Two publishers updating one index at once can
// lose an entry; the next publish restores it, as the index is rebuilt from
// what it already lists plus the new version.
func (c *Client) AddToIndex(ctx context.Context, s source.Spec, ver, description string) (string, error) {
	ns := Namespace(s)
	idx, err := c.ReadIndex(ctx, s.Registry, ns)
	if err != nil {
		return "", err
	}
	name := Name(s)
	e := idx.Fragments[name]
	if !slices.Contains(e.Versions, ver) {
		e.Versions = append(e.Versions, ver)
	}
	sortVersions(e.Versions)
	e.Latest = e.Versions[len(e.Versions)-1]
	if description != "" {
		e.Description = description
	}
	idx.Fragments[name] = e
	return c.writeIndex(ctx, s.Registry, ns, idx)
}

func (c *Client) writeIndex(ctx context.Context, registry, namespace string, idx *Index) (string, error) {
	repo, err := c.repository(registry, indexRepo(namespace))
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(idx)
	if err != nil {
		return "", err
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
