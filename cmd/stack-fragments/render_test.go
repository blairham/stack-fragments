// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func files(t *testing.T, dir string, fs map[string]string) {
	t.Helper()
	for p, b := range fs {
		full := filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(b), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

const (
	dbFragment = "apiVersion: stack-fragments/v1alpha1\nkind: Fragment\nname: db\n" +
		"inputs:\n  port: {type: int, default: 5432}\n  tags: {type: list}\n" +
		"stack:\n  services:\n    db:\n      image: example.dev/db\n      ports: [{container: \"${input:port}\"}]\n"
	webFragment = "apiVersion: stack-fragments/v1alpha1\nkind: Fragment\nname: web\n" +
		"requires:\n  - source: ../db\n    with: {port: 6000}\n" +
		"stack:\n  services:\n    web: {image: example.dev/web}\n"
)

func TestRenderLocal(t *testing.T) {
	dir := t.TempDir()
	files(t, dir, map[string]string{
		"db/fragment.yaml": dbFragment, "web/fragment.yaml": webFragment, "values.yaml": "port: 7000\ntags: [a]\n",
	})
	db := filepath.Join(dir, "db", "fragment.yaml")
	base := []string{"render", "-cache-dir", t.TempDir()}

	out := runOK(t, append(base, db, "-with", "port=8080")...)
	contains(t, "render -with", out, "# "+db, "apiVersion: v1alpha1", "container: 8080")

	out = runOK(t, append(base, db, "-f", filepath.Join(dir, "values.yaml"), "-with", "port=9090")...)
	contains(t, "-with over -f", out, "container: 9090")

	out = runOK(t, append(base, filepath.Join(dir, "web", "fragment.yaml"))...)
	contains(t, "requirements first", out, "container: 6000\n---\n# ", "web:\n    image: example.dev/web\n    dependsOn:")

	contains(t, "undeclared", runFails(t, append(base, db, "-with", "prot=1")...), "with.prot: is not an input of db")
	contains(
		t,
		"wrong shape",
		runFails(t, append(base, db, "-with", "port=[1]")...),
		"with.port: must be an int, not a list",
	)
	runFails(t, append(base, db, "-with", "port")...) // the flag package reports it
}

func TestValidate(t *testing.T) {
	dir := t.TempDir()
	files(t, dir, map[string]string{
		"db/fragment.yaml":  dbFragment,
		"web/fragment.yaml": webFragment,
		"bad/fragment.yaml": "apiVersion: stack-fragments/v1alpha1\nkind: Fragment\nname: bad\n" +
			"inputs:\n  port: {type: number}\n  host:\n    type: string\n    required: true\n    default: x\n" +
			"stack:\n  services:\n    bad: {image: \"${input:nope}\"}\n",
		"stack.yaml":      "use:\n  - source: ./web/fragment.yaml\n  - source: ./db/fragment.yaml\n    with:\n      port: 1\n      prot: 2\nservices: {}\n",
		"good-stack.yaml": "use:\n  - source: ./web/fragment.yaml\nservices: {}\n",
	})
	base := []string{"validate", "-cache-dir", t.TempDir()}
	contains(t, "good fragment", runOK(t, append(base, filepath.Join(dir, "web", "fragment.yaml"))...),
		"ok (rendered with its defaults: 2 documents)")
	bad := filepath.Join(dir, "bad", "fragment.yaml")
	contains(
		t,
		"bad fragment",
		runFails(t, append(base, bad)...),
		bad+":5:10: inputs.port.type: \"number\" is not an input type",
		bad+":6:3: inputs.host: is both required and has a default",
	)
	st := filepath.Join(dir, "stack.yaml")
	contains(t, "bad use", runFails(t, append(base, st)...), st+":6:7: use[1].with.prot: is not an input of db")
	contains(t, "good stack", runOK(t, append(base, filepath.Join(dir, "good-stack.yaml"))...), "ok (1 uses, 2 documents)")
}
