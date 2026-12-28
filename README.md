# stack-fragments

[![CI](https://github.com/blairham/stack-fragments/actions/workflows/ci.yml/badge.svg)](https://github.com/blairham/stack-fragments/actions/workflows/ci.yml)
[![CodeQL](https://github.com/blairham/stack-fragments/actions/workflows/codeql.yml/badge.svg)](https://github.com/blairham/stack-fragments/actions/workflows/codeql.yml)
[![OpenSSF Scorecard](https://api.securityscorecards.dev/projects/github.com/blairham/stack-fragments/badge)](https://scorecard.dev/viewer/?uri=github.com/blairham/stack-fragments)
[![Go Reference](https://pkg.go.dev/badge/github.com/blairham/stack-fragments.svg)](https://pkg.go.dev/github.com/blairham/stack-fragments)
[![Go version](https://img.shields.io/github/go-mod/go-version/blairham/stack-fragments)](go.mod)
[![License: Apache-2.0](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)

**stack-fragments** is reusable parts of [stack-spec](https://github.com/blairham/stack-spec)
stacks: a database, a broker, the services around them, written once with typed inputs and used
by any stack that needs them, pinned like an image digest.

> **Status: pre-release.** Until `v1`, breaking changes are allowed.

## Why

Every stack that needs a Postgres or a Kafka writes its own, and each copy drifts. Copying a
service definition between repositories loses where it came from and what changed since. A
fragment is published once, versioned, and pinned in each consumer's lock, so a fix reaches a
stack only when its owner runs an explicit update and sees the diff.

Fragments work like plugins and providers: they are published to any OCI registry, and nothing
else has to run. Anyone can run their own namespace, browse it, preview a fragment, check a stack
that uses one, and publish a static catalog of it, all straight from the registry.

## What works

- **The format library** ([`format`](docs/reference/format.md)): decoding a fragment, strict
  binding, tokens, placement refusal, limits, and splitting a stack file's `use:` off.
- **Resolution** ([`resolve`](docs/reference/resolve.md)): from git, an OCI registry, a local
  path, or the consuming repository itself, in merge order.
- **Pinning** ([`lock`](docs/reference/lock.md)): one lock per consumer, holding immutable pins
  that move only on an explicit update.
- **A registry protocol on any OCI registry** ([`registry`](docs/reference/registry.md)): fragment
  artifacts plus a versioned namespace index recording each version's inputs and requirements,
  keyless signing trusted per namespace ([signing](docs/reference/signing.md)), and an optional
  reference server for tests and self-hosting.
- **The CLI** ([cli.md](docs/reference/cli.md)), reading any OCI registry directly:
  - `pack` publishes a fragment together with its local requirements;
  - `list` and `show` browse a namespace and one fragment, with its verified signer;
  - `render` previews a fragment with resolution's strict binding;
  - `validate` checks a fragment or a stack file, with line numbers;
  - `catalog` builds a static catalog site of a namespace, readable with no script.

  Every reading command verifies signatures as resolution does and works offline from its cache.
- **The resolver plugin** ([resolver](docs/reference/resolver.md)): resolution served to any tool
  over the plugin protocol.

## Quick start

Install the `stack-fragments` command with Go, then browse a public namespace, look at a
fragment and its verified signer, and render it. Nothing runs but the registry:

```sh
go install github.com/blairham/stack-fragments/cmd/stack-fragments@latest

stack-fragments list ghcr.io/blairham/fragments
stack-fragments show ghcr.io/blairham/fragments/postgres \
  -issuer https://token.actions.githubusercontent.com \
  -identity 'https://github.com/blairham/kind-fragments/.github/workflows/publish-stack-fragment.yml@refs/tags/stack/{name}/v{version}'
stack-fragments render ghcr.io/blairham/fragments/postgres -with password_secret=db-password
```

[Getting started](docs/getting-started.md) walks through it, then writes and validates a stack
file that uses the fragment.

Each release also carries the tagged source archive and a signed `checksums.txt`
([SECURITY.md](SECURITY.md) shows how to verify it). There is no Homebrew formula: this
repository is a library, a plugin and a small command, not an end-user tool. Tools that use
fragments resolve and pin the resolver plugin themselves.

## How it runs

The resolver ships as a [plugin-registry](https://github.com/blairham/plugin-registry) plugin: a
tool that uses fragments dials it with a stack file and a lock path, and gets back rendered stack
files in merge order. Only a small format library (the types, the format version and the lock
schema, with no network code) is compiled into the tool, so a resolver fix ships once rather than
in every tool's release.

## Documentation

See [docs/](docs/README.md).

### Known gaps

- Fragments have no features, outputs or capabilities ([RFC 0001](docs/rfcs/0001-fragment-format.md#known-gaps-accepted)):
  an optional part is a fragment of its own.

## Tests

```sh
go test -race ./...
```

Tests never touch the network: git sources are tested against repositories the test creates, and
OCI sources against a registry the test starts in-process.

## Contributing

Contributions are welcome: read [CONTRIBUTING.md](CONTRIBUTING.md) first. Contributions require a
signed [CLA](CLA.md). This project follows a [Code of Conduct](CODE_OF_CONDUCT.md).

## Security

Report vulnerabilities privately, never in a public issue: see [SECURITY.md](SECURITY.md). A pin
the resolver should have refused, or a fragment that escaped its repository, is a vulnerability.

Releases are signed with cosign: see [Verifying a release](SECURITY.md#verifying-a-release).

## License

[Apache License 2.0](LICENSE).
