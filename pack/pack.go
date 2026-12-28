// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package pack builds a fragment and its local requirements into
// publishable fragments and publishes them, requirements first.
//
// A requirement written as a relative path or as self is part of the
// closure: it is published under the root's namespace by its own name, and
// the requirer's reference to it is rewritten to that OCI source at the
// exact version published. A requirement already naming a git or OCI source
// is kept as written. A short registry name is refused, because a published
// fragment cannot rely on a consumer's registries: mapping.
//
// Versions: a requirement takes the latest published version when its bytes
// are identical, else the next patch, else 0.1.0. The root takes the
// version given, or the same rule. So planning an unchanged closure reuses
// every step.
package pack

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/blairham/stack-fragments/format"
	"github.com/blairham/stack-fragments/registry"
	"github.com/blairham/stack-fragments/source"
	"github.com/blairham/stack-fragments/version"
)

const tagStr = "!!str"

// Errors a caller may test for.
var (
	// ErrReference reports a requirement that cannot be rewritten into a
	// published reference.
	ErrReference = errors.New("requirement cannot be published")
	// ErrUnreleased reports, when signing, a requirement whose bytes no
	// published version holds: it must be released by its own tag first.
	ErrUnreleased = errors.New("requirement not released")
)

// Registry is what packing needs of a registry client. registry.Client
// implements it.
type Registry interface {
	Versions(ctx context.Context, s source.Spec) ([]string, error)
	Select(ctx context.Context, s source.Spec, want string) (string, string, error)
	Fetch(ctx context.Context, s source.Spec, digest string, offline bool) ([]byte, error)
	Publish(ctx context.Context, s source.Spec, ver string, fragment []byte, cfg registry.Config) (string, error)
	AddToIndex(ctx context.Context, s source.Spec, ver string, rel registry.Release) (string, error)
	Sign(ctx context.Context, s source.Spec, digest string, signer registry.Signer) error
}

// Target is where a closure is published: oci://<registry>/<namespace>.
type Target struct {
	Registry  string
	Namespace string
}

// ParseTarget reads oci://<registry>/<namespace>.
func ParseTarget(s string) (Target, error) {
	rest, ok := strings.CutPrefix(s, "oci://")
	reg, ns, _ := strings.Cut(rest, "/")
	if !ok || reg == "" || ns == "" {
		return Target{}, fmt.Errorf("pack: %q is not oci://<registry>/<namespace>", s)
	}
	return Target{Registry: reg, Namespace: strings.TrimSuffix(ns, "/")}, nil
}

func (t Target) spec(name string) (source.Spec, error) {
	return source.Parse("oci://"+t.Registry+"/"+t.Namespace+"/"+name, "", nil)
}

// Step is one fragment of a plan.
type Step struct {
	Source  source.Spec
	Name    string
	Version string
	// Digest is the published manifest's, set when the step is reused or
	// once it is published.
	Digest      string
	Description string
	Data        []byte
	Requires    []registry.Requirement
	// Reused says the version is already published with these bytes.
	Reused bool
	// Root marks the fragment pack was asked for.
	Root bool
}

// Plan is a closure in publish order: requirements before requirers.
type Plan struct {
	Steps []Step
}

// Options configure planning.
type Options struct {
	Registry Registry
	// RepoRoot is the repository self paths are relative to.
	RepoRoot string
	// Version is the root's version; empty applies the requirement rule.
	Version string
	Target  Target
	Limits  format.Limits
}

type planner struct {
	ctx    context.Context
	done   map[string]Step
	names  map[string]string
	active map[string]bool
	plan   Plan
	o      Options
}

// Build plans the closure of the fragment at file.
func Build(ctx context.Context, file string, o Options) (*Plan, error) {
	abs, err := filepath.Abs(file)
	if err != nil {
		return nil, err
	}
	if o.RepoRoot == "" {
		o.RepoRoot = filepath.Dir(abs)
	}
	p := &planner{ctx: ctx, o: o, done: map[string]Step{}, names: map[string]string{}, active: map[string]bool{}}
	if _, err := p.visit(abs, true); err != nil {
		return nil, err
	}
	return &p.plan, nil
}

