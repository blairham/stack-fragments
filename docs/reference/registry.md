# Registry protocol

Packages [`registry`](https://pkg.go.dev/github.com/blairham/stack-fragments/registry) (the client)
and [`registry/server`](https://pkg.go.dev/github.com/blairham/stack-fragments/registry/server)
(the reference server).

Any OCI registry that stores OCI 1.1 artifacts hosts fragments. Nothing here needs a custom API.

## A fragment version

| | |
|---|---|
| Repository | `<registry>/<namespace>/<name>` |
| Tag | the version, with `+` written as `_` (`1.3.0+arm` is tagged `1.3.0_arm`) |
| Manifest | OCI image manifest 1.1, `artifactType: application/vnd.stack-fragments.fragment.v1` |
| Config | `application/vnd.stack-fragments.fragment.config.v1+json`: `name`, `version`, `formatVersion`, `description`, `requires` |
| Layer | one `application/vnd.stack-fragments.fragment.layer.v1.tar+gzip` holding `fragment.yaml` |

- Manifests are deterministic: the `created` annotation is fixed and the layer carries no
  timestamps, so the same fragment bytes give the same digest on every registry.
- **Published versions never change.** Publishing the same bytes again is a no-op; other bytes
  under a published version are refused (`ErrExists`).
- A consumer pins the manifest digest in its lock.

## The index

`<registry>/<namespace>/index:latest` is a manifest with
`artifactType: application/vnd.stack-fragments.index.v1` whose config
(`application/vnd.stack-fragments.index.config.v1+json`) lists each fragment's versions, latest
version and description. It lets a registry be browsed without a catalog API. Publishing updates
it. Two publishers updating one namespace at the same moment can drop an entry; the next publish
restores it.

## Client

- `Publish`, `Versions`, `Select` (an exactly named version wins before a constraint), `Fetch`,
  `ReadIndex` and `AddToIndex`.
- Credentials come only from options: a username and password, or an explicit path to a
  container-tools `config.json`. No environment variable or home directory is read.
- Fetched fragments are cached by manifest digest, so a pinned fragment reads offline.
  Manifests, layers and the unpacked document are each bounded at 4 MiB.

## Reference server

`registry/server` serves blobs (monolithic and chunked uploads), manifests, tags (with `n`/`last`
paging) and the referrers API, stored under one directory. Reads are public; writes need the
configured token as a bearer token or a basic-auth password. Nothing is ever deleted. Blobs are
bounded at 64 MiB and manifests at 4 MiB by default. The tests start the same server in-process.
