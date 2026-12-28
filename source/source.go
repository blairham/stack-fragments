// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package source is where a fragment comes from: the source grammar a
// use: or a requirement names, its canonical form (the lock key's source
// part), and the fetchers that read a fragment's files from a git
// repository, a local path or the consuming repository itself. OCI sources
// are read by the registry client.
//
// Parsing reads no network and no process state; fetchers take everything
// they reach (the environment a git child process gets, cache directories)
// from their options.
package source

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/blairham/stack-fragments/format"
)

// Kind is the kind of a source.
type Kind string

// The source kinds.
const (
	// Git is a git repository: a URL, with an optional //path inside it.
	Git Kind = "git"
	// OCI is a registry repository: oci://<registry>/<repository>.
	OCI Kind = "oci"
	// Local is a path on this machine, relative to the consuming stack
	// file. It is never locked.
	Local Kind = "local"
	// Self is the consuming repository itself, at a repo-relative path
	// that may not escape it. It is never locked.
	Self Kind = "self"
)

// SelfName is the source name of the consuming repository.
const SelfName = "self"

// DefaultFile is a fragment's file name when a source names a directory.
const DefaultFile = "fragment.yaml"

// DefaultTemplate is where a short <namespace>/<name> source goes when no
// registry names its namespace.
const DefaultTemplate = "https://github.com/" + format.NameSubstitution

// ErrInvalid reports a source that does not parse.
var ErrInvalid = errors.New("invalid source")

// Spec is a parsed source.
type Spec struct {
	Kind Kind
	// URL is a git source's repository URL.
	URL string
	// Registry and Repository name an OCI source.
	Registry   string
	Repository string
	// Path is, for git, the path of the fragment's file inside the
	// repository; for local, the path given; for self, the clean
	// repo-relative path of the fragment's file.
	Path string
	// Namespace is the namespace a short source named, if it was short.
	Namespace string
}

// Canonical returns the source part of the spec's lock key: git+<url> with
// //<path> when the file is not the repository's root fragment, or
// oci://<registry>/<repository>. Local and self sources have none.
func (s Spec) Canonical() string {
	switch s.Kind {
	case Git:
		c := "git+" + s.URL
		if s.Path != DefaultFile {
			c += "//" + s.Path
		}
		return c
	case OCI:
		return "oci://" + s.Registry + "/" + s.Repository
	default:
		return ""
	}
}

// TagPrefix returns the prefix of a git source's version tags: empty for a
// fragment at the repository's root, <dir>/ for one in a directory, so that
// fragment's versions are tagged <dir>/v1.2.3.
func (s Spec) TagPrefix() string {
	dir := path.Dir(s.Path)
	if dir == "." {
		return ""
	}
	return dir + "/"
}

