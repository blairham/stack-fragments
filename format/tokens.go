// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package format

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// tokenOpen starts a token. Other ${...} forms are not tokens and are left
// alone: they belong to whatever reads the rendered stack.
const tokenOpen = "${input:"

// segment is one piece of a scalar: literal text, or a token's input name.
type segment struct {
	text  string
	input string
}

var errUnterminated = errors.New("unterminated token")

// split cuts s into literal text and tokens.
func split(s string) ([]segment, error) {
	var segs []segment
	for {
		i := strings.Index(s, tokenOpen)
		if i < 0 {
			if s != "" {
				segs = append(segs, segment{text: s})
			}
			return segs, nil
		}
		if i > 0 {
			segs = append(segs, segment{text: s[:i]})
		}
		rest := s[i+len(tokenOpen):]
		j := strings.IndexByte(rest, '}')
		if j < 0 {
			return nil, fmt.Errorf("%w %q: a token ends with }", errUnterminated, s[i:])
		}
		segs = append(segs, segment{input: rest[:j]})
		s = rest[j+1:]
	}
}

// hasToken reports whether s holds anything that starts a token.
func hasToken(s string) bool { return strings.Contains(s, tokenOpen) }

// checkTokens finds every token problem in f before anything is rendered:
// an unterminated token, a token naming an input f does not declare, and a
// token in a map key.
func checkTokens(f *Fragment, p *problems) {
	check := func(n *yaml.Node, path string) {
		walk(n, path, func(n *yaml.Node, path string, key bool) { checkScalar(f, n, path, key, p) })
	}
	if f.Stack != nil {
		check(f.Stack, "stack")
	}
	for i, r := range f.Requires {
		for _, k := range sortedKeys(r.With) {
			check(r.With[k], indexPath("requires", i)+".with."+k)
		}
	}
}

// checkScalar finds the token problems in one scalar.
func checkScalar(f *Fragment, n *yaml.Node, path string, key bool, p *problems) {
	if !hasToken(n.Value) {
		return
	}
	if key {
		p.add(path, "a map key may not hold a token")
		return
	}
	segs, err := split(n.Value)
	if err != nil {
		p.add(path, "%v", err)
		return
	}
	for _, s := range segs {
		if _, ok := f.Inputs[s.input]; s.text == "" && !ok {
			p.add(path, "token ${input:%s} names no declared input (inputs: %v)", s.input, f.InputNames())
		}
	}
}

// walk calls fn for every scalar under n, saying whether it is a map key.
func walk(n *yaml.Node, path string, fn func(n *yaml.Node, path string, key bool)) {
	switch n.Kind {
	case yaml.ScalarNode:
		fn(n, path, false)
	case yaml.SequenceNode:
		for i, c := range n.Content {
			walk(c, indexPath(path, i), fn)
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			kp := joinPath(path, n.Content[i].Value)
			fn(n.Content[i], kp, true)
			walk(n.Content[i+1], kp, fn)
		}
	}
}

// substitute returns a copy of n with every token replaced by its value. A
// scalar that is exactly one token takes the input's value and type; a token
// embedded in text becomes text, with a list joined by commas.
func substitute(n *yaml.Node, vals Values, path string) (*yaml.Node, error) {
	switch n.Kind {
	case yaml.ScalarNode:
		return substituteScalar(n, vals, path)
	case yaml.SequenceNode, yaml.MappingNode:
		out := shallow(n)
		for i, c := range n.Content {
			cp := path
			if n.Kind == yaml.SequenceNode {
				cp = indexPath(path, i)
			} else if i%2 == 1 {
				cp = joinPath(path, n.Content[i-1].Value)
			}
			if n.Kind == yaml.MappingNode && i%2 == 0 {
				// Keys never hold tokens: Decode refused them.
				out.Content = append(out.Content, shallow(c))
				continue
			}
			s, err := substitute(c, vals, cp)
			if err != nil {
				return nil, err
			}
			out.Content = append(out.Content, s)
		}
		return out, nil
	default:
		return shallow(n), nil
	}
}

func substituteScalar(n *yaml.Node, vals Values, path string) (*yaml.Node, error) {
	if !hasToken(n.Value) {
		return shallow(n), nil
	}
	segs, err := split(n.Value)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(segs) == 1 && segs[0].text == "" {
		v, ok := vals[segs[0].input]
		if !ok {
			return nil, fmt.Errorf("%s: no value for input %s", path, segs[0].input)
		}
		var out yaml.Node
		if err := out.Encode(v); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		return &out, nil
	}
	var b strings.Builder
	for _, s := range segs {
		if s.text != "" {
			b.WriteString(s.text)
			continue
		}
		v, ok := vals[s.input]
		if !ok {
			return nil, fmt.Errorf("%s: no value for input %s", path, s.input)
		}
		t, err := text(v)
		if err != nil {
			return nil, fmt.Errorf("%s: input %s %w", path, s.input, err)
		}
		b.WriteString(t)
	}
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: tagStr, Value: b.String()}, nil
}

// text is v as it reads inside a string.
func text(v any) (string, error) {
	switch t := v.(type) {
	case string:
		return t, nil
	case int:
		return strconv.Itoa(t), nil
	case bool:
		return strconv.FormatBool(t), nil
	case []any:
		parts := make([]string, 0, len(t))
		for _, e := range t {
			switch e.(type) {
			case []any, map[string]any:
				return "", errors.New("is a list holding a list or map, which cannot be joined into text")
			}
			parts = append(parts, fmt.Sprint(e))
		}
		return strings.Join(parts, ","), nil
	case map[string]any:
		return "", errors.New("is a map, which cannot be used inside text")
	default:
		return fmt.Sprint(t), nil
	}
}

// Tokens returns the inputs a fragment's tokens name, sorted, each once.
func (f *Fragment) Tokens() []string {
	seen := map[string]bool{}
	collect := func(n *yaml.Node) {
		walk(n, "", func(n *yaml.Node, _ string, key bool) {
			if key {
				return
			}
			segs, err := split(n.Value)
			if err != nil {
				return
			}
			for _, s := range segs {
				if s.text == "" {
					seen[s.input] = true
				}
			}
		})
	}
	if f.Stack != nil {
		collect(f.Stack)
	}
	for _, r := range f.Requires {
		for _, n := range r.With {
			collect(n)
		}
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
