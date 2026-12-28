// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package catalog_test

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/blairham/stack-fragments/catalog"
	"github.com/blairham/stack-fragments/registry"
	"github.com/blairham/stack-fragments/registry/server"
	"github.com/blairham/stack-fragments/source"
)

const (
	db = "apiVersion: stack-fragments/v1alpha1\nkind: Fragment\nname: db\ndescription: A <database>.\n" +
		"inputs:\n  port: {type: int, default: 5432, description: The port.}\n  password: {type: string, required: true}\n" +
		"stack:\n  services:\n    db: {image: example.dev/db}\n"
	web = "apiVersion: stack-fragments/v1alpha1\nkind: Fragment\nname: web\ndescription: A web server.\n" +
		"requires:\n  - source: oci://HOST/acme/db\n    version: ^1\n" +
		"stack:\n  services:\n    web: {image: example.dev/web}\n"
)

func TestBuild(t *testing.T) {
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
	publish := func(name, ver, doc string, reqs []registry.Requirement, index bool) {
		s, perr := source.Parse("oci://"+host+"/acme/"+name, "", nil)
		if perr != nil {
			t.Fatal(perr)
		}
		d, perr := c.Publish(t.Context(), s, ver, []byte(doc), registry.Config{Requires: reqs})
		if perr != nil {
			t.Fatal(perr)
		}
		if index {
			if _, perr = c.AddToIndex(t.Context(), s, ver, registry.Release{Digest: d, Requires: reqs}); perr != nil {
				t.Fatal(perr)
			}
		}
	}
	publish("db", "1.0.0", db, nil, true)
	// 1.1.0's publisher leaves the index to a rebuild.
	publish("db", "1.1.0", strings.Replace(db, "5432", "5433", 1), nil, false)
	if _, _, err = c.RebuildIndex(t.Context(), host, "acme", nil); err != nil {
		t.Fatal(err)
	}
	publish("web", "0.2.0", strings.ReplaceAll(web, "HOST", host),
		[]registry.Requirement{{Source: "oci://" + host + "/acme/db", Version: "^1"}}, true)

	o := catalog.Options{Client: c, Registry: host, Namespace: "acme", Generator: "test"}
	site, err := catalog.Build(t.Context(), o)
	if err != nil {
		t.Fatal(err)
	}
	paths := make([]string, 0, len(site))
	for p := range site {
		paths = append(paths, p)
	}
	for _, want := range []string{
		".nojekyll", "index.html", "index.json", "db/index.html", "db/1.0.0/index.html", "db/1.1.0/index.html",
		"web/index.html", "web/0.2.0/index.html",
	} {
		if _, ok := site[want]; !ok {
			t.Errorf("no %s among %v", want, paths)
		}
	}
	if len(site) != 8 {
		t.Errorf("%d files: %v", len(site), paths)
	}
	page := func(p string, want ...string) {
		t.Helper()
		for _, w := range want {
			if !bytes.Contains(site[p], []byte(w)) {
				t.Errorf("%s lacks %q:\n%s", p, w, site[p])
			}
		}
	}
	page("index.html", `<a href="db/">db</a></td><td>1.1.0</td><td>A &lt;database&gt;.</td>`,
		`<a href="web/">web</a>`, "Signatures were not checked.", `<a class="home" href="./">`)
	page(
		"db/index.html",
		"<h1>db <small>1.1.0</small></h1>",
		`<a class="home" href="../">`,
		"  acme: oci://"+host+"/acme/{name}\nuse:\n  - source: acme/db\n    version: &#34;^1.1.0&#34;\n    with:\n      password: &#34;&#34; # required\n",
		"<td><code>port</code></td><td>int</td><td><code>5433</code></td><td>The port.</td>",
		`<a href="../db/1.0.0/">1.0.0</a>`,
		"<strong>1.1.0</strong>",
		`<span class="warn">not checked</span>`,
	)
	page(
		"db/1.0.0/index.html",
		`(latest is <a href="../../db/">1.1.0</a>)`,
		"<code>5432</code>",
		`<a class="home" href="../../">`,
	)
	page("web/index.html", `<a href="../db/"><code>oci://`+host+`/acme/db</code></a></td><td>^1</td>`)
	if bytes.Contains(site["db/index.html"], []byte("<script src")) {
		t.Error("a page loads a script")
	}

	var idx registry.Index
	if jerr := json.Unmarshal(site["index.json"], &idx); jerr != nil {
		t.Fatal(jerr)
	}
	if r := idx.Fragments["db"].Releases["1.1.0"]; r.Digest == "" || len(r.Inputs) != 2 {
		t.Errorf("index.json's db 1.1.0: %+v", r)
	}

	again, err := catalog.Build(t.Context(), o)
	if err != nil {
		t.Fatal(err)
	}
	for p, b := range site {
		if !bytes.Equal(again[p], b) {
			t.Errorf("%s differs between two builds of the same namespace", p)
		}
	}
}
