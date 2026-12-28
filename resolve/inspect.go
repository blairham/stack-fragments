// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package resolve

import (
	"context"
	"maps"
	"os"
	"path/filepath"

	"github.com/blairham/stack-fragments/format"
	"github.com/blairham/stack-fragments/lock"
)

// InspectRequest names one fragment to read, as a use in a stack file would.
type InspectRequest struct {
	// StackFile, when set, is the consumer the fragment is read for: its
	// registries: map short names and demand signatures, and its lock's pin
	// is used when it holds one.
	StackFile string
	// LockFile defaults to [lock.File] beside StackFile.
	LockFile string
	// RepoRoot is the repository self and local paths are held inside. It
	// defaults to StackFile's directory.
	RepoRoot string
	// Source, Version and Path are what a use writes.
	Source  string
	Version string
	Path    string
	// Registries are registries: entries added to the consumer's, winning
	// over an entry of the same name: a short name to expand, or a
	// namespace to demand signatures of, given without a stack file.
	Registries map[string]format.Registry
	// Offline reads only what is pinned and cached.
	Offline bool
}

// Inspected is one fragment, read but not rendered.
type Inspected struct {
	// Fragment is the decoded document.
	Fragment *format.Fragment
	// Source, Version and Pin are what a lock would record.
	Source  string
	Version string
	Pin     string
	// Signer is the identity a signature was verified for, if any.
	Signer string
	// Content is the document as published.
	Content []byte
}

// Inspect reads the one fragment req names, with the same sources, pins,
// signature checks and limits as [Resolve], and writes nothing: a source the
// lock does not pin takes the version a resolution would select now.
func Inspect(ctx context.Context, o Options, req InspectRequest) (*Inspected, error) {
	consumer, before, err := inspectFor(o, &req)
	if err != nil {
		return nil, err
	}
	base := req.RepoRoot
	if req.StackFile != "" {
		base = filepath.Dir(req.StackFile)
	}
	r := newRun(ctx, o, Request{
		StackFile: req.StackFile, LockFile: req.LockFile, RepoRoot: req.RepoRoot,
		Mode: Ensure, Offline: req.Offline,
	}, consumer, before)
	f, err := r.fetch(
		want{source: req.Source, version: req.Version, path: req.Path},
		frame{kind: frameConsumer, base: base},
	)
	if err != nil {
		return nil, err
	}
	frag, err := format.Decode(f.source, f.data, o.Limits)
	if err != nil {
		return nil, err
	}
	return &Inspected{
		Fragment: frag, Source: f.source, Version: f.entry.Version, Pin: f.entry.Pin(),
		Signer: f.entry.Signer, Content: f.data,
	}, nil
}

// inspectFor reads the consumer req inspects for, and its lock, filling in
// req's defaults; with no stack file it is an empty consumer and lock.
func inspectFor(o Options, req *InspectRequest) (*format.Consumer, *lock.Lock, error) {
	consumer, before, err := consumerFor(o, req)
	if err != nil {
		return nil, nil, err
	}
	if len(req.Registries) > 0 && consumer.Registries == nil {
		consumer.Registries = map[string]format.Registry{}
	}
	maps.Copy(consumer.Registries, req.Registries)
	return consumer, before, nil
}

func consumerFor(o Options, req *InspectRequest) (*format.Consumer, *lock.Lock, error) {
	if req.StackFile == "" {
		return &format.Consumer{}, lock.New(), nil
	}
	data, err := os.ReadFile(filepath.Clean(req.StackFile))
	if err != nil {
		return nil, nil, err
	}
	consumer, _, err := format.Split(req.StackFile, data, o.Limits)
	if err != nil {
		return nil, nil, err
	}
	if req.LockFile == "" {
		req.LockFile = filepath.Join(filepath.Dir(req.StackFile), lock.File)
	}
	if req.RepoRoot == "" {
		req.RepoRoot = filepath.Dir(req.StackFile)
	}
	before, err := lock.Read(req.LockFile)
	if err != nil {
		return nil, nil, err
	}
	return consumer, before, nil
}
