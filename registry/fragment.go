// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package registry

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2"
	"oras.land/oras-go/v2/content"
	"oras.land/oras-go/v2/errdef"
	"oras.land/oras-go/v2/registry/remote"
	"oras.land/oras-go/v2/registry/remote/errcode"

	"github.com/blairham/stack-fragments/format"
	"github.com/blairham/stack-fragments/source"
	"github.com/blairham/stack-fragments/version"
)

// Config is a fragment artifact's config: what a registry browser or a
// planner can read without fetching the layer.
type Config struct {
	Name          string        `json:"name"`
	Version       string        `json:"version"`
	FormatVersion string        `json:"formatVersion"`
	Description   string        `json:"description,omitempty"`
	Requires      []Requirement `json:"requires,omitempty"`
}

// Requirement is one requirement a config lists.
type Requirement struct {
	Source  string `json:"source"`
	Version string `json:"version,omitempty"`
}

// fixedCreated keeps manifests deterministic: a manifest's digest depends
// on its bytes alone.
const fixedCreated = "1970-01-01T00:00:00Z"

// FragmentFile is the layer's one file.
const FragmentFile = "fragment.yaml"

// maxFragmentBytes bounds a fetched layer, before and after decompression.
const maxFragmentBytes = 4 << 20

// Publish pushes fragment as version of s and returns its manifest digest.
// Publishing the same bytes again is a no-op; publishing other bytes under
// a published version is [ErrExists].
func (c *Client) Publish(ctx context.Context, s source.Spec, ver string, fragment []byte, cfg Config) (string, error) {
	if _, err := version.Parse(ver); err != nil {
		return "", fmt.Errorf("registry: version %q: %w", ver, err)
	}
	repo, err := c.fragmentRepo(s)
	if err != nil {
		return "", err
	}
	cfg.Version, cfg.FormatVersion = ver, format.FormatVersion
	if cfg.Name == "" {
		cfg.Name = Name(s)
	}
	cfgBytes, err := json.Marshal(cfg)
	if err != nil {
		return "", err
	}
	layer, err := packLayer(fragment)
	if err != nil {
		return "", err
	}
	desc, err := c.pack(ctx, repo, cfgBytes, layer)
	if err != nil {
		return "", err
	}
	tag := TagOf(ver)
	if existing, rerr := repo.Resolve(ctx, tag); rerr == nil {
		if existing.Digest != desc.Digest {
			return "", fmt.Errorf("%w: %s %s is %s", ErrExists, s.Canonical(), ver, existing.Digest)
		}
		return desc.Digest.String(), nil
	} else if !errors.Is(rerr, errdef.ErrNotFound) {
		return "", rerr
	}
	if err := repo.Tag(ctx, desc, tag); err != nil {
		return "", err
	}
	return desc.Digest.String(), nil
}

func (c *Client) pack(ctx context.Context, repo oras.Target, cfg, layer []byte) (ocispec.Descriptor, error) {
	cfgDesc, err := oras.PushBytes(ctx, repo, MediaConfig, cfg)
	if err != nil {
		return ocispec.Descriptor{}, err
	}
	layerDesc, err := oras.PushBytes(ctx, repo, MediaLayer, layer)
	if err != nil {
		return ocispec.Descriptor{}, err
	}
	layerDesc.Annotations = map[string]string{ocispec.AnnotationTitle: FragmentFile}
	return oras.PackManifest(ctx, repo, oras.PackManifestVersion1_1, ArtifactType, oras.PackManifestOptions{
		ConfigDescriptor:    &cfgDesc,
		Layers:              []ocispec.Descriptor{layerDesc},
		ManifestAnnotations: map[string]string{ocispec.AnnotationCreated: fixedCreated},
	})
}

// packLayer is a deterministic tar+gzip of one file.
func packLayer(fragment []byte) ([]byte, error) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	h := &tar.Header{
		Name:     FragmentFile,
		Mode:     0o644,
		Size:     int64(len(fragment)),
		Typeflag: tar.TypeReg,
		Format:   tar.FormatPAX,
	}
	if err := tw.WriteHeader(h); err != nil {
		return nil, err
	}
	if _, err := tw.Write(fragment); err != nil {
		return nil, err
	}
	if err := errors.Join(tw.Close(), gz.Close()); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Versions returns the versions s has published, as tags spell them back.
func (c *Client) Versions(ctx context.Context, s source.Spec) ([]string, error) {
	repo, err := c.fragmentRepo(s)
	if err != nil {
		return nil, err
	}
	var out []string
	err = repo.Tags(ctx, "", func(tags []string) error {
		for _, t := range tags {
			if _, perr := version.Parse(VersionOf(t)); perr == nil {
				out = append(out, VersionOf(t))
			}
		}
		return nil
	})
	if notFound(err) {
		return nil, nil
	}
	return out, err
}

