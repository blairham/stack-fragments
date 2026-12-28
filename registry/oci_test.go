// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package registry_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/blairham/stack-fragments/lock"
	"github.com/blairham/stack-fragments/registry"
	"github.com/blairham/stack-fragments/resolve"
)

var _ resolve.OCI = (*registry.Client)(nil)

// TestResolveFromRegistry resolves a stack whose fragment lives in the
// reference server, then again offline from the lock and the cache.
func TestResolveFromRegistry(t *testing.T) {
	host := start(t)
	s := spec(t, host, "acme/db")
	digest, err := client(t, true).Publish(t.Context(), s, "1.0.0", frag("1"), registry.Config{})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	stack := filepath.Join(dir, "stack.yaml")
	if werr := os.WriteFile(
		stack,
		[]byte("use:\n  - source: oci://"+host+"/acme/db\n    version: ^1\n"),
		0o600,
	); werr != nil {
		t.Fatal(werr)
	}
	reader := client(t, false)
	res, err := resolve.Resolve(
		t.Context(),
		resolve.Options{OCI: reader},
		resolve.Request{StackFile: stack, Mode: resolve.Ensure},
	)
	if err != nil || len(res.Overlays) != 1 || res.Overlays[0].Pin != digest || res.Overlays[0].Version != "1.0.0" {
		t.Fatalf("res %+v err %v", res, err)
	}
	l, err := lock.Read(filepath.Join(dir, lock.File))
	if err != nil || l.Fragments["oci://"+host+"/acme/db"].Digest != digest {
		t.Fatalf("lock %+v err %v", l, err)
	}
	if _, err = resolve.Resolve(t.Context(), resolve.Options{OCI: reader}, resolve.Request{
		StackFile: stack, Mode: resolve.Locked, Offline: true,
	}); err != nil {
		t.Fatalf("offline: %v", err)
	}
}
