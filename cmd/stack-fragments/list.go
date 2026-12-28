// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"maps"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/hashicorp/cli"

	"github.com/blairham/stack-fragments/format"
	"github.com/blairham/stack-fragments/registry"
	"github.com/blairham/stack-fragments/source"
)

type listCommand struct{ ui cli.Ui }

func (c *listCommand) Synopsis() string { return "List a namespace's fragments from its index" }

func (c *listCommand) Help() string {
	return strings.TrimSpace(`
Usage: stack-fragments list [options] [<registry>/<namespace>]

  Lists each fragment a namespace has published, its latest version and
  its description, from the namespace's index: nothing but the registry
  is read. With no namespace, lists every OCI namespace the stack file's
  registries: name.

Options:
` + readHelp + `
`)
}

func (c *listCommand) Run(args []string) int {
	var f readFlags
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	fs.Usage = func() { c.ui.Output(c.Help()) }
	f.register(fs)
	pos, err := parseArgs(fs, args)
	if err != nil {
		return 1
	}
	if err := c.list(&f, pos); err != nil {
		c.ui.Error(err.Error())
		return 1
	}
	return 0
}

type namespaceRef struct{ registry, namespace string }

func (c *listCommand) list(f *readFlags, args []string) error {
	r, err := f.reader()
	if err != nil {
		return err
	}
	var refs []namespaceRef
	switch len(args) {
	case 0:
		if refs = stackNamespaces(r.consumer); len(refs) == 0 {
			return errors.New("list needs <registry>/<namespace>, or a stack file whose registries: name one")
		}
	case 1:
		reg, ns, perr := parseNamespace(args[0])
		if perr != nil {
			return perr
		}
		refs = []namespaceRef{{reg, ns}}
	default:
		return errors.New("list takes one <registry>/<namespace>")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var buf bytes.Buffer
	tw := newTable(&buf)
	tw.row("FRAGMENT", "LATEST", "DESCRIPTION")
	for _, ref := range refs {
		idx, ierr := r.browser.Index(ctx, ref.registry, ref.namespace)
		if ierr != nil {
			return ierr
		}
		for _, name := range slices.Sorted(maps.Keys(idx.Fragments)) {
			e := idx.Fragments[name]
			tw.row(ref.registry+"/"+ref.namespace+"/"+name, e.Latest, oneLine(e.Description, 72))
		}
	}
	if err := tw.flush(); err != nil {
		return err
	}
	c.ui.Output(strings.TrimRight(buf.String(), "\n"))
	return nil
}

// stackNamespaces returns the OCI namespaces a stack file's registries:
// name, sorted and without repeats.
func stackNamespaces(c *format.Consumer) []namespaceRef {
	seen := map[namespaceRef]bool{}
	var out []namespaceRef
	for _, k := range slices.Sorted(maps.Keys(c.Registries)) {
		s, err := source.Parse(strings.Replace(c.Registries[k].Template, format.NameSubstitution, "x", 1), "", nil)
		if err != nil || s.Kind != source.OCI {
			continue
		}
		ref := namespaceRef{s.Registry, registry.Namespace(s)}
		if ref.namespace != "" && !seen[ref] {
			seen[ref] = true
			out = append(out, ref)
		}
	}
	return out
}

// oneLine is s on one line, cut to at most n runes at a word.
func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	cut := string(r[:n-1])
	if i := strings.LastIndexByte(cut, ' '); i > n/2 {
		cut = cut[:i]
	}
	return cut + "…"
}
