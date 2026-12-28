// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package resolve_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/blairham/stack-fragments/lock"
	"github.com/blairham/stack-fragments/resolve"
)

func TestInspect(t *testing.T) {
	g := newGitRepo(t)
	web := frag(
		"web",
		"# the web tier\ninputs:\n  port: {type: int, default: 80}\nstack:\n  services:\n    web: {image: example.dev/web:1}\n",
	)
	c1 := g.release("web/v1.0.0", map[string]string{"web/fragment.yaml": web})
	dir, cache := t.TempDir(), t.TempDir()
	o := gitOptions(t, cache)
	url := "file://" + filepath.ToSlash(g.dir)
	write(t, dir, map[string]string{"stack.yaml": "use:\n  - source: " + url + "//web\n    version: ^1\n"})
	if _, err := resolveDir(t, dir, o, resolve.Ensure); err != nil {
		t.Fatal(err)
	}
	lockFile := filepath.Join(dir, lock.File)
	pinned, err := os.ReadFile(lockFile)
	if err != nil {
		t.Fatal(err)
	}
	c2 := g.release("web/v1.1.0", map[string]string{"web/fragment.yaml": strings.Replace(web, ":1}", ":2}", 1)})

	req := resolve.InspectRequest{StackFile: filepath.Join(dir, "stack.yaml"), Source: url + "//web", Version: "^1"}
	got, err := resolve.Inspect(t.Context(), o, req)
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != "1.0.0" || got.Pin != c1 || got.Fragment.Name != "web" ||
		got.Fragment.InputNames()[0] != "port" || !bytes.Contains(got.Content, []byte("# the web tier")) {
		t.Fatalf("with the consumer's lock: %+v", got)
	}

	req.StackFile = ""
	if got, err = resolve.Inspect(t.Context(), o, req); err != nil || got.Version != "1.1.0" || got.Pin != c2 {
		t.Fatalf("without a consumer: %+v %v", got, err)
	}
	if after, _ := os.ReadFile(lockFile); !bytes.Equal(after, pinned) {
		t.Fatalf("inspect changed the lock:\n%s", after)
	}

	req.Offline = true
	if _, oerr := resolve.Inspect(t.Context(), o, req); !errors.Is(oerr, resolve.ErrNotLocked) {
		t.Fatalf("offline with nothing pinned: err = %v", oerr)
	}

	write(t, dir, map[string]string{"db/fragment.yaml": frag("db", dbBody)})
	local := resolve.InspectRequest{StackFile: filepath.Join(dir, "stack.yaml"), Source: "./db"}
	if got, err = resolve.Inspect(t.Context(), resolve.Options{}, local); err != nil || got.Source != "db/fragment.yaml" {
		t.Fatalf("local: %+v %v", got, err)
	}
}
