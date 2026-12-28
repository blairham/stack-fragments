// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package git

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func archive(t *testing.T, names ...string) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, n := range names {
		if err := tw.WriteHeader(&tar.Header{Name: n, Mode: 0o600, Size: 1, Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf
}

func TestUntarRefusesEscapes(t *testing.T) {
	for _, name := range []string{"../evil", "db/../../evil", "/etc/evil"} {
		root := t.TempDir()
		dest := filepath.Join(root, "tree")
		if err := os.Mkdir(dest, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := untar(archive(t, name), dest, "."); err == nil {
			t.Errorf("%q was extracted", name)
		}
		if _, err := os.Stat(filepath.Join(root, "evil")); err == nil {
			t.Errorf("%q landed outside the tree", name)
		}
	}
}

func TestUntarKeepsOnlyDir(t *testing.T) {
	dest := t.TempDir()
	if err := untar(archive(t, "db/fragment.yaml", "web/fragment.yaml"), dest, "db"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest, "fragment.yaml")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest, "web")); err == nil {
		t.Fatal("web was extracted")
	}
}
