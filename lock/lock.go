// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package lock is a consumer's fragment lock: one file per consumer,
// checked in, pinning every fragment the consumer uses, directly or through
// another fragment, to immutable bytes.
//
// A pin is a full commit for a git source and a full manifest digest for an
// OCI source. Pins are keyed by the source plus its normalized suffix, and
// move only when the consumer runs an explicit update and sees the diff:
// like image digests, not like version ranges, versions do not float between
// updates.
//
// The package is part of the format library compiled into the tools that use
// fragments: it reads and writes files at paths it is given and holds no
// network code.
package lock

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// File is a lock's name beside the stack file it belongs to.
const File = "stack-fragments.lock"

// Version is the lock schema this package reads and writes.
const Version = 1

// ErrInvalid reports a lock that does not parse, has an unknown schema, or
// holds a malformed pin.
var ErrInvalid = errors.New("invalid lock")

// Lock is a decoded lock file.
type Lock struct {
	// Fragments are keyed by [Key].
	Fragments map[string]Entry `yaml:"fragments"`
	// Version is the schema, [Version].
	Version int `yaml:"lockVersion"`
}

// Entry pins one source.
type Entry struct {
	// Version is the version the pin was chosen as, with any +suffix.
	// Empty for a pin taken from a literal ref that is not a version: a
	// branch or a commit.
	Version string `yaml:"version,omitempty"`
	// Commit is a git source's full commit hash.
	Commit string `yaml:"commit,omitempty"`
	// Digest is an OCI source's full manifest digest.
	Digest string `yaml:"digest,omitempty"`
	// Signer is the identity that signed an OCI source's version, when it
	// was verified.
	Signer string `yaml:"signer,omitempty"`
}

// Pin returns the entry's immutable pin: its commit or its digest.
func (e Entry) Pin() string {
	if e.Commit != "" {
		return e.Commit
	}
	return e.Digest
}

// New returns an empty lock of the current schema.
func New() *Lock { return &Lock{Version: Version, Fragments: map[string]Entry{}} }

// The source schemes a key starts with. A local path and the consuming
// repository itself (self) are never locked: their bytes are the consumer's.
const (
	SchemeGit = "git+"
	SchemeOCI = "oci://"
)

// NormalizeSuffix returns a version suffix's one canonical spelling, with the
// leading +, so x and +x select the same versions and share one lock key. An
// empty suffix stays empty.
func NormalizeSuffix(s string) string {
	s = strings.TrimPrefix(s, "+")
	if s == "" {
		return ""
	}
	return "+" + s
}

// Key returns the lock key of a canonical source and a version suffix.
func Key(source, suffix string) string { return source + NormalizeSuffix(suffix) }

