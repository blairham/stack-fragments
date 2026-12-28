# The fragment format

Package [`format`](https://pkg.go.dev/github.com/blairham/stack-fragments/format). The decision and
its reasons are [RFC 0001](../rfcs/0001-fragment-format.md).

## Document

| Key | Required | What |
|---|---|---|
| `apiVersion` | yes | `stack-fragments/v1alpha1` |
| `kind` | yes | `Fragment` |
| `name` | yes | lowercase letters, digits and `-`; what the fragment's address ends with |
| `description` | no | for people |
| `inputs` | no | name → input |
| `requires` | no | list of requirements |
| `stack` | yes | a stack-spec stack overlay; may not set `apiVersion` |

An **input** has `type` (`string`, `int`, `bool`, `list`, `map`), and `required: true` or a
`default`, or neither (it then takes the type's zero value), and an optional `description`. Input
names start with a letter and hold letters, digits, `-` and `_`.

A **requirement** has `source` (required), `version`, `path`, `with` and `order` (default `true`).

## Binding

| `with:` | Result |
|---|---|
| a key the fragment does not declare | refused, naming the fragment's inputs |
| a required input left out | refused |
| `"8080"` for an `int`, `"true"` for a `bool` | accepted: quoting undone |
| `8080` or `true` for a `string` | accepted as the text written |
| a list for a `string`, a map for a `list`, `yes` for a `bool` | refused |
| `null` | refused |

## Tokens

| Written | Renders as |
|---|---|
| `port: ${input:port}` | the input's value, with its type (`port: 5432`) |
| `URL: "db://${input:host}:${input:port}"` | text (`db://db:5432`) |
| `TAGS: "${input:tags}"` inside text | the list joined with commas |
| a map inside text | refused at render |
| `"${input:x}": ...` (a map key) | refused at decode |
| `"${input:x"` | refused at decode: unterminated |
| `${input:nope}` | refused at decode: no such input |
| `${HOME}`, `${secret:pw}` | left alone |

## Placement keys

Refused in a fragment, each named by its key path, sorted (`format.PlacementKeys` lists them):

- `stack.name`, `stack.compose`, `stack.kubernetes`
- `stack.services.*.ports[].host`
- `stack.services.*.compose.{network_mode,platform,runtime}`
- `stack.services.*.kubernetes.{affinity,nodeName,nodeSelector,priorityClassName,runtimeClassName,tolerations,topologySpreadConstraints}`

## Limits

| Limit | Default | Bounds |
|---|---|---|
| `max-nodes` | 10,000 | nodes once every alias is expanded, counted before decoding |
| `max-document-bytes` | 1 MiB | a document as read |
| `max-rendered-bytes` | 1 MiB | one rendered fragment |

Anchors, aliases and merge keys are expanded before anything else reads the document, so the
rendered output, which stack-spec reads, holds none.

## Consumer keys

A stack file's top-level `use:` and `registries:` are split off by `format.Split` before stack-spec
decodes the rest. Lines keep their numbers, so stack-spec's errors still point at the right line.

```yaml
registries:
  acme: "https://git.example.dev/acme/fragments.git//{name}/fragment.yaml"
  corp: {template: "oci://registry.example.dev/corp/{name}", identity: "^https://example\\.dev/", issuer: "https://issuer.example.dev"}
use:
  - source: acme/kafka
    version: ^1.2+arm
    with: {heap: 1g}
  - source: self
    path: fragments/web
```

A registry template holds `{name}` exactly once.
