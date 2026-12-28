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

	"github.com/blairham/stack-spec/stack"
	"github.com/hashicorp/cli"
	"go.yaml.in/yaml/v3"

	"github.com/blairham/stack-fragments/format"
	"github.com/blairham/stack-fragments/resolve"
)

type validateCommand struct{ ui cli.Ui }

func (c *validateCommand) Synopsis() string {
	return "Check a fragment, or a stack file's uses, for format and binding errors"
}

func (c *validateCommand) Help() string {
	return strings.TrimSpace(`
Usage: stack-fragments validate [options] [<fragment file> | <stack file>]

  Checks a file and reports every problem with its location, as
  <file>:<line>:<column>: <key path>: <message>. Writes nothing.

  A fragment file is decoded with every static check (header, inputs and
  defaults, tokens, placement keys), then, when it has no required input,
  rendered with its defaults, with its requirements resolved and bound.

  A stack file has each fragment its use: names resolved, bound to its
  with: values and rendered, as a resolution would (the lock's pins are
  used; nothing is added to it), and the rest of it decoded by stack-spec.

  With no file: ./fragment.yaml, else ./stack.yaml.

Options:
` + readHelp + `
`)
}

func (c *validateCommand) Run(args []string) int {
	var f readFlags
	fs := flag.NewFlagSet("validate", flag.ContinueOnError)
	fs.Usage = func() { c.ui.Output(c.Help()) }
	f.register(fs)
	pos, err := parseArgs(fs, args)
	if err != nil {
		return 1
	}
	if len(pos) > 1 {
		c.ui.Error("validate takes one file")
		return 1
	}
	file := defaultStackFile
	switch {
	case len(pos) == 1:
		file = pos[0]
	case fileExists("fragment.yaml"):
		file = "fragment.yaml"
	}
	msg, err := c.validate(&f, file)
	if err != nil {
		c.ui.Error(err.Error())
		return 1
	}
	c.ui.Output(msg)
	return 0
}

// isFragment says whether data is a fragment document rather than a
// stack file: its kind says so.
func isFragment(data []byte) bool {
	var doc yaml.Node
	if yaml.Unmarshal(data, &doc) != nil || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return false
	}
	m := doc.Content[0]
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == "kind" {
			return m.Content[i+1].Value == format.Kind
		}
	}
	return false
}

func (c *validateCommand) validate(f *readFlags, file string) (string, error) {
	data, err := os.ReadFile(filepath.Clean(file))
	if err != nil {
		return "", err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if isFragment(data) {
		return c.validateFragment(ctx, f, file, data)
	}
	return c.validateStack(ctx, f, file, data)
}

func (c *validateCommand) validateFragment(
	ctx context.Context,
	f *readFlags,
	file string,
	data []byte,
) (string, error) {
	frag, err := format.Decode(file, data, format.Limits{})
	if err != nil {
		return "", located(err, file, data, "")
	}
	for _, name := range frag.InputNames() {
		if frag.Inputs[name].Required {
			return fmt.Sprintf("%s: ok (format only: input %s is required, so it was not rendered)", file, name), nil
		}
	}
	f.stack = "" // a fragment is checked on its own, never for a consumer
	r, err := f.reader()
	if err != nil {
		return "", err
	}
	abs, err := filepath.Abs(file)
	if err != nil {
		return "", err
	}
	res, err := resolve.Render(ctx, r.resolve, resolve.RenderRequest{InspectRequest: resolve.InspectRequest{
		Source: abs, RepoRoot: filepath.Dir(abs),
	}})
	if err != nil {
		return "", located(err, file, data, "render.")
	}
	return fmt.Sprintf("%s: ok (rendered with its defaults: %s)", file, count(len(res.Overlays), "document")), nil
}

func (c *validateCommand) validateStack(ctx context.Context, f *readFlags, file string, data []byte) (string, error) {
	consumer, rest, err := format.Split(file, data, format.Limits{})
	if err != nil {
		return "", located(err, file, data, "")
	}
	if _, derr := stack.Decode(file, rest); derr != nil {
		return "", derr
	}
	if len(consumer.Use) == 0 {
		return file + ": ok (no use:)", nil
	}
	f.stack = file
	r, err := f.reader()
	if err != nil {
		return "", err
	}
	res, err := resolve.Resolve(ctx, r.resolve, resolve.Request{StackFile: file, Mode: resolve.Ensure, DryRun: true})
	if err != nil {
		return "", located(err, file, data, "")
	}
	msg := fmt.Sprintf("%s: ok (%s, %s)", file, count(len(consumer.Use), "use"), count(len(res.Overlays), "document"))
	if len(res.Changes) > 0 {
		msg += fmt.Sprintf("; a resolution would add %s to the lock", count(len(res.Changes), "pin"))
	}
	return msg, nil
}

// located rewrites a format error's problems as <file>:<line>:<col>:
// lines, for the problems that sit in data. A problem in another document
// (a required fragment's) keeps that document's name. strip is the prefix
// the error names this file's uses with ("render." when the file was
// rendered as one).
func located(err error, file string, data []byte, strip string) error {
	var fe *format.Error
	if !errors.As(err, &fe) {
		return err
	}
	// The problem's paths are relative to this file when the error names
	// the file, or to one of its uses (use[0], or render.requires[0] when
	// the file was rendered as a use).
	prefix, here := "", fe.Name == file
	if rest, ok := strings.CutPrefix(fe.Name, strip); !here && strip != "" && ok {
		prefix, here = rest+".", true
	} else if !here && strings.HasPrefix(fe.Name, "use[") {
		prefix, here = fe.Name+".", true
	}
	lines := make([]string, 0, len(fe.Problems))
	for _, p := range fe.Problems {
		path := prefix + p.Path
		if line, col, ok := format.Locate(data, path); here && ok {
			lines = append(lines, fmt.Sprintf("%s:%d:%d: %s: %s", file, line, col, path, p.Message))
			continue
		}
		lines = append(lines, fmt.Sprintf("%s: %s", fe.Name, p.String()))
	}
	return fmt.Errorf("%w\n%s", fe.Kind, strings.Join(lines, "\n"))
}

// count is n words, the word plural unless n is 1.
func count(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}
