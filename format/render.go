// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package format

import (
	"bytes"
	"fmt"
	"slices"

	"github.com/blairham/stack-spec/stack"
	"go.yaml.in/yaml/v3"
)

// Rendered is a fragment with its inputs substituted.
type Rendered struct {
	// Stack is the stack overlay with every token replaced: plain data,
	// ready for [Marshal].
	Stack *yaml.Node
	// Requires are the fragment's requirements, their with: values
	// substituted with this fragment's inputs.
	Requires []Requirement
}

// Render substitutes vals, as [Fragment.Bind] returned them, into f's stack
// and its requirements' with: values. name names the use in errors.
func (f *Fragment) Render(name string, vals Values) (*Rendered, error) {
	s, err := substitute(f.Stack, vals, "stack")
	if err != nil {
		return nil, &Error{Kind: ErrInvalid, Name: name, Problems: []Problem{{Message: err.Error()}}}
	}
	out := &Rendered{Stack: s, Requires: make([]Requirement, 0, len(f.Requires))}
	for i, r := range f.Requires {
		br := r
		br.With = make(map[string]*yaml.Node, len(r.With))
		for _, k := range sortedKeys(r.With) {
			v, err := substitute(r.With[k], vals, indexPath("requires", i)+".with."+k)
			if err != nil {
				return nil, &Error{Kind: ErrInvalid, Name: name, Problems: []Problem{{Message: err.Error()}}}
			}
			br.With[k] = v
		}
		out.Requires = append(out.Requires, br)
	}
	return out, nil
}

// Services returns the names of the services a stack overlay declares,
// sorted.
func Services(s *yaml.Node) []string {
	services := lookup(s, "services")
	if services == nil || services.Kind != yaml.MappingNode {
		return nil
	}
	names := make([]string, 0, len(services.Content)/2)
	for i := 0; i+1 < len(services.Content); i += 2 {
		names = append(names, services.Content[i].Value)
	}
	slices.Sort(names)
	return names
}

// plain clears every node's style, so the output's layout depends on the
// data alone, not on how the fragment's author wrote it. The encoder still
// quotes a string that would otherwise read as another type.
func plain(n *yaml.Node) {
	n.Style = 0
	n.HeadComment, n.LineComment, n.FootComment = "", "", ""
	for _, c := range n.Content {
		plain(c)
	}
}

// Marshal writes a rendered stack overlay as a stack-spec stack document,
// within l. The document says only apiVersion (stack.APIVersion) and the
// overlay's keys: it carries no fragment header, so a merged result is never
// mistaken for a fragment. The result is decoded by stack-spec before it is
// returned, so a fragment whose body is not a valid stack overlay is refused
// here, naming the use.
func Marshal(name string, s *yaml.Node, l Limits) ([]byte, error) {
	l = l.withDefaults()
	doc := &yaml.Node{Kind: yaml.MappingNode, Tag: tagMap}
	doc.Content = append(doc.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: tagStr, Value: keyAPIVersion},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: tagStr, Value: stack.APIVersion},
	)
	for i := 0; i+1 < len(s.Content); i += 2 {
		if s.Content[i].Value == keyAPIVersion {
			continue
		}
		doc.Content = append(doc.Content, s.Content[i], s.Content[i+1])
	}
	plain(doc)
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if int64(buf.Len()) > l.MaxRenderedBytes {
		return nil, fmt.Errorf(
			"%s: %w",
			name,
			&LimitError{Limit: LimitRenderedBytes, Max: l.MaxRenderedBytes, Got: int64(buf.Len())},
		)
	}
	if _, err := stack.Decode(name, buf.Bytes()); err != nil {
		return nil, fmt.Errorf("%s: the rendered fragment is not a valid stack overlay: %w", name, err)
	}
	return buf.Bytes(), nil
}
