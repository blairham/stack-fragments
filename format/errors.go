// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package format

import (
	"errors"
	"fmt"
	"strings"
)

// ErrNotFragment reports a document whose header is not a fragment of this
// format: a missing or wrong apiVersion or kind.
var ErrNotFragment = errors.New("not a fragment")

// ErrInvalid is what every [*Error] unwraps to.
var ErrInvalid = errors.New("invalid fragment")

// ErrBinding reports with: values that do not fit a fragment's inputs.
var ErrBinding = errors.New("invalid with")

// ErrPlacement reports a fragment that sets a key saying where or on what a
// service runs, which is the consumer's choice.
var ErrPlacement = errors.New("fragment sets placement")

// ErrLimit reports a document or a rendering larger than a limit allows.
var ErrLimit = errors.New("limit exceeded")

// Problem is one thing wrong with a document, at a key path such as
// inputs.port.type or stack.services.web.ports[0].host.
type Problem struct {
	Path    string
	Message string
}

func (p Problem) String() string {
	if p.Path == "" {
		return p.Message
	}
	return p.Path + ": " + p.Message
}

// Error carries every problem found in one document, so a fragment's author
// sees them all at once.
type Error struct {
	// Kind is the sentinel the error unwraps to besides [ErrInvalid].
	Kind error
	// Name names the document, as the caller gave it.
	Name     string
	Problems []Problem
}

func (e *Error) Error() string {
	var b strings.Builder
	b.WriteString(e.Name)
	b.WriteString(": ")
	b.WriteString(e.Kind.Error())
	if len(e.Problems) == 1 {
		b.WriteString(": ")
		b.WriteString(e.Problems[0].String())
		return b.String()
	}
	for _, p := range e.Problems {
		b.WriteString("\n  - ")
		b.WriteString(p.String())
	}
	return b.String()
}

// Unwrap returns the error's kind and [ErrInvalid].
func (e *Error) Unwrap() []error { return []error{e.Kind, ErrInvalid} }

// LimitError reports which limit was exceeded, and by how much.
type LimitError struct {
	// Limit is the limit's name, as [Limits] spells it: max-nodes,
	// max-document-bytes or max-rendered-bytes.
	Limit string
	Max   int64
	Got   int64
}

func (e *LimitError) Error() string {
	return fmt.Sprintf("%s: %d exceeds the %s limit of %d", ErrLimit, e.Got, e.Limit, e.Max)
}

// Unwrap returns [ErrLimit].
func (e *LimitError) Unwrap() error { return ErrLimit }

// problems collects problems while a document is read.
type problems struct {
	list []Problem
}

func (p *problems) add(path, format string, args ...any) {
	p.list = append(p.list, Problem{Path: path, Message: fmt.Sprintf(format, args...)})
}

func (p *problems) err(kind error, name string) error {
	if len(p.list) == 0 {
		return nil
	}
	return &Error{Kind: kind, Name: name, Problems: p.list}
}
