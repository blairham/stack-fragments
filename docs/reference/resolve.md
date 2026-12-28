# Resolution

Package [`resolve`](https://pkg.go.dev/github.com/blairham/stack-fragments/resolve).

`resolve.Resolve` reads a stack file's `use:` list and returns one rendered stack overlay per
fragment, in merge order, keeping the consumer's lock beside the stack file.

## Order and edges

- A fragment's requirements resolve before it, so overlays come out requirements first: the order
  a stack-spec merge needs.
- A requirement's `with:` may hold the requiring fragment's tokens; they are substituted before
  the requirement is bound, so values pass down.
- With `order: true` (the default), each service the requiring fragment declares gets a
  `dependsOn` on each service the requirement declares, with condition `ready` when that service
  declares readiness, else `started`. An edge the fragment wrote itself is kept.
- A service both declare is a **patch** of the requirement's and gets no edge. `order: false`
  adds none.

## One fragment, one stack

- A fragment used more than once in a stack (by the consumer or as a requirement) is rendered once
  when every use binds the same values, and refused as a conflict when they differ.
- A source has one pin per stack: a second use whose version the pin does not allow is a conflict.
- A requirement cycle is a conflict.
- The state is per call; nothing is cached between stacks except the git and OCI caches, which are
  keyed by pin.

## Sources inside fragments

- `self` inside a git fragment is the same repository at the same pin, at a repo-relative path. It
  takes no version and no lock entry of its own.
- `self` inside a local fragment, or in the stack file, is the consuming repository.
- A relative local path inside a local fragment is relative to that fragment's directory. A
  published (git or OCI) fragment cannot name a local path.

## Lock modes

| Mode | Missing pin | Pin the use no longer allows | Unused pin |
|---|---|---|---|
| `Locked` | `ErrNotLocked` | `ErrStale` | `ErrStale` |
| `Ensure` | selected and added | re-selected | kept |
| `Update` | selected and added | re-selected | dropped |

`Update` re-selects every source, or only those `UpdateOnly` names (by lock key or as written).
With `Offline`, a source must be locked and its tree cached: nothing touches the network.

## Inspecting one fragment

`resolve.Inspect` reads the one fragment a use would name, decoded but not rendered, with the same
sources, signature checks and limits. Given the consumer's stack file it uses that file's
`registries:` and its lock's pin; a source the lock does not pin takes the version a resolution
would select now. It never writes the lock.

## Limits

Each fragment is bounded by the format's limits; all overlays of one stack together by
`max-total-bytes` (8 MiB by default).
