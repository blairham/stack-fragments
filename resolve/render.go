// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package resolve

import (
	"context"
	"path/filepath"

	"go.yaml.in/yaml/v3"
)

// RenderRequest is one fragment to render as a use with these values
// would render it.
type RenderRequest struct {
	// With are the values the use gives the fragment.
	With map[string]*yaml.Node
	InspectRequest
}

// Render renders the one fragment req names, and its requirements, with
// the same sources, pins, signature checks, binding and limits as
// [Resolve], and writes nothing: a source the lock does not pin takes the
// version a resolution would select now. The overlays come in merge
// order, requirements first; Changes are what a resolution would add to
// the lock.
func Render(ctx context.Context, o Options, req RenderRequest) (*Result, error) {
	consumer, before, err := inspectFor(o, &req.InspectRequest)
	if err != nil {
		return nil, err
	}
	base := req.RepoRoot
	if req.StackFile != "" {
		base = filepath.Dir(req.StackFile)
	}
	r := newRun(ctx, o, Request{
		StackFile: req.StackFile, LockFile: req.LockFile, RepoRoot: req.RepoRoot,
		Mode: Ensure, Offline: req.Offline, DryRun: true,
	}, consumer, before)
	w := want{with: req.With, source: req.Source, version: req.Version, path: req.Path}
	if _, err := r.use(w, frame{kind: frameConsumer, base: base}, "render"); err != nil {
		return nil, err
	}
	if err := r.checkTotal(); err != nil {
		return nil, err
	}
	return r.finish()
}
