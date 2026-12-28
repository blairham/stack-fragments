# The lock

Package [`lock`](https://pkg.go.dev/github.com/blairham/stack-fragments/lock). One lock per consumer,
`stack-fragments.lock` beside the stack file, checked in.

```yaml
# Written by stack-fragments. Pins move only on an explicit update.
fragments:
  git+https://git.example.dev/acme/kafka:
    version: 1.2.3
    commit: 0123456789abcdef0123456789abcdef01234567
  oci://registry.example.dev/acme/db+arm:
    version: 15.0.1+arm
    digest: sha256:<64 hex>
    signer: https://example.dev/.github/workflows/publish.yml@refs/tags/db/v15.0.1
lockVersion: 1
```

- **Keys** are the canonical source plus the normalized suffix: `x` and `+x` are one key. Only git
  and OCI sources are locked; a local path and `self` are the consumer's own bytes.
- **Pins are immutable:** a full commit (40 or 64 hex) for git, a full `sha256:` or `sha512:`
  manifest digest for OCI. A short hash, a branch, a tag or a digest on a git key is refused.
- **Versions** are semantic versions, never ranges. A pin taken from a literal branch or commit has
  no version; its commit is still the pin.
- **Writing** is deterministic (keys sorted), atomic (a reader sees the old lock or the new one),
  and serialized across processes by an exclusive lock on `stack-fragments.lock.lock`.
- **A pin moves only on an explicit update,** which reports each change: `+` added, `~` moved, `-`
  removed.
