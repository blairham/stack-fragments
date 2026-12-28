// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package resolve_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/blairham/stack-fragments/format"
	"github.com/blairham/stack-fragments/lock"
	"github.com/blairham/stack-fragments/resolve"
)

func node(t *testing.T, s string) *yaml.Node {
	t.Helper()
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(s), &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Content[0]
}

func TestRender(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{
		"db/fragment.yaml": frag("db", "inputs:\n  port: {type: int, default: 5432}\n"+
			"stack:\n  services:\n    db:\n      image: example.dev/db\n      ports: [{container: \"${input:port}\"}]\n"),
		"web/fragment.yaml": frag(
			"web",
			"inputs:\n  image: {type: string, required: true}\n  db_port: {type: int, default: 5432}\n"+
				"requires:\n  - source: ../db\n    with: {port: \"${input:db_port}\"}\n"+
				"stack:\n  services:\n    web: {image: \"${input:image}\"}\n",
		),
	})
	render := func(with map[string]*yaml.Node) (*resolve.Result, error) {
		return resolve.Render(t.Context(), resolve.Options{}, resolve.RenderRequest{
			InspectRequest: resolve.InspectRequest{Source: "./web", RepoRoot: dir},
			With:           with,
		})
	}
	res, err := render(map[string]*yaml.Node{"image": node(t, "example.dev/web:2"), "db_port": node(t, "6000")})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Overlays) != 2 || res.Overlays[0].Name != "db" || res.Overlays[1].Name != "web" {
		t.Fatalf("overlays %+v", res.Overlays)
	}
	db, web := string(res.Overlays[0].Content), string(res.Overlays[1].Content)
	for what, want := range map[string]string{
		db:  "container: 6000",
		web: "image: example.dev/web:2",
	} {
		if !strings.Contains(what, want) {
			t.Errorf("%q lacks %q", what, want)
		}
	}
	if !strings.Contains(web, "dependsOn:\n      db:") {
		t.Errorf("web does not depend on db:\n%s", web)
	}

	_, err = render(map[string]*yaml.Node{"image": node(t, "x"), "imgae": node(t, "y")})
	var fe *format.Error
	if !errors.Is(err, format.ErrBinding) || !errors.As(err, &fe) || fe.Problems[0].Path != "with.imgae" {
		t.Fatalf("an undeclared key: %v", err)
	}
	if _, err = render(
		nil,
	); !errors.Is(err, format.ErrBinding) ||
		!strings.Contains(err.Error(), "with.image: is required") {
		t.Fatalf("a missing required input: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(dir, lock.File)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("render wrote a lock: %v", statErr)
	}
}

// TestDryRunWritesNoLock checks a dry run reports the pins it would add
// and leaves the lock alone.
func TestDryRunWritesNoLock(t *testing.T) {
	g := newGitRepo(t)
	g.release(
		"web/v1.0.0",
		map[string]string{"web/fragment.yaml": frag("web", "stack:\n  services:\n    web: {image: example.dev/web}\n")},
	)
	dir := t.TempDir()
	write(
		t,
		dir,
		map[string]string{"stack.yaml": "use:\n  - source: file://" + filepath.ToSlash(g.dir) + "//web\n    version: ^1\n"},
	)
	res, err := resolve.Resolve(t.Context(), gitOptions(t, t.TempDir()), resolve.Request{
		StackFile: filepath.Join(dir, "stack.yaml"), Mode: resolve.Ensure, DryRun: true,
	})
	if err != nil || len(res.Changes) != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if _, statErr := os.Stat(filepath.Join(dir, lock.File)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("a dry run wrote the lock: %v", statErr)
	}
}
