// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package git reads fragments from git repositories with the git binary.
//
// Listing refs is the only network call on the resolve path, and a caller
// skips it when a source is already locked and its tree cached. A fetch is a
// blob-less, bare clone (no checkout), and the files a fragment needs are
// extracted once per commit and cached by it, so a locked fragment is read
// offline.
//
// The child process gets only the environment the options give it, plus
// GIT_TERMINAL_PROMPT=0 so a missing credential fails instead of waiting for
// a person.
package git

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"

	"github.com/blairham/stack-fragments/source"
)

// ErrAuth reports a repository that could not be read for want of
// credentials: it is private, or it does not exist.
var ErrAuth = errors.New("repository needs credentials")

// Options configure a [Client].
type Options struct {
	// Binary is the git binary. Empty means "git", looked up in the PATH of
	// Env.
	Binary string
	// CacheDir holds the clones and the extracted trees. Required.
	CacheDir string
	// Env is the child process's whole environment: PATH, HOME, SSH agent
	// and credential settings. Nothing is inherited.
	Env []string
}

// Client runs git.
type Client struct {
	o Options
}

// New returns a client.
func New(o Options) (*Client, error) {
	if o.CacheDir == "" {
		return nil, errors.New("git: a cache directory is required")
	}
	if o.Binary == "" {
		o.Binary = "git"
	}
	return &Client{o: o}, nil
}

// ListRefs returns the tags and branches url advertises, annotated tags
// peeled to their commits.
func (c *Client) ListRefs(ctx context.Context, url string) ([]source.Ref, error) {
	out, err := c.run(ctx, "", url, "ls-remote", "--tags", "--heads", "--", url)
	if err != nil {
		return nil, err
	}
	peeled := map[string]string{}
	var refs []source.Ref
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		commit, name, ok := strings.Cut(sc.Text(), "\t")
		if !ok {
			continue
		}
		if base, isPeeled := strings.CutSuffix(name, "^{}"); isPeeled {
			peeled[base] = commit
			continue
		}
		refs = append(refs, source.Ref{Name: name, Commit: commit})
	}
	for i, r := range refs {
		if p, ok := peeled[r.Name]; ok {
			refs[i].Commit = p
		}
	}
	return refs, sc.Err()
}

// Tree returns the directory holding dir's files at commit if it is cached,
// without running git.
func (c *Client) Tree(commit, dir string) (string, bool) {
	p := c.treePath(commit, dir)
	if _, err := os.Stat(p); err == nil {
		return p, true
	}
	return "", false
}

// Fetch makes dir's files at commit available, fetching what is missing,
// and returns the directory that holds them. dir is a clean repo-relative
// path; "." is the whole repository.
func (c *Client) Fetch(ctx context.Context, url, commit, dir string) (string, error) {
	if !source.IsCommit(commit) {
		return "", fmt.Errorf("git: %q is not a full commit hash", commit)
	}
	if p, ok := c.Tree(commit, dir); ok {
		return p, nil
	}
	repo, err := c.clone(ctx, url)
	if err != nil {
		return "", err
	}
	if err := c.ensureCommit(ctx, repo, url, commit); err != nil {
		return "", err
	}
	return c.extract(ctx, repo, url, commit, dir)
}

func (c *Client) repoPath(url string) string {
	sum := sha256.Sum256([]byte(url))
	return filepath.Join(c.o.CacheDir, "repos", hex.EncodeToString(sum[:12]))
}

func (c *Client) treePath(commit, dir string) string {
	return filepath.Join(c.o.CacheDir, "trees", commit, filepath.FromSlash(dir))
}

// clone makes a blob-less bare clone of url, once.
func (c *Client) clone(ctx context.Context, url string) (string, error) {
	repo := c.repoPath(url)
	if _, err := os.Stat(filepath.Join(repo, "HEAD")); err == nil {
		return repo, nil
	}
	if err := os.MkdirAll(filepath.Dir(repo), 0o750); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(repo), ".clone-*")
	if err != nil {
		return "", err
	}
	defer removeAll(tmp)
	if _, err := c.run(ctx, "", url, "clone", "--quiet", "--bare", "--filter=blob:none", "--", url, tmp); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, repo); err != nil && !exists(filepath.Join(repo, "HEAD")) {
		return "", err
	}
	return repo, nil
}

