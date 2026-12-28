// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package version is fragment versions: semantic versions with an optional
// suffix (semver build metadata), and the constraints a use: or a
// requirement selects them with.
//
// The suffix has one canonical spelling, with the leading +, so x and +x
// select the same versions and share one lock key. A version with a suffix
// is a variant (1.2.3+arm), selected only by a constraint naming that
// suffix; a constraint with no suffix selects only versions with none.
package version

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// ErrInvalid reports a version or constraint that does not parse.
var ErrInvalid = errors.New("invalid version")

// Version is a semantic version.
type Version struct {
	// Pre is the pre-release, without the leading -.
	Pre string
	// Suffix is the build metadata, canonically with the leading +.
	Suffix string
	Major  int
	Minor  int
	Patch  int
}

var versionRE = regexp.MustCompile(
	`^v?(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-([0-9A-Za-z.-]+))?(?:\+([0-9A-Za-z.-]+))?$`,
)

// Parse reads a version, with or without a leading v.
func Parse(s string) (Version, error) {
	m := versionRE.FindStringSubmatch(s)
	if m == nil {
		return Version{}, fmt.Errorf("%w: %q is not a semantic version", ErrInvalid, s)
	}
	v := Version{Pre: m[4], Suffix: NormalizeSuffix(m[5])}
	var err error
	if v.Major, err = atoi(m[1]); err != nil {
		return Version{}, err
	}
	if v.Minor, err = atoi(m[2]); err != nil {
		return Version{}, err
	}
	if v.Patch, err = atoi(m[3]); err != nil {
		return Version{}, err
	}
	return v, nil
}

func atoi(s string) (int, error) {
	n, err := strconv.ParseInt(s, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("%w: %q is too large", ErrInvalid, s)
	}
	return int(n), nil
}

// String writes the version without a leading v.
func (v Version) String() string {
	s := fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
	if v.Pre != "" {
		s += "-" + v.Pre
	}
	return s + v.Suffix
}

// NormalizeSuffix returns a suffix's canonical spelling, with the leading +.
func NormalizeSuffix(s string) string {
	s = strings.TrimPrefix(s, "+")
	if s == "" {
		return ""
	}
	return "+" + s
}

// Compare orders versions by semver precedence; the suffix does not take
// part, as build metadata does not.
func Compare(a, b Version) int {
	for _, d := range [3]int{a.Major - b.Major, a.Minor - b.Minor, a.Patch - b.Patch} {
		if d != 0 {
			return sign(d)
		}
	}
	return comparePre(a.Pre, b.Pre)
}

func sign(d int) int {
	if d < 0 {
		return -1
	}
	return 1
}

// comparePre orders pre-releases: none sorts after any, and identifiers
// compare numerically when both are numbers.
func comparePre(a, b string) int {
	switch {
	case a == b:
		return 0
	case a == "":
		return 1
	case b == "":
		return -1
	}
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(as) && i < len(bs); i++ {
		if c := compareIdent(as[i], bs[i]); c != 0 {
			return c
		}
	}
	return sign(len(as) - len(bs))
}

func compareIdent(a, b string) int {
	an, aerr := strconv.Atoi(a)
	bn, berr := strconv.Atoi(b)
	switch {
	case aerr == nil && berr == nil:
		if an == bn {
			return 0
		}
		return sign(an - bn)
	case aerr == nil:
		return -1
	case berr == nil:
		return 1
	default:
		return strings.Compare(a, b)
	}
}

// Constraint selects versions: comparators all of which must hold, and the
// suffix a version must have.
type Constraint struct {
	// Suffix is the suffix a selected version has, canonically spelled.
	Suffix string
	raw    string
	cmps   []comparator
}

type comparator struct {
	op string
	v  Version
}

var opRE = regexp.MustCompile(`^(\^|~|>=|<=|>|<|=)?\s*(.+)$`)

