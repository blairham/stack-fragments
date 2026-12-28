# CLI

`stack-fragments` publishes fragments, reads them from any OCI registry (list, show, render,
validate), builds a namespace's static catalog, and keeps a namespace's index. Install it with
`go install github.com/blairham/stack-fragments/cmd/stack-fragments@<version>`.

**Nothing has to run but a registry.** Fragments are OCI artifacts, so publishing, browsing,
rendering and resolving all talk to the registry directly, like fetching a plugin. `serve` is an
optional extra: a small registry for tests or for self-hosting from a directory, never something
the other commands need.

| Command | |
|---|---|
| [`pack`](#pack) | Publish a fragment and its local requirements |
| [`list`](#list) | List a namespace's fragments from its index |
| [`show`](#show) | One fragment's description, inputs, requirements, versions and verified signer |
| [`render`](#render) | Render a fragment locally, as a use would |
| [`validate`](#validate) | Check a fragment, or a stack file's uses, with line numbers |
| [`catalog`](#catalog) | Build a static catalog site of a namespace |
| [`index rebuild`](#index-rebuild) | Rebuild a namespace's index from the registry |
| [`serve`](#serve) | Optional: the reference registry, from a directory |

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

## Reading fragments

`list` and `show` (and `render`, `validate` and `catalog`) read any OCI registry directly, with
the credentials a container tool uses: nothing has to run but the registry. They share these
options:

| Option | |
|---|---|
| `-stack` | A stack file: its `registries:` expand short names and name the identities signatures must carry, and its lock pins versions. Default: `./stack.yaml` when there is one. |
| `-issuer`, `-identity` | Given together: the identity the source's namespace must be signed by, written as a `registries:` entry writes it (`{name}` and `{version}` are replaced). |
| `-trusted-root` | A Sigstore trusted root. Default: the embedded public-good root. |
| `-offline` | Read only the cache: the namespace index last read, and fragments and signatures read before. |
| `-docker-config`, `-cache-dir`, `-plain-http` | As for `pack`. |

**Signatures are verified exactly as resolution verifies them.** When the stack file's
`registries:` entry for the namespace names an identity, or `-issuer` and `-identity` do, the
fragment must carry a valid signature by it, or the command fails. Otherwise nothing is demanded,
and `show` says the signer was not verified.

**Offline.** Every online read caches what it read: the namespace's index, by namespace, and
fragments and signatures, by digest. Offline, a version is selected from the cached index (a
schema-2 index records each version's digest), and the fragment and its signatures are read from
the cache. A namespace never read online fails offline with "not cached".

### list

```sh
stack-fragments list [registry.example.dev/acme]
```

Lists each fragment the namespace has published, with its latest version and description, from
the namespace's index. With no namespace, lists every OCI namespace the stack file's
`registries:` name.

```text
FRAGMENT                         LATEST  DESCRIPTION
registry.example.dev/acme/db     1.1.0   A database at db:5432.
registry.example.dev/acme/web    0.3.0   A web server in front of the database.
```

### show

```sh
stack-fragments show registry.example.dev/acme/db[@<version>]
```

Shows one fragment as resolution would read it: the version a use with that version selects (or
the stack file's lock pins), its digest, the signer its signature was verified for, its
description, inputs and requirements, and every published version (the repository's tags online,
the index offline). The source is anything a `use:` writes (a short name through `registries:`,
`oci://…`, a git URL, a local path) or `<registry>/<repository>`.

```text
db 1.1.0

  source    oci://registry.example.dev/acme/db
  pin       sha256:7b2d…
  signer    https://git.example.dev/acme/fragments/.github/workflows/publish.yml@refs/tags/db/v1.1.0 (verified)
  versions  1.0.0, 1.1.0

A database at db:5432.

Inputs:
  NAME             TYPE    DEFAULT     DESCRIPTION
  password_secret  string  (required)  The secret holding the superuser's password.
  port             int     5432        The port.

Requires:
  none
```

### render

```sh
stack-fragments render registry.example.dev/acme/db[@<version>] [-with port=6000 ...] [-f values.yaml]
```

Renders one fragment, and every fragment it requires, as a `use:` with these values would, and
prints the stack-spec documents in merge order, requirements first, each headed by a comment
naming its source, version and pin. Binding is resolution's own: a key the fragment does not
declare, a missing required input, or a value of the wrong shape is an error. Nothing is written:
a source the stack file's lock does not pin takes the version a resolution would select now.

- `-with k=v` gives one input, its value read as YAML (`8080` is an int, `[a, b]` a list, `{a: 1}`
  a map). Repeat it. It wins over `-f`.
- `-f` is a YAML file mapping inputs to values, as a `use:` writes them under `with:`.
- Flags may follow the source.

### validate

```sh
stack-fragments validate [fragment.yaml | stack.yaml]
```

Checks one file and reports every problem it can find with its location, then exits non-zero:

```text
invalid fragment
db/fragment.yaml:5:10: inputs.port.type: "number" is not an input type: one of [string int bool list map]
stack.yaml:6:7: use[1].with.prot: is not an input of db (inputs: [port tags])
```

- **A fragment file** (its `kind` is `Fragment`) gets every static check: header, inputs and
  defaults, tokens, placement keys. When it has no required input, it is then rendered with its
  defaults, so its requirements are resolved and bound and its body is checked as a stack-spec
  overlay.
- **A stack file** has each fragment its `use:` names resolved, bound to its `with:` values and
  rendered, as a resolution would. It uses the lock's pins, adds nothing to the lock, and says how
  many pins a resolution would add. The rest of the file is decoded by stack-spec.
- With no file, `./fragment.yaml`, else `./stack.yaml`.
- A problem inside a required fragment names that fragment instead of a line.

## index rebuild

```sh
stack-fragments index rebuild registry.example.dev/acme [db web ...]
```

Rebuilds the namespace's index from the registry: every fragment the index lists plus the names
given, each with every version its repository has tagged, read from the fragments themselves. A
fragment with no published version is left out. A registry offers no portable way to list
repositories, so name any fragment the index has lost. It prints each fragment's versions and the
new index's digest. Takes `-docker-config`, `-cache-dir` and `-plain-http` like `pack`.

## catalog

```sh
stack-fragments catalog -out site [-title …] [-alias …] [-issuer … -identity …] registry.example.dev/acme
```

Builds a static site of the namespace into `-out`:

| Path | |
|---|---|
| `index.html` | Every fragment, its latest version and description |
| `<name>/index.html` | The fragment's latest version: description, source, digest, signer, a `use:` snippet to copy, inputs, requirements (linked within the namespace) and every version |
| `<name>/<version>/index.html` | The same for each version |
| `index.json` | The namespace's index as the catalog read it, with every release filled in |
| `.nojekyll` | So a host that would otherwise process the site serves it as it is |

- Every page is plain HTML with its style inline and reads with **no script**. The one script, a
  copy button for the snippet, is optional: without it the button stays hidden and the snippet is
  plain text.
- With `-issuer` and `-identity`, every version's signature is verified for that identity, and a
  version that does not verify **fails the build**. The pages show the verified signer, and the
  snippets carry the same `registries:` entry. Without them, the site says signatures were not
  checked.
- `-alias` is the `registries:` key the snippets use (default: the namespace's last element).
  `-title` heads every page.
- The output is deterministic: the same namespace gives the same bytes, so a regenerated site
  changes only when something was published.
- Any static host serves it. kind-fragments rebuilds its catalog after every publish and deploys
  it to GitHub Pages: see its `publish-stack-fragment.yml`.

## serve

```sh
stack-fragments serve -dir /var/lib/fragments [-addr 127.0.0.1:5000] [-write-token-file token]
```

**Optional.** Nothing else in this CLI needs it: every other command works against any OCI
registry. `serve` is for tests and for self-hosting a namespace from one directory when you have
no registry. It serves the reference registry (see [registry.md](registry.md)). Reads are public;
pushes need the token when one is set. Serve anything but localhost behind a TLS-terminating
proxy.
