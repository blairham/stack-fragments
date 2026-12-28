// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package resolve

import (
	"fmt"
	"slices"

	"github.com/blairham/stack-fragments/lock"
	"github.com/blairham/stack-fragments/source"
	"github.com/blairham/stack-fragments/version"
)

// pin returns the pin for key: the one this resolution already chose, else
// the lock's when the mode keeps it and it still satisfies w, else a fresh
// selection when the mode allows one.
func (r *run) pin(key string, w want, sel func() (lock.Entry, error)) (lock.Entry, error) {
	if e, ok := r.pins[key]; ok {
		if !satisfies(e, w.version) {
			return lock.Entry{}, fmt.Errorf("%w: %s is pinned at %s in this stack, which %q does not allow",
				ErrConflict, key, describe(e), w.version)
		}
		return e, nil
	}
	e, locked := r.before.Fragments[key]
	switch {
	case locked && !r.updating(key, w.source) && satisfies(e, w.version):
		r.pins[key] = e
		return e, nil
	case locked && r.req.Mode == Locked:
		return lock.Entry{}, fmt.Errorf("%w: %s is pinned at %s, which %q does not allow; run an update",
			ErrStale, key, describe(e), w.version)
	case !locked && r.req.Mode == Locked:
		return lock.Entry{}, fmt.Errorf("%w: %s is not in %s; resolve once without --locked to add it",
			ErrNotLocked, key, r.req.LockFile)
	case r.req.Offline:
		return lock.Entry{}, fmt.Errorf("%w: %s needs a version selected, and resolution is offline",
			ErrNotLocked, key)
	}
	e, err := sel()
	if err != nil {
		return lock.Entry{}, err
	}
	r.pins[key] = e
	return e, nil
}

// updating says whether Update mode re-selects key.
func (r *run) updating(key, written string) bool {
	if r.req.Mode != Update {
		return false
	}
	return len(r.req.UpdateOnly) == 0 || slices.Contains(r.req.UpdateOnly, key) ||
		slices.Contains(r.req.UpdateOnly, written)
}

// satisfies says whether pin e still answers want. A literal branch or tag
// name cannot be checked without the network, so it is kept until an update.
func satisfies(e lock.Entry, want string) bool {
	if source.IsCommit(want) {
		return e.Commit == want
	}
	c, err := version.ParseConstraint(want)
	if err != nil {
		return true
	}
	if e.Version == "" {
		return false
	}
	v, err := version.Parse(e.Version)
	return err == nil && c.Allows(v)
}

func suffixOf(want string) string {
	if c, err := version.ParseConstraint(want); err == nil {
		return c.Suffix
	}
	return ""
}

func describe(e lock.Entry) string {
	if e.Version != "" {
		return e.Version
	}
	return e.Pin()
}
