// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package server is the default fragment resolver: the Resolver service over
// the stack-fragments resolution library.
package server

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/blairham/plugin-registry/trustroot"
	"github.com/sigstore/sigstore-go/pkg/root"
	"go.yaml.in/yaml/v3"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/blairham/stack-fragments/format"
	"github.com/blairham/stack-fragments/lock"
	"github.com/blairham/stack-fragments/registry"
	"github.com/blairham/stack-fragments/resolve"
	"github.com/blairham/stack-fragments/resolver"
	"github.com/blairham/stack-fragments/resolver/resolverv1"
	"github.com/blairham/stack-fragments/source"
	"github.com/blairham/stack-fragments/source/git"
	"github.com/blairham/stack-fragments/version"
)

// Server resolves for a host.
type Server struct {
	resolverv1.UnimplementedResolverServer
	// Environ is the plugin's environment, as the host set it: registry
	// credentials are read from it, and git runs with it.
	Environ []string
}

// Resolve resolves a stack file.
func (s *Server) Resolve(ctx context.Context, r *resolverv1.ResolveRequest) (*resolverv1.ResolveResponse, error) {
	if err := absolute("stack_file", r.GetStackFile(), true); err != nil {
		return nil, err
	}
	if err := absolutes(map[string]string{"lock_file": r.GetLockFile(), "repo_root": r.GetRepoRoot()}); err != nil {
		return nil, err
	}
	mode, err := modeOf(r.GetMode())
	if err != nil {
		return nil, err
	}
	o, err := s.options(r.GetHost())
	if err != nil {
		return nil, err
	}
	res, err := resolve.Resolve(ctx, o, resolve.Request{
		StackFile: r.GetStackFile(), LockFile: r.GetLockFile(), RepoRoot: r.GetRepoRoot(),
		Mode: mode, UpdateOnly: r.GetUpdateOnly(), Offline: r.GetOffline(),
	})
	if err != nil {
		return nil, refuse(ctx, err)
	}
	out := &resolverv1.ResolveResponse{}
	for _, ov := range res.Overlays {
		out.Overlays = append(out.Overlays, &resolverv1.Overlay{
			Name: ov.Name, Source: ov.Source, Version: ov.Version, Pin: ov.Pin, Content: ov.Content,
		})
	}
	for _, c := range res.Changes {
		out.Changes = append(out.Changes, &resolverv1.Change{Key: c.Key, From: pin(c.From), To: pin(c.To)})
	}
	return out, nil
}

// Inspect reads one fragment.
func (s *Server) Inspect(ctx context.Context, r *resolverv1.InspectRequest) (*resolverv1.InspectResponse, error) {
	if err := absolutes(map[string]string{
		"stack_file": r.GetStackFile(), "lock_file": r.GetLockFile(), "repo_root": r.GetRepoRoot(),
	}); err != nil {
		return nil, err
	}
	if r.GetSource() == "" {
		return nil, resolver.Status(codes.InvalidArgument, "INVALID", "inspect needs a source")
	}
	o, err := s.options(r.GetHost())
	if err != nil {
		return nil, err
	}
	in, err := resolve.Inspect(ctx, o, resolve.InspectRequest{
		StackFile: r.GetStackFile(), LockFile: r.GetLockFile(), RepoRoot: r.GetRepoRoot(),
		Source: r.GetSource(), Version: r.GetVersion(), Path: r.GetPath(), Offline: r.GetOffline(),
	})
	if err != nil {
		return nil, refuse(ctx, err)
	}
	out := &resolverv1.InspectResponse{
		Name: in.Fragment.Name, Description: in.Fragment.Description, Source: in.Source,
		Version: in.Version, Pin: in.Pin, Signer: in.Signer, Content: in.Content,
	}
	for _, n := range in.Fragment.InputNames() {
		i := in.Fragment.Inputs[n]
		def, derr := defaultYAML(i.Default)
		if derr != nil {
			return nil, status.Error(codes.Internal, derr.Error())
		}
		out.Inputs = append(out.Inputs, &resolverv1.Input{
			Name: n, Type: i.Type, DefaultYaml: def, Description: i.Description, Required: i.Required,
		})
	}
	for _, req := range in.Fragment.Requires {
		out.Requires = append(out.Requires, &resolverv1.Requirement{
			Source: req.Source, Version: req.Version, Path: req.Path,
		})
	}
	return out, nil
}

