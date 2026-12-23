package eval

import (
	"context"
	"fmt"
	"regexp"

	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/internal/expr"
	"github.com/simon-lentz/yammm/internal/value"
)

// Evaluator evaluates compiled expressions. It is stateless and safe for concurrent use.
type Evaluator struct{}

// NewEvaluator returns an Evaluator.
func NewEvaluator() *Evaluator {
	return &Evaluator{}
}

// EvaluateBool returns the expression's boolean value under scope. Nil reads as false, and any other value is
// an error. It returns ctx's error when ctx ends it.
func (e *Evaluator) EvaluateBool(ctx context.Context, expression expr.Expression, scope *Scope) (bool, error) {
	result, err := e.evaluate(ctx, expression, scope)
	if err != nil {
		return false, err
	}
	if result == nil {
		return false, nil
	}
	b, ok := result.(bool)
	if !ok {
		return false, fmt.Errorf("evaluates to %s, and an invariant evaluates to a boolean", described(result))
	}
	return b, nil
}

// evaluate takes a tree the loader accepted, so every node has the shape the parser gives it.
func (e *Evaluator) evaluate(ctx context.Context, expression expr.Expression, scope *Scope) (any, error) {
	switch ex := expression.(type) {
	case *expr.Literal:
		return ex.Val, nil
	case expr.SExpr:
		return e.evalSExpr(ctx, ex, scope)
	}
	panic(fmt.Sprintf("eval: no expression of type %T", expression))
}

func (e *Evaluator) evalSExpr(ctx context.Context, sexpr expr.SExpr, scope *Scope) (any, error) {
	// A lambda's body passes here for each element.
	if err := ctx.Err(); err != nil {
		return nil, err //nolint:wrapcheck // the caller reports the context's own error
	}
	op := sexpr.Op()
	children := sexpr.Children()

	switch op {
	case "&&":
		return e.evalAnd(ctx, children, scope)
	case "||":
		return e.evalOr(ctx, children, scope)
	case "?":
		return e.evalTernary(ctx, children, scope)
	case "$", "p":
		// Load refuses a name nothing binds, so a name not found is an unset member or positional variable.
		if val, found := scope.Lookup(expr.StringLiteral(children[0])); found {
			return val.Any(), nil
		}
		return nil, nil //nolint:nilnil // an unset member or positional variable is nil
	case ".":
		return e.evalMember(ctx, children, scope)
	case "@":
		return e.evalSlice(ctx, children, scope)
	case "[]":
		return e.evalAll(ctx, children, scope)
	}

	if def, ok := lookupBuiltin(op); ok {
		return e.evalBuiltin(ctx, def, children, scope)
	}

	args, err := e.evalAll(ctx, children, scope)
	if err != nil {
		return nil, err
	}
	return operate(op, args)
}

func (e *Evaluator) evalAnd(ctx context.Context, children []expr.Expression, scope *Scope) (any, error) {
	for i, child := range children {
		val, err := e.evaluate(ctx, child, scope)
		if err != nil {
			return nil, err
		}
		b, ok := val.(bool)
		if !ok {
			return nil, operandError("&&", "a boolean", operandPosition(i), val)
		}
		if !b {
			return false, nil
		}
	}
	return true, nil
}

func (e *Evaluator) evalOr(ctx context.Context, children []expr.Expression, scope *Scope) (any, error) {
	for i, child := range children {
		val, err := e.evaluate(ctx, child, scope)
		if err != nil {
			return nil, err
		}
		b, ok := val.(bool)
		if !ok {
			return nil, operandError("||", "a boolean", operandPosition(i), val)
		}
		if b {
			return true, nil
		}
	}
	return false, nil
}

func (e *Evaluator) evalTernary(ctx context.Context, children []expr.Expression, scope *Scope) (any, error) {
	cond, err := e.evaluate(ctx, children[0], scope)
	if err != nil {
		return nil, err
	}

	b, ok := cond.(bool)
	if !ok {
		return nil, operandError("a conditional", "a boolean", "its condition", cond)
	}

	if b {
		return e.evaluate(ctx, children[1], scope)
	}
	return e.evaluate(ctx, children[2], scope)
}

// evalMember reads a member of the receiver. A builtin's name after the dot is a member too, never a call.
func (e *Evaluator) evalMember(ctx context.Context, children []expr.Expression, scope *Scope) (any, error) {
	obj, err := e.evaluate(ctx, children[0], scope)
	if err != nil {
		return nil, err
	}
	return accessMember(obj, expr.StringLiteral(children[1]))
}

