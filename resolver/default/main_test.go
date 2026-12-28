// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/blairham/plugin-registry/launch"

	"github.com/blairham/stack-fragments/resolver"
	"github.com/blairham/stack-fragments/resolver/resolverv1"
)

// TestMain makes the test binary the plugin when a host launches it, so the
// launch test runs the real handshake against this very main.
func TestMain(m *testing.M) {
	if resolver.Launched() {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestLaunchAndResolve(t *testing.T) {
	dir := t.TempDir()
	stack := filepath.Join(dir, "stack.yaml")
	files := map[string]string{
		stack: "use:\n  - source: ./db\n",
		filepath.Join(dir, "db", "fragment.yaml"): "apiVersion: stack-fragments/v1alpha1\nkind: Fragment\nname: db\n" +
			"stack:\n  services:\n    db: {image: example.dev/db}\n",
	}
	for p, b := range files {
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(b), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m := launch.New(launch.Options{Host: "test", Stderr: io.Discard})
	t.Cleanup(m.Close)
	p, err := m.Launch(t.Context(), resolver.Spec("test resolver", os.Args[0], nil))
	if err != nil {
		t.Fatal(err)
	}
	if p.Protocol() != resolver.ProtocolVersion {
		t.Fatalf("protocol %d", p.Protocol())
	}
	c, err := resolver.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	host := &resolverv1.Host{CacheDir: t.TempDir()}
	res, err := c.Resolve(t.Context(), &resolverv1.ResolveRequest{
		Host: host, StackFile: stack, Mode: resolverv1.Mode_MODE_ENSURE,
	})
	if err != nil {
		t.Fatal(resolver.Err(err))
	}
	if len(res.GetOverlays()) != 1 || res.GetOverlays()[0].GetName() != "db" {
		t.Fatalf("overlays %v", res.GetOverlays())
	}
	_, err = c.Inspect(t.Context(), &resolverv1.InspectRequest{Host: host, StackFile: stack, Source: "./missing"})
	if err = resolver.Err(err); err == nil || errors.Is(err, resolver.ErrNotLocked) {
		t.Fatalf("inspecting a missing file: %v", err)
	}
}
