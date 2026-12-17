package expr

import (
	"regexp"
	"slices"
)

// InvariantExpression returns a schema.Invariant's tree, and panics on any other argument. The schema package
// sets it once, in its init, so a read takes no lock. It takes any because this package sits below schema.
var InvariantExpression func(inv any) Expression

// PatternRegexp returns a schema.PatternConstraint's compiled pattern, or nil for a constraint that holds
// none, and panics on any other argument. The schema package sets it once, in its init, so a read takes no
// lock.
var PatternRegexp func(constraint any) *regexp.Regexp

// SelfVariable is the name bound to the instance under evaluation. The completer refuses a member of this
// name.
const SelfVariable = "self"

// Expression is a node of the expression tree: an [SExpr], a [*Literal] or an [Op].
type Expression interface {
	expression()
}

// SExpr is an operation and its operands: (+ 1 2) is SExpr{Op("+"), Literal{1}, Literal{2}}.
type SExpr []Expression

// Op returns the operation name, or "" when the first element is no Op or there is none.
func (e SExpr) Op() string {
	if len(e) == 0 {
		return ""
	}
	if op, ok := e[0].(Op); ok {
		return string(op)
	}
	return ""
}

// Children returns a copy of the operands.
func (e SExpr) Children() []Expression {
	if len(e) <= 1 {
		return nil
	}
	return slices.Clone(e[1:])
}

func (SExpr) expression() {}

// Literal is a literal value. Val is nil, a string, int64, float64, bool or *regexp.Regexp, or a call's
// []Expression arguments or []string parameter names.
type Literal struct {
	Val any
}

// NewLiteral wraps val in a [*Literal], and returns a val that is one already.
func NewLiteral(val any) Expression {
	if lit, ok := val.(*Literal); ok {
		return lit
	}
	return &Literal{Val: val}
}

func (*Literal) expression() {}

// Op is an operation name: an operator's spelling, a builtin's name, or one of "-x" (unary minus), "?"
// (conditional), "$" (variable), "p" (property), "." (member), "@" (index) and "[]" (list).
type Op string

func (Op) expression() {}

// StringLiteral returns the string a [*Literal] wraps, and false for any other node.
func StringLiteral(expr Expression) (string, bool) {
	lit, ok := expr.(*Literal)
	if !ok {
		return "", false
	}
	str, ok := lit.Val.(string)
	return str, ok
}

// ArgsLiteral returns the call arguments a [*Literal] wraps, and false for any other node.
func ArgsLiteral(expr Expression) ([]Expression, bool) {
	if expr == nil {
		return nil, false
	}
	lit, ok := expr.(*Literal)
	if !ok {
		return nil, false
	}
	args, ok := lit.Val.([]Expression)
	return args, ok
}

// ParamsLiteral returns the lambda parameter names a [*Literal] wraps, and false for any other node.
func ParamsLiteral(expr Expression) ([]string, bool) {
	if expr == nil {
		return nil, false
	}
	lit, ok := expr.(*Literal)
	if !ok {
		return nil, false
	}
	params, ok := lit.Val.([]string)
	return params, ok
}
