// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package registry_test

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	protobundle "github.com/sigstore/protobuf-specs/gen/pb-go/bundle/v1"
	protocommon "github.com/sigstore/protobuf-specs/gen/pb-go/common/v1"
	protorekor "github.com/sigstore/protobuf-specs/gen/pb-go/rekor/v1"
	"github.com/sigstore/sigstore-go/pkg/testing/ca"
	"github.com/sigstore/sigstore-go/pkg/tlog"
	"github.com/sigstore/sigstore-go/pkg/verify"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/blairham/stack-fragments/browse"
	"github.com/blairham/stack-fragments/catalog"
	"github.com/blairham/stack-fragments/format"
	"github.com/blairham/stack-fragments/lock"
	"github.com/blairham/stack-fragments/registry"
	"github.com/blairham/stack-fragments/registry/server"
	"github.com/blairham/stack-fragments/resolve"
)

const (
	issuer   = "https://token.example.dev"
	workflow = "https://git.example.dev/acme/fragments/.github/workflows/publish.yml"
)

// virtualSigner signs as subject with a test certificate authority and
// transparency log, and builds the same bundle a real keyless signing does.
type virtualSigner struct {
	ca      *ca.VirtualSigstore
	subject string
}

func (v virtualSigner) Sign(_ context.Context, artifact []byte) ([]byte, error) {
	e, err := v.ca.Sign(v.subject, issuer, artifact)
	if err != nil {
		return nil, err
	}
	vc, err := e.VerificationContent()
	if err != nil {
		return nil, err
	}
	sc, err := e.SignatureContent()
	if err != nil {
		return nil, err
	}
	entries, err := e.TlogEntries()
	if err != nil {
		return nil, err
	}
	tlogs := make([]*protorekor.TransparencyLogEntry, 0, len(entries))
	for _, t := range entries {
		// The test log keeps its entry's promise to itself; sign it again
		// so the bundle carries it, as a real log's response does.
		set, err := v.ca.RekorSignPayload(tlog.RekorPayload{
			Body: t.Body(), IntegratedTime: t.IntegratedTime().Unix(), LogIndex: t.LogIndex(),
			LogID: hex.EncodeToString([]byte(t.LogKeyID())),
		})
		if err != nil {
			return nil, err
		}
		tle := t.TransparencyLogEntry()
		tle.KindVersion = &protorekor.KindVersion{Kind: "hashedrekord", Version: "0.0.1"}
		tle.InclusionPromise = &protorekor.InclusionPromise{SignedEntryTimestamp: set}
		if tle.InclusionProof, err = inclusionProof(v.ca, tle); err != nil {
			return nil, err
		}
		tlogs = append(tlogs, tle)
	}
	ms := sc.MessageSignatureContent()
	b := &protobundle.Bundle{
		MediaType: registry.MediaBundle,
		VerificationMaterial: &protobundle.VerificationMaterial{
			Content: &protobundle.VerificationMaterial_Certificate{
				Certificate: &protocommon.X509Certificate{RawBytes: vc.Certificate().Raw},
			},
			TlogEntries: tlogs,
		},
		Content: &protobundle.Bundle_MessageSignature{MessageSignature: &protocommon.MessageSignature{
			MessageDigest: &protocommon.HashOutput{Algorithm: protocommon.HashAlgorithm_SHA2_256, Digest: ms.Digest()},
			Signature:     ms.Signature(),
		}},
	}
	return protojson.Marshal(b)
}

var _ verify.SignedEntity = (*ca.TestEntity)(nil)

