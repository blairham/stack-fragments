// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/blairham/stack-fragments/registry"
)

// clientFlags are the flags every command that talks to a registry takes.
type clientFlags struct {
	dockerConfig, cacheDir string
	plainHTTP              bool
}

const clientHelp = `
  -docker-config   Registry credentials file. Default: ~/.docker/config.json.
  -cache-dir       Default: the user cache directory.
  -plain-http      Talk HTTP to the registry (a local one).`

func (f *clientFlags) register(fs *flag.FlagSet) {
	fs.StringVar(&f.dockerConfig, "docker-config", "", "")
	fs.StringVar(&f.cacheDir, "cache-dir", "", "")
	fs.BoolVar(&f.plainHTTP, "plain-http", false, "")
}

// cache returns the cache directory: the flag's, else the user cache
// directory's stack-fragments.
func (f *clientFlags) cache() (string, error) {
	if f.cacheDir != "" {
		return f.cacheDir, nil
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "stack-fragments"), nil
}

// options returns the registry client's options, without trusted material.
func (f *clientFlags) options() (registry.Options, error) {
	cache, err := f.cache()
	if err != nil {
		return registry.Options{}, err
	}
	cfg := f.dockerConfig
	if cfg == "" {
		if home, err := os.UserHomeDir(); err == nil {
			if p := filepath.Join(home, ".docker", "config.json"); fileExists(p) {
				cfg = p
			}
		}
	}
	return registry.Options{CacheDir: cache, DockerConfig: cfg, PlainHTTP: f.plainHTTP}, nil
}

func (f *clientFlags) client() (*registry.Client, error) {
	o, err := f.options()
	if err != nil {
		return nil, err
	}
	return registry.New(o)
}

// parseNamespace reads <registry>/<namespace>, with or without oci://.
func parseNamespace(s string) (reg, ns string, err error) {
	rest := strings.TrimSuffix(strings.TrimPrefix(s, "oci://"), "/")
	reg, ns, _ = strings.Cut(rest, "/")
	if reg == "" || ns == "" || !strings.ContainsAny(reg, ".:") && reg != "localhost" {
		return "", "", fmt.Errorf("%q is not <registry>/<namespace>", s)
	}
	return reg, ns, nil
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
