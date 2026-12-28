// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package resolve

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/blairham/stack-fragments/format"
	"github.com/blairham/stack-fragments/lock"
	"github.com/blairham/stack-fragments/registry"
	"github.com/blairham/stack-fragments/source"
)

// OCI reads fragments from OCI registries. The registry client implements
// it; resolution needs nothing else from it.
type OCI interface {
	// Select returns the highest published version want allows (or the
	// version a literal want names) and its manifest digest.
	Select(ctx context.Context, s source.Spec, want string) (version, digest string, err error)
	// Fetch returns the fragment document at digest. Offline, it reads only
	// what is cached and fails otherwise.
	Fetch(ctx context.Context, s source.Spec, digest string, offline bool) ([]byte, error)
	// Verify checks that the manifest at digest, version of s, is signed
	// by trust's identity, and returns the subject it verified.
	Verify(ctx context.Context, s source.Spec, version, digest string, trust registry.Trust, offline bool) (string, error)
}

// trustFor returns the trust a consumer's registries: entry demands of an
// OCI source: the entry whose template, given the source's name, is that
// source, and which names an identity.
func (r *run) trustFor(s source.Spec) (registry.Trust, bool) {
	for _, ns := range slices.Sorted(maps.Keys(r.consumer.Registries)) {
		reg := r.consumer.Registries[ns]
		if reg.Identity == "" {
			continue
		}
		t, err := source.Parse(strings.Replace(reg.Template, format.NameSubstitution, registry.Name(s), 1), "", nil)
		if err == nil && t.Canonical() == s.Canonical() {
			return registry.Trust{Issuer: reg.Issuer, Identity: reg.Identity}, true
		}
	}
	return registry.Trust{}, false
}

// frameKind is what a use was written in.
type frameKind int

const (
	frameConsumer frameKind = iota
	frameGit
	frameOCI
	frameLocal
)

// frame is where a use was written: the consumer, or a fragment, which
// decides what self and a relative local path mean inside it.
type frame struct {
	// spec and entry are a git fragment's, so self inside it is the same
	// repository at the same pin.
	spec  source.Spec
	entry lock.Entry
	// base is the directory a relative local path is relative to.
	base string
	kind frameKind
}

// want is one use or requirement, whatever wrote it.
type want struct {
	with    map[string]*yaml.Node
	source  string
	version string
	path    string
}

func fromUse(u format.Use) want {
	return want{with: u.With, source: u.Source, version: u.Version, path: u.Path}
}

func fromRequirement(r format.Requirement) want {
	return want{with: r.With, source: r.Source, version: r.Version, path: r.Path}
}

// resolved is what a fragment contributed, kept for its requirers' edges.
type resolved struct {
	// ready says, per service, whether it declares readiness.
	ready map[string]bool
	args  string
}

type run struct {
	ctx      context.Context
	consumer *format.Consumer
	before   *lock.Lock
	pins     map[string]lock.Entry
	memo     map[string]*resolved
	active   map[string]bool
	o        Options
	overlays []Overlay
	req      Request
}

func newRun(ctx context.Context, o Options, req Request, c *format.Consumer, before *lock.Lock) *run {
	return &run{
		ctx: ctx, o: o, req: req, consumer: c, before: before,
		pins:   map[string]lock.Entry{},
		memo:   map[string]*resolved{},
		active: map[string]bool{},
	}
}

// fetched is one fragment's document and where it came from.
type fetched struct {
	entry   lock.Entry
	source  string
	memoKey string
	frame   frame
	data    []byte
}

