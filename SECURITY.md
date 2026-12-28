# Security Policy

## What stack-fragments can do

stack-fragments is a library, plus the plugin and tools built from it: each runs **as the program
that embeds or starts it**. What it does:

- **It fetches only the sources a consumer names.** A git source is a URL the stack file gives;
  an OCI source is a registry and repository the stack file gives. It never reads the environment,
  the working directory or the home directory to find one.
- **It runs `git` with an explicit environment** and refuses arguments that could be read as
  options, so a URL or ref cannot inject a flag.
- **Pins are immutable.** A lock holds a full commit or a full manifest digest; a malformed pin is
  refused, and a fragment moves only when the consumer runs an explicit update.
- **A fragment cannot choose where it runs.** Placement keys in a fragment are refused, and a
  path in the consuming repository may not escape it.
- **Expansion is bounded.** YAML alias expansion and the rendered size are limited, so an alias
  bomb is refused rather than rendered.

## Supported versions

stack-fragments is pre-stable (`v0.x`). Only the latest release receives fixes.

## Verifying a release

Releases are signed with [cosign](https://github.com/sigstore/cosign) keyless signing: the signature is tied to the
GitHub Actions workflow that built the release, not to a key someone could leak. `.github/workflows/release.yml`
runs the shared workflow in [blairham/.github](https://github.com/blairham/.github)
(`.github/workflows/go-release.yml`), so the signing identity is that shared workflow; the certificate also names this
repository. A release is built by a workflow running on `main` (release-please merges and tags, then calls it), so
the certificate names `main` as its ref and the release's commit as its SHA: pin the SHA, which ties the signature to
exactly that tag.

`checksums.txt` is signed; it lists the digest of the source archive. Verify the signature, then the archive against
it:

```sh
VERSION=v0.0.0
SHA=$(gh api "repos/blairham/stack-fragments/commits/$VERSION" --jq .sha)
cosign verify-blob \
  --certificate-identity-regexp '^https://github\.com/blairham/\.github/\.github/workflows/go-release\.yml@' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --certificate-github-workflow-repository blairham/stack-fragments \
  --certificate-github-workflow-sha "$SHA" \
  --bundle checksums.txt.sigstore.json checksums.txt
sha256sum --check --ignore-missing checksums.txt
```

Go modules are also pinned by the [Go checksum database](https://sum.golang.org): `go get` refuses a tag whose
content changed.

## Reporting a vulnerability

Report it privately through
[Security → Report a vulnerability](https://github.com/blairham/stack-fragments/security/advisories/new),
not in a public issue.
