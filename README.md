# stack-fragments

[![CI](https://github.com/blairham/stack-fragments/actions/workflows/ci.yml/badge.svg)](https://github.com/blairham/stack-fragments/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/blairham/stack-fragments?sort=semver)](https://github.com/blairham/stack-fragments/releases/latest)
[![CodeQL](https://github.com/blairham/stack-fragments/actions/workflows/codeql.yml/badge.svg)](https://github.com/blairham/stack-fragments/actions/workflows/codeql.yml)
[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/blairham/stack-fragments/badge)](https://scorecard.dev/viewer/?uri=github.com/blairham/stack-fragments)
[![Go version](https://img.shields.io/github/go-mod/go-version/blairham/stack-fragments)](go.mod)
[![License: Apache-2.0](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)

Reusable fragments of [stack-spec](https://github.com/blairham/stack-spec) stacks. A fragment is
a part of a stack (a database, a broker, the services around them) with typed inputs, published
once and used by any stack that needs it.

> **Status: pre-release.** The repository is being set up; the format and the resolver land in the
> next pull requests. Until `v1`, breaking changes are allowed.

It holds:

- **the fragment format:** a YAML document with typed inputs and requirements on other fragments;
- **resolution:** from git, an OCI registry, a local path, or the consuming repository itself;
- **pinning:** one lock per consumer, holding immutable pins that move only on an explicit update;
- **a registry protocol anyone can host:** OCI artifacts plus an index, with a reference server and
  a client;
- **`pack`:** builds publishable fragments, and publishes a fragment together with its requirements.

## License

[Apache License 2.0](LICENSE).
