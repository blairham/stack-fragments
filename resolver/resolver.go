// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package resolver is the fragment resolver plugin's contract, as both sides
// import it: its protocol family, the go-plugin glue for the Resolver gRPC
// service (package resolverv1, generated from
// proto/stackfragments/resolver/v1), [Serve] for the plugin's side, and
// [Spec] and [Open] for a host's. Launching, the handshake and shutdown are
// plugin-registry's (github.com/blairham/plugin-registry/launch). It holds no
// resolution code: a host that imports it compiles in no network code.
package resolver

import (
	"context"
	"errors"
	"fmt"

	"github.com/blairham/plugin-registry/family"
	"github.com/blairham/plugin-registry/launch"
	goplugin "github.com/hashicorp/go-plugin"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/blairham/stack-fragments/resolver/resolverv1"
)

// ProtocolVersion is the resolver contract's version.
const ProtocolVersion = 1

// Address is the default resolver's plugin address.
const Address = "blairham/stack/fragment-resolver/default"

// Family is the resolver protocol family: plugins published at
// stack/fragment-resolver/<name>, protocol ProtocolVersion.
var Family = family.Family{
	Name:      "fragment-resolver",
	Type:      "stack/fragment-resolver",
	Protocols: []int{ProtocolVersion},
	Cookie:    family.Cookie{Key: "STACK_FRAGMENT_RESOLVER_PLUGIN", Value: "stack-fragment-resolver"},
}

// DispenseKey is the plugin kind a resolver serves.
const DispenseKey = "resolver"

// The environment variables a resolver reads registry credentials from,
// for registries the docker config does not cover. A host sets them in
// [Spec]'s env.
const (
	EnvRegistryUsername = "STACK_FRAGMENTS_REGISTRY_USERNAME"
	EnvRegistryPassword = "STACK_FRAGMENTS_REGISTRY_PASSWORD"
)

// Plugin adapts a ResolverServer to hashicorp/go-plugin.
type Plugin struct {
	goplugin.NetRPCUnsupportedPlugin // gRPC only
	Impl                             resolverv1.ResolverServer
}

// GRPCServer registers the plugin's implementation.
func (p *Plugin) GRPCServer(_ *goplugin.GRPCBroker, s *grpc.Server) error {
	resolverv1.RegisterResolverServer(s, p.Impl)
	return nil
}

// GRPCClient returns the generated client.
func (p *Plugin) GRPCClient(_ context.Context, _ *goplugin.GRPCBroker, c *grpc.ClientConn) (any, error) {
	return resolverv1.NewResolverClient(c), nil
}

// Launched reports whether a host launched this process as a resolver.
func Launched() bool { return launch.Launched(Family) }

// Serve serves impl to the host and returns when the host is done with it.
func Serve(impl resolverv1.ResolverServer) {
	launch.Serve(Family, ProtocolVersion, DispenseKey, &Plugin{Impl: impl}, nil)
}

// Spec is the launch spec for the resolver binary at path, named name (its
// address) in errors, with env added to its environment: the registry
// credentials, and whatever git needs to authenticate.
func Spec(name, path string, env []string) launch.Spec {
	return launch.Spec{
		Plugin: &Plugin{}, Name: name, Path: path, Dispense: DispenseKey, Family: Family, Env: env,
	}
}

// Open returns a launched resolver's client.
func Open(p *launch.Plugin) (resolverv1.ResolverClient, error) {
	return launch.As[resolverv1.ResolverClient](p)
}

// Errors a host may test for, after [Err].
var (
	// ErrConflict reports one fragment used twice with different arguments
	// or incompatible versions, or a requirement cycle.
	ErrConflict = errors.New("conflicting fragment uses")
	// ErrNotLocked reports a source the lock does not pin, when locked or
	// offline.
	ErrNotLocked = errors.New("source not locked")
	// ErrStale reports a pin its use no longer allows, when locked.
	ErrStale = errors.New("lock is stale")
	// ErrUnsigned reports a fragment with no signature where its registry
	// demands one.
	ErrUnsigned = errors.New("fragment is not signed")
	// ErrUntrusted reports a signature by an identity its registry does
	// not trust.
	ErrUntrusted = errors.New("fragment signature is not trusted")
	// ErrAuth reports a source that needs credentials the resolver lacks.
	ErrAuth = errors.New("source needs credentials")
	// ErrInvalid reports a stack file, fragment or request that is wrong.
	ErrInvalid = errors.New("invalid fragment input")
)

// Domain is the ErrorInfo domain a resolver's refusals carry.
const Domain = "stackfragments.resolver.v1"

var reasons = map[string]error{
	"CONFLICT":   ErrConflict,
	"NOT_LOCKED": ErrNotLocked,
	"STALE":      ErrStale,
	"UNSIGNED":   ErrUnsigned,
	"UNTRUSTED":  ErrUntrusted,
	"AUTH":       ErrAuth,
	"INVALID":    ErrInvalid,
}

// Err turns an error a resolver call returned into one a host can test with
// errors.Is against this package's errors, keeping the resolver's message.
// Any other error is returned as it is.
func Err(err error) error {
	st, ok := status.FromError(err)
	if !ok || err == nil {
		return err
	}
	for _, d := range st.Details() {
		if info, isInfo := d.(*errdetails.ErrorInfo); isInfo && info.GetDomain() == Domain {
			if sentinel, known := reasons[info.GetReason()]; known {
				return &refusal{msg: st.Message(), err: sentinel}
			}
		}
	}
	return fmt.Errorf("fragment resolver: %s", st.Message())
}

// Status is the gRPC status a resolver returns for a refusal: code, msg,
// and an ErrorInfo carrying reason, one of the reasons [Err] knows.
func Status(code codes.Code, reason, msg string) error {
	st := status.New(code, msg)
	if withInfo, err := st.WithDetails(&errdetails.ErrorInfo{Domain: Domain, Reason: reason}); err == nil {
		st = withInfo
	}
	return st.Err()
}

type refusal struct {
	err error
	msg string
}

func (r *refusal) Error() string { return r.msg }
func (r *refusal) Unwrap() error { return r.err }
