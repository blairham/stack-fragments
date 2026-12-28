// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package format is the fragment format: the document a fragment is
// written in ([FormatVersion]), its typed inputs, strict binding of a
// consumer's with: values, ${input:<name>} tokens, the refusal of placement
// keys, and the limits that bound what a document may expand to.
//
// It is the part of stack-fragments compiled into the tools that use
// fragments, so it holds no network, git or registry code. Nothing here
// touches the process: documents come in as bytes and leave as bytes.
//
// A fragment's body is a stack-spec stack overlay. Rendering substitutes
// the bound inputs into it and returns plain stack-spec YAML, with no
// fragment header, so a rendered fragment is never mistaken for a fragment.
package format
