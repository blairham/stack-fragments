// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package format

import (
	"errors"
	"fmt"
	"strconv"

	"go.yaml.in/yaml/v3"
)

// Values are bound inputs, keyed by input name. Each value is a string, an
// int, a bool, a []any or a map[string]any, by its input's type.
type Values map[string]any

// Bind checks with against f's inputs and returns every input's value.
// Binding is strict both ways:
//
//   - a with: key the fragment does not declare is an error, never ignored,
//     since a typo'd key would otherwise render silently with the default;
//   - a required input with no value is an error;
//   - a value must have its input's shape. The only coercion undoes YAML
//     scalar quoting ("8080" for an int, "true" for a bool); a list given to
//     a string input is an error, not a join.
//
// name names the use in errors.
func (f *Fragment) Bind(name string, with map[string]*yaml.Node) (Values, error) {
	var p problems
	for _, k := range sortedKeys(with) {
		if _, ok := f.Inputs[k]; !ok {
			p.add("with."+k, "is not an input of %s (inputs: %v)", f.Name, f.InputNames())
		}
	}
	vals := Values{}
	for _, k := range f.InputNames() {
		in := f.Inputs[k]
		n, given := with[k]
		switch {
		case given:
		case in.Default != nil:
			n = in.Default
		case in.Required:
			p.add("with."+k, "is required by %s", f.Name)
			continue
		default:
			vals[k] = zero(in.Type)
			continue
		}
		v, err := convert(in.Type, n)
		if err != nil {
			p.add("with."+k, "%v", err)
			continue
		}
		vals[k] = v
	}
	if err := p.err(ErrBinding, name); err != nil {
		return nil, err
	}
	return vals, nil
}

// DefaultValue returns the value an unset input takes from its default, in
// the shape [Fragment.Bind] gives it, and whether the input has a default.
// [Decode] has already checked that a default fits its type.
func (in Input) DefaultValue() (any, bool) {
	if in.Default == nil {
		return nil, false
	}
	v, err := convert(in.Type, in.Default)
	if err != nil {
		return nil, false
	}
	return v, true
}

// zero is the value an optional input with no default takes.
func zero(typ string) any {
	switch typ {
	case TypeInt:
		return 0
	case TypeBool:
		return false
	case TypeList:
		return []any{}
	case TypeMap:
		return map[string]any{}
	default:
		return ""
	}
}

var errNull = errors.New("is null")

// convert reads n as a value of type typ.
func convert(typ string, n *yaml.Node) (any, error) {
	if n.Kind == yaml.ScalarNode && n.Tag == tagNull {
		return nil, fmt.Errorf("%w: a %s input needs a value", errNull, typ)
	}
	switch typ {
	case TypeString:
		if n.Kind != yaml.ScalarNode {
			return nil, fmt.Errorf("must be a string, not a %s", shape(n))
		}
		return n.Value, nil
	case TypeInt:
		return convertInt(n)
	case TypeBool:
		return convertBool(n)
	case TypeList:
		if n.Kind != yaml.SequenceNode {
			return nil, fmt.Errorf("must be a list, not a %s", shape(n))
		}
		var v []any
		if err := n.Decode(&v); err != nil {
			return nil, err
		}
		if v == nil {
			v = []any{}
		}
		return v, nil
	case TypeMap:
		if n.Kind != yaml.MappingNode {
			return nil, fmt.Errorf("must be a map, not a %s", shape(n))
		}
		v := map[string]any{}
		if err := n.Decode(&v); err != nil {
			return nil, err
		}
		return v, nil
	default:
		return nil, fmt.Errorf("unknown input type %q", typ)
	}
}

func convertInt(n *yaml.Node) (any, error) {
	if n.Kind != yaml.ScalarNode || (n.Tag != tagInt && !quoted(n)) {
		return nil, fmt.Errorf("must be an int, not a %s", shape(n))
	}
	i, err := strconv.ParseInt(n.Value, 10, 32)
	if err != nil {
		return nil, fmt.Errorf("must be an int, not %q", n.Value)
	}
	return int(i), nil
}

func convertBool(n *yaml.Node) (any, error) {
	if n.Kind != yaml.ScalarNode || (n.Tag != tagBool && !quoted(n)) {
		return nil, fmt.Errorf("must be true or false, not a %s", shape(n))
	}
	switch n.Value {
	case "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return nil, fmt.Errorf("must be true or false, not %q", n.Value)
	}
}

// quoted reports whether n is a string scalar written in quotes: the one
// form a coercion undoes.
func quoted(n *yaml.Node) bool {
	return n.Tag == tagStr && (n.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle)) != 0
}

func shape(n *yaml.Node) string {
	switch n.Kind {
	case yaml.SequenceNode:
		return "list"
	case yaml.MappingNode:
		return "map"
	default:
		switch n.Tag {
		case tagInt:
			return TypeInt
		case tagBool:
			return TypeBool
		case tagFloat:
			return "float"
		default:
			return "string"
		}
	}
}
