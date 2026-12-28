// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package resolver_test

import (
	"errors"
	"testing"

	"github.com/blairham/plugin-registry/address"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/blairham/stack-fragments/resolver"
)

func TestFamilyAndAddress(t *testing.T) {
	if err := resolver.Family.Validate(); err != nil {
		t.Fatal(err)
	}
	a, err := address.Parse(resolver.Address, address.Defaults{})
	if err != nil {
		t.Fatal(err)
	}
	if a.Type() != resolver.Family.Type {
		t.Fatalf("address type %q, family type %q", a.Type(), resolver.Family.Type)
	}
}

func TestErr(t *testing.T) {
	err := resolver.Err(resolver.Status(codes.FailedPrecondition, "NOT_LOCKED", "acme/db is not in the lock"))
	if !errors.Is(err, resolver.ErrNotLocked) || err.Error() != "acme/db is not in the lock" {
		t.Fatalf("known reason: %v", err)
	}
	if err = resolver.Err(
		resolver.Status(codes.FailedPrecondition, "SOMETHING_NEW", "m"),
	); errors.Is(
		err,
		resolver.ErrNotLocked,
	) ||
		err.Error() != "fragment resolver: m" {
		t.Fatalf("unknown reason: %v", err)
	}
	if err = resolver.Err(status.Error(codes.Unknown, "boom")); err.Error() != "fragment resolver: boom" {
		t.Fatalf("no reason: %v", err)
	}
	plain := errors.New("plain")
	if !errors.Is(resolver.Err(plain), plain) || resolver.Err(nil) != nil {
		t.Fatal("a non-status error changed")
	}
}
