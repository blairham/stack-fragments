// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package format_test

import (
	"strings"
	"testing"

	"github.com/blairham/stack-spec/stack"

	"github.com/blairham/stack-fragments/format"
)

const consumerFile = `apiVersion: v1alpha1
name: shop
registries:
  acme: "https://git.example.dev/acme/fragments.git//{name}/fragment.yaml"
  corp:
    template: oci://registry.example.dev/corp/{name}
    identity: ^https://example\.dev/
    issuer: https://issuer.example.dev
use:
  - source: acme/kafka
    version: ^1.2+arm
    with: {heap: 1g}
  - source: self
    path: fragments/web
services:
  web:
    image: example.dev/web
    imag: typo
`

func TestSplitKeepsLines(t *testing.T) {
	c, rest, err := format.Split("stack.yaml", []byte(consumerFile), format.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Use) != 2 || c.Use[0].Source != "acme/kafka" || c.Use[0].Version != "^1.2+arm" ||
		c.Use[1].Path != "fragments/web" {
		t.Fatalf("Use = %+v", c.Use)
	}
	if c.Use[0].With["heap"].Value != "1g" {
		t.Fatalf("with = %+v", c.Use[0].With)
	}
	if c.Registries["corp"].Issuer != "https://issuer.example.dev" ||
		!strings.Contains(c.Registries["acme"].Template, "{name}") {
		t.Fatalf("Registries = %+v", c.Registries)
	}
	if strings.Count(string(rest), "\n") != strings.Count(consumerFile, "\n") {
		t.Fatalf("line count changed:\n%s", rest)
	}
	// stack-spec reads the rest, and its error still points at the typo's
	// line in the original file, 18.
	_, err = stack.Decode("stack.yaml", rest)
	if err == nil || !strings.Contains(err.Error(), "stack.yaml:18:5") {
		t.Fatalf("stack.Decode err = %v, want one at stack.yaml:18:5", err)
	}
}

func TestSplitWithoutUsesIsUnchanged(t *testing.T) {
	in := "apiVersion: v1alpha1\nservices: {web: {image: x}}\n"
	c, rest, err := format.Split("s", []byte(in), format.Limits{})
	if err != nil || len(c.Use) != 0 || string(rest) != in {
		t.Fatalf("c=%+v rest=%q err=%v", c, rest, err)
	}
}

func TestSplitRefusals(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"template without name", "registries: {acme: https://x.example.dev/a}\n", "exactly once, not 0"},
		{"template twice", "registries: {acme: \"{name}/{name}\"}\n", "not 2"},
		{
			"identity without issuer",
			"registries: {acme: {template: \"oci://r.example.dev/a/{name}\", identity: x}}\n",
			"identity and issuer are given together",
		},
		{"use not a list", "use: {source: x}\n", "use: must be a list"},
		{"use without source", "use:\n  - version: 1\n", "use[0].source: is required"},
		{"unknown use key", "use:\n  - source: x\n    order: false\n", "use[0].order: is not a known key"},
		{"flow root", "{use: [{source: x}]}\n", "block-style"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := format.Split("s", []byte(tc.in), format.Limits{})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}
