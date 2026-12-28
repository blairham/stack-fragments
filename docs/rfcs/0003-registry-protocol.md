# RFC 0003: a fragment registry anyone can host

- **Status:** decided 2026-12-28

## Problem

People will publish fragments for their own services and run their own registries. The registry
must be something any OCI registry can serve, with signatures a consumer can check without trusting
the registry.

## Decision

- **One fragment version is one OCI image manifest:**
  - `artifactType` `application/vnd.stack-fragments.fragment.v1`;
  - config `application/vnd.stack-fragments.fragment.config.v1+json`: name, version, format
    version and requirements;
  - one layer `application/vnd.stack-fragments.fragment.layer.v1.tar+gzip`: `fragment.yaml` and any
    files it carries.
- **Repository** `<registry>/<namespace>/<name>`; the **tag** is the version. A `+suffix` is written
  `_suffix`, since `+` is not legal in a tag, and the client maps it back.
- **Operations:** publish (push and sign), list versions (the tags list), latest (the highest
  version with a given suffix), fetch (manifest by digest, then the layer) and verify.
- **Index:** a signed JSON artifact at `<registry>/<namespace>/index:latest` lists fragments,
  versions and digests, for discovery and for registries without the tags API.
- **Signatures** are keyless and bound to the tag: the certificate names the publishing workflow at
  `refs/tags/<name>/v<version>`. They are attached as OCI referrers. A consumer sets the trusted
  issuer and identity per namespace, in `registries:`, and the signer is recorded in the lock.
- **Reference server:** `stack-fragments serve -dir <path>`, a small OCI distribution server
  (blobs, manifests, tags and referrers) on local disk. Tests start it in-process.

## Options weighed

| Option | Against |
|---|---|
| Fragments inside the plugin registry | Couples two release cadences; one host's trust identity |
| A bespoke HTTP API | Every host must run custom software |
| **OCI artifacts plus an index** | Tags cannot hold `+`, so suffixes are mapped |