// use resolves one use or requirement and everything it requires, appending
// their overlays, and returns what it contributed.
func (r *run) use(w want, in frame, where string) (*resolved, error) {
	f, err := r.fetch(w, in)
	if err != nil {
		return nil, fmt.Errorf("%s (%s): %w", where, w.source, err)
	}
	if r.active[f.memoKey] {
		return nil, fmt.Errorf("%w: %s requires itself through %s", ErrConflict, f.source, where)
	}
	frag, err := format.Decode(f.source, f.data, r.o.Limits)
	if err != nil {
		return nil, err
	}
	vals, err := frag.Bind(where, w.with)
	if err != nil {
		return nil, err
	}
	args := fmt.Sprint(vals)
	if prev, ok := r.memo[f.memoKey]; ok {
		if prev.args != args {
			return nil, fmt.Errorf("%w: %s is used more than once in this stack with different with: values",
				ErrConflict, f.source)
		}
		return prev, nil
	}
	rendered, err := frag.Render(where, vals)
	if err != nil {
		return nil, err
	}
	r.active[f.memoKey] = true
	defer delete(r.active, f.memoKey)
	if rerr := r.requirements(rendered, f, where); rerr != nil {
		return nil, rerr
	}
	content, err := format.Marshal(where, rendered.Stack, r.o.Limits)
	if err != nil {
		return nil, err
	}
	res := &resolved{args: args, ready: readiness(rendered.Stack)}
	r.memo[f.memoKey] = res
	r.overlays = append(r.overlays, Overlay{
		Name: frag.Name, Source: f.source, Version: f.entry.Version, Pin: f.entry.Pin(), Content: content,
	})
	return res, nil
}

// requirements resolves a fragment's requirements, first, and adds the
// dependsOn edges its order requirements ask for.
func (r *run) requirements(rendered *format.Rendered, f fetched, where string) error {
	own := format.Services(rendered.Stack)
	for i, req := range rendered.Requires {
		dep, err := r.use(fromRequirement(req), f.frame, fmt.Sprintf("%s.requires[%d]", where, i))
		if err != nil {
			return err
		}
		if req.Order {
			addEdges(rendered.Stack, own, dep.ready)
		}
	}
	return nil
}

// addEdges makes each of own's services depend on each required service it
// does not declare itself (one it declares is a patch, not a dependency),
// waiting until ready when the required service declares readiness. An
// edge the fragment wrote itself is kept.
func addEdges(stack *yaml.Node, own []string, required map[string]bool) {
	services := child(stack, "services")
	targets := make([]string, 0, len(required))
	for name := range required {
		if !slices.Contains(own, name) {
			targets = append(targets, name)
		}
	}
	slices.Sort(targets)
	for _, svc := range own {
		body := child(services, svc)
		if body == nil || body.Kind != yaml.MappingNode {
			continue
		}
		deps := child(body, "dependsOn")
		for _, t := range targets {
			if deps == nil {
				deps = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
				body.Content = append(body.Content, scalar("dependsOn"), deps)
			}
			if child(deps, t) != nil {
				continue
			}
			cond := "started"
			if required[t] {
				cond = "ready"
			}
			deps.Content = append(deps.Content, scalar(t),
				&yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{scalar("condition"), scalar(cond)}})
		}
	}
}

func readiness(stack *yaml.Node) map[string]bool {
	out := map[string]bool{}
	services := child(stack, "services")
	for _, name := range format.Services(stack) {
		out[name] = child(child(services, name), "readiness") != nil
	}
	return out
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

func scalar(v string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v} }

// fetch finds the fragment w names, from the frame it was written in.
func (r *run) fetch(w want, in frame) (fetched, error) {
	if w.source == source.SelfName && in.kind == frameGit {
		return r.fetchSelfInGit(w, in)
	}
	if w.source == source.SelfName && in.kind == frameOCI {
		return fetched{}, fmt.Errorf("%w: an OCI fragment has no repository for self to name", source.ErrInvalid)
	}
	spec, err := source.Parse(w.source, w.path, r.consumer.Registries)
	if err != nil {
		return fetched{}, err
	}
	switch spec.Kind {
	case source.Git:
		return r.fetchGit(spec, w)
	case source.OCI:
		return r.fetchOCI(spec, w)
	default:
		if in.kind == frameGit || in.kind == frameOCI {
			return fetched{}, fmt.Errorf("%w: a published fragment cannot read a path on this machine; "+
				"use self for a file in its own repository", source.ErrInvalid)
		}
		return r.fetchLocal(spec, in)
	}
}

func (r *run) fetchLocal(spec source.Spec, in frame) (fetched, error) {
	file, err := source.LocalFile(spec, in.base, r.req.RepoRoot)
	if err != nil {
		return fetched{}, err
	}
	// The consumer named this file; a self path was already held inside
	// the repository, symlinks included.
	data, err := os.ReadFile(filepath.Clean(file)) //nolint:gosec // see above
	if err != nil {
		return fetched{}, err
	}
	name := file
	if rel, rerr := filepath.Rel(r.req.RepoRoot, file); rerr == nil && !strings.HasPrefix(rel, "..") {
		name = filepath.ToSlash(rel)
	}
	return fetched{
		data: data, source: name, memoKey: "file:" + file,
		frame: frame{kind: frameLocal, base: filepath.Dir(file)},
	}, nil
}

