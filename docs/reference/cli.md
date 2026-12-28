# CLI

`stack-fragments` packs and publishes fragments and serves the reference registry. Install it with
`go install github.com/blairham/stack-fragments/cmd/stack-fragments@<version>`.

## pack

```sh
stack-fragments pack -to oci://registry.example.dev/acme [-version 1.2.0] [-plan] [-sign] web/fragment.yaml
```

Publishes the fragment's **closure**: the fragment plus every requirement it names by a relative
path or `self`, requirements first.

- Each requirement is published under the target namespace by its own `name`, and the requirer's
  reference is rewritten to `oci://<registry>/<namespace>/<name>` at the exact version published
  (its `path:` is dropped; comments and other keys are kept).
- **Versions:** a requirement takes its latest published version when its bytes are unchanged,
  else the next patch, else `0.1.0`. The root takes `-version`, or the same rule. So `pack` on an
  unchanged closure publishes nothing, and `-plan` shows each step as `unchanged` or
  `would publish`.
- A requirement already naming a git or OCI source is kept as written. A short registry name
  (`acme/db`) is refused: a published fragment cannot rely on a consumer's `registries:` mapping.
  Two fragments in one closure with the same name are refused.
- Each published version is added to the namespace index, with its inputs and requirements
  (see [registry.md](registry.md#the-index)). **`-no-index`** leaves the index alone: publishers
  that may run at once use it and leave the index to one serialized `index rebuild`.
- **`-sign`** signs each published fragment keylessly (see [signing.md](signing.md)), with the
  OIDC token from `-identity-token`, `SIGSTORE_ID_TOKEN`, or the CI job's ambient token. A
  release's identity is bound to its own tag, so with `-sign` every requirement must already be
  released: a changed requirement is refused before anything is published, with the tag to push.
- Credentials come from `-docker-config` (default `~/.docker/config.json`). `-plain-http` talks
  HTTP to a local registry.

## index rebuild

```sh
stack-fragments index rebuild registry.example.dev/acme [db web ...]
```

Rebuilds the namespace's index from the registry: every fragment the index lists plus the names
given, each with every version its repository has tagged, read from the fragments themselves. A
fragment with no published version is left out. A registry offers no portable way to list
repositories, so name any fragment the index has lost. It prints each fragment's versions and the
new index's digest. Takes `-docker-config`, `-cache-dir` and `-plain-http` like `pack`.

## serve

```sh
stack-fragments serve -dir /var/lib/fragments [-addr 127.0.0.1:5000] [-write-token-file token]
```

Serves the reference registry (see [registry.md](registry.md)) from one directory. Reads are
public; pushes need the token when one is set. Serve anything but localhost behind a
TLS-terminating proxy.
