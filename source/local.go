// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package source

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// ErrEscapes reports a self source whose file, once symlinks are followed,
// is outside the consuming repository.
var ErrEscapes = errors.New("path escapes the repository")

// LocalFile returns the file a local or self source names. A local path is
// relative to base, the directory of the stack file that names it; a self
// path is relative to root, the consuming repository, and may not leave it,
// even through a symlink.
func LocalFile(s Spec, base, root string) (string, error) {
	switch s.Kind {
	case Local:
		p := filepath.FromSlash(s.Path)
		if !filepath.IsAbs(p) {
			p = filepath.Join(base, p)
		}
		return p, nil
	case Self:
		return selfFile(root, s.Path)
	default:
		return "", fmt.Errorf("source: a %s source is not on this machine", s.Kind)
	}
}

func selfFile(root, p string) (string, error) {
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	file := filepath.Join(realRoot, filepath.FromSlash(p))
	resolved, err := filepath.EvalSymlinks(file)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(realRoot, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: self %s resolves to %s", ErrEscapes, p, resolved)
	}
	return resolved, nil
}