// Select returns the version want selects among s's published versions,
// and its manifest digest. A want naming a published version exactly wins
// before it is read as a constraint.
func (c *Client) Select(ctx context.Context, s source.Spec, want string) (string, string, error) {
	vs, err := c.Versions(ctx, s)
	if err != nil {
		return "", "", err
	}
	chosen := ""
	for _, v := range vs {
		if v == strings.TrimPrefix(want, "v") {
			chosen = v
		}
	}
	if chosen == "" {
		chosen, err = highest(vs, want)
		if err != nil {
			return "", "", fmt.Errorf("%s: %w", s.Canonical(), err)
		}
	}
	repo, err := c.fragmentRepo(s)
	if err != nil {
		return "", "", err
	}
	desc, err := repo.Resolve(ctx, TagOf(chosen))
	if err != nil {
		return "", "", err
	}
	return chosen, desc.Digest.String(), nil
}

func highest(vs []string, want string) (string, error) {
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
		return "", fmt.Errorf("no published version allows %q (versions: %s)", want, list(vs))
	}
	return best.String(), nil
}

func list(vs []string) string {
	if len(vs) == 0 {
		return "none"
	}
	return strings.Join(vs, ", ")
}

// Fetch returns the fragment document of s at digest, from the cache when
// it is there. Offline, it reads only the cache.
func (c *Client) Fetch(ctx context.Context, s source.Spec, digest string, offline bool) ([]byte, error) {
	cached := c.cachePath(digest)
	if cached == "" {
		return nil, fmt.Errorf("registry: %q is not a sha256 digest", digest)
	}
	if b, err := os.ReadFile(cached); err == nil { //nolint:gosec // built from a checked digest under CacheDir
		return b, nil
	}
	if offline {
		return nil, fmt.Errorf("%w: %s@%s, and fetching is offline", ErrNotCached, s.Canonical(), digest)
	}
	repo, err := c.fragmentRepo(s)
	if err != nil {
		return nil, err
	}
	b, err := c.fetchFragment(ctx, repo, digest)
	if err != nil {
		return nil, fmt.Errorf("%s@%s: %w", s.Canonical(), digest, err)
	}
	if err := writeCache(cached, b); err != nil {
		return nil, err
	}
	return b, nil
}

func (c *Client) fetchFragment(ctx context.Context, repo *remote.Repository, digest string) ([]byte, error) {
	desc, err := repo.Resolve(ctx, digest)
	if err != nil {
		return nil, err
	}
	if desc.Size > maxFragmentBytes {
		return nil, fmt.Errorf("manifest is %d bytes", desc.Size)
	}
	mb, err := content.FetchAll(ctx, repo, desc)
	if err != nil {
		return nil, err
	}
	m, err := decodeManifest(mb)
	if err != nil {
		return nil, err
	}
	if m.ArtifactType != ArtifactType || len(m.Layers) != 1 || m.Layers[0].MediaType != MediaLayer {
		return nil, ErrNotFragment
	}
	if m.Layers[0].Size > maxFragmentBytes {
		return nil, fmt.Errorf("layer is %d bytes", m.Layers[0].Size)
	}
	lb, err := content.FetchAll(ctx, repo, m.Layers[0])
	if err != nil {
		return nil, err
	}
	return unpackLayer(lb)
}

func unpackLayer(layer []byte) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(layer))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("%w: the layer holds no %s", ErrNotFragment, FragmentFile)
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg || h.Name != FragmentFile {
			continue
		}
		b, err := io.ReadAll(io.LimitReader(tr, maxFragmentBytes+1))
		if err != nil {
			return nil, err
		}
		if len(b) > maxFragmentBytes {
			return nil, fmt.Errorf("%s is larger than %d bytes", FragmentFile, maxFragmentBytes)
		}
		return b, nil
	}
}

func (c *Client) cachePath(digest string) string {
	hexd, ok := strings.CutPrefix(digest, "sha256:")
	if !ok || len(hexd) != 64 || strings.Trim(hexd, "0123456789abcdef") != "" {
		return ""
	}
	return filepath.Join(c.o.CacheDir, "oci", "sha256", hexd, FragmentFile)
}

// writeCache writes b to p, a path cachePath built from a checked digest,
// through a temporary file and a rename.
func writeCache(p string, b []byte) (err error) {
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
	_, werr := f.Write(b)
	if cerr := errors.Join(werr, f.Close()); cerr != nil {
		return cerr
	}
	return os.Rename(f.Name(), p)
}

func decodeManifest(b []byte) (*ocispec.Manifest, error) {
	var m ocispec.Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

// notFound says whether err is a registry's "no such repository or tag".
func notFound(err error) bool {
	var resp *errcode.ErrorResponse
	return errors.Is(err, errdef.ErrNotFound) || (errors.As(err, &resp) && resp.StatusCode == http.StatusNotFound)
}
