// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package git_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/blairham/stack-fragments/source"
	"github.com/blairham/stack-fragments/source/git"
)

// env is the whole environment the tests give git: no user or system
// configuration, so no signing, hooks or credential helpers leak in.
func env(t *testing.T) []string {
	t.Helper()
	home := t.TempDir()
	return []string{
		"HOME=" + home,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + filepath.Join(home, "gitconfig"),
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.dev",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.dev",
	}
}

func gitBin(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	return p
}

type repo struct {
	t   *testing.T
	dir string
	bin string
	env []string
}

func newRepo(t *testing.T) *repo {
	t.Helper()
	r := &repo{t: t, dir: t.TempDir(), env: env(t), bin: gitBin(t)}
	r.git("init", "-q", "-b", "main")
	return r
}

func (r *repo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command(r.bin, append([]string{"-c", "commit.gpgsign=false", "-c", "tag.gpgsign=false"}, args...)...)
	cmd.Dir = r.dir
	cmd.Env = r.env
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *repo) commit(files map[string]string) string {
	r.t.Helper()
	for p, body := range files {
		full := filepath.Join(r.dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			r.t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			r.t.Fatal(err)
		}
	}
	r.git("add", "-A")
	r.git("commit", "-q", "-m", "c")
	return r.git("rev-parse", "HEAD")
}

func (r *repo) url() string { return "file://" + filepath.ToSlash(r.dir) }

func client(t *testing.T) (*git.Client, string) {
	t.Helper()
	cache := t.TempDir()
	c, err := git.New(git.Options{Binary: gitBin(t), CacheDir: cache, Env: env(t)})
	if err != nil {
		t.Fatal(err)
	}
	return c, cache
}

func TestListSelectFetch(t *testing.T) {
	r := newRepo(t)
	first := r.commit(map[string]string{"db/fragment.yaml": "v1\n", "web/fragment.yaml": "web\n"})
	r.git("tag", "db/v1.0.0")
	r.git("tag", "-a", "-m", "annotated", "db/v1.1.0")
	second := r.commit(map[string]string{"db/fragment.yaml": "v2\n", "db/extra.conf": "x\n"})
	r.git("tag", "db/v2.0.0")

	c, cache := client(t)
	t.Cleanup(func() {
		// The clone is blob-less and bare: no blobs fetched up front, no
		// working tree.
		cfgs, _ := filepath.Glob(filepath.Join(cache, "repos", "*", "config"))
		if len(cfgs) != 1 {
			t.Fatalf("clones = %v", cfgs)
		}
		b, _ := os.ReadFile(cfgs[0])
		if !strings.Contains(string(b), "partialclonefilter = blob:none") || !strings.Contains(string(b), "bare = true") {
			t.Fatalf("clone config:\n%s", b)
		}
	})
	refs, err := c.ListRefs(t.Context(), r.url())
	if err != nil {
		t.Fatal(err)
	}
	sel, err := source.SelectGit(refs, "db/", "^1")
	if err != nil {
		t.Fatal(err)
	}
	if sel.Commit != first || sel.Version != "1.1.0" {
		t.Fatalf("selected %+v, want the annotated tag peeled to %s", sel, first)
	}
	dir, err := c.Fetch(t.Context(), r.url(), sel.Commit, "db")
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "fragment.yaml")); string(b) != "v1\n" {
		t.Fatalf("fragment.yaml = %q", b)
	}
	if _, serr := os.Stat(filepath.Join(dir, "..", "web")); serr == nil {
		t.Fatal("a sibling directory was extracted")
	}
	dir2, err := c.Fetch(t.Context(), r.url(), second, "db")
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir2, "extra.conf")); string(b) != "x\n" {
		t.Fatalf("extra.conf = %q", b)
	}
}

func TestCachedTreeNeedsNoGit(t *testing.T) {
	r := newRepo(t)
	commit := r.commit(map[string]string{"fragment.yaml": "root\n"})
	c, cache := client(t)
	if _, err := c.Fetch(t.Context(), r.url(), commit, "."); err != nil {
		t.Fatal(err)
	}
	// The repository is gone and git cannot run: a cached tree still reads.
	if err := os.RemoveAll(r.dir); err != nil {
		t.Fatal(err)
	}
	offline, err := git.New(git.Options{Binary: filepath.Join(t.TempDir(), "no-git"), CacheDir: cache})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := offline.Tree(commit, "."); !ok {
		t.Fatal("Tree missed a cached commit")
	}
	if _, err := offline.Fetch(t.Context(), r.url(), commit, "."); err != nil {
		t.Fatalf("Fetch of a cached tree ran git: %v", err)
	}
}

func TestFetchesACommitNoLongerAtATip(t *testing.T) {
	r := newRepo(t)
	old := r.commit(map[string]string{"fragment.yaml": "old\n"})
	r.commit(map[string]string{"fragment.yaml": "new\n"})
	c, _ := client(t)
	if _, err := c.ListRefs(t.Context(), r.url()); err != nil {
		t.Fatal(err)
	}
	dir, err := c.Fetch(t.Context(), r.url(), old, ".")
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "fragment.yaml")); string(b) != "old\n" {
		t.Fatalf("got %q", b)
	}
}

func TestPrivateRepoWithoutCredentials(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(srv.Close)
	c, _ := client(t)
	url := srv.URL + "/acme/private.git"
	_, err := c.ListRefs(t.Context(), url)
	if !errors.Is(err, git.ErrAuth) {
		t.Fatalf("err = %v, want ErrAuth", err)
	}
	for _, want := range []string{url, "Fix:", "credential helper"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q: %v", want, err)
		}
	}
}

func TestRefusesAShortCommit(t *testing.T) {
	c, _ := client(t)
	if _, err := c.Fetch(t.Context(), "file:///nowhere", "abc123", "."); err == nil {
		t.Fatal("a short commit was accepted")
	}
}