func (r *run) fetchGit(spec source.Spec, w want) (fetched, error) {
	if r.o.Git == nil {
		return fetched{}, fmt.Errorf("%w: this resolver reads no git sources", source.ErrInvalid)
	}
	key := lock.Key(spec.Canonical(), suffixOf(w.version))
	entry, err := r.pin(key, w, func() (lock.Entry, error) {
		refs, err := r.o.Git.ListRefs(r.ctx, spec.URL)
		if err != nil {
			return lock.Entry{}, err
		}
		sel, err := source.SelectGit(refs, spec.TagPrefix(), w.version)
		if err != nil {
			return lock.Entry{}, err
		}
		return lock.Entry{Version: sel.Version, Commit: sel.Commit}, nil
	})
	if err != nil {
		return fetched{}, err
	}
	data, err := r.readGit(spec, entry.Commit)
	if err != nil {
		return fetched{}, err
	}
	return fetched{
		data: data, source: key, entry: entry, memoKey: key + "@" + entry.Commit,
		frame: frame{kind: frameGit, spec: spec, entry: entry},
	}, nil
}

// fetchSelfInGit reads a file from the same repository, at the same pin, as
// the git fragment that names it. It takes no lock entry of its own: its pin
// moves with its requirer's.
func (r *run) fetchSelfInGit(w want, in frame) (fetched, error) {
	if w.version != "" {
		return fetched{}, fmt.Errorf("%w: self is pinned with the fragment that names it, so it takes no version",
			source.ErrInvalid)
	}
	self, err := source.Parse(source.SelfName, w.path, nil)
	if err != nil {
		return fetched{}, err
	}
	spec := in.spec
	spec.Path = self.Path
	data, err := r.readGit(spec, in.entry.Commit)
	if err != nil {
		return fetched{}, err
	}
	src := spec.Canonical()
	return fetched{
		data: data, source: src, entry: in.entry, memoKey: src + "@" + in.entry.Commit,
		frame: frame{kind: frameGit, spec: spec, entry: in.entry},
	}, nil
}

func (r *run) readGit(spec source.Spec, commit string) ([]byte, error) {
	dir := path.Dir(spec.Path)
	tree, ok := r.o.Git.Tree(commit, dir)
	if !ok {
		if r.req.Offline {
			return nil, fmt.Errorf("%w: %s at %s is not cached, and resolution is offline", ErrNotLocked, spec.URL, commit)
		}
		var err error
		if tree, err = r.o.Git.Fetch(r.ctx, spec.URL, commit, dir); err != nil {
			return nil, err
		}
	}
	// tree is the fetcher's cache directory and the name one path element.
	return os.ReadFile(filepath.Join(tree, filepath.FromSlash(path.Base(spec.Path)))) //nolint:gosec // see above
}

func (r *run) fetchOCI(spec source.Spec, w want) (fetched, error) {
	if r.o.OCI == nil {
		return fetched{}, fmt.Errorf("%w: this resolver reads no OCI sources", source.ErrInvalid)
	}
	key := lock.Key(spec.Canonical(), suffixOf(w.version))
	entry, err := r.pin(key, w, func() (lock.Entry, error) {
		v, digest, err := r.o.OCI.Select(r.ctx, spec, w.version)
		return lock.Entry{Version: v, Digest: digest}, err
	})
	if err != nil {
		return fetched{}, err
	}
	data, err := r.o.OCI.Fetch(r.ctx, spec, entry.Digest, r.req.Offline)
	if err != nil {
		return fetched{}, err
	}
	if trust, ok := r.trustFor(spec); ok {
		signer, verr := r.o.OCI.Verify(r.ctx, spec, entry.Version, entry.Digest, trust, r.req.Offline)
		if verr != nil {
			return fetched{}, verr
		}
		entry.Signer = signer
		r.pins[key] = entry
	}
	return fetched{
		data: data, source: key, entry: entry, memoKey: key + "@" + entry.Digest,
		frame: frame{kind: frameOCI, spec: spec, entry: entry},
	}, nil
}
