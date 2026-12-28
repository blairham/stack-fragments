// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package registry

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/sigstore/sigstore-go/pkg/bundle"
	"github.com/sigstore/sigstore-go/pkg/sign"
	"github.com/sigstore/sigstore-go/pkg/verify"
	"google.golang.org/protobuf/encoding/protojson"
	"oras.land/oras-go/v2"
	"oras.land/oras-go/v2/content"

	"github.com/blairham/stack-fragments/source"
)

// MediaBundle is the type of a signature: a sigstore bundle, stored as an
// OCI referrer of the fragment manifest it signs.
const MediaBundle = "application/vnd.dev.sigstore.bundle.v0.3+json"

// maxBundleBytes bounds one fetched signature.
const maxBundleBytes = 1 << 20

// Errors a caller may test for.
var (
	// ErrUnsigned reports a fragment a trusted namespace requires to be
	// signed that carries no signature.
	ErrUnsigned = errors.New("fragment is not signed")
	// ErrUntrusted reports a fragment whose signatures were all made by
	// someone other than the namespace's trusted identity.
	ErrUntrusted = errors.New("fragment is not signed by the trusted identity")
)

// Trust is who a namespace's fragments must be signed by: a consumer's
// registries: entry's issuer and identity.
type Trust struct {
	// Issuer is the OIDC issuer of the signing certificate, exactly.
	Issuer string
	// Identity is the certificate's subject, exactly, after {name} and
	// {version} are replaced by the fragment's. Without {version} it gets
	// "@refs/tags/{name}/v{version}" appended, so a signature made for one
	// version's release can never vouch for another.
	Identity string
}

// Subject returns the exact certificate subject t requires of version ver
// of the fragment called name.
func (t Trust) Subject(name, ver string) string {
	id := t.Identity
	if !strings.Contains(id, "{version}") {
		id += "@refs/tags/{name}/v{version}"
	}
	return strings.NewReplacer("{name}", name, "{version}", ver).Replace(id)
}

// Signer makes a sigstore bundle over artifact.
type Signer interface {
	Sign(ctx context.Context, artifact []byte) ([]byte, error)
}

// KeylessSigner signs with an ephemeral key, a certificate from a Fulcio
// instance for the holder of IDToken, and an entry in a Rekor log.
type KeylessSigner struct {
	HTTPClient *http.Client
	FulcioURL  string
	RekorURL   string
	// IDToken is the signer's OIDC token: the CI job's identity.
	IDToken string
}

// Sign implements [Signer].
func (k KeylessSigner) Sign(_ context.Context, artifact []byte) ([]byte, error) {
	if k.IDToken == "" || k.FulcioURL == "" || k.RekorURL == "" {
		return nil, errors.New("registry: keyless signing needs a Fulcio URL, a Rekor URL and an OIDC token")
	}
	kp, err := sign.NewEphemeralKeypair(nil)
	if err != nil {
		return nil, err
	}
	var transport http.RoundTripper
	if k.HTTPClient != nil {
		transport = k.HTTPClient.Transport
	}
	b, err := sign.Bundle(&sign.PlainData{DataReader: bytes.NewReader(artifact)}, kp, sign.BundleOptions{
		CertificateProvider: sign.NewFulcio(
			&sign.FulcioOptions{BaseURL: k.FulcioURL, Transport: transport, Retries: 2},
		),
		CertificateProviderOptions: &sign.CertificateProviderOptions{IDToken: k.IDToken},
		TransparencyLogs: []sign.Transparency{
			sign.NewRekor(&sign.RekorOptions{BaseURL: k.RekorURL, Transport: transport, Retries: 2}),
		},
	})
	if err != nil {
		return nil, err
	}
	return protojson.Marshal(b)
}

// Sign signs the manifest at digest in s's repository with signer and
// stores the bundle as its referrer.
func (c *Client) Sign(ctx context.Context, s source.Spec, digest string, signer Signer) error {
	repo, err := c.fragmentRepo(s)
	if err != nil {
		return err
	}
	desc, err := repo.Resolve(ctx, digest)
	if err != nil {
		return err
	}
	manifest, err := content.FetchAll(ctx, repo, desc)
	if err != nil {
		return err
	}
	b, err := signer.Sign(ctx, manifest)
	if err != nil {
		return fmt.Errorf("registry: signing %s@%s: %w", s.Canonical(), digest, err)
	}
	layer, err := oras.PushBytes(ctx, repo, MediaBundle, b)
	if err != nil {
		return err
	}
	_, err = oras.PackManifest(ctx, repo, oras.PackManifestVersion1_1, MediaBundle, oras.PackManifestOptions{
		Subject:             &desc,
		Layers:              []ocispec.Descriptor{layer},
		ManifestAnnotations: map[string]string{ocispec.AnnotationCreated: fixedCreated},
	})
	return err
}