// visit plans the fragment at file after its local requirements.
func (p *planner) visit(file string, root bool) (*Step, error) {
	if s, ok := p.done[file]; ok {
		return &s, nil
	}
	if p.active[file] {
		return nil, fmt.Errorf("%w: %s requires itself", ErrReference, file)
	}
	p.active[file] = true
	defer delete(p.active, file)
	data, err := os.ReadFile(filepath.Clean(file))
	if err != nil {
		return nil, err
	}
	frag, err := format.Decode(file, data, p.o.Limits)
	if err != nil {
		return nil, err
	}
	if prev, ok := p.names[frag.Name]; ok {
		return nil, fmt.Errorf("%w: %s and %s are both called %s", ErrReference, prev, file, frag.Name)
	}
	p.names[frag.Name] = file
	out, reqs, err := p.rewrite(file, data)
	if err != nil {
		return nil, err
	}
	step, err := p.version(frag, out, root)
	if err != nil {
		return nil, err
	}
	step.Requires = reqs
	p.plan.Steps = append(p.plan.Steps, *step)
	p.done[file] = *step
	return step, nil
}

// version settles a step's version against what is published.
func (p *planner) version(frag *format.Fragment, data []byte, root bool) (*Step, error) {
	spec, err := p.o.Target.spec(frag.Name)
	if err != nil {
		return nil, err
	}
	step := &Step{Source: spec, Name: frag.Name, Description: frag.Description, Data: data, Root: root}
	published, err := p.o.Registry.Versions(p.ctx, spec)
	if err != nil {
		return nil, err
	}
	if root && p.o.Version != "" {
		step.Version = strings.TrimPrefix(p.o.Version, "v")
		return step, p.reuse(step, published, step.Version)
	}
	latest := highest(published)
	if latest == "" {
		step.Version = "0.1.0"
		return step, nil
	}
	if err := p.reuse(step, published, latest); err != nil {
		return nil, err
	}
	if !step.Reused {
		step.Version = nextPatch(latest)
	}
	return step, nil
}

// reuse marks step reused when ver is published with step's bytes.
func (p *planner) reuse(step *Step, published []string, ver string) error {
	found := false
	for _, v := range published {
		found = found || v == ver
	}
	if !found {
		return nil
	}
	_, digest, err := p.o.Registry.Select(p.ctx, step.Source, ver)
	if err != nil {
		return err
	}
	b, err := p.o.Registry.Fetch(p.ctx, step.Source, digest, false)
	if err != nil {
		return err
	}
	if bytes.Equal(b, step.Data) {
		step.Version, step.Digest, step.Reused = ver, digest, true
	}
	return nil
}

func highest(vs []string) string {
	var best version.Version
	found := ""
	for _, s := range vs {
		v, err := version.Parse(s)
		if err != nil || v.Pre != "" || v.Suffix != "" {
			continue
		}
		if found == "" || version.Compare(v, best) > 0 {
			best, found = v, s
		}
	}
	return found
}

func nextPatch(s string) string {
	v, err := version.Parse(s)
	if err != nil {
		return "0.1.0"
	}
	return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch+1)
}

// Signer signs every published step when one is given; see [Publish].
type Signer = registry.Signer

// PublishOptions configure [Publish].
type PublishOptions struct {
	// Signer, when set, signs every published step.
	Signer Signer
	// NoIndex leaves the namespace's index alone. Publishers that may run
	// at once use it and leave the index to one serialized
	// [registry.Client.RebuildIndex], which cannot lose an entry.
	NoIndex bool
}

// Publish publishes every step of plan that is not reused, in order, adds
// each to its namespace's index unless o.NoIndex, and signs it when
// o.Signer is set. With a signer, a requirement that is not reused is
// refused before anything is published: a release's identity is bound to
// its own tag, so it can sign only the root.
func Publish(ctx context.Context, r Registry, plan *Plan, o PublishOptions) error {
	signer := o.Signer
	if signer != nil {
		for _, s := range plan.Steps {
			if !s.Root && !s.Reused {
				return fmt.Errorf("%w: %s changed; release it by its own tag before %s", ErrUnreleased, s.Name,
					plan.Steps[len(plan.Steps)-1].Name)
			}
		}
	}
	for i := range plan.Steps {
		if plan.Steps[i].Reused {
			continue
		}
		if err := publishStep(ctx, r, &plan.Steps[i], o); err != nil {
			return err
		}
	}
	return nil
}

