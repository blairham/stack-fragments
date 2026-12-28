// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/blairham/plugin-registry/trustroot"
	"github.com/sigstore/sigstore-go/pkg/root"

	"github.com/blairham/stack-fragments/browse"
	"github.com/blairham/stack-fragments/format"
	"github.com/blairham/stack-fragments/registry"
	"github.com/blairham/stack-fragments/resolve"
	"github.com/blairham/stack-fragments/source"
	"github.com/blairham/stack-fragments/source/git"
)

// defaultStackFile is the stack file a reading command uses when there is
// one in the working directory and -stack names none.
const defaultStackFile = "stack.yaml"

// flagsRegistry names the registries: entry -issuer and -identity add.
const flagsRegistry = "_flags"

// readFlags are the flags of the commands that read fragments: list, show,
// render, validate and catalog.
type readFlags struct {
	stack       string
	issuer      string
	identity    string
	trustedRoot string
	clientFlags
	offline bool
}

const readHelp = `
  -stack           A stack file whose registries: expand short names and
                   name the identities signatures must carry, and whose
                   lock pins versions. Default: ./stack.yaml when present.
  -issuer          With -identity: the OIDC issuer signatures of the
                   source's namespace must carry.
  -identity        With -issuer: the signer identity, as a registries:
                   entry writes it ({name} and {version} are replaced).
  -trusted-root    A Sigstore trusted root file. Default: the embedded
                   public-good root.
  -offline         Read only the cache: the last index read, and fragments
                   and signatures read before.` + clientHelp

func (f *readFlags) register(fs *flag.FlagSet) {
	f.clientFlags.register(fs)
	fs.StringVar(&f.stack, "stack", "", "")
	fs.StringVar(&f.issuer, "issuer", "", "")
	fs.StringVar(&f.identity, "identity", "", "")
	fs.StringVar(&f.trustedRoot, "trusted-root", "", "")
	fs.BoolVar(&f.offline, "offline", false, "")
}

// reader is what the reading commands share.
type reader struct {
	browser  *browse.Browser
	consumer *format.Consumer
	client   *registry.Client
	stack    string
	resolve  resolve.Options
	offline  bool
}

func (f *readFlags) reader() (*reader, error) {
	if (f.issuer == "") != (f.identity == "") {
		return nil, errors.New("-issuer and -identity are given together")
	}
	o, err := f.options()
	if err != nil {
		return nil, err
	}
	if o.TrustedMaterial, err = trusted(f.trustedRoot); err != nil {
		return nil, err
	}
	client, err := registry.New(o)
	if err != nil {
		return nil, err
	}
	b, err := browse.New(browse.Options{Client: client, CacheDir: o.CacheDir, Offline: f.offline})
	if err != nil {
		return nil, err
	}
	g, err := git.New(git.Options{CacheDir: filepath.Join(o.CacheDir, "git"), Env: os.Environ()})
	if err != nil {
		return nil, err
	}
	r := &reader{
		browser: b, client: client, offline: f.offline, consumer: &format.Consumer{},
		resolve: resolve.Options{Git: g, OCI: b.OCI()},
	}
	r.stack = f.stack
	if r.stack == "" && fileExists(defaultStackFile) {
		r.stack = defaultStackFile
	}
	if r.stack != "" {
		data, rerr := os.ReadFile(filepath.Clean(r.stack))
		if rerr != nil {
			return nil, rerr
		}
		if r.consumer, _, err = format.Split(r.stack, data, format.Limits{}); err != nil {
			return nil, err
		}
	}
	return r, nil
}

func trusted(path string) (root.TrustedMaterial, error) {
	if path == "" {
		return trustroot.Default()
	}
	return trustroot.FromFile(path)
}

// target is a fragment a command was pointed at.
type target struct {
	// regs are the registries: entries the flags add.
	regs    map[string]format.Registry
	written string
	version string
	spec    source.Spec
}

// target reads <source>[@<version>]: a short name through the stack file's
// registries:, oci://<registry>/<repository>, <registry>/<repository>, a
// git URL or a local path. With -issuer and -identity, the source's
// namespace must carry signatures by that identity.
func (f *readFlags) target(r *reader, arg string) (*target, error) {
	written, ver := splitVersion(arg)
	if !strings.Contains(written, "://") && strings.Count(written, "/") >= 2 {
		if host, _, _ := strings.Cut(written, "/"); strings.ContainsAny(host, ".:") || host == "localhost" {
			written = "oci://" + written
		}
	}
	s, err := source.Parse(written, "", r.consumer.Registries)
	if err != nil {
		return nil, err
	}
	t := &target{written: written, version: ver, spec: s}
	if f.identity != "" {
		if s.Kind != source.OCI {
			return nil, fmt.Errorf("-issuer and -identity apply to an OCI source, not %s", s.Canonical())
		}
		t.regs = map[string]format.Registry{flagsRegistry: {
			Template: "oci://" + s.Registry + "/" + namespacePrefix(s) + format.NameSubstitution,
			Issuer:   f.issuer, Identity: f.identity,
		}}
	}
	return t, nil
}

func namespacePrefix(s source.Spec) string {
	if ns := registry.Namespace(s); ns != "" {
		return ns + "/"
	}
	return ""
}

// splitVersion splits <source>@<version>. Only an @ after the last / is a
// version, so user@host: git sources keep theirs.
func splitVersion(arg string) (string, string) {
	i := strings.LastIndexByte(arg, '@')
	if i < 0 || i < strings.LastIndexByte(arg, '/') {
		return arg, ""
	}
	return arg[:i], arg[i+1:]
}

// trusts says whether t's source must carry a signature: a registries:
// entry, the stack file's or the flags', names an identity for it.
func (r *reader) trusts(t *target) bool {
	if t.spec.Kind != source.OCI {
		return false
	}
	regs := map[string]format.Registry{}
	for k, v := range r.consumer.Registries {
		regs[k] = v
	}
	for k, v := range t.regs {
		regs[k] = v
	}
	for _, reg := range regs {
		if reg.Identity == "" {
			continue
		}
		s, err := source.Parse(strings.Replace(reg.Template, format.NameSubstitution, registry.Name(t.spec), 1), "", nil)
		if err == nil && s.Canonical() == t.spec.Canonical() {
			return true
		}
	}
	return false
}

// table lays out rows in aligned columns, keeping the first write error.
type table struct {
	w   *tabwriter.Writer
	err error
}

func newTable(out io.Writer) *table { return &table{w: tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)} }

func (t *table) row(cells ...string) {
	if t.err == nil {
		_, t.err = io.WriteString(t.w, strings.Join(cells, "\t")+"\n")
	}
}

func (t *table) flush() error {
	if t.err != nil {
		return t.err
	}
	return t.w.Flush()
}

// parseArgs parses fs over args and returns the positional arguments,
// taking flags after them too: render <source> --with k=v.
func parseArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		rest := fs.Args()
		if len(rest) == 0 {
			return pos, nil
		}
		pos = append(pos, rest[0])
		args = rest[1:]
	}
}
