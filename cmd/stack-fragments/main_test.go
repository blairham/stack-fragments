// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/cli"

	"github.com/blairham/stack-fragments/registry/server"
)

func TestPackPlanThenPublish(t *testing.T) {
	srv, err := server.New(server.Options{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	host := strings.TrimPrefix(ts.URL, "http://")

	dir := t.TempDir()
	creds := filepath.Join(dir, "config.json")
	frag := "apiVersion: stack-fragments/v1alpha1\nkind: Fragment\nname: db\nstack:\n  services:\n    db: {image: example.dev/db}\n"
	for p, b := range map[string]string{creds: "{}", filepath.Join(dir, "db", "fragment.yaml"): frag} {
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(b), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	base := []string{
		"pack", "-to", "oci://" + host + "/acme", "-plain-http", "-docker-config", creds,
		"-cache-dir", t.TempDir(), "-repo-root", dir,
	}
	for _, c := range []struct {
		want  string
		extra []string
	}{
		{extra: []string{"-plan"}, want: "would publish oci://" + host + "/acme/db 0.1.0"},
		{want: "published  oci://" + host + "/acme/db 0.1.0 sha256:"},
		{extra: []string{"-plan"}, want: "unchanged  oci://" + host + "/acme/db 0.1.0 sha256:"},
	} {
		ui := cli.NewMockUi()
		args := append(append(append([]string{}, base...), c.extra...), filepath.Join(dir, "db", "fragment.yaml"))
		if code := run(args, ui); code != 0 {
			t.Fatalf("%v: exit %d: %s", c.extra, code, ui.ErrorWriter.String())
		}
		if out := ui.OutputWriter.String(); !strings.Contains(out, c.want) {
			t.Fatalf("%v: output %q lacks %q", c.extra, out, c.want)
		}
	}
}

func TestPackNeedsTarget(t *testing.T) {
	ui := cli.NewMockUi()
	if code := run([]string{"pack", "fragment.yaml"}, ui); code == 0 {
		t.Fatal("pack without -to succeeded")
	}
}

func TestIdentityToken(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer request-token" || r.URL.Query().Get("audience") != "sigstore" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(`{"value":"ambient"}`))
	}))
	t.Cleanup(ts.Close)
	env := map[string]string{}
	get := func(k string) string { return env[k] }
	if _, err := identityToken(t.Context(), "", get); err == nil {
		t.Fatal("no token source, yet a token")
	}
	env["ACTIONS_ID_TOKEN_REQUEST_URL"], env["ACTIONS_ID_TOKEN_REQUEST_TOKEN"] = ts.URL+"?x=1", "request-token"
	if tok, err := identityToken(t.Context(), "", get); err != nil || tok != "ambient" {
		t.Fatalf("ambient: %q %v", tok, err)
	}
	env["SIGSTORE_ID_TOKEN"] = "from-env"
	if tok, _ := identityToken(t.Context(), "", get); tok != "from-env" {
		t.Fatalf("env: %q", tok)
	}
	if tok, _ := identityToken(t.Context(), "from-flag", get); tok != "from-flag" {
		t.Fatalf("flag: %q", tok)
	}
}

func TestPackNoIndexThenRebuild(t *testing.T) {
	srv, err := server.New(server.Options{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	host := strings.TrimPrefix(ts.URL, "http://")
	dir := t.TempDir()
	creds, file := filepath.Join(dir, "config.json"), filepath.Join(dir, "fragment.yaml")
	frag := "apiVersion: stack-fragments/v1alpha1\nkind: Fragment\nname: db\nstack:\n  services:\n    db: {image: example.dev/db}\n"
	for p, b := range map[string]string{creds: "{}", file: frag} {
		if err := os.WriteFile(p, []byte(b), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	common := []string{"-plain-http", "-docker-config", creds, "-cache-dir", t.TempDir()}
	for _, c := range []struct {
		want string
		args []string
	}{
		{
			args: append(append([]string{"pack", "-no-index", "-to", "oci://" + host + "/acme", "-repo-root", dir}, common...), file),
			want: "published  oci://" + host + "/acme/db 0.1.0",
		},
		{
			args: append(append([]string{"index", "rebuild"}, common...), host+"/acme", "db"),
			want: "db                       0.1.0\nwrote " + host + "/acme/index:latest sha256:",
		},
	} {
		ui := cli.NewMockUi()
		if code := run(c.args, ui); code != 0 {
			t.Fatalf("%v: exit %d: %s", c.args, code, ui.ErrorWriter.String())
		}
		if out := ui.OutputWriter.String(); !strings.Contains(out, c.want) {
			t.Fatalf("%v: output %q lacks %q", c.args, out, c.want)
		}
	}
	ui := cli.NewMockUi()
	if code := run([]string{"index", "rebuild", "acme"}, ui); code == 0 {
		t.Fatal("index rebuild took a namespace without a registry")
	}
}
