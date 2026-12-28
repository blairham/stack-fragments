# Resolver plugin

Package [`resolver`](https://pkg.go.dev/github.com/blairham/stack-fragments/resolver) is the
contract; `resolver/default` is the default plugin. A tool that uses fragments resolves through
the plugin, so a resolution fix ships once, in the plugin, rather than in every tool's release.
The `resolver` package holds no resolution or network code: a host that imports it compiles in
the family, the gRPC stubs and the error mapping, and nothing else.

## Identity

| | |
|---|---|
| Family | `fragment-resolver`, address type `stack/fragment-resolver`, protocol `1` |
| Handshake cookie | `STACK_FRAGMENT_RESOLVER_PLUGIN=stack-fragment-resolver` |
| Dispense key | `resolver` |
| Default plugin | `blairham/stack/fragment-resolver/default`, published to `ghcr.io` |
| gRPC service | `stackfragments.resolver.v1.Resolver` ([proto](../../resolver/proto/stackfragments/resolver/v1/resolver.proto)) |
| Releases | `resolver/default/vX.Y.Z`, signed keylessly by `publish-plugin.yml` at that tag |

## Calls

- **`Resolve(stack_file, lock_file, repo_root, mode, update_only, offline)`** returns the overlays
  in merge order (name, source, version, pin, content) and the lock changes it made. The mode is
  `LOCKED`, `ENSURE` or `UPDATE`, as in [resolve.md](resolve.md#lock-modes). **The plugin writes
  the lock**; the host never does.
- **`Inspect(source, version, path)`** reads one fragment as a use would name it, optionally for a
  consumer's stack file (its `registries:` and lock pin), and returns its name, description,
  inputs (with defaults as YAML), requirements and document. It writes nothing.

Every path in a request is absolute: the plugin's working directory is not the host's.

## What the host lends

Each request carries a `Host`:

- `cache_dir` (required): the only directory the plugin writes besides the lock. Git clones go
  under `git/`, fetched fragments and signatures under `oci/`.
- `docker_config`: registry credentials, as a docker config file.
- `trusted_root`: a signing trusted root file. Without it the plugin uses the public-good root it
  carries, so verification needs no network.
- `plain_http`: talk HTTP to registries, for one on localhost.

Credentials otherwise come only from the plugin's environment, which the host sets in
`resolver.Spec`'s env: `STACK_FRAGMENTS_REGISTRY_USERNAME` and `STACK_FRAGMENTS_REGISTRY_PASSWORD`
for registries, and whatever git needs (an askpass program, an SSH agent socket) for git sources.
The plugin reads no other configuration.

## Errors

A refusal carries an `ErrorInfo` in domain `stackfragments.resolver.v1`, and `resolver.Err`
turns it into an error the host tests with `errors.Is`:

| Reason | Code | Error |
|---|---|---|
| `CONFLICT` | `FAILED_PRECONDITION` | `ErrConflict`: one fragment used twice differently, or a cycle |
| `NOT_LOCKED` | `FAILED_PRECONDITION` | `ErrNotLocked`: not pinned, when locked or offline |
| `STALE` | `FAILED_PRECONDITION` | `ErrStale`: a pin its use no longer allows, when locked |
| `UNSIGNED` | `PERMISSION_DENIED` | `ErrUnsigned` |
| `UNTRUSTED` | `PERMISSION_DENIED` | `ErrUntrusted` |
| `AUTH` | `UNAUTHENTICATED` | `ErrAuth`: a source needs credentials |
| `INVALID` | `INVALID_ARGUMENT` | `ErrInvalid`: a bad stack file, fragment or request |

## A host, in outline

```go
m := launch.New(launch.Options{Host: "mytool"})
defer m.Close()
p, err := m.Launch(ctx, resolver.Spec(resolver.Address, binaryPath, env))
// handle err
c, err := resolver.Open(p)
// handle err
res, err := c.Resolve(ctx, &resolverv1.ResolveRequest{
	Host:      &resolverv1.Host{CacheDir: cacheDir},
	StackFile: stackFile,
	Mode:      resolverv1.Mode_MODE_ENSURE,
})
if err != nil {
	return resolver.Err(err)
}
```

The host finds, verifies and pins `binaryPath` with plugin-registry, like any other plugin.

## Releasing a library fix

The plugin module builds against the library at the same commit (a `replace` of `../..`), and
release-please releases it only for commits under `resolver/default`. A library change that the
plugin should ship therefore needs a commit touching `resolver/default` (a `fix(resolver): …`
note in its `CHANGELOG.md` is enough) for release-please to cut a plugin release.
