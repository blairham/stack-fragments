# RFC 0002: the resolver ships as a registry plugin

- **Status:** decided 2026-12-28

## Problem

Several tools use fragments. If each compiled in the resolver (git, OCI, signatures, the lock), a
resolver fix would need a release of every tool, and their versions would skew.

## Decision

- Only the **format library** is compiled into tools: the document types, the format version, the
  `use:` split and the lock schema. It has no network, git or registry code.
- The **resolver** is a [plugin-registry](https://github.com/blairham/plugin-registry) plugin:
  - family `stack/fragment-resolver`, type `stack/fragment-resolver`, protocol 1;
  - address `blairham/stack/fragment-resolver/default`, signed keyless at module tags
    `resolver/v<version>`;
  - served with plugin-registry's `launch`.
- **Protocol 1** (gRPC `stackfragments.resolver.v1.Resolver`):
  - `Resolve(stack_file, lock_file, repo_root, mode, update_only, offline)` returns the rendered
    overlays in merge order (requirements before requirers, each with its source, version and pin)
    and the lock changes. Mode `LOCKED` refuses any change to the lock (CI), `ENSURE` adds missing
    pins only, and `UPDATE` moves the named pins, or all of them, and returns the diff. The plugin
    writes the lock, atomically, under a cross-process lock.
  - `Inspect(source, version)` returns a fragment's inputs and requirements.
- **Credentials** come only from what the host passes: the environment in `launch.Spec.Env` for git
  and an explicit registry credentials file for OCI. Caches live under a directory the host names.

## Options weighed

| Option | Against |
|---|---|
| Resolver compiled into every tool | A fix ships as one release per tool; versions skew |
| A separate CLI that writes files | Generated files drift or need a step everyone remembers |
| **A registry plugin** | One more protocol to version |