// ensureCommit fetches commit into repo when it is not there: by its hash
// first, which most servers allow, then by fetching every tag and branch.
func (c *Client) ensureCommit(ctx context.Context, repo, url, commit string) error {
	if c.hasCommit(ctx, repo, commit) {
		return nil
	}
	_, byHash := c.run(ctx, repo, url, "fetch", "--quiet", "--filter=blob:none", "origin", commit)
	if byHash == nil && c.hasCommit(ctx, repo, commit) {
		return nil
	}
	if _, err := c.run(ctx, repo, url, "fetch", "--quiet", "--filter=blob:none", "origin",
		"+refs/tags/*:refs/tags/*", "+refs/heads/*:refs/heads/*"); err != nil {
		return err
	}
	if !c.hasCommit(ctx, repo, commit) {
		return fmt.Errorf("git: %s has no commit %s", url, commit)
	}
	return nil
}

func (c *Client) hasCommit(ctx context.Context, repo, commit string) bool {
	_, err := c.run(ctx, repo, "", "cat-file", "-e", commit+"^{commit}")
	return err == nil
}

// extract writes dir's files at commit into the tree cache, atomically.
func (c *Client) extract(ctx context.Context, repo, url, commit, dir string) (string, error) {
	args := []string{"archive", "--format=tar", commit}
	if dir != "." {
		args = append(args, "--", dir)
	}
	out, err := c.run(ctx, repo, url, args...)
	if err != nil {
		return "", err
	}
	dest := c.treePath(commit, dir)
	if merr := os.MkdirAll(filepath.Dir(dest), 0o750); merr != nil {
		return "", merr
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dest), ".tree-*")
	if err != nil {
		return "", err
	}
	defer removeAll(tmp)
	if err := untar(bytes.NewReader(out), tmp, dir); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, dest); err != nil && !exists(dest) {
		return "", err
	}
	return dest, nil
}

// untar writes the regular files under dir in an archive into dest,
// refusing any entry that would land outside it.
func untar(r io.Reader, dest, dir string) error {
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		if strings.Contains(h.Name, "..") || !filepath.IsLocal(filepath.FromSlash(h.Name)) {
			return fmt.Errorf("git: archive entry %q escapes the tree", h.Name)
		}
		rel := path.Clean(h.Name)
		if dir != "." {
			var ok bool
			if rel, ok = strings.CutPrefix(rel, dir+"/"); !ok {
				continue
			}
		}
		if err := writeFile(filepath.Join(dest, filepath.FromSlash(rel)), tr); err != nil {
			return err
		}
	}
}

const maxFileBytes = 16 << 20

func writeFile(p string, r io.Reader) (err error) {
	if merr := os.MkdirAll(filepath.Dir(p), 0o750); merr != nil {
		return merr
	}
	f, err := os.OpenFile(filepath.Clean(p), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	n, err := io.Copy(f, io.LimitReader(r, maxFileBytes+1))
	if err != nil {
		return err
	}
	if n > maxFileBytes {
		return fmt.Errorf("git: %s is larger than %d bytes", p, maxFileBytes)
	}
	return nil
}

// run runs git in dir (none when empty) with the client's environment. url,
// when set, names the repository in an error.
func (c *Client) run(ctx context.Context, dir, url string, args ...string) ([]byte, error) {
	full := append([]string{"-c", "core.askPass=", "-c", "credential.interactive=false"}, args...)
	cmd := exec.CommandContext(
		ctx,
		c.o.Binary,
		full...,
	) //nolint:gosec // the binary and arguments are the client's, never shell-interpreted
	cmd.Dir = dir
	cmd.Env = append(append([]string{}, c.o.Env...), "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=", "SSH_ASKPASS=")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, classify(url, args[0], stderr.String(), err)
	}
	return stdout.Bytes(), nil
}

var authSigns = []string{
	"terminal prompts disabled",
	"could not read username",
	"could not read password",
	"unable to get password",
	"unable to get username",
	"authentication failed",
	"permission denied (publickey",
	"repository not found",
	"access denied",
	"http basic: access denied",
	"the requested url returned error: 401",
	"the requested url returned error: 403",
}

// classify turns a failed git run into an error a person can act on.
func classify(url, op, stderr string, err error) error {
	low := strings.ToLower(stderr)
	if url != "" {
		for _, s := range authSigns {
			if strings.Contains(low, s) {
				return fmt.Errorf("%w: cannot read %s: it is private or does not exist, and git was given "+
					"no credentials for it. Fix: give git a credential helper or an SSH key for that host "+
					"in the environment the tool passes to the resolver, or check the URL", ErrAuth, url)
			}
		}
	}
	msg := strings.TrimSpace(stderr)
	if url != "" {
		return fmt.Errorf("git %s %s: %w: %s", op, url, err, msg)
	}
	return fmt.Errorf("git %s: %w: %s", op, err, msg)
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func removeAll(p string) {
	if err := os.RemoveAll(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return
	}
}
