// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package format

import (
	"slices"

	"github.com/blairham/stack-spec/stack"
	"go.yaml.in/yaml/v3"
)

// Placement keys say where or on what a service runs. That is the
// consumer's choice, so a fragment that sets one is refused.
var (
	// stackPlacement are stack-level keys: the stack's name, and every
	// stack-level engine block (see stack.BlockKinds).
	stackPlacement = []string{"name"}
	// servicePlacement are keys inside a service's engine blocks, by block.
	servicePlacement = map[stack.BlockKind][]string{
		stack.Kubernetes: {
			"affinity", "nodeName", "nodeSelector", "priorityClassName",
			"runtimeClassName", "tolerations", "topologySpreadConstraints",
		},
		stack.Compose: {"network_mode", "platform", "runtime"},
	}
)

// PlacementKeys returns the placement keys this package refuses, as key
// paths under a fragment's stack: with * for any service and [] for any
// port.
func PlacementKeys() []string {
	keys := make([]string, 0, 16)
	for _, k := range stackPlacement {
		keys = append(keys, "stack."+k)
	}
	for _, b := range stack.BlockKinds() {
		keys = append(keys, "stack."+string(b))
	}
	keys = append(keys, "stack.services.*.ports[].host")
	for _, b := range stack.BlockKinds() {
		for _, k := range servicePlacement[b] {
			keys = append(keys, "stack.services.*."+string(b)+"."+k)
		}
	}
	slices.Sort(keys)
	return keys
}

// placementKeys returns the key paths of every placement key set in s,
// sorted.
func placementKeys(s *yaml.Node) []string {
	if s == nil {
		return nil
	}
	var found []string
	for _, k := range stackPlacement {
		if lookup(s, k) != nil {
			found = append(found, "stack."+k)
		}
	}
	for _, b := range stack.BlockKinds() {
		if lookup(s, string(b)) != nil {
			found = append(found, "stack."+string(b))
		}
	}
	services := lookup(s, "services")
	if services != nil && services.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(services.Content); i += 2 {
			found = append(found, servicePlacementKeys(services.Content[i].Value, services.Content[i+1])...)
		}
	}
	slices.Sort(found)
	return found
}

func servicePlacementKeys(name string, svc *yaml.Node) []string {
	var found []string
	base := "stack.services." + name
	if ports := lookup(svc, "ports"); ports != nil && ports.Kind == yaml.SequenceNode {
		for i, p := range ports.Content {
			if lookup(p, "host") != nil {
				found = append(found, indexPath(base+".ports", i)+".host")
			}
		}
	}
	for _, b := range stack.BlockKinds() {
		block := lookup(svc, string(b))
		for _, k := range servicePlacement[b] {
			if lookup(block, k) != nil {
				found = append(found, base+"."+string(b)+"."+k)
			}
		}
	}
	return found
}
