# AGENTS.md: stack-fragments

Guidance for AI coding agents working in this repo. `CLAUDE.md` imports it. The workspace-wide
`AGENTS.md` one level up applies too; this file wins on conflict.

## Project overview

Reusable fragments of `github.com/blairham/stack-spec` stacks: the fragment format, resolution
(git, OCI, local path and the consuming repository itself), pinning in a per-consumer lock, a
registry protocol anyone can host (OCI artifacts plus an index, with a reference server and a
client), and `pack`, which builds publishable fragments. The resolver ships as a plugin-registry
plugin; only a small format library (types, format version, lock schema, no network code) is
compiled into the tools that use fragments. Module `github.com/blairham/stack-fragments`, Go 1.27.

**Pre-release.** The module is `v0`: breaking changes are allowed until `v1`.

## Quick reference

| | |
| --- | --- |
| `make build` | `go build ./...` |
| `make test` | `go test -race ./...` (no network) |
| `make fmt` / `make vet` / `make tidy` | gofumpt, `go vet`, `go mod tidy` |

## Design decisions

- **The library never touches the process.** No environment reads, standard streams, `os.Exit`,
  signals, working directory or `$HOME`. Paths, credentials and the environment a child process
  gets come from options. A child process always gets an explicit `Cmd.Env`. `context.Context` is
  the only way to cancel.
- **Binding is strict both ways.** An undeclared `with:` key and a missing required input are
  errors; nothing is ignored or converted between shapes.
- **Rendering is data, never text templates,** and pure: the same fragment bytes and inputs give
  the same output, offline.
- **Pins are immutable** (a full commit or manifest digest) and move only on an explicit update.

## Conventions

- Go, gofumpt, golangci-lint v2 via the pre-commit hook (never by hand); SPDX header on every
  `.go` file. American English, no em dashes in prose.
- No names of other tools, organizations or their services in code, comments, tests or history:
  examples use neutral names (`example.dev`, `web`, `db`).
- The baseline's synced files (`.golangci.yml`, `.pre-commit-config.yaml`, `.gitleaks.toml`,
  `.yamllint.yml`, `.editorconfig`, `.github/renovate.json5`, `.github/CODEOWNERS`, the Scorecard and
  CodeQL workflows) are rendered by `blairham/.github`'s `make sync REPO=stack-fragments`; never
  hand-edit them. It is listed in `repos.yml` there, so the weekly drift check covers it.

## CI/CD

- `ci.yml` calls `blairham/.github`'s `go-ci.yml` (Pre-commit, Build and test, Fuzz); its checks
  report as `CI / <job>`.
- `pr-title.yml` requires a Conventional Commit title: it is the changelog entry and the bump.
- Releases are release-please's (`release-please.yml`): merging its `chore(main): release X.Y.Z`
  pull request tags and calls `release.yml`, which runs `go-release.yml`. Until the binaries land
  it is a library, so nothing is built: the release is the tagged source archive, a signed
  `checksums.txt` and provenance. The first release is `v0.0.0`.
- The repository needs the same settings as the other release-please repos: the
  `RELEASE_APP_CLIENT_ID` variable, the `RELEASE_APP_PRIVATE_KEY` secret, private vulnerability
  reporting, and a `main` ruleset requiring the CI, CodeQL and PR title checks.

## Testing

- `go test -race ./...` needs no network. Files a test reads or writes live under `t.TempDir()`;
  tests never read the real home directory or environment.
- Git sources are tested against repositories the test creates; OCI sources against a registry the
  test starts in-process.
- New functionality comes with tests in the same pull request; a bug fix with the test that would
  have caught it.
