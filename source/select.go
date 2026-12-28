// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package source

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/blairham/stack-fragments/version"
)

// Ref is one ref a git repository advertises.
type Ref struct {
	// Name is the full ref name: refs/tags/v1.2.3 or refs/heads/main.
	Name string
	// Commit is the commit it points at, peeled for an annotated tag.
	Commit string
}

// Selection is the commit a version selected.
type Selection struct {
	// Commit is the full commit hash.
	Commit string
	// Version is the version it was selected as, empty for a literal
	// branch or commit.
	Version string
	// Ref is the ref it came from, empty for a literal commit.
	Ref string
}

var commitRE = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// IsCommit reports whether s is a full commit hash.
func IsCommit(s string) bool { return commitRE.MatchString(s) }

const (
	tagsPrefix  = "refs/tags/"
	headsPrefix = "refs/heads/"
)

// SelectGit picks the commit want selects among refs, for a fragment whose
// version tags carry prefix (see [Spec.TagPrefix]). A literal ref wins before
// anything is read as a range: a full commit hash, then a tag named want or
// <prefix>want, then a branch named want. Otherwise want is a constraint over
// the tags <prefix>v<version>, and the highest allowed version wins.
func SelectGit(refs []Ref, prefix, want string) (Selection, error) {
	if IsCommit(want) {
		return Selection{Commit: want}, nil
	}
	byName := map[string]string{}
	for _, r := range refs {
		byName[r.Name] = r.Commit
	}
	if want != "" {
		for _, name := range []string{tagsPrefix + prefix + want, tagsPrefix + want} {
			if c, ok := byName[name]; ok {
				return Selection{Commit: c, Ref: name, Version: tagVersion(name, prefix)}, nil
			}
		}
		if c, ok := byName[headsPrefix+want]; ok {
			return Selection{Commit: c, Ref: headsPrefix + want}, nil
		}
	}
	c, err := version.ParseConstraint(want)
	if err != nil {
		return Selection{}, fmt.Errorf("%q is neither a ref in the repository nor a version constraint: %w", want, err)
	}
	var best version.Version
	var bestRef string
	for _, r := range refs {
		v, ok := parseTag(r.Name, prefix)
		if !ok || !c.Allows(v) {
			continue
		}
		if bestRef == "" || version.Compare(v, best) > 0 {
			best, bestRef = v, r.Name
		}
	}
	if bestRef == "" {
		return Selection{}, fmt.Errorf("no tag %sv<version> allows %q (versions: %s)", prefix, want, available(refs, prefix))
	}
	return Selection{Commit: byName[bestRef], Ref: bestRef, Version: best.String()}, nil
}

func parseTag(name, prefix string) (version.Version, bool) {
	t, ok := strings.CutPrefix(name, tagsPrefix+prefix)
	if !ok || !strings.HasPrefix(t, "v") {
		return version.Version{}, false
	}
	v, err := version.Parse(t)
	return v, err == nil
}

func tagVersion(name, prefix string) string {
	if v, ok := parseTag(name, prefix); ok {
		return v.String()
	}
	return ""
}

func available(refs []Ref, prefix string) string {
	var vs []string
	for _, r := range refs {
		if v, ok := parseTag(r.Name, prefix); ok {
			vs = append(vs, v.String())
		}
	}
	if len(vs) == 0 {
		return "none"
	}
	slices.Sort(vs)
	return strings.Join(vs, ", ")
}
