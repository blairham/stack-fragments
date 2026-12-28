// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package pack_test

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/blairham/stack-fragments/lock"
	"github.com/blairham/stack-fragments/pack"
	"github.com/blairham/stack-fragments/registry"
	"github.com/blairham/stack-fragments/registry/server"
	"github.com/blairham/stack-fragments/resolve"
)

func frag(name, body string) string {
	return "apiVersion: stack-fragments/v1alpha1\nkind: Fragment\nname: " + name + "\n" + body
}

func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for p, body := range files {
		full := filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func setup(t *testing.T) (*registry.Client, pack.Target, string) {
	t.Helper()
	srv, err := server.New(server.Options{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	host := strings.TrimPrefix(ts.URL, "http://")
	c, err := registry.New(registry.Options{CacheDir: t.TempDir(), PlainHTTP: true})
	if err != nil {
		t.Fatal(err)
	}
	return c, pack.Target{Registry: host, Namespace: "acme"}, host
}

const dbBody = "inputs:\n  port: {type: int, default: 5432}\nstack:\n  services:\n    db: {image: example.dev/db}\n"

func repo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	write(t, dir, map[string]string{
		"db/fragment.yaml":    frag("db", dbBody),
		"cache/fragment.yaml": frag("cache", "stack:\n  services:\n    cache: {image: example.dev/cache}\n"),
		"web/fragment.yaml": frag("web", `# the web tier
requires:
  - source: ../db
    with: {port: 6000}
  - source: self
    path: cache
stack:
  services:
    web: {image: example.dev/web}
`),
	})
	return dir
}

func plan(t *testing.T, c *registry.Client, tgt pack.Target, dir, ver string) *pack.Plan {
	t.Helper()
	p, err := pack.Build(t.Context(), filepath.Join(dir, "web", "fragment.yaml"),
		pack.Options{Registry: c, Target: tgt, RepoRoot: dir, Version: ver})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func summary(p *pack.Plan) string {
	s := make([]string, 0, len(p.Steps))
	for _, st := range p.Steps {
		r := "new"
		if st.Reused {
			r = "reused"
		}
		s = append(s, st.Name+"@"+st.Version+":"+r)
	}
	return strings.Join(s, " ")
}

func TestPackClosure(t *testing.T) {
	c, tgt, host := setup(t)
	dir := repo(t)
	p := plan(t, c, tgt, dir, "1.0.0")
	if got := summary(p); got != "db@0.1.0:new cache@0.1.0:new web@1.0.0:new" {
		t.Fatalf("first plan: %s", got)
	}
	web := string(p.Steps[2].Data)
	for _, want := range []string{
		"source: oci://" + host + "/acme/db\n    version: 0.1.0",
		"source: oci://" + host + "/acme/cache",
		"# the web tier",
		"with: {port: 6000}",
	} {
		if !strings.Contains(web, want) {
			t.Errorf("rewritten web lacks %q:\n%s", want, web)
		}
	}
	if strings.Contains(web, "path:") {
		t.Errorf("a path survived the rewrite:\n%s", web)
	}
	if err := pack.Publish(t.Context(), c, p, pack.PublishOptions{}); err != nil {
		t.Fatal(err)
	}
	idx, err := c.ReadIndex(t.Context(), host, "acme")
	if err != nil {
		t.Fatal(err)
	}
	rel := idx.Fragments["web"].Releases["1.0.0"]
	if idx.Schema != registry.IndexSchema || rel.Digest != p.Steps[2].Digest || len(rel.Requires) != 2 ||
		rel.Requires[0].Source != "oci://"+host+"/acme/db" || rel.Requires[0].Version != "0.1.0" {
		t.Fatalf("index records web 1.0.0 as %+v (schema %d)", rel, idx.Schema)
	}
	if in := idx.Fragments["db"].Releases["0.1.0"].Inputs; len(in) != 1 || in[0].Name != "port" ||
		in[0].Type != "int" || in[0].Default != float64(5432) {
		t.Fatalf("index records db's inputs as %+v", in)
	}

	if got := summary(plan(t, c, tgt, dir, "1.0.0")); got != "db@0.1.0:reused cache@0.1.0:reused web@1.0.0:reused" {
		t.Fatalf("unchanged plan: %s", got)
	}
	write(t, dir, map[string]string{"db/fragment.yaml": frag("db", strings.Replace(dbBody, "5432", "5433", 1))})
	if got := summary(plan(t, c, tgt, dir, "")); got != "db@0.1.1:new cache@0.1.0:reused web@1.0.1:new" {
		t.Fatalf("changed plan: %s", got)
	}

	// The published root resolves, pulling its published requirements.
	consumer := t.TempDir()
	write(
		t,
		consumer,
		map[string]string{"stack.yaml": "use:\n  - source: oci://" + host + "/acme/web\n    version: 1.0.0\n"},
	)
	res, err := resolve.Resolve(t.Context(), resolve.Options{OCI: c},
		resolve.Request{StackFile: filepath.Join(consumer, "stack.yaml"), Mode: resolve.Ensure})
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(res.Overlays))
	for _, o := range res.Overlays {
		names = append(names, o.Name)
	}
	if strings.Join(names, ",") != "db,cache,web" {
		t.Fatalf("overlays %v", names)
	}
	if l, _ := lock.Read(filepath.Join(consumer, lock.File)); len(l.Fragments) != 3 {
		t.Fatalf("lock %+v", l.Fragments)
	}
}

type refuseSigner struct{}

func (refuseSigner) Sign(context.Context, []byte) ([]byte, error) { return nil, errors.New("unused") }

func TestSigningNeedsReleasedRequirements(t *testing.T) {
	c, tgt, _ := setup(t)
	p := plan(t, c, tgt, repo(t), "1.0.0")
	if err := pack.Publish(
		t.Context(),
		c,
		p,
		pack.PublishOptions{Signer: refuseSigner{}},
	); !errors.Is(
		err,
		pack.ErrUnreleased,
	) {
		t.Fatalf("err = %v", err)
	}
	if vs, _ := c.Versions(t.Context(), p.Steps[0].Source); len(vs) != 0 {
		t.Fatalf("something was published before the refusal: %v", vs)
	}
}

// TestNoIndexThenRebuild publishes without touching the index, as
// publishers that run at once do, and leaves the index to one rebuild,
// which must name the fragments the index does not list yet.
func TestNoIndexThenRebuild(t *testing.T) {
	c, tgt, host := setup(t)
	p := plan(t, c, tgt, repo(t), "1.0.0")
	if err := pack.Publish(t.Context(), c, p, pack.PublishOptions{NoIndex: true}); err != nil {
		t.Fatal(err)
	}
	idx, err := c.ReadIndex(t.Context(), host, "acme")
	if err != nil || len(idx.Fragments) != 0 {
		t.Fatalf("NoIndex wrote the index: %+v %v", idx, err)
	}
	if _, _, rerr := c.RebuildIndex(t.Context(), host, "acme", []string{"db", "web"}); rerr != nil {
		t.Fatal(rerr)
	}
	// A second rebuild names only cache: the index remembers db and web.
	idx, _, err = c.RebuildIndex(t.Context(), host, "acme", []string{"cache", "never-published"})
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(idx.Fragments))
	for _, n := range []string{"cache", "db", "never-published", "web"} {
		if e, ok := idx.Fragments[n]; ok {
			got = append(got, n+"@"+e.Latest+"="+e.Releases[e.Latest].Digest)
		}
	}
	want := []string{
		"cache@0.1.0=" + p.Steps[1].Digest, "db@0.1.0=" + p.Steps[0].Digest, "web@1.0.0=" + p.Steps[2].Digest,
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("rebuilt index:\n got %v\nwant %v", got, want)
	}
	if d := idx.Fragments["web"].Description; d != "" {
		t.Fatalf("web has no description, yet %q", d)
	}
}

func TestRefusesRegistryNames(t *testing.T) {
	c, tgt, _ := setup(t)
	dir := t.TempDir()
	write(t, dir, map[string]string{"web/fragment.yaml": frag("web", "requires:\n  - source: acme/db\nstack: {}\n")})
	_, err := pack.Build(t.Context(), filepath.Join(dir, "web", "fragment.yaml"), pack.Options{Registry: c, Target: tgt})
	if !errors.Is(err, pack.ErrReference) {
		t.Fatalf("err = %v", err)
	}
}
