# Sources and versions

Packages [`source`](https://pkg.go.dev/github.com/blairham/stack-fragments/source),
[`source/git`](https://pkg.go.dev/github.com/blairham/stack-fragments/source/git) and
[`version`](https://pkg.go.dev/github.com/blairham/stack-fragments/version).

## Source grammar

| `source:` | Kind | Lock key |
|---|---|---|
| `acme/kafka` (a registry named `acme`) | whatever its template expands to | the expansion's |
| `someone/redis` (no registry named `someone`) | git `https://github.com/someone/redis` | `git+https://github.com/someone/redis` |
| `https://git.example.dev/a/b.git` | git, file `fragment.yaml` at the root | `git+https://git.example.dev/a/b.git` |
| `https://git.example.dev/a/b.git//db` or `path: db` | git, file `db/fragment.yaml` | `git+https://git.example.dev/a/b.git//db/fragment.yaml` |
| `git@git.example.dev:a/b.git`, `ssh://…`, `git+https://…` | git | `git+<url>` |
| `oci://registry.example.dev/acme/db` | OCI | `oci://registry.example.dev/acme/db` |
| `./fragments/db` | local, relative to the stack file | not locked |
| `self` with `path: fragments/web` | the consuming repository | not locked |

- A **registry template** holds `{name}` once; a short `<namespace>/<name>` replaces it with
  `<name>`. A template can point anywhere, and name another file (`…//{name}/stack-fragment.yaml`).
- A path naming a `.yaml` or `.yml` file is that file; otherwise it is a directory holding
  `fragment.yaml`.
- **Refused:** a tag or digest in an OCI source (the version belongs in `version:` and the pin in
  the lock), a path with an OCI source, a self path that is absolute or escapes the repository
  (also through a symlink), a source or path starting with `-`, a URL carrying a password, and a
  scheme other than https, http, ssh, git or file.

## Versions

- Tags are `v<semver>` for a fragment at a repository's root, and `<dir>/v<semver>` for one in a
  directory.
- Constraints: empty or `*` (the highest), `1.2.3`, `1.2` (`~1.2`), `^1.2`, `~1.2`, and comparators
  (`>=1.0 <2.0`). Pre-releases are selected only by a constraint naming one.
- **Suffix:** a version's build metadata is its variant (`1.3.0+arm`). `^1+arm`, `^1 +arm` select
  the same versions and share one lock key; a constraint with no suffix selects only versions
  without one.
- **A literal ref wins first:** a full commit hash, then a tag named exactly as written (with or
  without the fragment's directory prefix), then a branch. Only then is the text read as a
  constraint, so a tag named `v1.x` is that tag, not a range.

## Git

- `ls-remote` is the only network call on the resolve path, and it is skipped when the source is
  locked and its tree is cached: resolution then works offline.
- A fetch is a bare, blob-less clone (`--filter=blob:none`), once per repository; the fragment's
  directory at the pinned commit is extracted into a cache keyed by commit.
- A commit no longer at a branch or tag tip is fetched by hash, or failing that, by fetching every
  tag and branch.
- git runs with only the environment the tool passes, plus `GIT_TERMINAL_PROMPT=0`. A private
  repository without credentials fails with an error naming the repository and the fix, not git's
  own message.
