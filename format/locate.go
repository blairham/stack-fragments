// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package format

import (
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Locate returns the line and column, counted from 1, of the key path a
// [Problem] names (such as inputs.port.type or use[0].with.port) in data:
// the key's position for a mapping entry, the item's for a list index. ok
// is false when data does not parse or holds no such path; the position is
// then that of the deepest part of the path that is present.
func Locate(data []byte, path string) (line, col int, ok bool) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil || len(doc.Content) == 0 {
		return 0, 0, false
	}
	n := doc.Content[0]
	line, col = n.Line, n.Column
	if path == "" {
		return line, col, true
	}
	for _, seg := range segments(path) {
		next, at := step(n, seg)
		if next == nil {
			return line, col, false
		}
		n, line, col = next, at.Line, at.Column
	}
	return line, col, true
}

// step follows one path segment from n: a key in a mapping, or [i] in a
// list. It returns the node reached and the node whose position to report.
func step(n *yaml.Node, seg string) (*yaml.Node, *yaml.Node) {
	if i, isIndex := index(seg); isIndex {
		if n.Kind != yaml.SequenceNode || i >= len(n.Content) {
			return nil, nil
		}
		return n.Content[i], n.Content[i]
	}
	if n.Kind != yaml.MappingNode {
		return nil, nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == seg {
			return n.Content[i+1], n.Content[i]
		}
	}
	return nil, nil
}

// segments splits a key path into keys and [i] indexes.
func segments(path string) []string {
	var out []string
	for part := range strings.SplitSeq(path, ".") {
		for part != "" {
			open := strings.IndexByte(part, '[')
			switch {
			case open < 0:
				out = append(out, part)
				part = ""
			case open > 0:
				out = append(out, part[:open])
				part = part[open:]
			default:
				end := strings.IndexByte(part, ']')
				if end < 0 {
					out = append(out, part)
					part = ""
					continue
				}
				out = append(out, part[:end+1])
				part = part[end+1:]
			}
		}
	}
	return out
}

func index(seg string) (int, bool) {
	if !strings.HasPrefix(seg, "[") || !strings.HasSuffix(seg, "]") {
		return 0, false
	}
	i, err := strconv.Atoi(seg[1 : len(seg)-1])
	return i, err == nil && i >= 0
}
