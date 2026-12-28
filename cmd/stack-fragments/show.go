// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/hashicorp/cli"

	"github.com/blairham/stack-fragments/format"
	"github.com/blairham/stack-fragments/resolve"
	"github.com/blairham/stack-fragments/source"
)

type showCommand struct{ ui cli.Ui }

func (c *showCommand) Synopsis() string {
	return "Show a fragment's description, inputs, requirements and versions"
}

func (c *showCommand) Help() string {
	return strings.TrimSpace(`
Usage: stack-fragments show [options] <source>[@<version>]

  Shows one fragment as resolution would read it: the version a use with
  that version would select (or the stack file's lock pins), its digest,
  the signer its signature was verified for, its description, inputs and
  requirements, and every published version.

  <source> is what a use: writes (a short name through the stack file's
  registries:, oci://<registry>/<repository>, a git URL, a local path), or
  <registry>/<repository>. A namespace whose registries: entry names an
  identity, or -issuer and -identity, must carry a valid signature by it.

Options:
` + readHelp + `
`)
}

func (c *showCommand) Run(args []string) int {
	var f readFlags
	fs := flag.NewFlagSet("show", flag.ContinueOnError)
	fs.Usage = func() { c.ui.Output(c.Help()) }
	f.register(fs)
	pos, err := parseArgs(fs, args)
	if err != nil {
		return 1
	}
	if len(pos) != 1 {
		c.ui.Error("show needs one <source>[@<version>]")
		return 1
	}
	out, err := c.show(&f, pos[0])
	if err != nil {
		c.ui.Error(err.Error())
		return 1
	}
	c.ui.Output(out)
	return 0
}

func (c *showCommand) show(f *readFlags, arg string) (string, error) {
	r, err := f.reader()
	if err != nil {
		return "", err
	}
	t, err := f.target(r, arg)
	if err != nil {
		return "", err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	in, err := resolve.Inspect(ctx, r.resolve, resolve.InspectRequest{
		StackFile: r.stack, Source: t.written, Version: t.version, Registries: t.regs,
	})
	if err != nil {
		return "", err
	}
	var versions []string
	if t.spec.Kind == source.OCI {
		if versions, err = r.browser.Versions(ctx, t.spec); err != nil {
			return "", err
		}
	}
	signer := in.Signer
	switch {
	case signer != "":
		signer += " (verified)"
	case t.spec.Kind == source.OCI && !r.trusts(t):
		signer = "not verified: no registries: entry or -identity names one for this namespace"
	default:
		signer = "none required"
	}
	return describe(in, versions, signer)
}

// describe lays out what show prints.
func describe(in *resolve.Inspected, versions []string, signer string) (string, error) {
	var b bytes.Buffer
	frag := in.Fragment
	head := frag.Name
	if in.Version != "" {
		head += " " + in.Version
	}
	b.WriteString(head + "\n\n")
	tw := newTable(&b)
	tw.row("  source", in.Source)
	if in.Pin != "" {
		tw.row("  pin", in.Pin)
	}
	tw.row("  signer", signer)
	if len(versions) > 0 {
		tw.row("  versions", strings.Join(versions, ", "))
	}
	if err := tw.flush(); err != nil {
		return "", err
	}
	if frag.Description != "" {
		b.WriteString("\n" + wrap(frag.Description, 76, "") + "\n")
	}
	b.WriteString("\nInputs:\n")
	if len(frag.Inputs) == 0 {
		b.WriteString("  none\n")
	} else {
		tw = newTable(&b)
		tw.row("  NAME", "TYPE", "DEFAULT", "DESCRIPTION")
		for _, name := range frag.InputNames() {
			i := frag.Inputs[name]
			tw.row("  "+name, i.Type, defaultText(i), oneLine(i.Description, 60))
		}
		if err := tw.flush(); err != nil {
			return "", err
		}
	}
	b.WriteString("\nRequires:\n")
	if len(frag.Requires) == 0 {
		b.WriteString("  none\n")
	}
	for _, r := range frag.Requires {
		line := "  " + r.Source
		if r.Path != "" {
			line += " (" + r.Path + ")"
		}
		if r.Version != "" {
			line += " " + r.Version
		}
		b.WriteString(line + "\n")
	}
	lines := strings.Split(strings.TrimRight(b.String(), "\n"), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " ")
	}
	return strings.Join(lines, "\n"), nil
}

// defaultText is how show prints an input's default: required, a JSON
// value, or nothing.
func defaultText(in format.Input) string {
	if in.Required {
		return "(required)"
	}
	v, ok := in.DefaultValue()
	if !ok {
		return ""
	}
	if s, isString := v.(string); isString {
		return s
	}
	j, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(j)
}

// wrap fills s to width columns, each line after the indent.
func wrap(s string, width int, indent string) string {
	var b strings.Builder
	n := 0
	for _, word := range strings.Fields(s) {
		switch {
		case n == 0:
			b.WriteString(indent)
			n = len(indent)
		case n+1+len(word) > width:
			b.WriteString("\n" + indent)
			n = len(indent)
		default:
			b.WriteByte(' ')
			n++
		}
		b.WriteString(word)
		n += len(word)
	}
	return b.String()
}
