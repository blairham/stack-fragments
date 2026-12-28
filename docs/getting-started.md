# Getting started

This guide uses fragments published to a public registry, with nothing running but the registry
itself. You browse a namespace, look at one fragment and its verified signer, preview what it
renders, write a stack file that uses it, and check that file. Every command reads the registry
directly, the way a plugin or a provider is fetched; no catalog server is involved.

The namespace used throughout is `ghcr.io/blairham/fragments`, which the
[kind-fragments](https://github.com/blairham/kind-fragments) repository publishes, signed by its
release workflow. Any OCI registry works the same way, with the credentials your container tools
already use.

## 1. Install

```sh
go install github.com/blairham/stack-fragments/cmd/stack-fragments@latest
```

## 2. Browse a namespace

`list` reads the namespace's index, one small OCI artifact:

```console
$ stack-fragments list ghcr.io/blairham/fragments
FRAGMENT                             LATEST  DESCRIPTION
ghcr.io/blairham/fragments/kafka     0.1.0   Apache Kafka, one broker, at kafka:9092, coordinating through the…
ghcr.io/blairham/fragments/kafka-ui  0.1.0   kafka-ui, a web UI for one Kafka cluster, at kafka-ui:8080. It…
ghcr.io/blairham/fragments/postgres  0.1.0   PostgreSQL, one server, at postgres:5432. The superuser's password is…
```

The same namespace is also browsable as a static site, built from the same index by
[`stack-fragments catalog`](reference/cli.md#catalog).

## 3. Trust the namespace

A stack names the namespaces it uses under `registries:`. Naming an issuer and an identity there
makes every fragment from the namespace carry a valid signature by that identity, here the
kind-fragments release workflow at the fragment's own release tag. Create `stack.yaml`:

```yaml
apiVersion: v1alpha1
registries:
  kind-fragments:
    template: oci://ghcr.io/blairham/fragments/{name}
    issuer: https://token.actions.githubusercontent.com
    identity: https://github.com/blairham/kind-fragments/.github/workflows/publish-stack-fragment.yml@refs/tags/stack/{name}/v{version}
use:
  - source: kind-fragments/postgres
    version: ^0.1.0
    with:
      password_secret: db-password
services:
  app:
    image: example.dev/app:1
```

Every command run in this directory reads `./stack.yaml`, so `kind-fragments/<name>` is now a
short name, and the signature check applies.

## 4. Look at one fragment

```console
$ stack-fragments show kind-fragments/postgres
postgres 0.1.0

  source    oci://ghcr.io/blairham/fragments/postgres
  pin       sha256:234829caec50f15f9871ac0aa36bae082a56bb14442ac067c6b1f5078eb46429
  signer    https://github.com/blairham/kind-fragments/.github/workflows/publish-stack-fragment.yml@refs/tags/stack/postgres/v0.1.0 (verified)
  versions  0.1.0

PostgreSQL, one server, at postgres:5432. The superuser's password is a
secret the stack's engine supplies (password_secret), so the value never
enters the stack.

Inputs:
  NAME             TYPE    DEFAULT            DESCRIPTION
  database         string  postgres           The database postgres creates.
  password_secret  string  postgres-password  The secret holding the superuser's password.
  user             string  postgres           The superuser postgres creates.
  version          string  17                 The postgres image tag (a major version).

Requires:
  none
```

The signer line means the signature was checked. A fragment signed by anyone else, or not
signed, fails here exactly as it would fail resolution. Without a stack file, `-issuer` and
`-identity` give the same trust on the command line.

## 5. Preview what it renders

`render` binds values strictly, as resolution does, and prints the stack-spec document (and those
of any requirement, first):

```console
$ stack-fragments render kind-fragments/postgres -with password_secret=db-password
# oci://ghcr.io/blairham/fragments/postgres 0.1.0 sha256:234829caec50f15f9871ac0aa36bae082a56bb14442ac067c6b1f5078eb46429
apiVersion: v1alpha1
services:
  postgres:
    image: postgres:17-alpine
    environment:
      POSTGRES_USER: postgres
      POSTGRES_DB: postgres
    secrets:
      POSTGRES_PASSWORD:
        ref: db-password
    ports:
      - name: postgres
        container: 5432
    …
```

## 6. Check the stack file

`validate` resolves each `use:` as a dry run (it writes no lock) and points at the line of any
problem:

```console
$ stack-fragments validate
stack.yaml: ok (1 use, 1 document); a resolution would add 1 pin to the lock
```

With the input misspelled as `password_secert`:

```console
$ stack-fragments validate
invalid with
stack.yaml:11:7: use[0].with.password_secert: is not an input of postgres (inputs: [database password_secret user version])
```

## 7. Work offline

Everything read online is cached: the namespace's index, and each fragment and its signatures by
digest. With `-offline`, the same commands answer from that cache, and the signature is verified
again from the cached copy:

```console
$ stack-fragments show -offline kind-fragments/postgres
postgres 0.1.0

  source    oci://ghcr.io/blairham/fragments/postgres
  pin       sha256:234829caec50f15f9871ac0aa36bae082a56bb14442ac067c6b1f5078eb46429
  signer    https://github.com/blairham/kind-fragments/.github/workflows/publish-stack-fragment.yml@refs/tags/stack/postgres/v0.1.0 (verified)
  …
```

## Next

- A tool that understands `use:` resolves the stack and pins every fragment in
  `stack-fragments.lock`: see [resolve.md](reference/resolve.md) and [lock.md](reference/lock.md).
- Publish your own namespace with [`pack`](reference/cli.md#pack), and give it a catalog site
  with [`catalog`](reference/cli.md#catalog).
- Every command and option: [cli.md](reference/cli.md). The index format:
  [registry.md](reference/registry.md#the-index).
