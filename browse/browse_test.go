// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package browse_test

import (
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/blairham/stack-fragments/browse"
	"github.com/blairham/stack-fragments/registry"
	"github.com/blairham/stack-fragments/registry/server"
	"github.com/blairham/stack-fragments/resolve"
	"github.com/blairham/stack-fragments/source"
)

// TestOfflineAfterOnlineWithoutAnIndex reads a fragment whose namespace
// has no index at all (as with an index older than schema 2, nothing
// records its digest), then reads it again offline with the registry gone:
// the online selection was recorded in the cache.
func TestOfflineAfterOnlineWithoutAnIndex(t *testing.T) {
	srv, err := server.New(server.Options{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	host := strings.TrimPrefix(ts.URL, "http://")
	cache := t.TempDir()
	c, err := registry.New(registry.Options{CacheDir: cache, PlainHTTP: true})
	if err != nil {
		t.Fatal(err)
	}
	s, err := source.Parse("oci://"+host+"/acme/db", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	doc := "apiVersion: stack-fragments/v1alpha1\nkind: Fragment\nname: db\nstack:\n  services:\n    db: {image: example.dev/db}\n"
	d, err := c.Publish(t.Context(), s, "1.2.0", []byte(doc), registry.Config{})
	if err != nil {
		t.Fatal(err)
	}
	inspect := func(offline bool) (*resolve.Inspected, error) {
		b, berr := browse.New(browse.Options{Client: c, CacheDir: cache, Offline: offline})
		if berr != nil {
			t.Fatal(berr)
		}
		return resolve.Inspect(t.Context(), resolve.Options{OCI: b.OCI()},
			resolve.InspectRequest{Source: s.Canonical(), Version: "^1"})
	}
	if _, ierr := inspect(true); !errors.Is(ierr, browse.ErrNotCached) {
		t.Fatalf("offline before any online read: err = %v", ierr)
	}
	if in, ierr := inspect(false); ierr != nil || in.Pin != d {
		t.Fatalf("online: %+v %v", in, ierr)
	}
	ts.Close()
	in, err := inspect(true)
	if err != nil || in.Pin != d || in.Version != "1.2.0" {
		t.Fatalf("offline after an online read: %+v %v", in, err)
	}
}
