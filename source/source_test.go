// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package source_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/blairham/stack-fragments/format"
	"github.com/blairham/stack-fragments/source"
)

var regs = map[string]format.Registry{
	"acme": {Template: "https://git.example.dev/acme/fragments.git//{name}/fragment.yaml"},
	"corp": {Template: "oci://registry.example.dev/corp/{name}"},
	"flat": {Template: "https://git.example.dev/flat/{name}.git//stack-fragment.yaml"},
}

func TestParse(t *testing.T) {
	tests := []struct {
		name, src, path string
		kind            source.Kind
		canonical       string
		file            string
		prefix          string
	}{
		{
			"short via registry",
			"acme/kafka",
			"",
			source.Git,
			"git+https://git.example.dev/acme/fragments.git//kafka/fragment.yaml",
			"kafka/fragment.yaml",
			"kafka/",
		},
		{"short via oci registry", "corp/db", "", source.OCI, "oci://registry.example.dev/corp/db", "", ""},
		{
			"short with another file name",
			"flat/web",
			"",
			source.Git,
			"git+https://git.example.dev/flat/web.git//stack-fragment.yaml",
			"stack-fragment.yaml",
			"",
		},
		{"short default host", "someone/redis", "", source.Git, "git+https://github.com/someone/redis", "fragment.yaml", ""},
		{
			"git url",
			"https://Git.Example.dev/a/b.git",
			"",
			source.Git,
			"git+https://git.example.dev/a/b.git",
			"fragment.yaml",
			"",
		},
		{
			"git url with path",
			"https://git.example.dev/a/b.git",
			"db",
			source.Git,
			"git+https://git.example.dev/a/b.git//db/fragment.yaml",
			"db/fragment.yaml",
			"db/",
		},
		{
			"git+ prefix",
			"git+ssh://git@git.example.dev/a/b",
			"",
			source.Git,
			"git+ssh://git@git.example.dev/a/b",
			"fragment.yaml",
			"",
		},
		{"scp form", "git@git.example.dev:a/b.git", "", source.Git, "git+git@git.example.dev:a/b.git", "fragment.yaml", ""},
		{"oci", "oci://Registry.example.dev/acme/db", "", source.OCI, "oci://registry.example.dev/acme/db", "", ""},
		{"local", "./fragments/db", "", source.Local, "", "fragments/db/fragment.yaml", ""},
		{"self", "self", "fragments/web", source.Self, "", "fragments/web/fragment.yaml", ""},
		{"self file", "self", "x/../fragments/web.yaml", source.Self, "", "fragments/web.yaml", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s, err := source.Parse(tc.src, tc.path, regs)
			if err != nil {
				t.Fatal(err)
			}
			if s.Kind != tc.kind || s.Canonical() != tc.canonical {
				t.Fatalf("got %s %q, want %s %q", s.Kind, s.Canonical(), tc.kind, tc.canonical)
			}
			if tc.file != "" && s.Path != tc.file {
				t.Fatalf("path = %q, want %q", s.Path, tc.file)
			}
			if s.Kind == source.Git && s.TagPrefix() != tc.prefix {
				t.Fatalf("tag prefix = %q, want %q", s.TagPrefix(), tc.prefix)
			}
		})
	}
}

func TestParseRefusals(t *testing.T) {
	tests := []struct{ name, src, path, want string }{
		{"oci tag", "oci://registry.example.dev/acme/db:1.0", "", "a tag belongs in version:"},
		{"oci digest", "oci://registry.example.dev/acme/db@sha256:abc", "", "a digest belongs in the lock"},
		{"oci no repo", "oci://registry.example.dev", "", "oci://<registry>/<repository>"},
		{"oci path", "oci://registry.example.dev/a/b", "x", "takes no path"},
		{"self escapes", "self", "../other/fragment.yaml", "escapes the repository"},
		{"self absolute", "self", "/etc/fragment.yaml", "relative to the repository"},
		{"self no path", "self", "", "self needs a path"},
		{"git path escapes", "https://git.example.dev/a/b.git", "../../x", "escapes the repository"},
		{"option injection", "--upload-pack=x", "", "may not start with -"},
		{"password", "https://u:p@git.example.dev/a/b", "", "may not carry a password"},
		{"bad scheme", "ftp://git.example.dev/a/b", "", "not a git URL"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := source.Parse(tc.src, tc.path, regs)
			if !errors.Is(err, source.ErrInvalid) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}
