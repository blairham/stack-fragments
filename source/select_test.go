// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package source_test

import (
	"strings"
	"testing"

	"github.com/blairham/stack-fragments/source"
)

func commitOf(c byte) string { return strings.Repeat(string(c), 40) }

var refs = []source.Ref{
	{Name: "refs/tags/v1.0.0", Commit: commitOf('a')},
	{Name: "refs/tags/v1.2.0", Commit: commitOf('b')},
	{Name: "refs/tags/v2.0.0", Commit: commitOf('c')},
	{Name: "refs/tags/v1.3.0+arm", Commit: commitOf('d')},
	{Name: "refs/tags/db/v0.4.0", Commit: commitOf('e')},
	{Name: "refs/tags/stable", Commit: commitOf('f')},
	{Name: "refs/heads/main", Commit: commitOf('1')},
	{Name: "refs/tags/v1.x", Commit: commitOf('2')},
}

func TestSelectGit(t *testing.T) {
	tests := []struct {
		name, prefix, want string
		commit, version    string
	}{
		{"caret", "", "^1", commitOf('b'), "1.2.0"},
		{"latest", "", "", commitOf('c'), "2.0.0"},
		{"suffix", "", "^1+arm", commitOf('d'), "1.3.0+arm"},
		{"suffix without plus", "", "^1 arm", "", ""},
		{"prefixed", "db/", "^0.4", commitOf('e'), "0.4.0"},
		{"literal tag", "", "stable", commitOf('f'), ""},
		{"literal tag that looks like a range", "", "v1.x", commitOf('2'), ""},
		{"literal version tag", "", "v1.0.0", commitOf('a'), "1.0.0"},
		{"literal branch", "", "main", commitOf('1'), ""},
		{"literal commit", "", commitOf('9'), commitOf('9'), ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sel, err := source.SelectGit(refs, tc.prefix, tc.want)
			if tc.commit == "" {
				if err == nil {
					t.Fatalf("selected %+v, want an error", sel)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if sel.Commit != tc.commit || sel.Version != tc.version {
				t.Fatalf("got %+v, want %s %s", sel, tc.commit, tc.version)
			}
		})
	}
}

func TestSelectGitNamesTheVersionsWhenNothingFits(t *testing.T) {
	_, err := source.SelectGit(refs, "", "^9")
	if err == nil || !strings.Contains(err.Error(), "1.0.0, 1.2.0, 1.3.0+arm, 2.0.0") {
		t.Fatalf("err = %v", err)
	}
}
