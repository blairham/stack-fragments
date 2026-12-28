// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package format

import (
	"errors"
	"regexp"
	"slices"

	"go.yaml.in/yaml/v3"
)

// FormatVersion is the fragment format this package reads: a fragment's
// apiVersion.
const FormatVersion = "stack-fragments/v1alpha1"

// Kind is a fragment's kind.
const Kind = "Fragment"

// The input types a fragment may declare.
const (
	TypeString = "string"
	TypeInt    = "int"
	TypeBool   = "bool"
	TypeList   = "list"
	TypeMap    = "map"
)

// Types returns the input types, in a fixed order.
func Types() []string { return []string{TypeString, TypeInt, TypeBool, TypeList, TypeMap} }

var (
	// A fragment's name is what its address ends with.
	nameRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)
	// An input's name is what a token names.
	inputRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*$`)
)

// Fragment is a decoded fragment document.
type Fragment struct {
	// Inputs are keyed by name.
	Inputs map[string]Input
	// Stack is the body: a stack-spec stack overlay, with aliases and merge
	// keys already expanded, holding tokens until it is rendered.
	Stack *yaml.Node
	// Name is the fragment's name.
	Name string
	// Description says what it is, for people.
	Description string
	// Requires are the fragments this one needs, in the order written.
	Requires []Requirement
}

// Input is one value a consumer passes with with:.
type Input struct {
	// Default is the value an unset input takes: nil when the input is
	// required or has no default.
	Default *yaml.Node
	// Type is one of [Types].
	Type        string
	Description string
	Required    bool
}

// Requirement is one fragment another fragment requires.
type Requirement struct {
	With    map[string]*yaml.Node
	Source  string
	Version string
	Path    string
	Order   bool
}

// InputNames returns the declared inputs' names, sorted.
func (f *Fragment) InputNames() []string {
	names := make([]string, 0, len(f.Inputs))
	for n := range f.Inputs {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

// Decode reads a fragment document within l. name is used only to name the
// document in errors. Every static problem is found here, so a document that
// decodes can fail to render only on its with: values or a size limit:
//
//   - the header must be apiVersion [FormatVersion] and kind [Kind]
//     ([ErrNotFragment] otherwise);
//   - each input has a known type, and is required or has a default, not
//     both; a default must fit the type;
//   - every token names a declared input, none is unterminated, and none
//     sits in a map key;
//   - no placement key is set ([ErrPlacement], naming each key path,
//     sorted).
func Decode(name string, data []byte, l Limits) (*Fragment, error) {
	l = l.withDefaults()
	root, err := parse(data, l)
	if err != nil && !errors.Is(err, errEmpty) {
		return nil, docError(name, err)
	}
	if root == nil || root.Kind != yaml.MappingNode {
		return nil, &Error{Kind: ErrNotFragment, Name: name, Problems: []Problem{{Message: "the document is not a mapping"}}}
	}
	if err := checkHeader(name, root); err != nil {
		return nil, err
	}
	var p problems
	f := decodeBody(root, &p)
	if err := p.err(ErrInvalid, name); err != nil {
		return nil, err
	}
	checkTokens(f, &p)
	if err := p.err(ErrInvalid, name); err != nil {
		return nil, err
	}
	if keys := placementKeys(f.Stack); len(keys) > 0 {
		for _, k := range keys {
			p.add(k, "is the consumer's choice, not a fragment's")
		}
		return nil, p.err(ErrPlacement, name)
	}
	return f, nil
}

// checkHeader refuses a document that is not a fragment of this format.
func checkHeader(name string, root *yaml.Node) error {
	var p problems
	api, kind := lookup(root, keyAPIVersion), lookup(root, "kind")
	switch {
	case api == nil:
		p.add(keyAPIVersion, "is missing: a fragment starts with apiVersion: %s", FormatVersion)
	case api.Kind != yaml.ScalarNode || api.Value != FormatVersion:
		p.add(keyAPIVersion, "is %q: this reader understands %s", api.Value, FormatVersion)
	}
	switch {
	case kind == nil:
		p.add("kind", "is missing: a fragment says kind: %s", Kind)
	case kind.Kind != yaml.ScalarNode || kind.Value != Kind:
		p.add("kind", "is %q, not %s", kind.Value, Kind)
	}
	return p.err(ErrNotFragment, name)
}

// decodeBody reads everything after the header.
func decodeBody(root *yaml.Node, p *problems) *Fragment {
	f := &Fragment{Inputs: map[string]Input{}}
	mapping(root, "", p, map[string]func(*yaml.Node, string){
		keyAPIVersion: func(*yaml.Node, string) {},
		"kind":        func(*yaml.Node, string) {},
		"name":        func(v *yaml.Node, path string) { f.Name = scalar(v, path, p) },
		"description": func(v *yaml.Node, path string) { f.Description = scalar(v, path, p) },
		"inputs": func(v *yaml.Node, path string) {
			entries(v, path, p, func(key string, iv *yaml.Node, ip string) {
				if !inputRE.MatchString(key) {
					p.add(ip, "is not a valid input name (a letter, then letters, digits, - or _)")
				}
				f.Inputs[key] = decodeInput(iv, ip, p)
			})
		},
		"requires": func(v *yaml.Node, path string) { f.Requires = decodeRequires(v, path, p) },
		"stack": func(v *yaml.Node, path string) {
			if v.Kind != yaml.MappingNode {
				p.add(path, "must be a mapping: a stack-spec stack overlay")
				return
			}
			if lookup(v, keyAPIVersion) != nil {
				p.add(path+".apiVersion", "is written by the renderer, not the fragment")
			}
			f.Stack = v
		},
	})
	switch {
	case f.Name == "":
		p.add("name", "is required")
	case !nameRE.MatchString(f.Name):
		p.add("name", "%q is not a valid name (lowercase letters, digits and -)", f.Name)
	}
	if f.Stack == nil {
		p.add("stack", "is required")
	}
	return f
}

func decodeInput(n *yaml.Node, path string, p *problems) Input {
	var in Input
	mapping(n, path, p, map[string]func(*yaml.Node, string){
		"type":        func(v *yaml.Node, vp string) { in.Type = scalar(v, vp, p) },
		"description": func(v *yaml.Node, vp string) { in.Description = scalar(v, vp, p) },
		"required":    func(v *yaml.Node, vp string) { in.Required = boolean(v, vp, p) },
		"default":     func(v *yaml.Node, _ string) { in.Default = v },
	})
	switch {
	case in.Type == "":
		p.add(path+".type", "is required: one of %v", Types())
		return in
	case !slices.Contains(Types(), in.Type):
		p.add(path+".type", "%q is not an input type: one of %v", in.Type, Types())
		return in
	}
	if in.Required && in.Default != nil {
		p.add(path, "is both required and has a default: choose one")
	}
	if in.Default != nil {
		if _, err := convert(in.Type, in.Default); err != nil {
			p.add(path+".default", "%v", err)
		}
	}
	return in
}

func decodeRequires(n *yaml.Node, path string, p *problems) []Requirement {
	if n.Kind != yaml.SequenceNode {
		p.add(path, "must be a list")
		return nil
	}
	reqs := make([]Requirement, 0, len(n.Content))
	for i, rn := range n.Content {
		rp := indexPath(path, i)
		r := Requirement{Order: true}
		mapping(rn, rp, p, map[string]func(*yaml.Node, string){
			"source":  func(v *yaml.Node, vp string) { r.Source = scalar(v, vp, p) },
			"version": func(v *yaml.Node, vp string) { r.Version = scalar(v, vp, p) },
			"path":    func(v *yaml.Node, vp string) { r.Path = scalar(v, vp, p) },
			"order":   func(v *yaml.Node, vp string) { r.Order = boolean(v, vp, p) },
			"with": func(v *yaml.Node, vp string) {
				r.With = map[string]*yaml.Node{}
				entries(v, vp, p, func(key string, wv *yaml.Node, _ string) { r.With[key] = wv })
			},
		})
		if r.Source == "" {
			p.add(rp+".source", "is required")
		}
		reqs = append(reqs, r)
	}
	return reqs
}
