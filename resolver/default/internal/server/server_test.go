// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package server_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	goplugin "github.com/hashicorp/go-plugin"

	"github.com/blairham/stack-fragments/format"
	"github.com/blairham/stack-fragments/lock"
	"github.com/blairham/stack-fragments/registry"
	regserver "github.com/blairham/stack-fragments/registry/server"
	"github.com/blairham/stack-fragments/resolver"
	"github.com/blairham/stack-fragments/resolver/default/internal/server"
	"github.com/blairham/stack-fragments/resolver/resolverv1"
	"github.com/blairham/stack-fragments/source"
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

// client serves a Server over go-plugin's in-memory gRPC connection: the
// adapter, the generated stubs and the wire, without a process.
func client(t *testing.T, environ []string) resolverv1.ResolverClient {
	t.Helper()
	c, _ := goplugin.TestPluginGRPCConn(t, false, map[string]goplugin.Plugin{
		resolver.DispenseKey: &resolver.Plugin{Impl: &server.Server{Environ: environ}},
	})
	t.Cleanup(func() { _ = c.Close() })
	raw, err := c.Dispense(resolver.DispenseKey)
	if err != nil {
		t.Fatal(err)
	}
	return raw.(resolverv1.ResolverClient)
}

const dbBody = "inputs:\n  port: {type: int, default: 5432}\nstack:\n  services:\n    db: {image: example.dev/db}\n"

func TestResolveLocal(t *testing.T) {
	c := client(t, nil)
	dir := t.TempDir()
	write(t, dir, map[string]string{
		"stack.yaml":       "use:\n  - source: ./web\n",
		"db/fragment.yaml": frag("db", dbBody),
		"web/fragment.yaml": frag("web",
			"requires:\n  - source: ../db\nstack:\n  services:\n    web: {image: example.dev/web}\n"),
	})
	host := &resolverv1.Host{CacheDir: t.TempDir()}
	req := &resolverv1.ResolveRequest{
		Host:      host,
		StackFile: filepath.Join(dir, "stack.yaml"),
		Mode:      resolverv1.Mode_MODE_ENSURE,
	}
	res, err := c.Resolve(t.Context(), req)
	if err != nil {
		t.Fatal(resolver.Err(err))
	}
	if len(res.GetOverlays()) != 2 || res.GetOverlays()[0].GetName() != "db" || res.GetOverlays()[1].GetName() != "web" ||
		!strings.Contains(string(res.GetOverlays()[0].GetContent()), "example.dev/db") {
		t.Fatalf("overlays %v", res.GetOverlays())
	}

	in, err := c.Inspect(t.Context(), &resolverv1.InspectRequest{
		Host: host, StackFile: filepath.Join(dir, "stack.yaml"), Source: "./db",
	})
	if err != nil {
		t.Fatal(resolver.Err(err))
	}
	if in.GetName() != "db" || len(in.GetInputs()) != 1 || in.GetInputs()[0].GetDefaultYaml() != "5432\n" ||
		in.GetInputs()[0].GetType() != "int" {
		t.Fatalf("inspect %v", in)
	}
}

func TestRefusals(t *testing.T) {
	c := client(t, nil)
	dir := t.TempDir()
	write(
		t,
		dir,
		map[string]string{"stack.yaml": "use:\n  - source: oci://registry.example.dev/acme/web\n    version: ^1\n"},
	)
	host := &resolverv1.Host{CacheDir: t.TempDir()}
	stack := filepath.Join(dir, "stack.yaml")
	for _, tc := range []struct {
		req  *resolverv1.ResolveRequest
		want error
		name string
	}{
		{
			name: "locked, nothing pinned", want: resolver.ErrNotLocked,
			req: &resolverv1.ResolveRequest{Host: host, StackFile: stack, Mode: resolverv1.Mode_MODE_LOCKED},
		},
		{
			name: "offline, nothing pinned", want: resolver.ErrNotLocked,
			req: &resolverv1.ResolveRequest{Host: host, StackFile: stack, Mode: resolverv1.Mode_MODE_ENSURE, Offline: true},
		},
		{
			name: "relative stack file", want: resolver.ErrInvalid,
			req: &resolverv1.ResolveRequest{Host: host, StackFile: "stack.yaml", Mode: resolverv1.Mode_MODE_ENSURE},
		},
		{
			name: "no cache dir", want: resolver.ErrInvalid,
			req: &resolverv1.ResolveRequest{Host: &resolverv1.Host{}, StackFile: stack, Mode: resolverv1.Mode_MODE_ENSURE},
		},
		{
			name: "no mode", want: resolver.ErrInvalid,
			req: &resolverv1.ResolveRequest{Host: host, StackFile: stack},
		},
	} {
		_, err := c.Resolve(t.Context(), tc.req)
		if err = resolver.Err(err); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", tc.name, err, tc.want)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, lock.File)); !os.IsNotExist(err) {
		t.Fatalf("a refused resolution wrote the lock: %v", err)
	}
}

// TestRegistryCredentialsFromEnviron publishes to a registry that demands
// a token for writes and reads, and resolves from it with the credentials
// only in the plugin's environment.
func TestRegistryCredentialsFromEnviron(t *testing.T) {
	srv, err := regserver.New(regserver.Options{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != "u" || p != "secret" {
			w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		srv.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	reg := strings.TrimPrefix(ts.URL, "http://")
	pub, err := registry.New(registry.Options{CacheDir: t.TempDir(), PlainHTTP: true, Username: "u", Password: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	spec, err := source.Parse("oci://"+reg+"/acme/db", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg := registry.Config{Name: "db", Version: "1.0.0", FormatVersion: format.FormatVersion}
	if _, err = pub.Publish(t.Context(), spec, "1.0.0", []byte(frag("db", dbBody)), cfg); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	write(t, dir, map[string]string{"stack.yaml": "use:\n  - source: oci://" + reg + "/acme/db\n    version: ^1\n"})
	req := &resolverv1.ResolveRequest{
		Host:      &resolverv1.Host{CacheDir: t.TempDir(), PlainHttp: true},
		StackFile: filepath.Join(dir, "stack.yaml"), Mode: resolverv1.Mode_MODE_ENSURE,
	}
	if _, err = client(t, nil).Resolve(t.Context(), req); err == nil {
		t.Fatal("resolved from a registry that demands a token, with none")
	}
	env := []string{resolver.EnvRegistryUsername + "=u", resolver.EnvRegistryPassword + "=secret"}
	res, err := client(t, env).Resolve(t.Context(), req)
	if err != nil {
		t.Fatal(resolver.Err(err))
	}
	if len(res.GetChanges()) != 1 || res.GetChanges()[0].GetTo().GetVersion() != "1.0.0" ||
		!strings.HasPrefix(res.GetChanges()[0].GetTo().GetDigest(), "sha256:") || res.GetChanges()[0].GetFrom() != nil {
		t.Fatalf("changes %v", res.GetChanges())
	}
}
