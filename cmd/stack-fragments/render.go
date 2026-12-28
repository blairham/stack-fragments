// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/hashicorp/cli"
	"go.yaml.in/yaml/v3"

	"github.com/blairham/stack-fragments/resolve"
)

type renderCommand struct{ ui cli.Ui }

func (c *renderCommand) Synopsis() string { return "Render a fragment locally, as a use would" }

func (c *renderCommand) Help() string {
	return strings.TrimSpace(`
Usage: stack-fragments render [options] <source>[@<version>] [-with k=v ...] [-f values.yaml]

  Renders one fragment, and every fragment it requires, as a use: with
  these values would, and prints the stack-spec documents in merge order,
  requirements first. Binding is resolution's: a key the fragment does not
  declare, a missing required input or a value of the wrong shape is an
  error. Signatures are checked as resolution checks them. Nothing is
  written: a source the stack file's lock does not pin takes the version a
  resolution would select now.

Options:

  -with k=v        One input's value, read as YAML (8080 is an int, [a, b] a
                   list). Repeat it; it wins over -f.
  -f               A YAML file mapping inputs to values, as a use's with:.` + readHelp + `
`)
}

// withFlag collects -with k=v.
type withFlag []string

func (w *withFlag) String() string { return strings.Join(*w, ",") }

func (w *withFlag) Set(v string) error {
	if k, _, ok := strings.Cut(v, "="); !ok || k == "" {
		return fmt.Errorf("%q is not k=v", v)
	}
	*w = append(*w, v)
	return nil
}

func (c *renderCommand) Run(args []string) int {
	var (
		f      readFlags
		with   withFlag
		values string
	)
	fs := flag.NewFlagSet("render", flag.ContinueOnError)
	fs.Usage = func() { c.ui.Output(c.Help()) }
	f.register(fs)
	fs.Var(&with, "with", "")
	fs.StringVar(&values, "f", "", "")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return 1
	}
	if len(pos) != 1 {
		c.ui.Error("render needs one <source>[@<version>]")
		return 1
	}
	out, err := c.render(&f, pos[0], values, with)
	if err != nil {
		c.ui.Error(err.Error())
		return 1
	}
	c.ui.Output(out)
	return 0
}

func (c *renderCommand) render(f *readFlags, arg, values string, with []string) (string, error) {
	vals, err := withValues(values, with)
	if err != nil {
		return "", err
	}
	r, err := f.reader()
	if err != nil {
		return "", err
	}
	t, err := f.target(r, arg)
	if err != nil {
		return "", err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	res, err := resolve.Render(ctx, r.resolve, resolve.RenderRequest{
		InspectRequest: resolve.InspectRequest{
			StackFile: r.stack, RepoRoot: cwd, Source: t.written, Version: t.version, Registries: t.regs,
		},
		With: vals,
	})
	if err != nil {
		return "", err
	}
	docs := make([]string, 0, len(res.Overlays))
	for _, o := range res.Overlays {
		head := "# " + o.Source
		if o.Version != "" {
			head += " " + o.Version
		}
		if o.Pin != "" {
			head += " " + o.Pin
		}
		docs = append(docs, head+"\n"+strings.TrimRight(string(o.Content), "\n"))
	}
	return strings.Join(docs, "\n---\n"), nil
}

// withValues reads a values file, then -with k=v over it, into a use's
// with: map.
func withValues(file string, with []string) (map[string]*yaml.Node, error) {
	vals, err := valuesFile(file)
	if err != nil {
		return nil, err
	}
	for _, kv := range with {
		k, v, _ := strings.Cut(kv, "=")
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(v), &doc); err != nil {
			return nil, fmt.Errorf("-with %s: %w", kv, err)
		}
		switch {
		case len(doc.Content) == 0:
			vals[k] = &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: ""}
		case doc.Content[0].Kind == yaml.MappingNode && !strings.HasPrefix(strings.TrimSpace(v), "{"):
			return nil, errors.New("-with " + kv + ": write a map value in braces, {a: 1}")
		default:
			vals[k] = doc.Content[0]
		}
	}
	return vals, nil
}

// valuesFile reads a YAML file mapping inputs to values; empty file names
// none.
func valuesFile(file string) (map[string]*yaml.Node, error) {
	vals := map[string]*yaml.Node{}
	if file == "" {
		return vals, nil
	}
	data, err := os.ReadFile(filepath.Clean(file))
	if err != nil {
		return nil, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	if len(doc.Content) == 0 {
		return vals, nil
	}
	m := doc.Content[0]
	if m.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s: a values file maps inputs to values", file)
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		vals[m.Content[i].Value] = m.Content[i+1]
	}
	return vals, nil
}
