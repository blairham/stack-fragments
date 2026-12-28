---
description: Build, vet, format-check and test stack-fragments.
allowed-tools: Bash(go build:*), Bash(go vet:*), Bash(gofmt:*), Bash(go test:*)
---

Run each step and report the first failure with its full output. Do not
summarize a failure: paste it.

```sh
go build ./...
go vet ./...
gofmt -l .          # must print nothing
go test -race ./... -count=1
```

Never run golangci-lint by hand, directly or via `pre-commit run --all-files`:
it runs as the pre-commit hook on every commit and in CI.

Tests never touch the network. A test that needs a git source creates the
repository under `t.TempDir()`; one that needs an OCI registry starts one
in-process.
