// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/hashicorp/cli"

	"github.com/blairham/stack-fragments/pack"
	"github.com/blairham/stack-fragments/registry"
)

const (
	defaultFulcio = "https://fulcio.sigstore.dev"
	defaultRekor  = "https://rekor.sigstore.dev"
)

type packCommand struct {
	ui  cli.Ui
	env func(string) string
}

func (c *packCommand) Synopsis() string { return "Publish a fragment and its local requirements" }

func (c *packCommand) Help() string {
	return strings.TrimSpace(`
Usage: stack-fragments pack [options] -to oci://<registry>/<namespace> <fragment.yaml>

  Publishes the fragment and every requirement it names by a relative path
  or self, requirements first, each under the namespace by its own name.
  A requirement takes its latest published version when its bytes are
  unchanged, else the next patch, else 0.1.0; references to it are
  rewritten to the published version.

Options:

  -to              Where to publish: oci://<registry>/<namespace>. Required.
  -version         The root fragment's version. Default: the requirement rule.
  -repo-root       The repository self paths are relative to. Default: ".".
  -plan            Print the plan and publish nothing.
  -sign            Sign every published fragment keylessly. Every requirement
                   must then already be released.
  -identity-token  The OIDC token to sign with. Default: $SIGSTORE_ID_TOKEN,
                   else the CI job's ambient token.
  -fulcio-url      Default: ` + defaultFulcio + `
  -rekor-url       Default: ` + defaultRekor + `
  -docker-config   Registry credentials file. Default: ~/.docker/config.json.
  -cache-dir       Default: the user cache directory.
  -plain-http      Talk HTTP to the registry (a local one).
`)
}

type packFlags struct {
	to, version, repoRoot, token, fulcio, rekor, dockerConfig, cacheDir string
	plan, sign, plainHTTP                                               bool
}

func (c *packCommand) flags(args []string) (*packFlags, []string, error) {
	f := &packFlags{}
	fs := flag.NewFlagSet("pack", flag.ContinueOnError)
	fs.Usage = func() { c.ui.Output(c.Help()) }
	fs.StringVar(&f.to, "to", "", "")
	fs.StringVar(&f.version, "version", "", "")
	fs.StringVar(&f.repoRoot, "repo-root", ".", "")
	fs.StringVar(&f.token, "identity-token", "", "")
	fs.StringVar(&f.fulcio, "fulcio-url", defaultFulcio, "")
	fs.StringVar(&f.rekor, "rekor-url", defaultRekor, "")
	fs.StringVar(&f.dockerConfig, "docker-config", "", "")
	fs.StringVar(&f.cacheDir, "cache-dir", "", "")
	fs.BoolVar(&f.plan, "plan", false, "")
	fs.BoolVar(&f.sign, "sign", false, "")
	fs.BoolVar(&f.plainHTTP, "plain-http", false, "")
	if err := fs.Parse(args); err != nil {
		return nil, nil, err
	}
	return f, fs.Args(), nil
}

func (c *packCommand) Run(args []string) int {
	f, rest, err := c.flags(args)
	if err != nil {
		return 1
	}
	if f.to == "" || len(rest) != 1 {
		c.ui.Error("pack needs -to and one fragment file")
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := c.pack(ctx, f, rest[0]); err != nil {
		c.ui.Error(err.Error())
		return 1
	}
	return 0
}

func (c *packCommand) pack(ctx context.Context, f *packFlags, file string) error {
	target, err := pack.ParseTarget(f.to)
	if err != nil {
		return err
	}
	client, err := c.client(f)
	if err != nil {
		return err
	}
	root, err := filepath.Abs(f.repoRoot)
	if err != nil {
		return err
	}
	plan, err := pack.Build(ctx, file, pack.Options{Registry: client, Target: target, RepoRoot: root, Version: f.version})
	if err != nil {
		return err
	}
	if f.plan {
		c.report(plan, "would publish")
		return nil
	}
	var signer pack.Signer
	if f.sign {
		token, terr := identityToken(ctx, f.token, c.env)
		if terr != nil {
			return terr
		}
		signer = registry.KeylessSigner{FulcioURL: f.fulcio, RekorURL: f.rekor, IDToken: token}
	}
	if err := pack.Publish(ctx, client, plan, signer); err != nil {
		return err
	}
	c.report(plan, "published")
	return nil
}

func (c *packCommand) client(f *packFlags) (*registry.Client, error) {
	cache := f.cacheDir
	if cache == "" {
		dir, err := os.UserCacheDir()
		if err != nil {
			return nil, err
		}
		cache = filepath.Join(dir, "stack-fragments")
	}
	cfg := f.dockerConfig
	if cfg == "" {
		if home, err := os.UserHomeDir(); err == nil {
			if p := filepath.Join(home, ".docker", "config.json"); fileExists(p) {
				cfg = p
			}
		}
	}
	return registry.New(registry.Options{CacheDir: cache, DockerConfig: cfg, PlainHTTP: f.plainHTTP})
}

func (c *packCommand) report(plan *pack.Plan, verb string) {
	for _, s := range plan.Steps {
		state := verb
		if s.Reused {
			state = "unchanged"
		}
		c.ui.Output(fmt.Sprintf("%-10s %s %s %s", state, s.Source.Canonical(), s.Version, s.Digest))
	}
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
