// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package source_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/blairham/stack-fragments/source"
)

func TestLocalFile(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "fragments", "web"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "fragments", "web", "fragment.yaml"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := source.Parse("self", "fragments/web", nil)
	if err != nil {
		t.Fatal(err)
	}
	p, err := source.LocalFile(s, "", root)
	if err != nil || filepath.Base(p) != "fragment.yaml" {
		t.Fatalf("p=%q err=%v", p, err)
	}
	l, err := source.Parse("./fragments/web", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if p, err := source.LocalFile(
		l,
		root,
		"",
	); err != nil ||
		p != filepath.Join(root, "fragments", "web", "fragment.yaml") {
		t.Fatalf("local p=%q err=%v", p, err)
	}
}

func TestSelfSymlinkCannotEscape(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "fragment.yaml"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	s, err := source.Parse("self", "link", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := source.LocalFile(s, "", root); !errors.Is(err, source.ErrEscapes) {
		t.Fatalf("err = %v, want ErrEscapes", err)
	}
}
