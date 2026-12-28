// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package catalog builds a static site from a fragment namespace: a list
// of its fragments, a page per fragment and per version with inputs,
// requirements, versions, the verified signer and a use: snippet to copy.
// Every page is plain HTML with its style inline, readable with no
// script; the one script, a copy button, is optional. The site is built
// from the registry alone, so it can be regenerated anywhere after each
// publish and served by any static host.
package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/blairham/stack-fragments/registry"
	"github.com/blairham/stack-fragments/source"
	"github.com/blairham/stack-fragments/version"
)

// Options configure [Build].
type Options struct {
	// Client reads the registry. With Trust, it needs trusted material.
	Client *registry.Client
	// Trust, when set, is who every version must be signed by: each
	// version's signature is verified, and a version that does not verify
	// fails the build. Nil checks no signature, and the site says so.
	Trust *registry.Trust
	// Registry and Namespace are the namespace to build the site of.
	Registry  string
	Namespace string
	// Alias is the registries: key the use: snippets name the namespace
	// by. Empty means the namespace's last element.
	Alias string
	// Title heads every page. Empty means "<registry>/<namespace>".
	Title string
	// Generator names what built the site, in each page's footer.
	Generator string
}

// Site is a built catalog: each file's path, slash-separated and
// relative to the site's root, and its content.
type Site map[string][]byte

// Build builds the catalog of o's namespace: index.html, a directory per
// fragment holding index.html (its latest version) and one directory per
// version, index.json (the namespace's index, every release filled in
// from the registry where the index lacks it) and .nojekyll.
func Build(ctx context.Context, o Options) (Site, error) {
	if o.Alias == "" {
		o.Alias = o.Namespace[strings.LastIndexByte(o.Namespace, '/')+1:]
	}
	if o.Title == "" {
		o.Title = o.Registry + "/" + o.Namespace
	}
	idx, err := o.Client.ReadIndex(ctx, o.Registry, o.Namespace)
	if err != nil {
		return nil, err
	}
	frags := make([]fragment, 0, len(idx.Fragments))
	for _, name := range slices.Sorted(maps.Keys(idx.Fragments)) {
		f, ferr := o.fragment(ctx, name, idx.Fragments[name])
		if ferr != nil {
			return nil, ferr
		}
		idx.Fragments[name] = f.entry
		frags = append(frags, f)
	}
	site := Site{".nojekyll": nil}
	b, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return nil, err
	}
	site["index.json"] = append(b, '\n')
	if site["index.html"], err = render("list", o.listPage(frags)); err != nil {
		return nil, err
	}
	for _, f := range frags {
		if err := o.fragmentPages(site, f, frags); err != nil {
			return nil, err
		}
	}
	return site, nil
}

// fragmentPages adds f's pages to site: one per version, and the
// fragment's own, which shows its latest version.
func (o Options) fragmentPages(site Site, f fragment, all []fragment) error {
	for i, v := range f.versions {
		out, err := render("fragment", o.versionPage(f, i, all))
		if err != nil {
			return err
		}
		site[f.name+"/"+v.Version+"/index.html"] = out
		if v.Version != f.entry.Latest {
			continue
		}
		latest := o.versionPage(f, i, all)
		latest.Root, latest.Canonical = "../", true
		if site[f.name+"/index.html"], err = render("fragment", latest); err != nil {
			return err
		}
	}
	return nil
}

// fragment is one fragment's versions, newest first, each read and
// verified.
type fragment struct {
	name     string
	entry    registry.IndexEntry
	versions []release
}

// release is one version as the site shows it.
type release struct {
	Version string
	Signer  string
	registry.Release
}

func (o Options) fragment(ctx context.Context, name string, e registry.IndexEntry) (fragment, error) {
	s, err := source.Parse("oci://"+o.Registry+"/"+o.Namespace+"/"+name, "", nil)
	if err != nil {
		return fragment{}, err
	}
	if e.Releases == nil {
		e.Releases = map[string]registry.Release{}
	}
	f := fragment{name: name, entry: e}
	for _, v := range slices.Backward(e.Versions) {
		rel, ok := e.Releases[v]
		if !ok || rel.Digest == "" {
			if rel, err = o.Client.ReadRelease(ctx, s, v); err != nil {
				return fragment{}, fmt.Errorf("%s %s: %w", s.Canonical(), v, err)
			}
			e.Releases[v] = rel
		}
		r := release{Release: rel, Version: v}
		if o.Trust != nil {
			if r.Signer, err = o.Client.Verify(ctx, s, v, rel.Digest, *o.Trust, false); err != nil {
				return fragment{}, err
			}
		}
		f.versions = append(f.versions, r)
	}
	return f, nil
}

// caret is the version range a snippet suggests for v: ^v, which allows
// what a release of v promises to keep compatible.
func caret(v string) string {
	p, err := version.Parse(v)
	if err != nil || p.Pre != "" {
		return v
	}
	return "^" + v
}
