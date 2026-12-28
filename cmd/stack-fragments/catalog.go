// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/hashicorp/cli"

	"github.com/blairham/stack-fragments/catalog"
	"github.com/blairham/stack-fragments/registry"
)

type catalogCommand struct{ ui cli.Ui }

func (c *catalogCommand) Synopsis() string {
	return "Build a static catalog site of a namespace's fragments"
}

func (c *catalogCommand) Help() string {
	return strings.TrimSpace(`
Usage: stack-fragments catalog [options] -out <directory> <registry>/<namespace>

  Builds a static site from the namespace's index and each version's
  metadata: a list of the fragments, then a page per fragment and per
  version with its inputs, requirements, versions, signer and a use:
  snippet to copy. Every page is plain HTML with its style inline and
  reads with no script. Any static host serves it; nothing else runs.

  With -issuer and -identity, every version's signature is verified for
  that identity, and a version that does not verify fails the build. The
  snippets then carry the same registries: entry.

Options:

  -out             The directory to write the site into. Required. Files
                   the site holds are replaced; nothing else is touched.
  -title           The site's title. Default: <registry>/<namespace>.
  -alias           The registries: key the snippets use. Default: the
                   namespace's last element.` + readHelp + `
`)
}

func (c *catalogCommand) Run(args []string) int {
	var (
		f                 readFlags
		out, title, alias string
	)
	fs := flag.NewFlagSet("catalog", flag.ContinueOnError)
	fs.Usage = func() { c.ui.Output(c.Help()) }
	f.register(fs)
	fs.StringVar(&out, "out", "", "")
	fs.StringVar(&title, "title", "", "")
	fs.StringVar(&alias, "alias", "", "")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return 1
	}
	if out == "" || len(pos) != 1 {
		c.ui.Error("catalog needs -out and one <registry>/<namespace>")
		return 1
	}
	if err := c.catalog(&f, pos[0], out, title, alias); err != nil {
		c.ui.Error(err.Error())
		return 1
	}
	return 0
}

func (c *catalogCommand) catalog(f *readFlags, arg, out, title, alias string) error {
	if f.offline {
		return errors.New("catalog reads the registry; it has no -offline")
	}
	reg, ns, err := parseNamespace(arg)
	if err != nil {
		return err
	}
	f.stack = "" // the catalog is the namespace's, never a consumer's
	r, err := f.reader()
	if err != nil {
		return err
	}
	o := catalog.Options{
		Client: r.client, Registry: reg, Namespace: ns, Alias: alias, Title: title,
		Generator: "stack-fragments " + version,
	}
	if f.identity != "" {
		o.Trust = &registry.Trust{Issuer: f.issuer, Identity: f.identity}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	site, err := catalog.Build(ctx, o)
	if err != nil {
		return err
	}
	for _, p := range slices.Sorted(maps.Keys(site)) {
		full := filepath.Join(out, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			return err
		}
		if err := os.WriteFile(full, site[p], 0o644); err != nil { //nolint:gosec // a public static site
			return err
		}
	}
	c.ui.Output(fmt.Sprintf("wrote %d files to %s", len(site), out))
	return nil
}
