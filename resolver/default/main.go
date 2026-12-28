// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Command fragment-resolver is the default fragment resolver plugin. A host
// launches it; run by hand it says so and exits.
package main

import (
	"fmt"
	"os"

	"github.com/blairham/stack-fragments/resolver"
	"github.com/blairham/stack-fragments/resolver/default/internal/server"
)

func main() {
	if !resolver.Launched() {
		fmt.Fprintln(os.Stderr, "fragment-resolver is a plugin: a tool that uses stack fragments launches it")
		os.Exit(1)
	}
	resolver.Serve(&server.Server{Environ: os.Environ()})
}
