// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/cli"

	"github.com/blairham/stack-fragments/registry/server"
)

// published starts a registry, publishes a web fragment that requires a
// db fragment into acme, and returns the registry's host, the flags that
// reach it, and the server so a test can stop it.
func published(t *testing.T) (string, []string, *httptest.Server) {
	t.Helper()
	srv, err := server.New(server.Options{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	host := strings.TrimPrefix(ts.URL, "http://")
	dir := t.TempDir()
	creds := filepath.Join(dir, "config.json")
	files := map[string]string{
		creds: "{}",
		filepath.Join(dir, "db", "fragment.yaml"): "apiVersion: stack-fragments/v1alpha1\nkind: Fragment\nname: db\n" +
			"description: A database.\ninputs:\n  port: {type: int, default: 5432, description: The port.}\n" +
			"  password: {type: string, required: true}\nstack:\n  services:\n    db: {image: example.dev/db}\n",
		filepath.Join(dir, "web", "fragment.yaml"): "apiVersion: stack-fragments/v1alpha1\nkind: Fragment\nname: web\n" +
			"description: A web server in front of the database.\nrequires:\n  - source: ../db\n    with: {password: pw}\n" +
			"stack:\n  services:\n    web: {image: example.dev/web}\n",
	}
	for p, b := range files {
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(b), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	common := []string{"-plain-http", "-docker-config", creds, "-cache-dir", t.TempDir()}
	ui := cli.NewMockUi()
	args := append(append([]string{"pack", "-to", "oci://" + host + "/acme", "-repo-root", dir}, common...),
		filepath.Join(dir, "web", "fragment.yaml"))
	if code := run(args, ui); code != 0 {
		t.Fatalf("pack: %s", ui.ErrorWriter.String())
	}
	// Reading commands get their own cache, as another machine would.
	return host, []string{"-plain-http", "-docker-config", creds, "-cache-dir", t.TempDir()}, ts
}

func runOK(t *testing.T, args ...string) string {
	t.Helper()
	ui := cli.NewMockUi()
	if code := run(args, ui); code != 0 {
		t.Fatalf("%v: exit %d: %s", args, code, ui.ErrorWriter.String())
	}
	return ui.OutputWriter.String()
}

func runFails(t *testing.T, args ...string) string {
	t.Helper()
	ui := cli.NewMockUi()
	if code := run(args, ui); code == 0 {
		t.Fatalf("%v succeeded: %s", args, ui.OutputWriter.String())
	}
	return ui.ErrorWriter.String()
}

func contains(t *testing.T, what, out string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("%s lacks %q:\n%s", what, w, out)
		}
	}
}

func TestListAndShow(t *testing.T) {
	host, flags, ts := published(t)
	list := runOK(t, append(append([]string{"list"}, flags...), host+"/acme")...)
	contains(t, "list", list, host+"/acme/db ", "0.1.0", "A database.", host+"/acme/web ")

	show := func(extra ...string) []string {
		return append(append(append([]string{"show"}, flags...), extra...), host+"/acme/web")
	}
	out := runOK(t, show()...)
	contains(t, "show web", out, "web 0.1.0", "source    oci://"+host+"/acme/web", "pin       sha256:",
		"signer    not verified", "versions  0.1.0", "A web server in front of the database.",
		"Inputs:\n  none", "Requires:\n  oci://"+host+"/acme/db 0.1.0")

	db := runOK(t, append(append([]string{"show"}, flags...), "oci://"+host+"/acme/db@^0.1")...)
	contains(t, "show db", db, "password  string  (required)\n", "port      int     5432        The port.")

	// Offline, with the registry gone, from what the reads above cached.
	ts.Close()
	contains(t, "offline list", runOK(t, append(append([]string{"list", "-offline"}, flags...), host+"/acme")...),
		host+"/acme/web")
	contains(t, "offline show", runOK(t, show("-offline")...), "web 0.1.0", "pin       sha256:")
	contains(t, "offline, never read",
		runFails(t, append(append([]string{"show", "-offline"}, flags...), host+"/other/db")...), "not cached")

	contains(t, "half a trust", runFails(t, show("-issuer", "https://token.example.dev")...),
		"-issuer and -identity are given together")
}
