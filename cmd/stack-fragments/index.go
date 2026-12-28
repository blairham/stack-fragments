// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"flag"
	"fmt"
	"maps"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/hashicorp/cli"
)

type indexCommand struct{ ui cli.Ui }

func (c *indexCommand) Synopsis() string { return "Maintain a namespace's index" }
func (c *indexCommand) Help() string {
	return strings.TrimSpace(`
Usage: stack-fragments index <subcommand> [options] [args]

  Maintains the index a namespace publishes at
  <registry>/<namespace>/index:latest.

Subcommands:

  rebuild    Rebuild the index from what the registry holds
`)
}
func (c *indexCommand) Run([]string) int { return cli.RunResultHelp }

type indexRebuildCommand struct{ ui cli.Ui }

func (c *indexRebuildCommand) Synopsis() string {
	return "Rebuild a namespace's index from what the registry holds"
}

func (c *indexRebuildCommand) Help() string {
	return strings.TrimSpace(`
Usage: stack-fragments index rebuild [options] <registry>/<namespace> [<name>...]

  Rebuilds the namespace's index from the registry: every fragment the
  index lists plus the names given, each with every version its repository
  has tagged, read from the fragments themselves. A fragment with no
  published version is left out.

  A registry has no portable way to list repositories, so name a fragment
  the index has lost. Publishers that may run at once publish with
  "pack -no-index" and leave the index to one serialized rebuild.

Options:
` + clientHelp + `
`)
}

func (c *indexRebuildCommand) Run(args []string) int {
	var f clientFlags
	fs := flag.NewFlagSet("index rebuild", flag.ContinueOnError)
	fs.Usage = func() { c.ui.Output(c.Help()) }
	f.register(fs)
	if err := fs.Parse(args); err != nil {
		return 1
	}
	if fs.NArg() < 1 {
		c.ui.Error("index rebuild needs <registry>/<namespace>")
		return 1
	}
	reg, ns, err := parseNamespace(fs.Arg(0))
	if err != nil {
		c.ui.Error(err.Error())
		return 1
	}
	client, err := f.client()
	if err != nil {
		c.ui.Error(err.Error())
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	idx, digest, err := client.RebuildIndex(ctx, reg, ns, fs.Args()[1:])
	if err != nil {
		c.ui.Error(err.Error())
		return 1
	}
	for _, name := range slices.Sorted(maps.Keys(idx.Fragments)) {
		e := idx.Fragments[name]
		c.ui.Output(fmt.Sprintf("%-24s %s", name, strings.Join(e.Versions, ", ")))
	}
	c.ui.Output(fmt.Sprintf("wrote %s/%s/index:latest %s", reg, ns, digest))
	return 0
}
