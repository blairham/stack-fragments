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
(`application/vnd.stack-fragments.index.config.v1+json`) describes everything the namespace has
published. It lets a namespace be browsed, and each fragment's inputs and requirements read,
from the index alone, with no catalog API and nothing running.

```json
{
  "schema": 2,
  "formatVersion": "stack-fragments/v1alpha1",
  "fragments": {
    "db": {
      "description": "A database at db:5432.",
      "latest": "1.1.0",
      "versions": ["1.0.0", "1.1.0"],
      "releases": {
        "1.1.0": {
          "digest": "sha256:…",
          "description": "A database at db:5432.",
          "inputs": [
            {"name": "port", "type": "int", "default": 5432, "description": "The port."},
            {"name": "password_secret", "type": "string", "required": true}
          ],
          "requires": [{"source": "oci://registry.example.dev/acme/disk", "version": "^1"}]
        }
      }
    }
  }
}
```

| Field | Since | |
|---|---|---|
| `fragments.<name>.latest`, `versions`, `description` | schema 1 | the highest version, every version lowest first, and the latest version's description |
| `formatVersion` | schema 1 | the fragment format the namespace publishes |
| `schema` | schema 2 | the index schema; absent in a schema-1 index |
| `fragments.<name>.releases.<version>` | schema 2 | that version's manifest `digest`, `description`, `inputs` (sorted by name; `default` is a JSON value, absent when there is none) and `requires` |

**Compatibility.** The media types never change for an addition. Every schema adds fields and
changes none, so a reader of an older schema reads a newer index and ignores what it does not
know. A reader of schema 2 reads a schema-1 index, or a version an older publisher added, with no
`releases` entry for it, and reads that fragment from the registry instead. A changed meaning
would be a new media type.

**The index is not signed.** It is a convenience for browsing. A reader that trusts a namespace
verifies the fragment at a release's `digest` (its signature names the version), never the index.

**Who writes it.** `pack` adds each version it publishes, which is enough for one publisher at a
time. Two publishers updating one index at the same moment can drop an entry. Publishers that may
run at once (one CI job per fragment release, say) should publish with `pack -no-index` and leave
the index to **one serialized `stack-fragments index rebuild`**, which rebuilds it from the
registry's tags and cannot lose an entry. A registry offers no portable way to list repositories,
so `index rebuild` takes the names of fragments the index does not list yet.

## Client

- `Publish`, `Versions`, `Select` (an exactly named version wins before a constraint), `Fetch`,
  `ReadIndex`, `AddToIndex`, `RebuildIndex` and `ReadRelease` (one version as an index describes
  it, read from the registry).
- Credentials come only from options: a username and password, or an explicit path to a
  container-tools `config.json`. No environment variable or home directory is read.
- Fetched fragments are cached by manifest digest, so a pinned fragment reads offline.
  Manifests, layers and the unpacked document are each bounded at 4 MiB.

## Reference server

`registry/server` serves blobs (monolithic and chunked uploads), manifests, tags (with `n`/`last`
paging) and the referrers API, stored under one directory. Reads are public; writes need the
configured token as a bearer token or a basic-auth password. Nothing is ever deleted. Blobs are
bounded at 64 MiB and manifests at 4 MiB by default. The tests start the same server in-process.