// ParseConstraint reads a constraint: empty or * (any version), an exact
// version, ^1.2 (compatible: below the next major, or the next minor for
// 0.x), ~1.2 (below the next minor), or comparators (>=1.0 <2.0) that must
// all hold. A partial version (1, 1.2) fills with zeros. A trailing +suffix
// applies to the whole constraint.
func ParseConstraint(s string) (Constraint, error) {
	c := Constraint{raw: s}
	body := strings.TrimSpace(s)
	if i := strings.LastIndexByte(body, '+'); i >= 0 {
		c.Suffix = NormalizeSuffix(body[i+1:])
		body = strings.TrimSpace(body[:i])
	}
	if body == "" || body == "*" {
		return c, nil
	}
	for _, f := range strings.Fields(body) {
		cs, err := parseComparator(f)
		if err != nil {
			return Constraint{}, fmt.Errorf("%w: constraint %q: %w", ErrInvalid, s, err)
		}
		c.cmps = append(c.cmps, cs...)
	}
	return c, nil
}

func parseComparator(f string) ([]comparator, error) {
	m := opRE.FindStringSubmatch(f)
	if m == nil {
		return nil, fmt.Errorf("%q is not a comparator", f)
	}
	op, raw := m[1], m[2]
	v, parts, err := partial(raw)
	if err != nil {
		return nil, err
	}
	switch op {
	case "^":
		return []comparator{{">=", v}, {"<", caretCeiling(v, parts)}}, nil
	case "~":
		return []comparator{{">=", v}, {"<", tildeCeiling(v, parts)}}, nil
	case "", "=":
		if parts == 3 {
			return []comparator{{"=", v}}, nil
		}
		return []comparator{{">=", v}, {"<", tildeCeiling(v, parts)}}, nil
	default:
		return []comparator{{op, v}}, nil
	}
}

// partial reads 1, 1.2 or 1.2.3[-pre], returning how many parts were given.
func partial(s string) (Version, int, error) {
	if v, err := Parse(s); err == nil {
		return v, 3, nil
	}
	parts := strings.Split(strings.TrimPrefix(s, "v"), ".")
	if len(parts) > 2 {
		return Version{}, 0, fmt.Errorf("%q is not a version", s)
	}
	nums := make([]int, 2)
	for i, p := range parts {
		n, err := atoi(p)
		if err != nil || n < 0 || p == "" {
			return Version{}, 0, fmt.Errorf("%q is not a version", s)
		}
		nums[i] = n
	}
	return Version{Major: nums[0], Minor: nums[1]}, len(parts), nil
}

func caretCeiling(v Version, parts int) Version {
	switch {
	case v.Major > 0 || parts == 1:
		return Version{Major: v.Major + 1}
	case v.Minor > 0 || parts == 2:
		return Version{Minor: v.Minor + 1}
	default:
		return Version{Patch: v.Patch + 1}
	}
}

func tildeCeiling(v Version, parts int) Version {
	if parts == 1 {
		return Version{Major: v.Major + 1}
	}
	return Version{Major: v.Major, Minor: v.Minor + 1}
}

// Allows reports whether c selects v: v has c's suffix, and every
// comparator holds. A pre-release is selected only by a comparator that
// names a pre-release of the same major.minor.patch.
func (c Constraint) Allows(v Version) bool {
	if v.Suffix != c.Suffix {
		return false
	}
	if v.Pre != "" && !c.mentionsPre(v) {
		return false
	}
	for _, cmp := range c.cmps {
		if !cmp.holds(v) {
			return false
		}
	}
	return true
}

func (c Constraint) mentionsPre(v Version) bool {
	for _, cmp := range c.cmps {
		if cmp.v.Pre != "" && cmp.v.Major == v.Major && cmp.v.Minor == v.Minor && cmp.v.Patch == v.Patch {
			return true
		}
	}
	return false
}

func (cmp comparator) holds(v Version) bool {
	d := Compare(v, cmp.v)
	switch cmp.op {
	case "=":
		return d == 0
	case ">":
		return d > 0
	case ">=":
		return d >= 0
	case "<":
		return d < 0
	default: // "<="
		return d <= 0
	}
}

// String returns the constraint as written.
func (c Constraint) String() string { return c.raw }

// Highest returns the highest of vs that c allows.
func (c Constraint) Highest(vs []Version) (Version, bool) {
	var best Version
	found := false
	for _, v := range vs {
		if c.Allows(v) && (!found || Compare(v, best) > 0) {
			best, found = v, true
		}
	}
	return best, found
}

// Sort sorts vs by precedence, lowest first.
func Sort(vs []Version) { slices.SortFunc(vs, Compare) }