var (
	shortRE    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*/[A-Za-z0-9][A-Za-z0-9_.-]*$`)
	scpRE      = regexp.MustCompile(`^[A-Za-z0-9_.-]+@[A-Za-z0-9.-]+:[^/].*$`)
	registryRE = regexp.MustCompile(`^[A-Za-z0-9.-]+(:\d+)?$`)
	repoRE     = regexp.MustCompile(`^[a-z0-9]+([._-][a-z0-9]+)*(/[a-z0-9]+([._-][a-z0-9]+)*)*$`)
)

// Parse reads a source name and the path a use: or requirement gave with it.
// A short <namespace>/<name> expands through regs[namespace]'s template, or
// through [DefaultTemplate] when no registry names the namespace.
func Parse(name, p string, regs map[string]format.Registry) (Spec, error) {
	if strings.HasPrefix(name, "-") || strings.HasPrefix(p, "-") {
		return Spec{}, fmt.Errorf("%w: %q: a source or path may not start with -", ErrInvalid, name)
	}
	switch {
	case name == SelfName:
		return parseSelf(p)
	case shortRE.MatchString(name) && !strings.Contains(name, ":"):
		return parseShort(name, p, regs)
	default:
		return parseFull(name, p)
	}
}

func parseShort(name, p string, regs map[string]format.Registry) (Spec, error) {
	ns, short, _ := strings.Cut(name, "/")
	tmpl := DefaultTemplate
	if r, ok := regs[ns]; ok {
		tmpl = r.Template
	} else {
		short = name
	}
	expanded := strings.Replace(tmpl, format.NameSubstitution, short, 1)
	s, err := parseFull(expanded, p)
	if err != nil {
		return Spec{}, fmt.Errorf("%s expands to %s: %w", name, expanded, err)
	}
	s.Namespace = ns
	return s, nil
}

func parseFull(name, p string) (Spec, error) {
	switch {
	case strings.HasPrefix(name, "oci://"):
		if p != "" {
			return Spec{}, fmt.Errorf("%w: %s: an OCI source holds one fragment, so it takes no path", ErrInvalid, name)
		}
		return parseOCI(name)
	case strings.HasPrefix(name, "./"),
		strings.HasPrefix(name, "../"),
		strings.HasPrefix(name, "/"),
		name == ".",
		name == "..":
		return parseLocal(name, p)
	default:
		return parseGit(name, p)
	}
}

func parseOCI(name string) (Spec, error) {
	rest := strings.TrimPrefix(name, "oci://")
	if strings.Contains(rest, "@") {
		return Spec{}, fmt.Errorf("%w: %s: a digest belongs in the lock, not the source", ErrInvalid, name)
	}
	reg, repo, ok := strings.Cut(rest, "/")
	if !ok || repo == "" {
		return Spec{}, fmt.Errorf("%w: %s: an OCI source is oci://<registry>/<repository>", ErrInvalid, name)
	}
	if last := repo[strings.LastIndexByte(repo, '/')+1:]; strings.Contains(last, ":") {
		return Spec{}, fmt.Errorf("%w: %s: a tag belongs in version:, not the source", ErrInvalid, name)
	}
	if !registryRE.MatchString(reg) {
		return Spec{}, fmt.Errorf("%w: %s: %q is not a registry host", ErrInvalid, name, reg)
	}
	if !repoRE.MatchString(repo) {
		return Spec{}, fmt.Errorf("%w: %s: %q is not a repository name", ErrInvalid, name, repo)
	}
	return Spec{Kind: OCI, Registry: strings.ToLower(reg), Repository: repo}, nil
}

func parseLocal(name, p string) (Spec, error) {
	full := name
	if p != "" {
		full = path.Join(name, p)
	}
	return Spec{Kind: Local, Path: fileOf(full)}, nil
}

func parseSelf(p string) (Spec, error) {
	if p == "" {
		return Spec{}, fmt.Errorf("%w: self needs a path: the fragment's place in this repository", ErrInvalid)
	}
	clean, err := inside(p)
	if err != nil {
		return Spec{}, fmt.Errorf("%w: self path %q: %w", ErrInvalid, p, err)
	}
	return Spec{Kind: Self, Path: fileOf(clean)}, nil
}

func parseGit(name, p string) (Spec, error) {
	repo, sub, _ := strings.Cut(stripScheme(name), "//")
	repoURL := name[:len(name)-len(stripScheme(name))] + repo
	if sub != "" && p != "" {
		sub = path.Join(sub, p)
	} else if p != "" {
		sub = p
	}
	u, err := gitURL(strings.TrimPrefix(repoURL, "git+"))
	if err != nil {
		return Spec{}, fmt.Errorf("%w: %s: %w", ErrInvalid, name, err)
	}
	file := DefaultFile
	if sub != "" {
		clean, err := inside(sub)
		if err != nil {
			return Spec{}, fmt.Errorf("%w: %s: path %q: %w", ErrInvalid, name, sub, err)
		}
		file = fileOf(clean)
	}
	return Spec{Kind: Git, URL: u, Path: file}, nil
}

// stripScheme returns name without its scheme's "x://", so a "//" left in
// it separates the repository from a path inside it.
func stripScheme(name string) string {
	if i := strings.Index(name, "://"); i >= 0 {
		return name[i+3:]
	}
	return name
}

// gitURL checks and normalizes a git repository URL: https, http, ssh,
// git, file, or the scp form user@host:path.
func gitURL(raw string) (string, error) {
	if scpRE.MatchString(raw) {
		return strings.TrimSuffix(raw, "/"), nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	switch u.Scheme {
	case "https", "http", "ssh", "git", "file":
	default:
		return "", fmt.Errorf("%q is not a git URL (https, ssh, git, file or user@host:path)", raw)
	}
	if u.Scheme != "file" && u.Host == "" {
		return "", errors.New("the URL names no host")
	}
	if u.User != nil {
		if _, hasPassword := u.User.Password(); hasPassword {
			return "", errors.New("a URL may not carry a password: use a git credential helper")
		}
	}
	u.Host = strings.ToLower(u.Host)
	u.RawQuery, u.Fragment = "", ""
	return strings.TrimSuffix(u.String(), "/"), nil
}

// inside cleans a repo-relative path and refuses one that escapes.
func inside(p string) (string, error) {
	if path.IsAbs(p) || strings.HasPrefix(p, `\`) {
		return "", errors.New("must be relative to the repository")
	}
	clean := path.Clean(strings.ReplaceAll(p, `\`, "/"))
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", errors.New("escapes the repository")
	}
	return clean, nil
}

// fileOf returns the fragment file a path names: the path itself when it
// names a .yaml or .yml file, else DefaultFile inside it.
func fileOf(p string) string {
	if ext := path.Ext(p); ext == ".yaml" || ext == ".yml" {
		return p
	}
	return path.Join(p, DefaultFile)
}
