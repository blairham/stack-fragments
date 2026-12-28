// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package resolve turns a stack file's fragment uses into rendered stack
// overlays, in merge order, and keeps the consumer's lock.
//
// Each use is parsed into a source, pinned (from the lock when it is there,
// else by selecting a version), fetched, decoded, bound to its with: values
// and rendered. Its requirements are resolved the same way, first, so the
// overlays come out requirements before requirers: the order a stack-spec
// merge needs. A requirement with order (the default) makes the requiring
// fragment's services depend on the requirement's; a service the requirer
// declares too is a patch of the requirement's and gets no edge.
//
// Resolution state is per call: one stack's memo can never hide a conflict
// in another.
package resolve

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/blairham/stack-fragments/format"
	"github.com/blairham/stack-fragments/lock"
	"github.com/blairham/stack-fragments/source/git"
)

// Mode says what resolution may do to the lock.
type Mode int

// The modes.
const (
	// Locked refuses any change to the lock: every source must be pinned
	// already. This is CI's mode.
	Locked Mode = iota
	// Ensure adds pins for sources the lock does not hold, and moves none.
	Ensure
	// Update re-selects the pins of the sources Request.UpdateOnly names,
	// or of every source when it names none, and drops pins no use needs.
	Update
)

// Errors a caller may test for.
var (
	// ErrConflict reports one fragment used twice in a stack with different
	// arguments or incompatible versions, or a requirement cycle.
	ErrConflict = errors.New("conflicting fragment uses")
	// ErrNotLocked reports a source the lock does not pin, in Locked mode or
	// offline.
	ErrNotLocked = errors.New("source not locked")
	// ErrStale reports a pin that no longer satisfies its use's version, in
	// Locked mode.
	ErrStale = errors.New("lock is stale")
)

// DefaultMaxTotalBytes bounds every overlay of one stack together.
const DefaultMaxTotalBytes = 8 << 20

// LimitTotalBytes is the name of the limit on all of a stack's overlays.
const LimitTotalBytes = "max-total-bytes"

// Options configure resolution.
type Options struct {
	// Git reads git sources. Nil refuses them.
	Git *git.Client
	// OCI reads OCI sources. Nil refuses them.
	OCI OCI
	// Limits bound each fragment.
	Limits format.Limits
	// MaxTotalBytes bounds all overlays together. Zero means
	// [DefaultMaxTotalBytes].
	MaxTotalBytes int64
}

// Request is one stack to resolve.
type Request struct {
	// StackFile is the consuming stack file.
	StackFile string
	// LockFile is its lock. Empty means lock.File beside StackFile.
	LockFile string
	// RepoRoot is the consuming repository, which self paths are relative
	// to. Empty means the stack file's directory.
	RepoRoot string
	// UpdateOnly names the sources (lock keys, or the source as written)
	// whose pins Update moves. Empty means all.
	UpdateOnly []string
	Mode       Mode
	// Offline refuses every network call: a source must be locked and
	// cached.
	Offline bool
	// DryRun writes no lock: Result.Changes are the changes the mode would
	// make.
	DryRun bool
}

// Overlay is one rendered fragment: a stack-spec stack document.
type Overlay struct {
	// Name is the fragment's name.
	Name string
	// Source is the fragment's source: the lock key for a locked source,
	// the file for a local or self one.
	Source string
	// Version is the version it was pinned as, if any.
	Version string
	// Pin is its commit or digest; empty for a local or self source.
	Pin string
	// Content is the rendered stack document.
	Content []byte
}

// Result is what a resolution produced.
type Result struct {
	// Overlays are in merge order: requirements before requirers.
	Overlays []Overlay
	// Changes are the lock changes made (Ensure, Update) or that would be
	// needed.
	Changes []lock.Change
}

// Resolve resolves req's stack file.
func Resolve(ctx context.Context, o Options, req Request) (*Result, error) {
	data, err := os.ReadFile(filepath.Clean(req.StackFile))
	if err != nil {
		return nil, err
	}
	consumer, _, err := format.Split(req.StackFile, data, o.Limits)
	if err != nil {
		return nil, err
	}
	if req.LockFile == "" {
		req.LockFile = filepath.Join(filepath.Dir(req.StackFile), lock.File)
	}
	if req.RepoRoot == "" {
		req.RepoRoot = filepath.Dir(req.StackFile)
	}
	before, err := lock.Read(req.LockFile)
	if err != nil {
		return nil, err
	}
	r := newRun(ctx, o, req, consumer, before)
	for i, u := range consumer.Use {
		if _, err := r.use(
			fromUse(u),
			frame{kind: frameConsumer, base: filepath.Dir(req.StackFile)},
			fmt.Sprintf("use[%d]", i),
		); err != nil {
			return nil, err
		}
	}
	if err := r.checkTotal(); err != nil {
		return nil, err
	}
	return r.finish()
}

// finish compares the lock the run arrived at with the one on disk, and
// writes it when the mode allows.
func (r *run) finish() (*Result, error) {
	after := lock.New()
	maps.Copy(after.Fragments, r.pins)
	if r.req.Mode == Ensure {
		for k, e := range r.before.Fragments {
			if _, ok := after.Fragments[k]; !ok {
				after.Fragments[k] = e
			}
		}
	}
	changes := lock.Diff(r.before, after)
	res := &Result{Overlays: r.overlays, Changes: changes}
	if len(changes) == 0 {
		return res, nil
	}
	if r.req.Mode == Locked {
		descs := make([]string, 0, len(changes))
		for _, c := range changes {
			descs = append(descs, c.String())
		}
		return nil, fmt.Errorf("%w: %s would change:\n  %s", ErrStale, r.req.LockFile, strings.Join(descs, "\n  "))
	}
	if r.req.DryRun {
		return res, nil
	}
	written, err := lock.Update(r.req.LockFile, func(l *lock.Lock) error {
		l.Fragments = after.Fragments
		return nil
	})
	if err != nil {
		return nil, err
	}
	res.Changes = written
	return res, nil
}

func (r *run) checkTotal() error {
	limit := r.o.MaxTotalBytes
	if limit <= 0 {
		limit = DefaultMaxTotalBytes
	}
	var total int64
	for _, ov := range r.overlays {
		total += int64(len(ov.Content))
	}
	if total > limit {
		return &format.LimitError{Limit: LimitTotalBytes, Max: limit, Got: total}
	}
	return nil
}
