// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package format_test

import (
	"errors"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/blairham/stack-fragments/format"
)

const header = "apiVersion: stack-fragments/v1alpha1\nkind: Fragment\nname: db\n"

func decode(t *testing.T, body string) (*format.Fragment, error) {
	t.Helper()
	return format.Decode("db.yaml", []byte(header+body), format.Limits{})
}

func mustDecode(t *testing.T, body string) *format.Fragment {
	t.Helper()
	f, err := decode(t, body)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	return f
}

// with parses a YAML mapping into with: values.
func with(t *testing.T, src string) map[string]*yaml.Node {
	t.Helper()
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(src), &doc); err != nil {
		t.Fatal(err)
	}
	out := map[string]*yaml.Node{}
	if len(doc.Content) == 0 {
		return out
	}
	m := doc.Content[0]
	for i := 0; i+1 < len(m.Content); i += 2 {
		out[m.Content[i].Value] = m.Content[i+1]
	}
	return out
}

func TestDecodeHeader(t *testing.T) {
	tests := []struct {
		name, doc, want string
	}{
		{"missing apiVersion", "kind: Fragment\nname: db\nstack: {}\n", "apiVersion: is missing"},
		{
			"wrong apiVersion",
			"apiVersion: stack-fragments/v2\nkind: Fragment\nname: db\nstack: {}\n",
			"this reader understands",
		},
		{"missing kind", "apiVersion: stack-fragments/v1alpha1\nname: db\nstack: {}\n", "kind: is missing"},
		{"wrong kind", "apiVersion: stack-fragments/v1alpha1\nkind: Stack\nname: db\nstack: {}\n", `kind: is "Stack"`},
		{"not a mapping", "- a\n", "not a mapping"},
		{"empty", "", "not a mapping"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := format.Decode("f.yaml", []byte(tc.doc), format.Limits{})
			if !errors.Is(err, format.ErrNotFragment) {
				t.Fatalf("err = %v, want ErrNotFragment", err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestDecodeInputs(t *testing.T) {
	tests := []struct {
		name, body, want string
	}{
		{
			"both required and default",
			"inputs:\n  port: {type: int, required: true, default: 1}\nstack: {}\n",
			"both required and has a default",
		},
		{"unknown type", "inputs:\n  port: {type: number}\nstack: {}\n", `"number" is not an input type`},
		{"missing type", "inputs:\n  port: {default: 1}\nstack: {}\n", "type: is required"},
		{"default wrong shape", "inputs:\n  port: {type: int, default: [1]}\nstack: {}\n", "must be an int, not a list"},
		{"unknown key", "inputs:\n  port: {type: int, deflt: 1}\nstack: {}\n", "inputs.port.deflt: is not a known key"},
		{"unknown top key", "flavor: x\nstack: {}\n", "flavor: is not a known key"},
		{"no stack", "inputs: {}\n", "stack: is required"},
		{"bad name", "stack: {}\n", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.want == "" {
				_, err := format.Decode(
					"f",
					[]byte("apiVersion: stack-fragments/v1alpha1\nkind: Fragment\nname: Bad_Name\n"+tc.body),
					format.Limits{},
				)
				if err == nil || !strings.Contains(err.Error(), "not a valid name") {
					t.Fatalf("err = %v", err)
				}
				return
			}
			_, err := decode(t, tc.body)
			if !errors.Is(err, format.ErrInvalid) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

const bindBody = `inputs:
  name: {type: string, required: true}
  port: {type: int, default: 5432}
  debug: {type: bool, default: false}
  tags: {type: list, default: []}
  labels: {type: map, default: {}}
stack:
  services:
    db:
      image: example.dev/db
`

func TestBindStrict(t *testing.T) {
	f := mustDecode(t, bindBody)
	tests := []struct {
		name, with, want string
	}{
		{"undeclared key", "{name: x, prot: 1}", "with.prot: is not an input of db"},
		{"missing required", "{port: 1}", "with.name: is required by db"},
		{"list to string", "{name: [a, b]}", "must be a string, not a list"},
		{"string to int", "{name: x, port: abc}", "must be an int, not a string"},
		{"quoted junk to int", `{name: x, port: "abc"}`, `must be an int, not "abc"`},
		{"map to list", "{name: x, tags: {a: b}}", "must be a list, not a map"},
		{"unquoted string to bool", "{name: x, debug: yes}", "must be true or false, not a string"},
		{"null to int", "{name: x, port: null}", "needs a value"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := f.Bind("use[0]", with(t, tc.with))
			if !errors.Is(err, format.ErrBinding) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestBindCoercionUndoesQuotingOnly(t *testing.T) {
	f := mustDecode(t, bindBody)
	vals, err := f.Bind("u", with(t, `{name: 8080, port: "8080", debug: "true"}`))
	if err != nil {
		t.Fatal(err)
	}
	if vals["port"] != 8080 || vals["debug"] != true || vals["name"] != "8080" {
		t.Fatalf("vals = %#v", vals)
	}
	vals, err = f.Bind("u", with(t, `{name: x}`))
	if err != nil {
		t.Fatal(err)
	}
	if vals["port"] != 5432 || vals["debug"] != false {
		t.Fatalf("defaults = %#v", vals)
	}
}

func TestTokens(t *testing.T) {
	f := mustDecode(t, `inputs:
  port: {type: int, default: 5432}
  tags: {type: list, default: [a, b]}
  host: {type: string, default: db}
stack:
  services:
    db:
      image: example.dev/db
      command: ["--port", "${input:port}"]
      environment:
        URL: "postgres://${input:host}:${input:port}/x"
        TAGS: "${input:tags}x"
        HOME_DIR: "${HOME}"
        SECRET: "${secret:pw}"
      ports:
        - container: ${input:port}
`)
	vals, err := f.Bind("u", nil)
	if err != nil {
		t.Fatal(err)
	}
	r, err := f.Render("u", vals)
	if err != nil {
		t.Fatal(err)
	}
	out, err := format.Marshal("u", r.Stack, format.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	got := string(out)
	for _, want := range []string{
		"apiVersion: v1alpha1",
		"container: 5432\n", // a whole token keeps its type
		`URL: postgres://db:5432/x`,
		"TAGS: a,bx", // a list inside text is joined
		`HOME_DIR: ${HOME}`,
		`SECRET: ${secret:pw}`,
		"- --port\n      - 5432\n", // a whole token keeps int, even in a list
	} {
		if !strings.Contains(got, want) {
			t.Errorf("rendered output lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "kind: Fragment") || strings.Contains(got, "stack-fragments/") {
		t.Errorf("rendered output carries the fragment header:\n%s", got)
	}
}

func TestTokenRefusals(t *testing.T) {
	tests := []struct {
		name, body, want string
	}{
		{
			"map key",
			"inputs: {k: {type: string, default: a}}\nstack:\n  services:\n    \"${input:k}\": {image: x}\n",
			"a map key may not hold a token",
		},
		{
			"unterminated",
			"inputs: {k: {type: string, default: a}}\nstack:\n  services:\n    db: {image: \"${input:k\"}\n",
			"unterminated token",
		},
		{"undeclared", "stack:\n  services:\n    db: {image: \"${input:nope}\"}\n", "names no declared input"},
		{
			"undeclared in requires",
			"requires:\n  - source: acme/x\n    with: {a: \"${input:nope}\"}\nstack: {}\n",
			"requires[0].with.a",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := decode(t, tc.body)
			if !errors.Is(err, format.ErrInvalid) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestMapInsideTextIsRefusedAtRender(t *testing.T) {
	f := mustDecode(
		t,
		"inputs: {m: {type: map, default: {a: b}}}\nstack:\n  services:\n    db:\n      image: \"x-${input:m}\"\n",
	)
	vals, err := f.Bind("u", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Render("u", vals); err == nil || !strings.Contains(err.Error(), "is a map") {
		t.Fatalf("err = %v", err)
	}
}

func TestPlacementRefused(t *testing.T) {
	_, err := decode(t, `stack:
  name: mine
  kubernetes: {namespace: x}
  services:
    web:
      image: x
      ports:
        - {container: 80, host: 8080}
      kubernetes:
        nodeSelector: {disk: ssd}
      compose:
        platform: linux/arm64
`)
	if !errors.Is(err, format.ErrPlacement) {
		t.Fatalf("err = %v, want ErrPlacement", err)
	}
	var fe *format.Error
	if !errors.As(err, &fe) {
		t.Fatal(err)
	}
	paths := make([]string, 0, len(fe.Problems))
	for _, p := range fe.Problems {
		paths = append(paths, p.Path)
	}
	want := []string{
		"stack.kubernetes",
		"stack.name",
		"stack.services.web.compose.platform",
		"stack.services.web.kubernetes.nodeSelector",
		"stack.services.web.ports[0].host",
	}
	if strings.Join(paths, ",") != strings.Join(want, ",") {
		t.Fatalf("paths = %v, want %v (sorted)", paths, want)
	}
}

func TestAnchorsAndMergeKeysWork(t *testing.T) {
	f := mustDecode(t, `stack:
  services:
    a: &base
      image: example.dev/a
      environment: {X: "1", Y: "2"}
    b:
      <<: *base
      environment: {X: "3"}
`)
	vals, _ := f.Bind("u", nil)
	r, err := f.Render("u", vals)
	if err != nil {
		t.Fatal(err)
	}
	out, err := format.Marshal("u", r.Stack, format.Limits{})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if strings.Contains(string(out), "&") || strings.Contains(string(out), "<<") {
		t.Fatalf("aliases survived:\n%s", out)
	}
	if !strings.Contains(string(out), "b:\n    environment:\n      X: \"3\"\n    image: example.dev/a") {
		t.Fatalf("merge did not apply as written-key-wins:\n%s", out)
	}
}

func TestAliasBombRefused(t *testing.T) {
	var b strings.Builder
	b.WriteString(header + "stack:\n  services: {}\n  x0: &a0 [x, x, x, x, x, x, x, x, x, x]\n")
	for i := 1; i < 9; i++ {
		b.WriteString("  x")
		b.WriteString(string(rune('0' + i)))
		b.WriteString(": &a")
		b.WriteString(string(rune('0' + i)))
		b.WriteString(" [")
		for j := range 10 {
			if j > 0 {
				b.WriteString(", ")
			}
			b.WriteString("*a")
			b.WriteString(string(rune('0' + i - 1)))
		}
		b.WriteString("]\n")
	}
	_, err := format.Decode("bomb", []byte(b.String()), format.Limits{})
	var le *format.LimitError
	if !errors.As(err, &le) || le.Limit != format.LimitNodes {
		t.Fatalf("err = %v, want a %s LimitError", err, format.LimitNodes)
	}
	if !strings.Contains(err.Error(), "max-nodes limit of 10000") {
		t.Fatalf("err = %v does not name the limit", err)
	}
}

func TestRenderedSizeLimit(t *testing.T) {
	f := mustDecode(t, "inputs: {v: {type: string, default: x}}\nstack:\n  services:\n    db: {image: \"${input:v}\"}\n")
	vals, err := f.Bind("u", with(t, "{v: "+strings.Repeat("a", 4096)+"}"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := f.Render("u", vals)
	if err != nil {
		t.Fatal(err)
	}
	_, err = format.Marshal("u", r.Stack, format.Limits{MaxRenderedBytes: 1024})
	var le *format.LimitError
	if !errors.As(err, &le) || le.Limit != format.LimitRenderedBytes {
		t.Fatalf("err = %v, want a %s LimitError", err, format.LimitRenderedBytes)
	}
}

func TestDocumentSizeLimit(t *testing.T) {
	_, err := format.Decode("big", []byte(header+"stack: {}\n"), format.Limits{MaxDocumentBytes: 10})
	var le *format.LimitError
	if !errors.As(err, &le) || le.Limit != format.LimitDocumentBytes {
		t.Fatalf("err = %v", err)
	}
}

func TestMarshalRefusesInvalidOverlay(t *testing.T) {
	f := mustDecode(t, "stack:\n  services:\n    db: {imag: x}\n")
	r, err := f.Render("u", format.Values{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := format.Marshal(
		"u",
		r.Stack,
		format.Limits{},
	); err == nil ||
		!strings.Contains(err.Error(), "not a valid stack overlay") {
		t.Fatalf("err = %v", err)
	}
}

func TestRequirementsPassTokensDown(t *testing.T) {
	f := mustDecode(t, `inputs:
  tick: {type: int, default: 3}
requires:
  - source: acme/zk
    version: ^1
    with: {tick: "${input:tick}", label: "zk-${input:tick}"}
  - source: acme/peer
    order: false
stack: {services: {db: {image: x}}}
`)
	if !f.Requires[0].Order || f.Requires[1].Order {
		t.Fatalf("order = %v %v, want default true and explicit false", f.Requires[0].Order, f.Requires[1].Order)
	}
	vals, err := f.Bind("u", with(t, "{tick: 7}"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := f.Render("u", vals)
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Requires[0].With["tick"]; got.Value != "7" || got.Tag != "!!int" {
		t.Fatalf("tick = %+v, want int 7", got)
	}
	if got := r.Requires[0].With["label"].Value; got != "zk-7" {
		t.Fatalf("label = %q", got)
	}
}

func TestServices(t *testing.T) {
	f := mustDecode(t, "stack: {services: {web: {image: x}, api: {image: y}}}\n")
	if got := strings.Join(format.Services(f.Stack), ","); got != "api,web" {
		t.Fatalf("Services = %s", got)
	}
}

func TestPlacementKeysListed(t *testing.T) {
	keys := format.PlacementKeys()
	if len(keys) == 0 || keys[0] > keys[len(keys)-1] {
		t.Fatalf("PlacementKeys = %v", keys)
	}
}

func TestLocate(t *testing.T) {
	doc := []byte("apiVersion: stack-fragments/v1alpha1\nkind: Fragment\nname: db\ninputs:\n  port:\n    type: number\n" +
		"stack:\n  services:\n    db:\n      ports:\n        - {host: 5432}\n        - 80\n")
	for _, c := range []struct {
		path      string
		line, col int
		ok        bool
	}{
		{"inputs.port.type", 6, 5, true},
		{"stack.services.db.ports[1]", 12, 11, true},
		{"stack.services.db.ports[0].host", 11, 12, true},
		{"inputs.port.missing", 5, 3, false},
		{"", 1, 1, true},
		{"nowhere", 1, 1, false},
	} {
		line, col, ok := format.Locate(doc, c.path)
		if line != c.line || col != c.col || ok != c.ok {
			t.Errorf("%q: %d:%d %v, want %d:%d %v", c.path, line, col, ok, c.line, c.col, c.ok)
		}
	}
}