// accessMember reads name from obj by its declared name. Nil reads nil, and a value that is no map is an
// error.
func accessMember(obj any, name string) (any, error) {
	if obj == nil {
		return nil, nil //nolint:nilnil // member access on nil returns nil
	}
	m, ok := obj.(immutable.Properties)
	if !ok {
		return nil, fmt.Errorf("%q is read from %s, which has no members", name, described(obj))
	}
	if val, exists := m.Get(name); exists {
		return val.Any(), nil
	}
	return nil, nil //nolint:nilnil // missing key returns nil
}

func (e *Evaluator) evalSlice(ctx context.Context, children []expr.Expression, scope *Scope) (any, error) {
	obj, err := e.evaluate(ctx, children[0], scope)
	if err != nil {
		return nil, err
	}

	idx, err := e.evaluate(ctx, children[1], scope)
	if err != nil {
		return nil, err
	}

	return accessIndex(obj, idx)
}

func accessIndex(obj, idx any) (any, error) {
	if obj == nil {
		return nil, nil //nolint:nilnil // indexing nil returns nil
	}

	i, ok := value.GetInt64(idx)
	if !ok {
		return nil, operandError("indexing", "an integer", "its index", idx)
	}

	if slice, ok := obj.([]any); ok {
		if i < 0 || i >= int64(len(slice)) {
			return nil, nil //nolint:nilnil // out of bounds returns nil
		}
		return slice[int(i)], nil
	}

	if slice, ok := obj.(immutable.Slice); ok {
		// Compare in int64: narrowing first would wrap a large index into range on a 32-bit build.
		if i < 0 || i >= int64(slice.Len()) {
			return nil, nil //nolint:nilnil // out of bounds returns nil
		}
		return slice.At(int(i)).Any(), nil
	}

	// A string is indexed by rune.
	if s, ok := obj.(string); ok {
		runes := []rune(s)
		if i < 0 || i >= int64(len(runes)) {
			return nil, nil //nolint:nilnil // out of bounds returns nil
		}
		return string(runes[int(i)]), nil
	}

	return nil, fmt.Errorf("%s cannot be indexed", described(obj))
}

// evalAll evaluates each expression in order, and stops at the first error.
func (e *Evaluator) evalAll(ctx context.Context, children []expr.Expression, scope *Scope) ([]any, error) {
	result := make([]any, len(children))
	for i, child := range children {
		val, err := e.evaluate(ctx, child, scope)
		if err != nil {
			return nil, err
		}
		result[i] = val
	}
	return result, nil
}

// evalBuiltin calls def on a call's children: the receiver, the arguments, the parameters and the body, which
// is nil when the call has none.
func (e *Evaluator) evalBuiltin(ctx context.Context, def builtinDef, children []expr.Expression, scope *Scope) (any, error) {
	lhs, err := e.evaluate(ctx, children[0], scope)
	if err != nil {
		return nil, err
	}
	argList, _ := expr.ArgsLiteral(children[1])
	args, err := e.evalAll(ctx, argList, scope)
	if err != nil {
		return nil, err
	}
	params, _ := expr.ParamsLiteral(children[2])
	return def.fn(ctx, e, lhs, args, params, children[3], scope)
}

func operate(op string, args []any) (any, error) {
	switch op {
	case "-x":
		return negate(args[0])
	case "!":
		return not(args[0])
	}

	left, right := args[0], args[1]
	switch op {
	case "+":
		return add(left, right)
	case "-":
		return arithmetic(op, left, right, expr.SubInt64, func(a, b float64) any { return a - b })
	case "*":
		return arithmetic(op, left, right, expr.MulInt64, func(a, b float64) any { return a * b })
	case "/":
		// expr.DivInt64 refuses a zero divisor; a float divides by IEEE 754, where zero gives ±Inf or NaN.
		return arithmetic(op, left, right, expr.DivInt64, func(a, b float64) any { return a / b })
	case "%":
		return mod(left, right)
	case "==":
		// Equality never errs, for values the total order cannot rank too.
		return value.Equal(left, right), nil
	case "!=":
		return !value.Equal(left, right), nil
	case "<":
		return compare(op, left, right, func(c int) bool { return c < 0 })
	case "<=":
		return compare(op, left, right, func(c int) bool { return c <= 0 })
	case ">":
		return compare(op, left, right, func(c int) bool { return c > 0 })
	case ">=":
		return compare(op, left, right, func(c int) bool { return c >= 0 })
	case "=~", "!~":
		matched, err := match(op, left, right)
		if err != nil {
			return nil, err
		}
		return matched == (op == "=~"), nil
	case "in":
		return in(left, right)
	}
	panic("eval: no operator " + op)
}

