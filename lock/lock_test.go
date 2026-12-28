// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package lock_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/blairham/stack-fragments/lock"
)

var (
	commit = strings.Repeat("a", 40)
	digest = "sha256:" + strings.Repeat("b", 64)
	gitKey = "git+https://git.example.dev/acme/kafka"
	ociKey = "oci://registry.example.dev/acme/db+arm"
)

func sample() *lock.Lock {
	l := lock.New()
	l.Fragments[gitKey] = lock.Entry{Version: "1.2.3", Commit: commit}
	l.Fragments[ociKey] = lock.Entry{
		Version: "15.0.1+arm",
		Digest:  digest,
		Signer:  "https://example.dev/wf@refs/tags/db/v15.0.1",
	}
	return l
}

func TestSuffixHasOneSpelling(t *testing.T) {
	src := "oci://registry.example.dev/acme/db"
	if lock.Key(src, "arm") != lock.Key(src, "+arm") {
		t.Fatalf("%q != %q", lock.Key(src, "arm"), lock.Key(src, "+arm"))
	}
	if lock.Key(src, "") != src || lock.Key(src, "+") != src {
		t.Fatal("an empty suffix changed the key")
	}
}

func TestRoundTripIsDeterministic(t *testing.T) {
	a, err := sample().Encode()
	if err != nil {
		t.Fatal(err)
	}
	b, err := sample().Encode()
	if err != nil {
		t.Fatal(err)
	}
	if string(a) != string(b) {
		t.Fatal("two encodings of one lock differ")
	}
	if strings.Index(string(a), gitKey) > strings.Index(string(a), ociKey) {
		t.Fatalf("keys not sorted:\n%s", a)
	}
	l, err := lock.Decode(a)
	if err != nil {
		t.Fatal(err)
	}
	if len(lock.Diff(sample(), l)) != 0 {
		t.Fatal("round trip changed the lock")
	}
}

func TestMalformedPinsRefused(t *testing.T) {
	tests := []struct {
		name  string
		key   string
		entry lock.Entry
		want  string
	}{
		{"short commit", gitKey, lock.Entry{Version: "1.0.0", Commit: "abc123"}, "not a full commit hash"},
		{"branch as commit", gitKey, lock.Entry{Version: "1.0.0", Commit: "main"}, "not a full commit hash"},
		{"digest on git", gitKey, lock.Entry{Version: "1.0.0", Commit: commit, Digest: digest}, "pinned by commit"},
		{"tag as digest", ociKey, lock.Entry{Version: "1.0.0", Digest: "1.0.0"}, "not a full manifest digest"},
		{"short digest", ociKey, lock.Entry{Version: "1.0.0", Digest: "sha256:abc"}, "not a full manifest digest"},
		{"commit on oci", ociKey, lock.Entry{Version: "1.0.0", Digest: digest, Commit: commit}, "pinned by digest"},
		{"range as version", gitKey, lock.Entry{Version: "^1.0", Commit: commit}, "not a semantic version"},
		{"local path key", "./fragments/db", lock.Entry{Version: "1.0.0", Commit: commit}, "names neither"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			l := lock.New()
			l.Fragments[tc.key] = tc.entry
			err := l.Validate()
			if !errors.Is(err, lock.ErrInvalid) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestDecodeRefusals(t *testing.T) {
	for name, in := range map[string]string{
		"unknown schema": "lockVersion: 2\nfragments: {}\n",
		"unknown field":  "lockVersion: 1\nfragments: {}\npins: {}\n",
		"entry field":    "lockVersion: 1\nfragments:\n  " + gitKey + ": {version: 1.0.0, commit: " + commit + ", ref: main}\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := lock.Decode([]byte(in)); !errors.Is(err, lock.ErrInvalid) {
				t.Fatalf("err = %v, want ErrInvalid", err)
			}
		})
	}
}

func TestReadMissingIsEmpty(t *testing.T) {
	l, err := lock.Read(filepath.Join(t.TempDir(), lock.File))
	if err != nil || len(l.Fragments) != 0 || l.Version != lock.Version {
		t.Fatalf("l=%+v err=%v", l, err)
	}
}

func TestUpdateWritesOnlyOnChangeAndReportsDiff(t *testing.T) {
	path := filepath.Join(t.TempDir(), lock.File)
	changes, err := lock.Update(path, func(l *lock.Lock) error {
		l.Fragments[gitKey] = lock.Entry{Version: "1.2.3", Commit: commit}
		return nil
	})
	if err != nil || len(changes) != 1 || changes[0].From != nil || !strings.HasPrefix(changes[0].String(), "+ ") {
		t.Fatalf("changes=%v err=%v", changes, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	changes, err = lock.Update(path, func(*lock.Lock) error { return nil })
	if err != nil || changes != nil {
		t.Fatalf("no-op update: changes=%v err=%v", changes, err)
	}
	info2, _ := os.Stat(path)
	if !info.ModTime().Equal(info2.ModTime()) {
		t.Fatal("a no-op update rewrote the file")
	}
	moved := strings.Repeat("c", 40)
	changes, err = lock.Update(path, func(l *lock.Lock) error {
		l.Fragments[gitKey] = lock.Entry{Version: "1.3.0", Commit: moved}
		return nil
	})
	if err != nil || len(changes) != 1 || changes[0].To.Commit != moved || !strings.HasPrefix(changes[0].String(), "~ ") {
		t.Fatalf("changes=%v err=%v", changes, err)
	}
}

func TestUpdateRefusesAnInvalidResult(t *testing.T) {
	path := filepath.Join(t.TempDir(), lock.File)
	_, err := lock.Update(path, func(l *lock.Lock) error {
		l.Fragments[gitKey] = lock.Entry{Version: "1.0.0", Commit: "short"}
		return nil
	})
	if !errors.Is(err, lock.ErrInvalid) {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("an invalid lock was written")
	}
}

func TestConcurrentUpdatesKeepEveryPin(t *testing.T) {
	path := filepath.Join(t.TempDir(), lock.File)
	const n = 16
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			key := gitKey + string(rune('a'+i))
			_, err := lock.Update(path, func(l *lock.Lock) error {
				l.Fragments[key] = lock.Entry{Version: "1.0.0", Commit: commit}
				return nil
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	l, err := lock.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Fragments) != n {
		t.Fatalf("%d pins survived, want %d", len(l.Fragments), n)
	}
}