// publishStep publishes one step, records it in the index unless
// o.NoIndex, and signs it when o.Signer is set.
func publishStep(ctx context.Context, r Registry, s *Step, o PublishOptions) error {
	cfg := registry.Config{Name: s.Name, Description: s.Description, Requires: s.Requires}
	d, err := r.Publish(ctx, s.Source, s.Version, s.Data, cfg)
	if err != nil {
		return err
	}
	s.Digest = d
	if !o.NoIndex {
		if err := addToIndex(ctx, r, s); err != nil {
			return err
		}
	}
	if o.Signer != nil {
		return r.Sign(ctx, s.Source, d, o.Signer)
	}
	return nil
}

// rewrite returns file's document with each local requirement replaced by
// its published OCI reference, planning those requirements first, and the
// requirements as a config lists them.
func (p *planner) rewrite(file string, data []byte) ([]byte, []registry.Requirement, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, nil, err
	}
	reqs := child(doc.Content[0], "requires")
	var listed []registry.Requirement
	if reqs != nil {
		for i, r := range reqs.Content {
			l, err := p.rewriteOne(file, r)
			if err != nil {
				return nil, nil, fmt.Errorf("%s: requires[%d]: %w", file, i, err)
			}
			listed = append(listed, l)
		}
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, nil, err
	}
	return buf.Bytes(), listed, nil
}

func (p *planner) rewriteOne(file string, r *yaml.Node) (registry.Requirement, error) {
	src, pth, ver := value(r, "source"), value(r, "path"), value(r, "version")
	spec, err := source.Parse(src, pth, nil)
	switch {
	case err == nil && spec.Namespace != "" && !strings.HasPrefix(src, "./") && !strings.HasPrefix(src, "../"):
		return registry.Requirement{}, fmt.Errorf("%w: %s is a registry name; write its full source", ErrReference, src)
	case err != nil:
		return registry.Requirement{}, err
	case spec.Kind == source.Git || spec.Kind == source.OCI:
		return registry.Requirement{Source: src, Version: ver}, nil
	}
	local, err := source.LocalFile(spec, filepath.Dir(file), p.o.RepoRoot)
	if err != nil {
		return registry.Requirement{}, err
	}
	dep, err := p.visit(local, false)
	if err != nil {
		return registry.Requirement{}, err
	}
	ref := dep.Source.Canonical()
	set(r, "source", ref)
	set(r, "version", dep.Version)
	remove(r, "path")
	return registry.Requirement{Source: ref, Version: dep.Version}, nil
}

func child(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

func value(n *yaml.Node, key string) string {
	if c := child(n, key); c != nil {
		return c.Value
	}
	return ""
}

func set(n *yaml.Node, key, v string) {
	if c := child(n, key); c != nil {
		c.Value, c.Tag, c.Style = v, tagStr, 0
		return
	}
	// A new key goes right after source:, where a reader looks for it.
	at := len(n.Content)
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == "source" {
			at = i + 2
		}
	}
	n.Content = slices.Insert(n.Content, at,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: tagStr, Value: key},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: tagStr, Value: v})
}

func remove(n *yaml.Node, key string) {
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			n.Content = append(n.Content[:i], n.Content[i+2:]...)
			return
		}
	}
}

// addToIndex records a published step, with its inputs and requirements,
// in its namespace's index.
func addToIndex(ctx context.Context, r Registry, s *Step) error {
	frag, err := format.Decode(s.Name, s.Data, format.Limits{})
	if err != nil {
		return err
	}
	_, err = r.AddToIndex(ctx, s.Source, s.Version, registry.NewRelease(frag, s.Digest, s.Requires))
	return err
}
