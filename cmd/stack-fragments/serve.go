// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"flag"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/hashicorp/cli"

	"github.com/blairham/stack-fragments/registry/server"
)

type serveCommand struct{ ui cli.Ui }

func (c *serveCommand) Synopsis() string {
	return "Serve the reference fragment registry from a directory"
}

func (c *serveCommand) Help() string {
	return strings.TrimSpace(`
Usage: stack-fragments serve -dir <directory> [options]

  Serves the OCI distribution API a fragment registry needs, storing
  everything under one directory. Reads are public; pushing needs the write
  token when one is set. Put it behind a TLS-terminating proxy to serve
  anything but localhost.

Options:

  -dir               Where everything is stored. Required.
  -addr              Listen address. Default: 127.0.0.1:5000.
  -write-token-file  A file holding the token pushes must present.
`)
}

func (c *serveCommand) Run(args []string) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.Usage = func() { c.ui.Output(c.Help()) }
	dir := fs.String("dir", "", "")
	addr := fs.String("addr", "127.0.0.1:5000", "")
	tokenFile := fs.String("write-token-file", "", "")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	if *dir == "" {
		c.ui.Error("serve needs -dir")
		return 1
	}
	if err := c.serve(*dir, *addr, *tokenFile); err != nil {
		c.ui.Error(err.Error())
		return 1
	}
	return 0
}

func (c *serveCommand) serve(dir, addr, tokenFile string) error {
	o := server.Options{Dir: dir}
	if tokenFile != "" {
		b, err := os.ReadFile(filepath.Clean(tokenFile))
		if err != nil {
			return err
		}
		o.WriteToken = strings.TrimSpace(string(b))
	}
	h, err := server.New(o)
	if err != nil {
		return err
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", addr)
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	c.ui.Output("serving " + dir + " on http://" + ln.Addr().String())
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdown); err != nil {
		return err
	}
	if err := <-done; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
