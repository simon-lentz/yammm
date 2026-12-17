package schema

import (
	"regexp"

	"github.com/simon-lentz/yammm/internal/expr"
	"github.com/simon-lentz/yammm/location"
)

func init() {
	expr.InvariantExpression = func(inv any) expr.Expression {
		return inv.(Invariant).expr //nolint:errcheck // each caller passes an Invariant
	}
	expr.PatternRegexp = func(constraint any) *regexp.Regexp {
		return constraint.(PatternConstraint).compiled //nolint:errcheck // each caller passes a PatternConstraint
	}
}

// Invariant is a boolean expression attached to a type, compiled at load and evaluated at instance
// validation. Its name is the failure message and also its identity: a subtype's invariant overrides an
// inherited one of the same name.
type Invariant struct{ *invariantState }

// IsZero reports whether the handle names no record.
func (i Invariant) IsZero() bool { return i.invariantState == nil }

type invariantState struct {
	name string
	text string // the expression as [Invariant.Expression] returns it
	expr expr.Expression
	span location.Span
	doc  string
}

func newInvariant(name, text string, e expr.Expression, span location.Span, doc string) Invariant {
	return Invariant{&invariantState{
		name: name,
		text: text,
		expr: e,
		span: span,
		doc:  doc,
	}}
}

// Name returns the message displayed when the invariant evaluates to false.
func (i Invariant) Name() string {
	return i.name
}

// Expression returns the invariant's expression as its author wrote it, with comments removed. A gap between
// two tokens is one line break when it holds one, else one space. Parsing the text again gives the same
// expression.
func (i Invariant) Expression() string {
	return i.text
}

func (i Invariant) Span() location.Span {
	return i.span
}

func (i Invariant) Documentation() string {
	return i.doc
}