var (
	commitRE  = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)
	digestRE  = regexp.MustCompile(`^(sha256:[0-9a-f]{64}|sha512:[0-9a-f]{128})$`)
	versionRE = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$`)
)

// Validate checks every entry: a key names a git or OCI source, a git entry
// holds a full commit and no digest, an OCI entry a full digest and no
// commit, and every version given is a semantic version, never a range.
func (l *Lock) Validate() error {
	if l.Version != Version {
		return fmt.Errorf("%w: lockVersion %d, this reader understands %d", ErrInvalid, l.Version, Version)
	}
	var probs []string
	for _, k := range slices.Sorted(maps.Keys(l.Fragments)) {
		if err := l.Fragments[k].validate(k); err != nil {
			probs = append(probs, k+": "+err.Error())
		}
	}
	if len(probs) > 0 {
		return fmt.Errorf("%w:\n  - %s", ErrInvalid, strings.Join(probs, "\n  - "))
	}
	return nil
}

func (e Entry) validate(key string) error {
	if e.Version != "" && !versionRE.MatchString(e.Version) {
		return fmt.Errorf("version %q is not a semantic version", e.Version)
	}
	switch {
	case strings.HasPrefix(key, SchemeGit):
		if e.Digest != "" {
			return errors.New("a git source is pinned by commit, not digest")
		}
		if !commitRE.MatchString(e.Commit) {
			return fmt.Errorf("commit %q is not a full commit hash", e.Commit)
		}
	case strings.HasPrefix(key, SchemeOCI):
		if e.Commit != "" {
			return errors.New("an OCI source is pinned by digest, not commit")
		}
		if !digestRE.MatchString(e.Digest) {
			return fmt.Errorf("digest %q is not a full manifest digest", e.Digest)
		}
	default:
		return fmt.Errorf("the key names neither a %s nor an %s source", SchemeGit, SchemeOCI)
	}
	return nil
}

// Decode reads a lock and validates it.
func Decode(data []byte) (*Lock, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	l := &Lock{}
	if err := dec.Decode(l); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if l.Fragments == nil {
		l.Fragments = map[string]Entry{}
	}
	if err := l.Validate(); err != nil {
		return nil, err
	}
	return l, nil
}

// Encode writes a lock deterministically: the same lock always gives the
// same bytes, keys sorted.
func (l *Lock) Encode() ([]byte, error) {
	if err := l.Validate(); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.WriteString("# Written by stack-fragments. Pins move only on an explicit update.\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(l); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Read reads the lock at path. A missing file is an empty lock, so a
// consumer's first resolve starts from nothing.
func Read(path string) (*Lock, error) {
	data, err := os.ReadFile(filepath.Clean(path))
	if errors.Is(err, os.ErrNotExist) {
		return New(), nil
	}
	if err != nil {
		return nil, err
	}
	l, err := Decode(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return l, nil
}

// Write writes l to path atomically: a reader sees the old lock or the new
// one, never part of either.
func Write(path string, l *Lock) (err error) {
	data, err := l.Encode()
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer func() {
		// After a successful rename the temporary file is gone already.
		if rerr := os.Remove(tmp.Name()); rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
			err = errors.Join(err, rerr)
		}
	}()
	_, werr := tmp.Write(data)
	if werr == nil {
		werr = tmp.Sync()
	}
	if cerr := errors.Join(werr, tmp.Close()); cerr != nil {
		return cerr
	}
	return os.Rename(tmp.Name(), path)
}

// Update reads the lock at path, calls fn, and writes the result if fn
// changed it, all under an exclusive lock on path+".lock", so two processes
// updating one lock never lose each other's pins. It returns the changes.
func Update(path string, fn func(*Lock) error) (changes []Change, err error) {
	unlock, err := acquire(path + ".lock")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, unlock()) }()
	before, err := Read(path)
	if err != nil {
		return nil, err
	}
	after := before.clone()
	if ferr := fn(after); ferr != nil {
		return nil, ferr
	}
	changes = Diff(before, after)
	if len(changes) == 0 {
		return nil, nil
	}
	if werr := Write(path, after); werr != nil {
		return nil, werr
	}
	return changes, nil
}

func (l *Lock) clone() *Lock {
	c := New()
	maps.Copy(c.Fragments, l.Fragments)
	return c
}

// Change is one pin added, moved or removed. From is nil for an added pin and
// To for a removed one.
type Change struct {
	From *Entry
	To   *Entry
	Key  string
}

func (c Change) String() string {
	switch {
	case c.From == nil:
		return fmt.Sprintf("+ %s %s (%s)", c.Key, c.To.Version, c.To.Pin())
	case c.To == nil:
		return fmt.Sprintf("- %s %s (%s)", c.Key, c.From.Version, c.From.Pin())
	default:
		return fmt.Sprintf("~ %s %s (%s) -> %s (%s)", c.Key, c.From.Version, c.From.Pin(), c.To.Version, c.To.Pin())
	}
}

// Diff returns the changes from a to b, sorted by key.
func Diff(a, b *Lock) []Change {
	keys := map[string]bool{}
	for k := range a.Fragments {
		keys[k] = true
	}
	for k := range b.Fragments {
		keys[k] = true
	}
	var out []Change
	for _, k := range slices.Sorted(maps.Keys(keys)) {
		ea, ina := a.Fragments[k]
		eb, inb := b.Fragments[k]
		switch {
		case ina && inb && ea == eb:
		case !ina:
			out = append(out, Change{Key: k, To: &eb})
		case !inb:
			out = append(out, Change{Key: k, From: &ea})
		default:
			out = append(out, Change{Key: k, From: &ea, To: &eb})
		}
	}
	return out
}
