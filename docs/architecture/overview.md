# Architecture overview

stack-fragments has three parts, split so that a fix to resolution ships once:

- **The format library** is the only part compiled into the tools that use fragments: the
  document types, the format version and the lock schema. It has no network code.
- **The resolver** reads a stack file's fragment uses, resolves each source to an immutable pin,
  writes the lock, and renders each fragment with its inputs. It ships as a
  [plugin-registry](https://github.com/blairham/plugin-registry) plugin: a tool launches it, passes
  the stack file and the lock path, and gets back rendered stack files in merge order.
- **The registry protocol** lets anyone host fragments: OCI artifacts plus an index, signed
  keyless. This repository carries a reference server and a client.

`pack` builds publishable fragments and publishes a fragment together with its requirements.

The rendered output is plain [stack-spec](https://github.com/blairham/stack-spec) stack files, so
every engine that reads a stack reads a stack that uses fragments, with nothing new to learn.