// options builds resolution's clients from what the host lent.
func (s *Server) options(h *resolverv1.Host) (resolve.Options, error) {
	if err := absolute("host.cache_dir", h.GetCacheDir(), true); err != nil {
		return resolve.Options{}, err
	}
	if err := absolutes(map[string]string{
		"host.docker_config": h.GetDockerConfig(), "host.trusted_root": h.GetTrustedRoot(),
	}); err != nil {
		return resolve.Options{}, err
	}
	trusted, err := trustedRoot(h.GetTrustedRoot())
	if err != nil {
		return resolve.Options{}, resolver.Status(codes.InvalidArgument, "INVALID", err.Error())
	}
	g, err := git.New(git.Options{CacheDir: filepath.Join(h.GetCacheDir(), "git"), Env: s.Environ})
	if err != nil {
		return resolve.Options{}, status.Error(codes.FailedPrecondition, err.Error())
	}
	oci, err := registry.New(registry.Options{
		CacheDir:        filepath.Join(h.GetCacheDir(), "oci"),
		DockerConfig:    h.GetDockerConfig(),
		Username:        s.getenv(resolver.EnvRegistryUsername),
		Password:        s.getenv(resolver.EnvRegistryPassword),
		TrustedMaterial: trusted,
		PlainHTTP:       h.GetPlainHttp(),
	})
	if err != nil {
		return resolve.Options{}, status.Error(codes.FailedPrecondition, err.Error())
	}
	return resolve.Options{Git: g, OCI: oci}, nil
}

func (s *Server) getenv(key string) string {
	for _, kv := range s.Environ {
		if k, v, ok := strings.Cut(kv, "="); ok && k == key {
			return v
		}
	}
	return ""
}

func trustedRoot(path string) (root.TrustedMaterial, error) {
	if path == "" {
		return trustroot.Default()
	}
	return trustroot.FromFile(path)
}

func modeOf(m resolverv1.Mode) (resolve.Mode, error) {
	switch m {
	case resolverv1.Mode_MODE_LOCKED:
		return resolve.Locked, nil
	case resolverv1.Mode_MODE_ENSURE:
		return resolve.Ensure, nil
	case resolverv1.Mode_MODE_UPDATE:
		return resolve.Update, nil
	default:
		return 0, resolver.Status(codes.InvalidArgument, "INVALID", "resolve needs a mode: locked, ensure or update")
	}
}

// absolute refuses a relative path: the plugin's working directory is not
// the host's business, nor the host's the plugin's.
func absolute(field, p string, required bool) error {
	switch {
	case p == "" && required:
		return resolver.Status(codes.InvalidArgument, "INVALID", field+" is required")
	case p != "" && !filepath.IsAbs(p):
		return resolver.Status(codes.InvalidArgument, "INVALID", fmt.Sprintf("%s %q is not an absolute path", field, p))
	}
	return nil
}

func absolutes(fields map[string]string) error {
	for f, p := range fields {
		if err := absolute(f, p, false); err != nil {
			return err
		}
	}
	return nil
}

func pin(e *lock.Entry) *resolverv1.Pin {
	if e == nil {
		return nil
	}
	return &resolverv1.Pin{Version: e.Version, Commit: e.Commit, Digest: e.Digest, Signer: e.Signer}
}

func defaultYAML(n *yaml.Node) (string, error) {
	if n == nil {
		return "", nil
	}
	b, err := yaml.Marshal(n)
	return string(b), err
}

// refusals maps the library's errors to the reasons hosts test for.
var refusals = []struct {
	err    error
	code   codes.Code
	reason string
}{
	{resolve.ErrConflict, codes.FailedPrecondition, "CONFLICT"},
	{resolve.ErrNotLocked, codes.FailedPrecondition, "NOT_LOCKED"},
	{resolve.ErrStale, codes.FailedPrecondition, "STALE"},
	{registry.ErrUnsigned, codes.PermissionDenied, "UNSIGNED"},
	{registry.ErrUntrusted, codes.PermissionDenied, "UNTRUSTED"},
	{git.ErrAuth, codes.Unauthenticated, "AUTH"},
	{source.ErrInvalid, codes.InvalidArgument, "INVALID"},
	{source.ErrEscapes, codes.InvalidArgument, "INVALID"},
	{lock.ErrInvalid, codes.InvalidArgument, "INVALID"},
	{version.ErrInvalid, codes.InvalidArgument, "INVALID"},
	{registry.ErrNotFragment, codes.InvalidArgument, "INVALID"},
	{format.ErrNotFragment, codes.InvalidArgument, "INVALID"},
	{format.ErrInvalid, codes.InvalidArgument, "INVALID"},
	{format.ErrBinding, codes.InvalidArgument, "INVALID"},
	{format.ErrPlacement, codes.InvalidArgument, "INVALID"},
	{format.ErrLimit, codes.InvalidArgument, "INVALID"},
}

func refuse(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return status.FromContextError(ctx.Err()).Err()
	}
	for _, r := range refusals {
		if errors.Is(err, r.err) {
			return resolver.Status(r.code, r.reason, err.Error())
		}
	}
	return status.Error(codes.Unknown, err.Error())
}
