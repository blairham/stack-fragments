// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package format

import (
	"slices"
	"strconv"

	"go.yaml.in/yaml/v3"
)

// YAML tags this package reads and writes.
const (
	tagStr   = "!!str"
	tagInt   = "!!int"
	tagBool  = "!!bool"
	tagFloat = "!!float"
	tagNull  = "!!null"
	tagMap   = "!!map"
	tagMerge = "!!merge"
)

// keyAPIVersion is the key a fragment's and a stack's version sit under.
const keyAPIVersion = "apiVersion"

// lookup returns the value of key in mapping n, or nil.
func lookup(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

// mapping reads mapping n strictly: every key must be one of fields, and an
// unknown key is a problem naming the keys allowed.
func mapping(n *yaml.Node, path string, p *problems, fields map[string]func(*yaml.Node, string)) {
	if n.Kind != yaml.MappingNode {
		p.add(path, "must be a mapping")
		return
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i].Value, n.Content[i+1]
		kp := joinPath(path, k)
		f, ok := fields[k]
		if !ok {
			p.add(kp, "is not a known key (known: %v)", sortedKeys(fields))
			continue
		}
		f(v, kp)
	}
}

// entries calls fn for each entry of mapping n, in the order written.
func entries(n *yaml.Node, path string, p *problems, fn func(key string, v *yaml.Node, path string)) {
	if n.Kind != yaml.MappingNode {
		p.add(path, "must be a mapping")
		return
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k := n.Content[i].Value
		fn(k, n.Content[i+1], joinPath(path, k))
	}
}

func scalar(n *yaml.Node, path string, p *problems) string {
	if n.Kind != yaml.ScalarNode || n.Tag == tagNull {
		p.add(path, "must be a string")
		return ""
	}
	return n.Value
}

func boolean(n *yaml.Node, path string, p *problems) bool {
	if n.Kind != yaml.ScalarNode || n.Tag != tagBool {
		p.add(path, "must be true or false")
		return false
	}
	b, err := strconv.ParseBool(n.Value)
	if err != nil {
		p.add(path, "must be true or false")
	}
	return b
}

func joinPath(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

func indexPath(path string, i int) string { return path + "[" + strconv.Itoa(i) + "]" }

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
