package eval

import (
	"context"
	"errors"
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

// Evaluate returns the expression's value under scope. Cancellation is the caller's to check between
// evaluations.
func (e *Evaluator) Evaluate(ctx context.Context, expression expr.Expression, scope Scope) (any, error) {
	return e.evaluate(ctx, expression, scope)
}

// EvaluateBool returns the expression's boolean value. Nil reads as false, and any other value is an error.
func (e *Evaluator) EvaluateBool(ctx context.Context, expression expr.Expression, scope Scope) (bool, error) {
	result, err := e.Evaluate(ctx, expression, scope)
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

// evaluate dispatches on the expression's kind. A nil expression is an error.
func (e *Evaluator) evaluate(ctx context.Context, expression expr.Expression, scope Scope) (any, error) {
	switch ex := expression.(type) {
	case *expr.Literal:
		return ex.Val, nil
	case expr.SExpr:
		return e.evalSExpr(ctx, ex, scope)
	default:
		return nil, fmt.Errorf("unknown expression type: %T", expression)
	}
}

// operatorOps are the operators evalSExpr dispatches after it evaluates every child.
var operatorOps = map[string]bool{
	"+": true, "-": true, "*": true, "/": true, "%": true, "-x": true,
	"==": true, "!=": true, "<": true, "<=": true, ">": true, ">=": true,
	"=~": true, "!~": true, "in": true, "!": true,
}

func (e *Evaluator) evalSExpr(ctx context.Context, sexpr expr.SExpr, scope Scope) (any, error) {
	op := sexpr.Op()
	children := sexpr.Children()

	switch op {
	case "&&":
		return e.evalAnd(ctx, children, scope)
	case "||":
		return e.evalOr(ctx, children, scope)
	case "?":
		return e.evalTernary(ctx, children, scope)
	case "$":
		return e.evalVar(children, scope)
	case "p":
		return e.evalProperty(children, scope)
	case ".":
		return e.evalMember(ctx, children, scope)
	case "@":
		return e.evalSlice(ctx, children, scope)
	case "[]":
		return e.evalList(ctx, children, scope)
	}

	if def, ok := lookupBuiltin(op); ok {
		return e.evalBuiltin(ctx, def, children, scope)
	}

	// An unknown function is reported first: a parsed call carries a nil body, which is no expression to
	// evaluate.
	if !operatorOps[op] {
		return nil, fmt.Errorf("unknown function: %s", op)
	}

	args := make([]any, len(children))
	for i, child := range children {
		val, err := e.evaluate(ctx, child, scope)
		if err != nil {
			return nil, err
		}
		args[i] = val
	}

	switch op {
	case "+":
		return e.add(args)
	case "-":
		return e.sub(args)
	case "*":
		return e.mul(args)
	case "/":
		return e.div(args)
	case "%":
		return e.mod(args)
	case "-x":
		return e.negate(args)

	case "==":
		return e.equal(args)
	case "!=":
		return e.notEqual(args)
	case "<":
		return e.lessThan(args)
	case "<=":
		return e.lessOrEqual(args)
	case ">":
		return e.greaterThan(args)
	case ">=":
		return e.greaterOrEqual(args)

	case "=~", "!~":
		matched, err := e.match(op, args)
		if err != nil {
			return nil, err
		}
		return matched == (op == "=~"), nil
	case "in":
		return e.inOp(args)

	case "!":
		return e.not(args)

	default:
		return nil, fmt.Errorf("unknown function: %s", op)
	}
}

func (e *Evaluator) evalAnd(ctx context.Context, children []expr.Expression, scope Scope) (any, error) {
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

func (e *Evaluator) evalOr(ctx context.Context, children []expr.Expression, scope Scope) (any, error) {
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

func (e *Evaluator) evalTernary(ctx context.Context, children []expr.Expression, scope Scope) (any, error) {
	if len(children) != 3 {
		return nil, errors.New("ternary operator requires 3 operands")
	}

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

// evalVar reads a $ variable by [Scope.Lookup]. Load refuses a name nothing binds, so an unbound name here is
// an unset member or an unset positional variable, and reads nil.
func (e *Evaluator) evalVar(children []expr.Expression, scope Scope) (any, error) {
	if len(children) != 1 {
		return nil, errors.New("variable lookup requires 1 operand")
	}

	name, ok := expr.StringLiteral(children[0])
	if !ok {
		return nil, errors.New("variable name must be a string literal")
	}

	val, found := scope.Lookup(name)
	if !found {
		return nil, nil //nolint:nilnil // an unset member or positional variable is nil
	}
	return val.Any(), nil
}

// evalProperty reads a bare name by [Scope.Lookup], and an unset member reads nil.
func (e *Evaluator) evalProperty(children []expr.Expression, scope Scope) (any, error) {
	if len(children) != 1 {
		return nil, errors.New("property lookup requires 1 operand")
	}

	name, ok := expr.StringLiteral(children[0])
	if !ok {
		return nil, errors.New("property name must be a string literal")
	}

	val, found := scope.Lookup(name)
	if !found {
		return nil, nil //nolint:nilnil // missing property → nil enables lest/then patterns
	}
	return val.Any(), nil
}

// evalMember reads a member of the receiver. A builtin's name after the dot is a member too, never a call.
func (e *Evaluator) evalMember(ctx context.Context, children []expr.Expression, scope Scope) (any, error) {
	if len(children) != 2 {
		return nil, errors.New("member access requires exactly 2 operands")
	}

	obj, err := e.evaluate(ctx, children[0], scope)
	if err != nil {
		return nil, err
	}

	memberName, ok := expr.StringLiteral(children[1])
	if !ok {
		return nil, errors.New("member name must be a string literal")
	}

	return e.accessMember(obj, memberName)
}

// accessMember reads name from obj by its declared name. Nil reads nil, and a value that is no map is an
// error.
func (e *Evaluator) accessMember(obj any, name string) (any, error) {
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

func (e *Evaluator) evalSlice(ctx context.Context, children []expr.Expression, scope Scope) (any, error) {
	if len(children) != 2 {
		return nil, errors.New("index access requires exactly 2 operands")
	}

	obj, err := e.evaluate(ctx, children[0], scope)
	if err != nil {
		return nil, err
	}

	idx, err := e.evaluate(ctx, children[1], scope)
	if err != nil {
		return nil, err
	}

	return e.accessIndex(obj, idx)
}

func (e *Evaluator) accessIndex(obj, idx any) (any, error) {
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

func (e *Evaluator) evalList(ctx context.Context, children []expr.Expression, scope Scope) (any, error) {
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

// callBuiltin checks a call against the builtin's spec and runs it.
func (e *Evaluator) callBuiltin(ctx context.Context, def builtinDef, lhs any, args []any, params []string, body expr.Expression, scope Scope) (any, error) {
	if len(args) < def.spec.MinArgs {
		return nil, fmt.Errorf("%s requires at least %d arguments", def.spec.Name, def.spec.MinArgs)
	}
	if def.spec.MaxArgs >= 0 && len(args) > def.spec.MaxArgs {
		return nil, fmt.Errorf("%s accepts at most %d arguments", def.spec.Name, def.spec.MaxArgs)
	}

	// The order is the static checker's: a body the builtin never takes is reported before its parameters.
	switch {
	case body != nil && !def.spec.AcceptBody:
		return nil, fmt.Errorf("%s does not accept a lambda expression", def.spec.Name)
	case body == nil && def.spec.AcceptBody:
		return nil, fmt.Errorf("%s requires a lambda expression", def.spec.Name)
	case len(params) > def.spec.MaxParams:
		return nil, fmt.Errorf("%s accepts at most %d parameters", def.spec.Name, def.spec.MaxParams)
	}

	return def.fn(ctx, e, lhs, args, params, body, scope)
}

func (e *Evaluator) evalBuiltin(ctx context.Context, def builtinDef, children []expr.Expression, scope Scope) (any, error) {
	var lhs any
	var err error
	childStart := 0

	if len(children) > 0 {
		lhs, err = e.evaluate(ctx, children[0], scope)
		if err != nil {
			return nil, err
		}
		childStart = 1
	}

	var args []any
	var params []string
	var body expr.Expression

	for i := childStart; i < len(children); i++ {
		child := children[i]

		if argList, ok := expr.ArgsLiteral(child); ok {
			for _, arg := range argList {
				val, err := e.evaluate(ctx, arg, scope)
				if err != nil {
					return nil, err
				}
				args = append(args, val)
			}
			continue
		}

		if paramList, ok := expr.ParamsLiteral(child); ok {
			params = paramList
			continue
		}

		// The parser leaves an absent body nil, and a nil literal is a body.
		if child != nil {
			body = child
		}
	}

	return e.callBuiltin(ctx, def, lhs, args, params, body, scope)
}

func (e *Evaluator) add(args []any) (any, error) {
	if len(args) != 2 {
		return nil, errors.New("+ requires 2 operands")
	}

	left, right := args[0], args[1]
	if left == nil || right == nil {
		// asSlice reads nil as empty, which holds for a collection builtin and not for an operator.
		return nil, operandsError("+", "two numbers, two strings or two lists", left, right)
	}

	result, err := e.numericOp(left, right, expr.AddInt64, func(a, b float64) any { return a + b })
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

func (e *Evaluator) sub(args []any) (any, error) {
	if len(args) != 2 {
		return nil, errors.New("- requires 2 operands")
	}

	result, err := e.numericOp(args[0], args[1], expr.SubInt64, func(a, b float64) any { return a - b })
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, operandsError("-", "two numbers", args[0], args[1])
	}
	return result, nil
}

func (e *Evaluator) mul(args []any) (any, error) {
	if len(args) != 2 {
		return nil, errors.New("* requires 2 operands")
	}

	result, err := e.numericOp(args[0], args[1], expr.MulInt64, func(a, b float64) any { return a * b })
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, operandsError("*", "two numbers", args[0], args[1])
	}
	return result, nil
}

// div divides integers through expr.DivInt64, which refuses a zero divisor, and floats by IEEE 754, where one
// gives ±Inf or NaN.
func (e *Evaluator) div(args []any) (any, error) {
	if len(args) != 2 {
		return nil, errors.New("/ requires 2 operands")
	}

	result, err := e.numericOp(args[0], args[1], expr.DivInt64, func(a, b float64) any { return a / b })
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, operandsError("/", "two numbers", args[0], args[1])
	}
	return result, nil
}

func (e *Evaluator) mod(args []any) (any, error) {
	if len(args) != 2 {
		return nil, errors.New("% requires 2 operands")
	}

	left, lok := value.GetInt64(args[0])
	right, rok := value.GetInt64(args[1])
	if !lok || !rok {
		return nil, operandsError("%", "two integers", args[0], args[1])
	}

	r, err := expr.ModInt64(left, right)
	if err != nil {
		return nil, err //nolint:wrapcheck // the message names the fault
	}
	return r, nil
}

func (e *Evaluator) negate(args []any) (any, error) {
	if len(args) != 1 {
		return nil, errors.New("-x requires 1 operand")
	}

	if i, ok := value.GetInt64(args[0]); ok {
		n, err := expr.NegInt64(i)
		if err != nil {
			return nil, err //nolint:wrapcheck // the message names the fault
		}
		return n, nil
	}
	if f, ok := value.GetFloat64(args[0]); ok {
		return -f, nil
	}
	return nil, operandError("unary -", "a number", "its operand", args[0])
}

// numericOp applies intOp to two integers, and floatOp when either operand is a float. It returns (nil, nil)
// when an operand is not numeric.
func (e *Evaluator) numericOp(left, right any, intOp func(int64, int64) (int64, error), floatOp func(float64, float64) any) (any, error) {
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

// equal never errors, for instances the total order cannot rank too.
func (e *Evaluator) equal(args []any) (any, error) {
	if len(args) != 2 {
		return nil, errors.New("== requires 2 operands")
	}
	return value.Equal(args[0], args[1]), nil
}

func (e *Evaluator) notEqual(args []any) (any, error) {
	if len(args) != 2 {
		return nil, errors.New("!= requires 2 operands")
	}
	return !value.Equal(args[0], args[1]), nil
}

func (e *Evaluator) lessThan(args []any) (any, error) {
	if len(args) != 2 {
		return nil, errors.New("< requires 2 operands")
	}
	cmp, err := value.Order(args[0], args[1])
	if err != nil {
		return nil, orderError("<", err)
	}
	return cmp < 0, nil
}

func (e *Evaluator) lessOrEqual(args []any) (any, error) {
	if len(args) != 2 {
		return nil, errors.New("<= requires 2 operands")
	}
	cmp, err := value.Order(args[0], args[1])
	if err != nil {
		return nil, orderError("<=", err)
	}
	return cmp <= 0, nil
}

func (e *Evaluator) greaterThan(args []any) (any, error) {
	if len(args) != 2 {
		return nil, errors.New("> requires 2 operands")
	}
	cmp, err := value.Order(args[0], args[1])
	if err != nil {
		return nil, orderError(">", err)
	}
	return cmp > 0, nil
}

func (e *Evaluator) greaterOrEqual(args []any) (any, error) {
	if len(args) != 2 {
		return nil, errors.New(">= requires 2 operands")
	}
	cmp, err := value.Order(args[0], args[1])
	if err != nil {
		return nil, orderError(">=", err)
	}
	return cmp >= 0, nil
}

// match reports whether the string matches the pattern. An error names op, =~ or !~.
func (e *Evaluator) match(op string, args []any) (bool, error) {
	if len(args) != 2 {
		return false, fmt.Errorf("%s requires 2 operands", op)
	}

	pattern, ok := args[1].(*regexp.Regexp)
	if !ok {
		return false, operandError(op, "a pattern literal", "its right operand", args[1])
	}
	s, ok := args[0].(string)
	if !ok {
		return false, operandError(op, "a string", "its left operand", args[0])
	}
	return pattern.MatchString(s), nil
}

func (e *Evaluator) inOp(args []any) (any, error) {
	if len(args) != 2 {
		return nil, errors.New("in requires 2 operands")
	}

	left, right := args[0], args[1]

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

func (e *Evaluator) not(args []any) (any, error) {
	if len(args) != 1 {
		return nil, errors.New("! requires 1 operand")
	}
	b, ok := args[0].(bool)
	if !ok {
		return nil, operandError("!", "a boolean", "its operand", args[0])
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
