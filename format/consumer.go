// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package format

import (
	"bytes"
	"errors"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// The stack-file keys a consumer writes its fragment uses under. They are
// split off before stack-spec decodes the rest of the file.
const (
	KeyUse        = "use"
	KeyRegistries = "registries"
)

// NameSubstitution is the one placeholder a registry template holds.
const NameSubstitution = "{name}"

// Consumer is what a stack file says about the fragments it uses.
type Consumer struct {
	// Registries name sources by namespace, keyed by namespace.
	Registries map[string]Registry
	// Use are the fragments the stack uses, in the order written.
	Use []Use
}

// Use is one fragment a stack uses.
type Use struct {
	// With are the inputs the stack gives the fragment.
	With map[string]*yaml.Node
	// Source names the fragment: a short <namespace>/<name>, a git URL,
	// oci://<registry>/<repository>, a local path, or self.
	Source string
	// Version is the version or range, with an optional +suffix.
	Version string
	// Path is a path within the source: required for self.
	Path string
}

// Registry is a named namespace: a short source <namespace>/<name> expands
// through Template, with [NameSubstitution] replaced by <name>.
type Registry struct {
	// Template is the source a short name expands to.
	Template string
	// Identity, for an OCI registry, is the signer identity (a regular
	// expression) its fragments' signatures must name.
	Identity string
	// Issuer, for an OCI registry, is the OIDC issuer the signatures must
	// name.
	Issuer string
}

// Split reads a stack file's fragment uses and returns them with the rest
// of the file, which stack-spec decodes as before. The rest keeps every line
// where it was, the split-off keys replaced by blank lines, so stack-spec's
// errors still point at the right lines. A file with neither key comes back
// unchanged with an empty Consumer. name names the file in errors.
func Split(name string, data []byte, l Limits) (*Consumer, []byte, error) {
	l = l.withDefaults()
	root, err := parse(data, l)
	if err != nil && !errors.Is(err, errEmpty) {
		return nil, nil, docError(name, err)
	}
	c := &Consumer{}
	if root == nil || root.Kind != yaml.MappingNode {
		return c, data, nil
	}
	var p problems
	if u := lookup(root, KeyUse); u != nil {
		c.Use = decodeUses(u, KeyUse, &p)
	}
	if r := lookup(root, KeyRegistries); r != nil {
		c.Registries = decodeRegistries(r, KeyRegistries, &p)
	}
	if perr := p.err(ErrInvalid, name); perr != nil {
		return nil, nil, perr
	}
	if c.Use == nil && c.Registries == nil {
		return c, data, nil
	}
	rest, err := blank(data, KeyUse, KeyRegistries)
	if err != nil {
		return nil, nil, &Error{Kind: ErrInvalid, Name: name, Problems: []Problem{{Message: err.Error()}}}
	}
	return c, rest, nil
}

func decodeUses(n *yaml.Node, path string, p *problems) []Use {
	if n.Kind != yaml.SequenceNode {
		p.add(path, "must be a list")
		return nil
	}
	uses := make([]Use, 0, len(n.Content))
	for i, un := range n.Content {
		up := indexPath(path, i)
		var u Use
		mapping(un, up, p, map[string]func(*yaml.Node, string){
			"source":  func(v *yaml.Node, vp string) { u.Source = scalar(v, vp, p) },
			"version": func(v *yaml.Node, vp string) { u.Version = scalar(v, vp, p) },
			"path":    func(v *yaml.Node, vp string) { u.Path = scalar(v, vp, p) },
			"with": func(v *yaml.Node, vp string) {
				u.With = map[string]*yaml.Node{}
				entries(v, vp, p, func(key string, wv *yaml.Node, _ string) { u.With[key] = wv })
			},
		})
		if u.Source == "" {
			p.add(up+".source", "is required")
		}
		uses = append(uses, u)
	}
	return uses
}

func decodeRegistries(n *yaml.Node, path string, p *problems) map[string]Registry {
	regs := map[string]Registry{}
	entries(n, path, p, func(key string, v *yaml.Node, vp string) {
		var r Registry
		if v.Kind == yaml.ScalarNode {
			r.Template = scalar(v, vp, p)
		} else {
			mapping(v, vp, p, map[string]func(*yaml.Node, string){
				"template": func(v *yaml.Node, tp string) { r.Template = scalar(v, tp, p) },
				"identity": func(v *yaml.Node, tp string) { r.Identity = scalar(v, tp, p) },
				"issuer":   func(v *yaml.Node, tp string) { r.Issuer = scalar(v, tp, p) },
			})
		}
		if (r.Identity == "") != (r.Issuer == "") {
			p.add(vp, "identity and issuer are given together: a signature is trusted for both, never one")
		}
		if n := strings.Count(r.Template, NameSubstitution); n != 1 {
			p.add(vp, "a registry template holds %s exactly once, not %d times", NameSubstitution, n)
		}
		regs[key] = r
	})
	return regs
}

// blank replaces the top-level keys named, with their values, by blank lines.
// It needs a block-style top-level mapping, which is what a stack file is.
func blank(data []byte, keys ...string) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	root := doc.Content[0]
	if root.Style&yaml.FlowStyle != 0 {
		return nil, errFlowRoot
	}
	lines := bytes.SplitAfter(data, []byte("\n"))
	for i := 0; i+1 < len(root.Content); i += 2 {
		k := root.Content[i]
		if !slices.Contains(keys, k.Value) {
			continue
		}
		end := len(lines)
		if i+2 < len(root.Content) {
			end = root.Content[i+2].Line - 1
		}
		for ln := k.Line - 1; ln < end && ln < len(lines); ln++ {
			if bytes.HasSuffix(lines[ln], []byte("\n")) {
				lines[ln] = []byte("\n")
			} else {
				lines[ln] = nil
			}
		}
	}
	return bytes.Join(lines, nil), nil
}

var errFlowRoot = errors.New("use: and registries: need a block-style stack file, not a {...} mapping")