func TestSignAndVerify(t *testing.T) {
	vs, err := ca.NewVirtualSigstore()
	if err != nil {
		t.Fatal(err)
	}
	host := start(t)
	s := spec(t, host, "acme/db")
	pub := client(t, true)
	d1, err := pub.Publish(t.Context(), s, "1.0.0", frag("1"), registry.Config{})
	if err != nil {
		t.Fatal(err)
	}
	d2, err := pub.Publish(t.Context(), s, "2.0.0", frag("2"), registry.Config{})
	if err != nil {
		t.Fatal(err)
	}
	trust := registry.Trust{Issuer: issuer, Identity: workflow}
	if err = pub.Sign(t.Context(), s, d1, virtualSigner{ca: vs, subject: trust.Subject("db", "1.0.0")}); err != nil {
		t.Fatal(err)
	}
	// Version 2's manifest is signed, but by the release of version 1.
	if err = pub.Sign(t.Context(), s, d2, virtualSigner{ca: vs, subject: trust.Subject("db", "1.0.0")}); err != nil {
		t.Fatal(err)
	}

	reader, err := registry.New(registry.Options{CacheDir: t.TempDir(), PlainHTTP: true, TrustedMaterial: vs})
	if err != nil {
		t.Fatal(err)
	}
	got, err := reader.Verify(t.Context(), s, "1.0.0", d1, trust, false)
	if err != nil || got != workflow+"@refs/tags/db/v1.0.0" {
		t.Fatalf("verify 1.0.0: %q %v", got, err)
	}
	if _, err = reader.Verify(t.Context(), s, "1.0.0", d1, trust, true); err != nil {
		t.Fatalf("offline verify from the cache: %v", err)
	}
	if _, err = reader.Verify(t.Context(), s, "2.0.0", d2, trust, false); !errors.Is(err, registry.ErrUntrusted) {
		t.Fatalf("a signature from another version's release: err = %v", err)
	}
	other := registry.Trust{
		Issuer:   issuer,
		Identity: "https://git.example.dev/evil/fragments/.github/workflows/publish.yml",
	}
	if _, err = reader.Verify(t.Context(), s, "1.0.0", d1, other, false); !errors.Is(err, registry.ErrUntrusted) {
		t.Fatalf("another identity: err = %v", err)
	}
	d3, err := pub.Publish(t.Context(), s, "3.0.0", frag("3"), registry.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = reader.Verify(t.Context(), s, "3.0.0", d3, trust, false); !errors.Is(err, registry.ErrUnsigned) {
		t.Fatalf("unsigned: err = %v", err)
	}
}

func TestTrustSubject(t *testing.T) {
	for _, c := range []struct{ identity, want string }{
		{workflow, workflow + "@refs/tags/db/v1.2.0"},
		{workflow + "@refs/tags/stack/{name}/v{version}", workflow + "@refs/tags/stack/db/v1.2.0"},
	} {
		if got := (registry.Trust{Identity: c.identity}).Subject("db", "1.2.0"); got != c.want {
			t.Errorf("%s: %s, want %s", c.identity, got, c.want)
		}
	}
}

// inclusionProof is the test log's proof that tle is in it.
func inclusionProof(vs *ca.VirtualSigstore, tle *protorekor.TransparencyLogEntry) (*protorekor.InclusionProof, error) {
	p, err := vs.GetInclusionProof(tle.CanonicalizedBody)
	if err != nil {
		return nil, err
	}
	hashes := make([][]byte, 0, len(p.Hashes))
	for _, h := range p.Hashes {
		b, herr := hex.DecodeString(h)
		if herr != nil {
			return nil, herr
		}
		hashes = append(hashes, b)
	}
	root, err := hex.DecodeString(*p.RootHash)
	if err != nil {
		return nil, err
	}
	return &protorekor.InclusionProof{
		LogIndex: *p.LogIndex, RootHash: root, TreeSize: *p.TreeSize, Hashes: hashes,
		Checkpoint: &protorekor.Checkpoint{Envelope: *p.Checkpoint},
	}, nil
}

func TestResolveVerifiesTrustedNamespaces(t *testing.T) {
	vs, err := ca.NewVirtualSigstore()
	if err != nil {
		t.Fatal(err)
	}
	host := start(t)
	s := spec(t, host, "acme/db")
	pub := client(t, true)
	trust := registry.Trust{Issuer: issuer, Identity: workflow}
	for _, v := range []string{"1.0.0", "2.0.0"} {
		d, perr := pub.Publish(t.Context(), s, v, frag(v), registry.Config{})
		if perr != nil {
			t.Fatal(perr)
		}
		// 2.0.0 is signed by 1.0.0's release, so it must not resolve.
		if serr := pub.Sign(t.Context(), s, d, virtualSigner{ca: vs, subject: trust.Subject("db", "1.0.0")}); serr != nil {
			t.Fatal(serr)
		}
	}
	reader, err := registry.New(registry.Options{CacheDir: t.TempDir(), PlainHTTP: true, TrustedMaterial: vs})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	stack := filepath.Join(dir, "stack.yaml")
	write := func(version string) {
		t.Helper()
		body := "registries:\n  acme:\n    template: oci://" + host + "/acme/{name}\n    identity: " + workflow +
			"\n    issuer: " + issuer + "\nuse:\n  - source: acme/db\n    version: " + version + "\n"
		if werr := os.WriteFile(stack, []byte(body), 0o600); werr != nil {
			t.Fatal(werr)
		}
	}
	write("^1")
	res, err := resolve.Resolve(
		t.Context(),
		resolve.Options{OCI: reader},
		resolve.Request{StackFile: stack, Mode: resolve.Ensure},
	)
	if err != nil || len(res.Overlays) != 1 {
		t.Fatalf("resolve ^1: %v", err)
	}
	l, err := lock.Read(filepath.Join(dir, lock.File))
	if err != nil || l.Fragments["oci://"+host+"/acme/db"].Signer != workflow+"@refs/tags/db/v1.0.0" {
		t.Fatalf("lock %+v err %v", l.Fragments, err)
	}
	write("^2")
	_, err = resolve.Resolve(
		t.Context(),
		resolve.Options{OCI: reader},
		resolve.Request{StackFile: stack, Mode: resolve.Update},
	)
	if !errors.Is(err, registry.ErrUntrusted) {
		t.Fatalf("resolve ^2: err = %v, want ErrUntrusted", err)
	}
}

// TestBrowseVerifiesWithoutAStackFile inspects a signed fragment with the
// trust given as request registries, as show's -issuer and -identity do,
// first online and then offline from what the first read cached: the
// index for selection, the fragment and its signatures.
func TestBrowseVerifiesWithoutAStackFile(t *testing.T) {
	vs, err := ca.NewVirtualSigstore()
	if err != nil {
		t.Fatal(err)
	}
	srv, err := server.New(server.Options{Dir: t.TempDir(), WriteToken: token})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	host := strings.TrimPrefix(ts.URL, "http://")
	s := spec(t, host, "acme/db")
	pub := client(t, true)
	d, err := pub.Publish(t.Context(), s, "1.0.0", frag("1"), registry.Config{})
	if err != nil {
		t.Fatal(err)
	}
	trust := registry.Trust{Issuer: issuer, Identity: workflow}
	if err = pub.Sign(t.Context(), s, d, virtualSigner{ca: vs, subject: trust.Subject("db", "1.0.0")}); err != nil {
		t.Fatal(err)
	}
	if _, _, err = pub.RebuildIndex(t.Context(), host, "acme", []string{"db"}); err != nil {
		t.Fatal(err)
	}
	cache := t.TempDir()
	reader, err := registry.New(registry.Options{CacheDir: cache, PlainHTTP: true, TrustedMaterial: vs})
	if err != nil {
		t.Fatal(err)
	}
	regs := func(identity string) map[string]format.Registry {
		return map[string]format.Registry{"flags": {
			Template: "oci://" + host + "/acme/{name}", Issuer: issuer, Identity: identity,
		}}
	}
	inspect := func(offline bool, identity string) (*resolve.Inspected, error) {
		b, berr := browse.New(browse.Options{Client: reader, CacheDir: cache, Offline: offline})
		if berr != nil {
			t.Fatal(berr)
		}
		if !offline {
			if _, ierr := b.Index(t.Context(), host, "acme"); ierr != nil {
				t.Fatal(ierr)
			}
		}
		return resolve.Inspect(t.Context(), resolve.Options{OCI: b.OCI()}, resolve.InspectRequest{
			Source: "oci://" + host + "/acme/db", Version: "^1", Registries: regs(identity),
		})
	}
	for _, offline := range []bool{false, true} {
		if offline {
			ts.Close() // offline must not need the registry at all
		}
		in, ierr := inspect(offline, workflow)
		if ierr != nil || in.Signer != workflow+"@refs/tags/db/v1.0.0" || in.Pin != d {
			t.Fatalf("offline=%v: %+v %v", offline, in, ierr)
		}
	}
	if _, err = inspect(true, workflow+"-evil"); !errors.Is(err, registry.ErrUntrusted) {
		t.Fatalf("another identity: err = %v", err)
	}
	empty, err := browse.New(browse.Options{Client: reader, CacheDir: t.TempDir(), Offline: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = empty.Index(t.Context(), host, "acme"); !errors.Is(err, registry.ErrNotCached) {
		t.Fatalf("offline with nothing cached: err = %v", err)
	}
}

// TestCatalogVerifiesEveryVersion builds a catalog that demands a signer:
// the signer is shown, and a version that does not verify fails the build.
func TestCatalogVerifiesEveryVersion(t *testing.T) {
	vs, err := ca.NewVirtualSigstore()
	if err != nil {
		t.Fatal(err)
	}
	host := start(t)
	s := spec(t, host, "acme/db")
	pub := client(t, true)
	d, err := pub.Publish(t.Context(), s, "1.0.0", frag("1"), registry.Config{})
	if err != nil {
		t.Fatal(err)
	}
	trust := registry.Trust{Issuer: issuer, Identity: workflow}
	if err = pub.Sign(t.Context(), s, d, virtualSigner{ca: vs, subject: trust.Subject("db", "1.0.0")}); err != nil {
		t.Fatal(err)
	}
	if _, _, err = pub.RebuildIndex(t.Context(), host, "acme", []string{"db"}); err != nil {
		t.Fatal(err)
	}
	reader, err := registry.New(registry.Options{CacheDir: t.TempDir(), PlainHTTP: true, TrustedMaterial: vs})
	if err != nil {
		t.Fatal(err)
	}
	o := catalog.Options{Client: reader, Registry: host, Namespace: "acme", Trust: &trust}
	site, err := catalog.Build(t.Context(), o)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`<span class="ok">verified</span> <code class="digest">` + workflow + `@refs/tags/db/v1.0.0</code>`,
		"    issuer: " + issuer + "\n    identity: " + workflow + "\n",
	} {
		if !strings.Contains(string(site["db/index.html"]), want) {
			t.Errorf("db/index.html lacks %q", want)
		}
	}
	o.Trust = &registry.Trust{Issuer: issuer, Identity: workflow + "-other"}
	if _, err = catalog.Build(t.Context(), o); !errors.Is(err, registry.ErrUntrusted) {
		t.Fatalf("another identity: err = %v", err)
	}
}
