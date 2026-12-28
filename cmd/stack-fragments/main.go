// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Command stack-fragments packs and publishes fragments and serves the
// reference fragment registry.
package main

import (
	"os"

	"github.com/hashicorp/cli"
)

// version is set at build time.
var version = "dev"

func main() {
	os.Exit(run(os.Args[1:], &cli.BasicUi{Reader: os.Stdin, Writer: os.Stdout, ErrorWriter: os.Stderr}))
}

func run(args []string, ui cli.Ui) int {
	c := cli.NewCLI("stack-fragments", version)
	c.Args = args
	c.Commands = map[string]cli.CommandFactory{
		"catalog":       func() (cli.Command, error) { return &catalogCommand{ui: ui}, nil },
		"index":         func() (cli.Command, error) { return &indexCommand{ui: ui}, nil },
		"index rebuild": func() (cli.Command, error) { return &indexRebuildCommand{ui: ui}, nil },
		"list":          func() (cli.Command, error) { return &listCommand{ui: ui}, nil },
		"pack":          func() (cli.Command, error) { return &packCommand{ui: ui, env: os.Getenv}, nil },
		"render":        func() (cli.Command, error) { return &renderCommand{ui: ui}, nil },
		"show":          func() (cli.Command, error) { return &showCommand{ui: ui}, nil },
		"validate":      func() (cli.Command, error) { return &validateCommand{ui: ui}, nil },
		"serve":         func() (cli.Command, error) { return &serveCommand{ui: ui}, nil },
		"version":       func() (cli.Command, error) { return &versionCommand{ui: ui}, nil },
	}
	c.HelpWriter = os.Stdout
	code, err := c.Run()
	if err != nil {
		ui.Error(err.Error())
		return 1
	}
	return code
}

type versionCommand struct{ ui cli.Ui }

func (c *versionCommand) Help() string     { return "Usage: stack-fragments version" }
func (c *versionCommand) Synopsis() string { return "Print the version" }
func (c *versionCommand) Run([]string) int {
	c.ui.Output("stack-fragments " + version)
	return 0
}