// Verify checks that the manifest at digest, version ver of s, carries a
// signature by trust's identity, and returns the subject it verified. The
// signatures are cached by digest, so a verified fragment verifies again
// offline.
func (c *Client) Verify(
	ctx context.Context,
	s source.Spec,
	ver, digest string,
	trust Trust,
	offline bool,
) (string, error) {
	if c.o.TrustedMaterial == nil {
		return "", errors.New("registry: verifying signatures needs a trusted root")
	}
	want := trust.Subject(Name(s), ver)
	identity, err := verify.NewShortCertificateIdentity(trust.Issuer, "", want, "")
	if err != nil {
		return "", err
	}
	raw, sum, err := c.bundles(ctx, s, digest, offline)
	if err != nil {
		return "", err
	}
	if len(raw) == 0 {
		return "", fmt.Errorf("%w: %s@%s", ErrUnsigned, s.Canonical(), digest)
	}
	v, err := verify.NewVerifier(c.o.TrustedMaterial, c.verifierOptions()...)
	if err != nil {
		return "", err
	}
	policy := verify.NewPolicy(verify.WithArtifactDigest("sha256", sum), verify.WithCertificateIdentity(identity))
	var errs []error
	for _, r := range raw {
		var b bundle.Bundle
		if err := b.UnmarshalJSON(r); err != nil {
			errs = append(errs, err)
			continue
		}
		if _, err := v.Verify(&b, policy); err != nil {
			errs = append(errs, err)
			continue
		}
		return want, nil
	}
	return "", fmt.Errorf("%w: %s@%s must be signed by %s (issuer %s): %w",
		ErrUntrusted, s.Canonical(), digest, want, trust.Issuer, errors.Join(errs...))
}

// verifierOptions is what a signature must prove: a transparency log entry,
// and a time from it at which the short-lived certificate was valid.
func (c *Client) verifierOptions() []verify.VerifierOption {
	return []verify.VerifierOption{verify.WithTransparencyLog(1), verify.WithObserverTimestamps(1)}
}

// bundles returns the signature bundles of the manifest at digest, from
// the cache when it holds them, and the digest's raw bytes.
func (c *Client) bundles(ctx context.Context, s source.Spec, digest string, offline bool) ([][]byte, []byte, error) {
	hexd, ok := strings.CutPrefix(digest, "sha256:")
	sum, err := hex.DecodeString(hexd)
	if !ok || err != nil || len(sum) != 32 {
		return nil, nil, fmt.Errorf("registry: %q is not a sha256 digest", digest)
	}
	dir := filepath.Join(c.o.CacheDir, "oci", "sha256", hexd, "signatures")
	if cached := readDir(dir); len(cached) > 0 || offline {
		if len(cached) == 0 {
			return nil, nil, fmt.Errorf("%w: no signatures cached for %s@%s, and fetching is offline",
				ErrNotCached, s.Canonical(), digest)
		}
		return cached, sum, nil
	}
	raw, err := c.fetchBundles(ctx, s, digest)
	if err != nil {
		return nil, nil, err
	}
	for i, r := range raw {
		if err := writeCache(filepath.Join(dir, fmt.Sprintf("%03d.json", i)), r); err != nil {
			return nil, nil, err
		}
	}
	return raw, sum, nil
}

func (c *Client) fetchBundles(ctx context.Context, s source.Spec, digest string) ([][]byte, error) {
	repo, err := c.fragmentRepo(s)
	if err != nil {
		return nil, err
	}
	desc, err := repo.Resolve(ctx, digest)
	if err != nil {
		return nil, err
	}
	var refs []ocispec.Descriptor
	if err := repo.Referrers(ctx, desc, MediaBundle, func(r []ocispec.Descriptor) error {
		refs = append(refs, r...)
		return nil
	}); err != nil {
		return nil, err
	}
	var out [][]byte
	for _, r := range refs {
		b, err := c.fetchBundle(ctx, repo, r)
		if err != nil {
			return nil, err
		}
		if b != nil {
			out = append(out, b)
		}
	}
	return out, nil
}

func (c *Client) fetchBundle(ctx context.Context, repo content.Fetcher, ref ocispec.Descriptor) ([]byte, error) {
	if ref.Size > maxBundleBytes {
		return nil, nil
	}
	mb, err := content.FetchAll(ctx, repo, ref)
	if err != nil {
		return nil, err
	}
	m, err := decodeManifest(mb)
	if err != nil || len(m.Layers) != 1 || m.Layers[0].MediaType != MediaBundle || m.Layers[0].Size > maxBundleBytes {
		return nil, nil //nolint:nilerr // a referrer that is not a bundle is skipped, not fatal
	}
	return content.FetchAll(ctx, repo, m.Layers[0])
}

func readDir(dir string) [][]byte {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out [][]byte
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		// Under CacheDir, in a directory named by a checked digest.
		p := filepath.Join(dir, e.Name())
		if b, err := os.ReadFile(p); err == nil { //nolint:gosec // see above
			out = append(out, b)
		}
	}
	return out
}
