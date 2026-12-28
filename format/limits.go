// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package format

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"go.yaml.in/yaml/v3"
)

// Limits bound what a document may expand to. A zero field takes its
// default from [DefaultLimits].
type Limits struct {
	// MaxNodes bounds the nodes a document holds once every alias is
	// expanded, counted before anything is decoded, so anchors and merge
	// keys work but an alias bomb is refused.
	MaxNodes int64
	// MaxDocumentBytes bounds a document as read.
	MaxDocumentBytes int64
	// MaxRenderedBytes bounds one rendered fragment.
	MaxRenderedBytes int64
}

// DefaultLimits are the limits a zero [Limits] field takes.
var DefaultLimits = Limits{
	MaxNodes:         10_000,
	MaxDocumentBytes: 1 << 20,
	MaxRenderedBytes: 1 << 20,
}

// The limits' names, as a [*LimitError] reports them.
const (
	LimitNodes         = "max-nodes"
	LimitDocumentBytes = "max-document-bytes"
	LimitRenderedBytes = "max-rendered-bytes"
)

func (l Limits) withDefaults() Limits {
	if l.MaxNodes <= 0 {
		l.MaxNodes = DefaultLimits.MaxNodes
	}
	if l.MaxDocumentBytes <= 0 {
		l.MaxDocumentBytes = DefaultLimits.MaxDocumentBytes
	}
	if l.MaxRenderedBytes <= 0 {
		l.MaxRenderedBytes = DefaultLimits.MaxRenderedBytes
	}
	return l
}

// errMultipleDocuments reports a stream holding more than one document.
var errMultipleDocuments = errors.New("holds more than one YAML document")

// errEmpty reports a document with nothing in it.
var errEmpty = errors.New("the document is empty")

// parse reads one YAML document into a node tree within l, expanding every
// alias and merge key, so what is returned holds neither. An empty document
// is errEmpty.
func parse(data []byte, l Limits) (*yaml.Node, error) {
	if int64(len(data)) > l.MaxDocumentBytes {
		return nil, &LimitError{Limit: LimitDocumentBytes, Max: l.MaxDocumentBytes, Got: int64(len(data))}
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errEmpty
		}
		return nil, err
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err != nil {
			return nil, err
		}
		return nil, errMultipleDocuments
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return nil, errEmpty
	}
	root := doc.Content[0]
	c := counter{max: l.MaxNodes, sizes: map[*yaml.Node]int64{}, open: map[*yaml.Node]bool{}}
	n, err := c.size(root)
	if err != nil {
		return nil, err
	}
	if n > l.MaxNodes {
		return nil, &LimitError{Limit: LimitNodes, Max: l.MaxNodes, Got: n}
	}
	return expand(root)
}

// docError turns an error from parse into what a caller returns: a
// *LimitError as it is, anything else as an *Error naming the document.
func docError(name string, err error) error {
	var le *LimitError
	if errors.As(err, &le) {
		return le
	}
	return &Error{Kind: ErrInvalid, Name: name, Problems: []Problem{{Message: err.Error()}}}
}

// counter measures a node tree as if every alias were expanded, without
// expanding it: each node's size is remembered, so a chain of aliases
// doubling at each step costs one visit per node, not one per expansion.
type counter struct {
	sizes map[*yaml.Node]int64
	open  map[*yaml.Node]bool
	max   int64
}

func (c *counter) size(n *yaml.Node) (int64, error) {
	if s, ok := c.sizes[n]; ok {
		return s, nil
	}
	if c.open[n] {
		return 0, errors.New("an alias refers to a node that contains it")
	}
	c.open[n] = true
	defer delete(c.open, n)
	var s int64 = 1
	if n.Kind == yaml.AliasNode {
		a, err := c.size(n.Alias)
		if err != nil {
			return 0, err
		}
		s = a
	}
	for _, ch := range n.Content {
		cs, err := c.size(ch)
		if err != nil {
			return 0, err
		}
		s += cs
		if s > c.max {
			// Saturate: the exact figure past the limit does not matter, and
			// stopping here keeps a bomb from overflowing the count.
			return s, nil
		}
	}
	c.sizes[n] = s
	return s, nil
}

// expand returns a copy of n with every alias replaced by a copy of what it
// names and every merge key applied, so the result is plain data.
func expand(n *yaml.Node) (*yaml.Node, error) {
	switch n.Kind {
	case yaml.AliasNode:
		return expand(n.Alias)
	case yaml.MappingNode:
		return expandMapping(n)
	case yaml.SequenceNode, yaml.DocumentNode:
		out := shallow(n)
		for _, ch := range n.Content {
			e, err := expand(ch)
			if err != nil {
				return nil, err
			}
			out.Content = append(out.Content, e)
		}
		return out, nil
	default:
		return shallow(n), nil
	}
}

// expandMapping applies a mapping's merge keys: a key written in the mapping
// wins over a merged one, and an earlier merged mapping wins over a later
// one. A key written twice is refused.
func expandMapping(n *yaml.Node) (*yaml.Node, error) {
	out := shallow(n)
	seen := map[string]bool{}
	var merged []*yaml.Node
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if k.Tag == tagMerge {
			src, err := mergeSources(v)
			if err != nil {
				return nil, err
			}
			merged = append(merged, src...)
			continue
		}
		if seen[k.Value] {
			return nil, fmt.Errorf("line %d: key %q is written twice", k.Line, k.Value)
		}
		seen[k.Value] = true
		ev, err := expand(v)
		if err != nil {
			return nil, err
		}
		out.Content = append(out.Content, shallow(k), ev)
	}
	for _, m := range merged {
		for i := 0; i+1 < len(m.Content); i += 2 {
			if seen[m.Content[i].Value] {
				continue
			}
			seen[m.Content[i].Value] = true
			out.Content = append(out.Content, m.Content[i], m.Content[i+1])
		}
	}
	return out, nil
}

// mergeSources expands the value of a merge key: one mapping, or a sequence
// of mappings.
func mergeSources(v *yaml.Node) ([]*yaml.Node, error) {
	e, err := expand(v)
	if err != nil {
		return nil, err
	}
	switch e.Kind {
	case yaml.MappingNode:
		return []*yaml.Node{e}, nil
	case yaml.SequenceNode:
		for _, m := range e.Content {
			if m.Kind != yaml.MappingNode {
				return nil, fmt.Errorf("line %d: a merge key takes mappings only", m.Line)
			}
		}
		return e.Content, nil
	default:
		return nil, fmt.Errorf("line %d: a merge key takes a mapping or a list of mappings", v.Line)
	}
}

// shallow copies n without its children or anchor.
func shallow(n *yaml.Node) *yaml.Node {
	c := *n
	c.Content = nil
	c.Anchor = ""
	c.Alias = nil
	return &c
}
