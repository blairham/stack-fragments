// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package resolve_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/blairham/stack-fragments/format"
	"github.com/blairham/stack-fragments/lock"
	"github.com/blairham/stack-fragments/resolve"
	"github.com/blairham/stack-fragments/source/git"
)

func frag(name, body string) string {
	return "apiVersion: stack-fragments/v1alpha1\nkind: Fragment\nname: " + name + "\n" + body
}

const dbBody = `inputs:
  port: {type: int, default: 5432}
stack:
  services:
    db:
      image: example.dev/db
      readiness: {tcp: {port: "${input:port}"}}
`

const cacheBody = `stack:
  services:
    cache: {image: example.dev/cache}
`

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

func resolveDir(t *testing.T, dir string, o resolve.Options, mode resolve.Mode) (*resolve.Result, error) {
	t.Helper()
	return resolve.Resolve(t.Context(), o, resolve.Request{StackFile: filepath.Join(dir, "stack.yaml"), Mode: mode})
}

func names(res *resolve.Result) string {
	n := make([]string, 0, len(res.Overlays))
	for _, o := range res.Overlays {
		n = append(n, o.Name)
	}
	return strings.Join(n, ",")
}

func overlay(t *testing.T, res *resolve.Result, name string) string {
	t.Helper()
	for _, o := range res.Overlays {
		if o.Name == name {
			return string(o.Content)
		}
	}
	t.Fatalf("no overlay %s in %s", name, names(res))
	return ""
}

func TestRequirementsComeFirstWithEdges(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{
		"stack.yaml":                "use:\n  - source: ./frags/web\n    with: {dbPort: 6000}\n",
		"frags/db/fragment.yaml":    frag("db", dbBody),
		"frags/cache/fragment.yaml": frag("cache", cacheBody),
		"frags/web/fragment.yaml": frag("web", `inputs:
  dbPort: {type: int, required: true}
requires:
  - source: ../db
    with: {port: "${input:dbPort}"}
  - source: ../cache
stack:
  services:
    web: {image: example.dev/web}
`),
	})
	res, err := resolveDir(t, dir, resolve.Options{}, resolve.Ensure)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(res); got != "db,cache,web" {
		t.Fatalf("order = %s", got)
	}
	web := overlay(t, res, "web")
	for _, want := range []string{"db:\n        condition: ready", "cache:\n        condition: started"} {
		if !strings.Contains(web, want) {
			t.Errorf("web lacks %q:\n%s", want, web)
		}
	}
	if !strings.Contains(overlay(t, res, "db"), "port: 6000") {
		t.Errorf("the with: value did not reach db:\n%s", overlay(t, res, "db"))
	}
	if len(res.Changes) != 0 {
		t.Errorf("local sources changed the lock: %v", res.Changes)
	}
}

func TestPatchGetsNoEdgeAndOrderFalseNone(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{
		"stack.yaml":          "use:\n  - source: ./web\n",
		"db/fragment.yaml":    frag("db", dbBody),
		"cache/fragment.yaml": frag("cache", cacheBody),
		"web/fragment.yaml": frag("web", `requires:
  - source: ../db
  - source: ../cache
    order: false
stack:
  services:
    db: {environment: {MODE: replica}}
    web: {image: example.dev/web}
`),
	})
	res, err := resolveDir(t, dir, resolve.Options{}, resolve.Ensure)
	if err != nil {
		t.Fatal(err)
	}
	if web := overlay(t, res, "web"); strings.Contains(web, "dependsOn") {
		t.Fatalf("a patched service or an unordered requirement got an edge:\n%s", web)
	}
}

func TestSameFragmentTwice(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{
		"db/fragment.yaml": frag("db", dbBody),
		"stack.yaml":       "use:\n  - source: ./db\n    with: {port: 1}\n  - source: ./db\n    with: {port: 1}\n",
	})
	res, err := resolveDir(t, dir, resolve.Options{}, resolve.Ensure)
	if err != nil || names(res) != "db" {
		t.Fatalf("res=%v err=%v", res, err)
	}
	write(t, dir, map[string]string{
		"stack.yaml": "use:\n  - source: ./db\n    with: {port: 1}\n  - source: ./db\n    with: {port: 2}\n",
	})
	if _, err := resolveDir(t, dir, resolve.Options{}, resolve.Ensure); !errors.Is(err, resolve.ErrConflict) {
		t.Fatalf("err = %v, want ErrConflict", err)
	}
}

func TestCycle(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{
		"stack.yaml":      "use:\n  - source: ./a\n",
		"a/fragment.yaml": frag("a", "requires:\n  - source: ../b\nstack: {}\n"),
		"b/fragment.yaml": frag("b", "requires:\n  - source: ../a\nstack: {}\n"),
	})
	if _, err := resolveDir(t, dir, resolve.Options{}, resolve.Ensure); !errors.Is(err, resolve.ErrConflict) {
		t.Fatalf("err = %v, want ErrConflict", err)
	}
}

func TestTotalLimit(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{
		"db/fragment.yaml": frag("db", dbBody),
		"stack.yaml":       "use:\n  - source: ./db\n",
	})
	_, err := resolveDir(t, dir, resolve.Options{MaxTotalBytes: 10}, resolve.Ensure)
	var le *format.LimitError
	if !errors.As(err, &le) || le.Limit != resolve.LimitTotalBytes {
		t.Fatalf("err = %v", err)
	}
}

