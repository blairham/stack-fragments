# Signing

Package [`registry`](https://pkg.go.dev/github.com/blairham/stack-fragments/registry): `Sign`,
`Verify`, `Trust` and `KeylessSigner`.

## Signing

A published fragment manifest is signed keylessly: an ephemeral key, a short-lived certificate
from a Fulcio instance for the publisher's OIDC identity (a CI job's), and an entry in a Rekor
transparency log. The result is a sigstore bundle (`application/vnd.dev.sigstore.bundle.v0.3+json`)
stored as an OCI referrer of the manifest, so any registry with the referrers API, or its tag
fallback, holds it beside the fragment. The library takes the OIDC token and the service URLs as
options; it reads no environment.

Because a signature is bound to one release's tag (see *Trust*), a signed
[`pack`](cli.md#pack) publishes only fragments released by their own tag: every requirement in
the closure must already be published, unchanged, at its own version. A changed requirement is
refused before anything is published, naming the tag to release it from. An unsigned pack has
no such rule.

## Trust

A consumer names who signs a namespace in its `registries:` entry:

```yaml
registries:
  acme:
    template: oci://registry.example.dev/acme/{name}
    issuer: https://token.example.dev
    identity: https://git.example.dev/acme/fragments/.github/workflows/publish.yml
```

- `identity` and `issuer` come together; one without the other is refused.
- The certificate's subject must equal `identity` with `@refs/tags/{name}/v{version}` appended,
  so a signature made by one version's release can never vouch for another version. An identity
  that holds `{version}` is used as written, with `{name}` and `{version}` replaced: a repository
  that tags `stack/{name}/v{version}` writes
  `…/publish.yml@refs/tags/stack/{name}/v{version}`.
- The issuer must match exactly.

## Verification

- A source a trusted entry covers (its template, given the source's name, is that source) must
  carry a valid signature by that identity on **every** resolve, offline included: an unsigned
  fragment is `ErrUnsigned`, one signed only by others is `ErrUntrusted`.
- A signature must prove a transparency log entry, and a time from it at which the certificate
  was valid.
- The verified subject is recorded in the lock entry's `signer`. A change of signer is a lock
  change, so `Locked` mode refuses it.
- Signatures are cached by manifest digest, so verification works offline once a fragment has
  been fetched. The trusted root (certificate authorities and logs) is an option: the
  public-good root, or a private one.
- Sources no trusted entry covers are not verified.