func add(left, right any) (any, error) {
	if left == nil || right == nil {
		// asSlice reads nil as empty, which holds for a collection builtin and not for an operator.
		return nil, operandsError("+", "two numbers, two strings or two lists", left, right)
	}

	result, err := numericOp(left, right, expr.AddInt64, func(a, b float64) any { return a + b })
	if err != nil {
		return nil, err
	}
	if result != nil {
		return result, nil
	}

	if ls, lok := left.(string); lok {
		if rs, rok := right.(string); rok {
			return ls + rs, nil
		}
	}

	if lSlice, err := asSlice("+", left); err == nil {
		if rSlice, err := asSlice("+", right); err == nil {
			result := make([]any, 0, len(lSlice)+len(rSlice))
			result = append(result, lSlice...)
			result = append(result, rSlice...)
			return result, nil
		}
	}

	return nil, operandsError("+", "two numbers, two strings or two lists", left, right)
}

// arithmetic applies op, a numeric operator other than + and %, through numericOp.
func arithmetic(op string, left, right any, intOp func(int64, int64) (int64, error), floatOp func(float64, float64) any) (any, error) {
	result, err := numericOp(left, right, intOp, floatOp)
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, operandsError(op, "two numbers", left, right)
	}
	return result, nil
}

func mod(left, right any) (any, error) {
	l, lok := value.GetInt64(left)
	r, rok := value.GetInt64(right)
	if !lok || !rok {
		return nil, operandsError("%", "two integers", left, right)
	}

	m, err := expr.ModInt64(l, r)
	if err != nil {
		return nil, err //nolint:wrapcheck // the message names the fault
	}
	return m, nil
}

func negate(v any) (any, error) {
	if i, ok := value.GetInt64(v); ok {
		n, err := expr.NegInt64(i)
		if err != nil {
			return nil, err //nolint:wrapcheck // the message names the fault
		}
		return n, nil
	}
	if f, ok := value.GetFloat64(v); ok {
		return -f, nil
	}
	return nil, operandError("unary -", "a number", "its operand", v)
}

// numericOp applies intOp to two integers, and floatOp when either operand is a float. It returns (nil, nil)
// when an operand is not numeric.
func numericOp(left, right any, intOp func(int64, int64) (int64, error), floatOp func(float64, float64) any) (any, error) {
	li, liok := value.GetInt64(left)
	ri, riok := value.GetInt64(right)
	if liok && riok {
		r, err := intOp(li, ri)
		if err != nil {
			return nil, err
		}
		return r, nil
	}

	lf, lfok := value.GetFloat64(left)
	rf, rfok := value.GetFloat64(right)

	if liok && rfok {
		return floatOp(float64(li), rf), nil
	}
	if lfok && riok {
		return floatOp(lf, float64(ri)), nil
	}
	if lfok && rfok {
		return floatOp(lf, rf), nil
	}

	return nil, nil //nolint:nilnil // neither operand is numeric; the caller names the operator
}

// compare reports whether holds accepts the total order's comparison of left and right.
func compare(op string, left, right any, holds func(int) bool) (any, error) {
	c, err := value.Order(left, right)
	if err != nil {
		return nil, orderError(op, err)
	}
	return holds(c), nil
}

// match reports whether the string left matches right, a pattern literal as the load requires. An error names
// op, =~ or !~.
func match(op string, left, right any) (bool, error) {
	pattern := right.(*regexp.Regexp) //nolint:errcheck // the load requires a pattern literal
	s, ok := left.(string)
	if !ok {
		return false, operandError(op, "a string", "its left operand", left)
	}
	return pattern.MatchString(s), nil
}

func in(left, right any) (any, error) {
	slice, err := asSlice("in", right)
	if err != nil {
		return nil, operandError("in", "a list", "its right operand", right)
	}

	for _, elem := range slice {
		if value.Equal(left, elem) {
			return true, nil
		}
	}
	return false, nil
}

func not(v any) (any, error) {
	b, ok := v.(bool)
	if !ok {
		return nil, operandError("!", "a boolean", "its operand", v)
	}
	return !b, nil
}

// operandPosition names operand i of a binary operator as a message reads it.
func operandPosition(i int) string {
	if i == 0 {
		return "its left operand"
	}
	return "its right operand"
}
