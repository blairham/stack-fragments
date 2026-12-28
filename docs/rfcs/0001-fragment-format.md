# RFC 0001: the fragment format

- **Status:** decided 2026-12-28
- **Format version:** `stack-fragments/v1alpha1`

## Problem

Stacks need shared service definitions that are written once, take typed inputs, and render to
something every engine already reads. Earlier fragment systems rendered text templates into one
engine's file format, so an input could inject keys, the result was tied to one engine, and a
typo'd input rendered silently with its default.

## Decision

A fragment is a YAML document:

```yaml
apiVersion: stack-fragments/v1alpha1   # wrong or missing: refused
kind: Fragment
name: kafka
description: One Kafka broker.
inputs:
  port:   {type: int, default: 9092}
  topics: {type: list, default: []}
  heap:   {type: string, required: true}
requires:
  - source: example/zookeeper
    version: ^0.3
    with: {tick: "${input:heap}"}
    order: true                          # the default
stack:                                   # a stack-spec stack overlay
  services:
    kafka:
      image: example.dev/kafka:3
      environment: {PORT: "${input:port}", TOPICS: "${input:topics}"}
      ports: [{container: "${input:port}"}]
```

- **Inputs** have a type (string, int, bool, list, map) and are required or have a default, never
  both. An unknown type is an error.
- **Binding `with:` is strict both ways.** An undeclared key is an error, never ignored; a missing
  required input is an error. Coercion only undoes YAML scalar quoting (`"8080"` to int, `"true"`
  to bool) and never converts between shapes.
- **Tokens** are `${input:<name>}`. A value that is exactly one token keeps the input's type; a
  token in text becomes text, with a list joined by commas. A token in a map key, an unterminated
  token and a token naming no declared input are refused when the document is read. Other `${...}`
  forms are left alone.
- **The output is a plain stack-spec stack document** with no fragment header, so a merged result
  is never mistaken for a fragment. Services keep the names written in the fragment.
- **Requirements** may pass the requiring fragment's tokens down in their `with:`. `order: true`
  (the default) makes the requiring fragment's services depend on the requirement's; `order: false`
  is for a peer. A service the requirer also declares is a patch of the requirement's service and
  adds no ordering edge, so there are no cycles and no overwritten dependency lists.
- **Placement keys are refused,** naming every key path, sorted: the stack's `name`, every
  stack-level engine block, a port's `host`, and the node and platform keys of the `kubernetes`
  and `compose` service blocks. Where and on what a service runs, and which host port it takes, is
  the consumer's choice.
- **Limits:** alias expansion is counted before decoding (anchors and merge keys work; an alias
  bomb is refused), and the document and the rendered output are bounded in size. Each error names
  the limit.
- **Consumers** write a top-level `use:` list and `registries:` map in their stack file. The format
  library splits them off, keeping line numbers, before stack-spec decodes the rest, so stack-spec
  needed no change.

## Known gaps, accepted

The fragment formats that came before had features, outputs, capabilities and text templates. This
format has none of them, by decision:

- **Features** become separate fragments: an optional UI beside a broker is its own fragment and its
  own `use:`.
- **Outputs and capabilities** become fixed service names that a consumer references.
- **Templates** are replaced by tokens, which are data and cannot inject keys.

Each can be added later without breaking a v1alpha1 document.

## Options weighed

| Option | Against |
|---|---|
| Keep text templates rendering to compose | Injection, one engine only, silent typos |
| Render to each engine's format | One fragment per engine; the merge differs per engine |
| **Render to the stack-spec model** | Engines that need more than the model wait for stack-spec to gain it |