// gitRepo is a repository the test creates, served by file URL.
type gitRepo struct {
	t   *testing.T
	dir string
	env []string
}

func gitEnv(t *testing.T) []string {
	t.Helper()
	home := t.TempDir()
	return []string{
		"HOME=" + home, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + filepath.Join(home, "gitconfig"),
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.dev",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.dev",
	}
}

func newGitRepo(t *testing.T) *gitRepo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	g := &gitRepo{t: t, dir: t.TempDir(), env: gitEnv(t)}
	g.run("init", "-q", "-b", "main")
	return g
}

func (g *gitRepo) run(args ...string) string {
	g.t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "commit.gpgsign=false", "-c", "tag.gpgsign=false"}, args...)...)
	cmd.Dir, cmd.Env = g.dir, g.env
	out, err := cmd.CombinedOutput()
	if err != nil {
		g.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (g *gitRepo) release(tag string, files map[string]string) string {
	g.t.Helper()
	write(g.t, g.dir, files)
	g.run("add", "-A")
	g.run("commit", "-q", "-m", tag)
	g.run("tag", tag)
	return g.run("rev-parse", "HEAD")
}

func gitOptions(t *testing.T, cache string) resolve.Options {
	t.Helper()
	c, err := git.New(git.Options{CacheDir: cache, Env: append(gitEnv(t), "PATH="+os.Getenv("PATH"))})
	if err != nil {
		t.Fatal(err)
	}
	return resolve.Options{Git: c}
}

func TestGitLockModes(t *testing.T) {
	g := newGitRepo(t)
	webV1 := frag(
		"web",
		"requires:\n  - source: self\n    path: db\nstack:\n  services:\n    web: {image: example.dev/web:1}\n",
	)
	c1 := g.release("web/v1.0.0", map[string]string{"web/fragment.yaml": webV1, "db/fragment.yaml": frag("db", dbBody)})
	dir, cache := t.TempDir(), t.TempDir()
	o := gitOptions(t, cache)
	url := "file://" + filepath.ToSlash(g.dir)
	write(t, dir, map[string]string{"stack.yaml": "use:\n  - source: " + url + "//web\n    version: ^1\n"})
	key := lock.Key("git+"+url+"//web/fragment.yaml", "")

	if _, err := resolveDir(t, dir, o, resolve.Locked); !errors.Is(err, resolve.ErrNotLocked) {
		t.Fatalf("locked with no lock: err = %v", err)
	}
	res, err := resolveDir(t, dir, o, resolve.Ensure)
	if err != nil {
		t.Fatal(err)
	}
	if names(res) != "db,web" || len(res.Changes) != 1 || res.Overlays[1].Pin != c1 || res.Overlays[0].Pin != c1 {
		t.Fatalf("overlays %s, changes %v", names(res), res.Changes)
	}
	l, err := lock.Read(filepath.Join(dir, lock.File))
	if err != nil || l.Fragments[key].Commit != c1 || len(l.Fragments) != 1 {
		t.Fatalf("lock %+v err %v (self must not take an entry)", l.Fragments, err)
	}

	c2 := g.release("web/v1.1.0", map[string]string{"web/fragment.yaml": strings.Replace(webV1, ":1", ":2", 1)})
	if res, err = resolveDir(t, dir, o, resolve.Locked); err != nil || res.Overlays[1].Pin != c1 {
		t.Fatalf("locked moved or failed: %v", err)
	}
	if res, err = resolveDir(t, dir, o, resolve.Ensure); err != nil || len(res.Changes) != 0 {
		t.Fatalf("ensure moved a pin: %v %v", res.Changes, err)
	}
	if res, err = resolveDir(t, dir, o, resolve.Update); err != nil || res.Overlays[1].Pin != c2 || len(res.Changes) != 1 {
		t.Fatalf("update: %v", err)
	}

	write(t, dir, map[string]string{"stack.yaml": "use:\n  - source: " + url + "//web\n    version: ^2\n"})
	if _, err := resolveDir(t, dir, o, resolve.Locked); !errors.Is(err, resolve.ErrStale) {
		t.Fatalf("locked with a stale pin: err = %v", err)
	}
}

func TestGitOfflineFromCache(t *testing.T) {
	g := newGitRepo(t)
	g.release("v0.1.0", map[string]string{"fragment.yaml": frag("db", dbBody)})
	dir, cache := t.TempDir(), t.TempDir()
	url := "file://" + filepath.ToSlash(g.dir)
	write(t, dir, map[string]string{"stack.yaml": "use:\n  - source: " + url + "\n"})
	if _, err := resolveDir(t, dir, gitOptions(t, cache), resolve.Ensure); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(g.dir); err != nil {
		t.Fatal(err)
	}
	offline, err := git.New(git.Options{Binary: filepath.Join(t.TempDir(), "no-git"), CacheDir: cache})
	if err != nil {
		t.Fatal(err)
	}
	res, err := resolve.Resolve(t.Context(), resolve.Options{Git: offline}, resolve.Request{
		StackFile: filepath.Join(dir, "stack.yaml"), Mode: resolve.Locked, Offline: true,
	})
	if err != nil || names(res) != "db" {
		t.Fatalf("offline resolve: %v", err)
	}
}
