// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"runtime/debug"
	"testing"
)

func TestBuildVersion(t *testing.T) {
	info := func(v string, ok bool) func() (*debug.BuildInfo, bool) {
		return func() (*debug.BuildInfo, bool) {
			return &debug.BuildInfo{Main: debug.Module{Version: v}}, ok
		}
	}
	for _, c := range []struct {
		name, set string
		read      func() (*debug.BuildInfo, bool)
		want      string
	}{
		{"go install at a tag", "dev", info("v0.1.0", true), "0.1.0"},
		{"a pseudo-version", "dev", info("v0.1.1-0.20261228170000-abcdef123456", true), "0.1.1-0.20261228170000-abcdef123456"},
		{"a local build", "dev", info("(devel)", true), "dev"},
		{"no module version", "dev", info("", true), "dev"},
		{"no build info", "dev", info("v0.1.0", false), "dev"},
		{"set with ldflags", "0.2.0", info("v0.1.0", true), "0.2.0"},
	} {
		if got := buildVersion(c.set, c.read); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
