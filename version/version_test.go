// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package version_test

import (
	"testing"

	"github.com/blairham/stack-fragments/version"
)

func mustParse(t *testing.T, s string) version.Version {
	t.Helper()
	v, err := version.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestParse(t *testing.T) {
	v := mustParse(t, "v1.2.3-rc.1+arm")
	if v.Major != 1 || v.Minor != 2 || v.Patch != 3 || v.Pre != "rc.1" || v.Suffix != "+arm" ||
		v.String() != "1.2.3-rc.1+arm" {
		t.Fatalf("v = %+v (%s)", v, v)
	}
	for _, bad := range []string{"1.2", "01.2.3", "1.2.3.4", "main", "", "1.2.3+"} {
		if _, err := version.Parse(bad); err == nil {
			t.Errorf("Parse(%q) succeeded", bad)
		}
	}
}

func TestCompare(t *testing.T) {
	order := []string{
		"1.0.0-alpha",
		"1.0.0-alpha.1",
		"1.0.0-alpha.beta",
		"1.0.0-beta",
		"1.0.0-beta.2",
		"1.0.0-beta.11",
		"1.0.0-rc.1",
		"1.0.0",
		"1.0.1",
		"1.1.0",
		"2.0.0",
	}
	for i := 1; i < len(order); i++ {
		if version.Compare(mustParse(t, order[i-1]), mustParse(t, order[i])) >= 0 {
			t.Errorf("%s is not below %s", order[i-1], order[i])
		}
	}
	if version.Compare(mustParse(t, "1.0.0+a"), mustParse(t, "1.0.0+b")) != 0 {
		t.Error("the suffix took part in precedence")
	}
}

func TestConstraints(t *testing.T) {
	tests := []struct {
		c   string
		yes []string
		no  []string
	}{
		{"^1.2", []string{"1.2.0", "1.9.9"}, []string{"1.1.9", "2.0.0", "1.3.0-rc.1"}},
		{"^0.3", []string{"0.3.0", "0.3.9"}, []string{"0.4.0", "0.2.9"}},
		{"^0.0.3", []string{"0.0.3"}, []string{"0.0.4"}},
		{"~1.2", []string{"1.2.0", "1.2.9"}, []string{"1.3.0"}},
		{"1.2.3", []string{"1.2.3"}, []string{"1.2.4"}},
		{"1.2", []string{"1.2.0", "1.2.7"}, []string{"1.3.0"}},
		{">=1.0 <2.0", []string{"1.0.0", "1.99.0"}, []string{"2.0.0", "0.9.0"}},
		{"", []string{"0.0.1", "9.0.0"}, []string{"1.0.0+arm", "1.0.0-rc.1"}},
		{"^1.2+arm", []string{"1.2.0+arm", "1.5.0+arm"}, []string{"1.2.0", "1.2.0+amd"}},
		{"^1.2 +arm", []string{"1.3.0+arm"}, []string{"1.3.0"}},
		{"1.0.0-rc.1", []string{"1.0.0-rc.1"}, []string{"1.0.0"}},
	}
	for _, tc := range tests {
		c, err := version.ParseConstraint(tc.c)
		if err != nil {
			t.Fatalf("%q: %v", tc.c, err)
		}
		for _, y := range tc.yes {
			if !c.Allows(mustParse(t, y)) {
				t.Errorf("%q does not allow %s", tc.c, y)
			}
		}
		for _, n := range tc.no {
			if c.Allows(mustParse(t, n)) {
				t.Errorf("%q allows %s", tc.c, n)
			}
		}
	}
}

func TestSuffixSpellingsSelectTheSame(t *testing.T) {
	for _, s := range []string{"^1+arm", "^1 +arm"} {
		c, err := version.ParseConstraint(s)
		if err != nil || c.Suffix != "+arm" {
			t.Fatalf("%q: suffix %q, err %v", s, c.Suffix, err)
		}
	}
	if version.NormalizeSuffix("arm") != version.NormalizeSuffix("+arm") {
		t.Fatal("arm and +arm normalize differently")
	}
}

func TestHighest(t *testing.T) {
	c, _ := version.ParseConstraint("^1")
	vs := []version.Version{mustParse(t, "1.0.0"), mustParse(t, "1.4.0"), mustParse(t, "2.0.0"), mustParse(t, "1.4.0+arm")}
	h, ok := c.Highest(vs)
	if !ok || h.String() != "1.4.0" {
		t.Fatalf("Highest = %s %v", h, ok)
	}
}

func TestBadConstraints(t *testing.T) {
	for _, bad := range []string{"^main", "1.2.3.4", ">=x"} {
		if _, err := version.ParseConstraint(bad); err == nil {
			t.Errorf("ParseConstraint(%q) succeeded", bad)
		}
	}
}
