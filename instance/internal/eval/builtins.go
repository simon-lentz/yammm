package eval

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/internal/expr"
	"github.com/simon-lentz/yammm/internal/value"
)

// builtinEvaluator is the interface that builtins use to evaluate sub-expressions.
// This is passed to builtin functions so they can evaluate body expressions.
type builtinEvaluator interface {
	// evaluate evaluates an expression in the given scope under the
	// evaluation's context.
	evaluate(ctx context.Context, e expr.Expression, scope Scope) (any, error)
}

// builtinFunc is the signature for builtin function implementations.
// lhs is the left-hand side value (receiver for method-style calls).
// args are the evaluated positional arguments.
// params are the lambda parameter names (for functions with body).
// body is the unevaluated body expression for lambdas.
// scope is the evaluation scope.
// ev allows evaluating sub-expressions, under ctx, the evaluation's context.
type builtinFunc func(ctx context.Context, ev builtinEvaluator, lhs any, args []any, params []string, body expr.Expression, scope Scope) (any, error)

// builtinDef pairs a builtin's implementation with the spec the language
// defines for it in [expr.BuiltinSpec]; the arity rules live only there.
type builtinDef struct {
	spec expr.BuiltinSpec
	fn   builtinFunc
}

// builtinRegistry holds builtin function definitions.
var builtinRegistry = map[string]builtinDef{}

func init() {
	registerBuiltins()
}

func registerBuiltins() {
	// Collection builtins
	register("Reduce", builtinReduce)
	register("Map", builtinMap)
	register("Filter", builtinFilter)
	register("Count", builtinCount)
	register("All", builtinAll)
	register("Any", builtinAny)
	register("AllOrNone", builtinAllOrNone)
	register("Compact", builtinCompact)
	register("Unique", builtinUnique)
	register("Len", builtinLen)
	register("Sum", builtinSum)
	register("First", builtinFirst)
	register("Last", builtinLast)
	register("Sort", builtinSort)
	register("Reverse", builtinReverse)
	register("Flatten", builtinFlatten)
	register("Contains", builtinContains)

	// Control flow builtins
	register("Then", builtinThen)
	register("Lest", builtinLest)
	register("With", builtinWith)

	// Numeric builtins
	register("Abs", builtinAbs)
	register("Floor", builtinFloor)
	register("Ceil", builtinCeil)
	register("Round", builtinRound)
	register("Min", builtinMin)
	register("Max", builtinMax)
	register("Compare", builtinCompare)

	// String builtins
	register("Upper", builtinUpper)
	register("Lower", builtinLower)
	register("Trim", builtinTrim)
	register("TrimPrefix", builtinTrimPrefix)
	register("TrimSuffix", builtinTrimSuffix)
	register("Split", builtinSplit)
	register("Join", builtinJoin)
	register("StartsWith", builtinStartsWith)
	register("EndsWith", builtinEndsWith)
	register("Replace", builtinReplace)
	register("Substring", builtinSubstring)

	// Pattern matching
	register("Match", builtinMatch)

	// Utility builtins
	register("TypeOf", builtinTypeOf)
	register("IsNil", builtinIsNil)
	register("Default", builtinDefault)
	register("Coalesce", builtinCoalesce)
}

// register binds an implementation to the catalogue entry of the same name.
// A name the catalogue does not define is a programming error caught at init.
func register(name string, fn builtinFunc) {
	spec, ok := expr.LookupBuiltin(name)
	if !ok {
		panic("eval: builtin " + name + " is not in the expr catalogue")
	}
	builtinRegistry[name] = builtinDef{spec: spec, fn: fn}
}

// lookupBuiltin returns the definition of the builtin of exactly this name.
func lookupBuiltin(name string) (builtinDef, bool) {
	def, ok := builtinRegistry[name]
	return def, ok
}

// --- Collection Builtin implementations ---

func builtinReduce(ctx context.Context, ev builtinEvaluator, lhs any, args []any, params []string, body expr.Expression, scope Scope) (any, error) {
	slice, err := asSlice("Reduce", lhs)
	if err != nil {
		return nil, err
	}

	hasStart := len(args) > 0
	memoName := "0"
	nextName := "1"
	switch len(params) {
	case 1:
		memoName = params[0]
	case 2:
		memoName, nextName = params[0], params[1]
	}

	if len(slice) == 0 {
		if hasStart {
			return args[0], nil
		}
		return nil, errors.New("reduce of empty sequence with no initial value")
	}

	var memo any
	startIdx := 0
	if hasStart {
		memo = args[0]
	} else {
		memo = slice[0]
		startIdx = 1
	}

	for i := startIdx; i < len(slice); i++ {
		childScope := scope.WithVar(memoName, memo).WithVar(nextName, slice[i])
		result, err := ev.evaluate(ctx, body, childScope)
		if err != nil {
			return nil, err
		}
		memo = result
	}
	return memo, nil
}

func builtinMap(ctx context.Context, ev builtinEvaluator, lhs any, _ []any, params []string, body expr.Expression, scope Scope) (any, error) {
	slice, err := asSlice("Map", lhs)
	if err != nil {
		return nil, err
	}

	paramName := "0"
	if len(params) > 0 {
		paramName = params[0]
	}

	result := make([]any, len(slice))
	for i, elem := range slice {
		childScope := scope.WithVar(paramName, elem)
		val, err := ev.evaluate(ctx, body, childScope)
		if err != nil {
			return nil, err
		}
		result[i] = val
	}
	return result, nil
}

func builtinFilter(ctx context.Context, ev builtinEvaluator, lhs any, _ []any, params []string, body expr.Expression, scope Scope) (any, error) {
	slice, err := asSlice("Filter", lhs)
	if err != nil {
		return nil, err
	}

	paramName := "0"
	if len(params) > 0 {
		paramName = params[0]
	}

	result := make([]any, 0, len(slice))
	for _, elem := range slice {
		childScope := scope.WithVar(paramName, elem)
		val, err := ev.evaluate(ctx, body, childScope)
		if err != nil {
			return nil, err
		}
		b, err := predicateValue("Filter", val)
		if err != nil {
			return nil, err
		}
		if b {
			result = append(result, elem)
		}
	}
	return result, nil
}

func builtinCount(ctx context.Context, ev builtinEvaluator, lhs any, _ []any, params []string, body expr.Expression, scope Scope) (any, error) {
	slice, err := asSlice("Count", lhs)
	if err != nil {
		return nil, err
	}

	paramName := "0"
	if len(params) > 0 {
		paramName = params[0]
	}

	var count int64
	for _, elem := range slice {
		childScope := scope.WithVar(paramName, elem)
		val, err := ev.evaluate(ctx, body, childScope)
		if err != nil {
			return nil, err
		}
		b, err := predicateValue("Count", val)
		if err != nil {
			return nil, err
		}
		if b {
			count++
		}
	}
	return count, nil
}

func builtinAll(ctx context.Context, ev builtinEvaluator, lhs any, _ []any, params []string, body expr.Expression, scope Scope) (any, error) {
	slice, err := asSlice("All", lhs)
	if err != nil {
		return nil, err
	}

	// Empty slice returns true (vacuous truth: all zero elements satisfy any predicate)
	if len(slice) == 0 {
		return true, nil
	}

	paramName := "0"
	if len(params) > 0 {
		paramName = params[0]
	}

	for _, elem := range slice {
		childScope := scope.WithVar(paramName, elem)
		val, err := ev.evaluate(ctx, body, childScope)
		if err != nil {
			return nil, err
		}
		b, err := predicateValue("All", val)
		if err != nil {
			return nil, err
		}
		if !b {
			return false, nil
		}
	}
	return true, nil
}

func builtinAny(ctx context.Context, ev builtinEvaluator, lhs any, _ []any, params []string, body expr.Expression, scope Scope) (any, error) {
	slice, err := asSlice("Any", lhs)
	if err != nil {
		return nil, err
	}

	paramName := "0"
	if len(params) > 0 {
		paramName = params[0]
	}

	for _, elem := range slice {
		childScope := scope.WithVar(paramName, elem)
		val, err := ev.evaluate(ctx, body, childScope)
		if err != nil {
			return nil, err
		}
		b, err := predicateValue("Any", val)
		if err != nil {
			return nil, err
		}
		if b {
			return true, nil
		}
	}
	return false, nil
}

func builtinAllOrNone(ctx context.Context, ev builtinEvaluator, lhs any, _ []any, params []string, body expr.Expression, scope Scope) (any, error) {
	slice, err := asSlice("AllOrNone", lhs)
	if err != nil {
		return nil, err
	}

	// Empty slice returns true per spec
	if len(slice) == 0 {
		return true, nil
	}

	paramName := "0"
	if len(params) > 0 {
		paramName = params[0]
	}

	count := 0
	for _, elem := range slice {
		childScope := scope.WithVar(paramName, elem)
		val, err := ev.evaluate(ctx, body, childScope)
		if err != nil {
			return nil, err
		}
		b, err := predicateValue("AllOrNone", val)
		if err != nil {
			return nil, err
		}
		if b {
			count++
		}
	}
	return count == 0 || count == len(slice), nil
}

func builtinCompact(_ context.Context, _ builtinEvaluator, lhs any, _ []any, _ []string, _ expr.Expression, _ Scope) (any, error) {
	slice, err := asSlice("Compact", lhs)
	if err != nil {
		return nil, err
	}

	result := make([]any, 0, len(slice))
	for _, elem := range slice {
		if elem != nil {
			result = append(result, elem)
		}
	}
	return result, nil
}

func builtinUnique(_ context.Context, _ builtinEvaluator, lhs any, _ []any, _ []string, _ expr.Expression, _ Scope) (any, error) {
	slice, err := asSlice("Unique", lhs)
	if err != nil {
		return nil, err
	}

	if len(slice) == 0 {
		return []any{}, nil
	}

	// value.Equal is the DSL's equality: NaN equals NaN, 1 equals 1.0, and
	// an instance equals another structurally. A Go map keyed on the element
	// would follow IEEE 754 and could not hold an instance at all.
	result := make([]any, 0, len(slice))
	for _, elem := range slice {
		found := false
		for _, r := range result {
			if value.Equal(elem, r) {
				found = true
				break
			}
		}
		if !found {
			result = append(result, elem)
		}
	}
	return result, nil
}

func builtinLen(_ context.Context, _ builtinEvaluator, lhs any, _ []any, _ []string, _ expr.Expression, _ Scope) (any, error) {
	switch v := lhs.(type) {
	case nil:
		return int64(0), nil
	case string:
		// Use rune count per SPEC: string length is counted in runes, not bytes
		return int64(utf8.RuneCountInString(v)), nil
	case []any:
		return int64(len(v)), nil
	case immutable.Slice:
		return int64(v.Len()), nil
	case immutable.Properties:
		// Properties is a struct, so the reflect.Map arm below never sees it.
		return int64(v.Len()), nil
	}

	rv := reflect.ValueOf(lhs)
	switch rv.Kind() {
	case reflect.Slice:
		if rv.IsNil() {
			return int64(0), nil
		}
		return int64(rv.Len()), nil
	case reflect.Map:
		if rv.IsNil() {
			return int64(0), nil
		}
		return int64(rv.Len()), nil
	}

	return nil, receiverError("Len", "a string, a list or a map", lhs)
}

func builtinSum(_ context.Context, _ builtinEvaluator, lhs any, _ []any, _ []string, _ expr.Expression, _ Scope) (any, error) {
	slice, err := asSlice("Sum", lhs)
	if err != nil {
		return nil, err
	}

	if len(slice) == 0 {
		return int64(0), nil
	}

	// Two passes over the slice, no slice of its own: the first classifies —
	// every element numeric, and whether any is a float — and the second sums
	// in the kind the result has. A list holding a float is float arithmetic,
	// so the integer subtotal it would discard cannot overflow it; an integer
	// carried by a json.Number is an integer.
	hasFloat := false
	for i, elem := range slice {
		if _, ok := value.GetInt64(elem); ok {
			continue
		}
		if _, ok := value.GetFloat64(elem); ok {
			hasFloat = true
			continue
		}
		return nil, elementError("Sum", "a list of numbers", i, elem)
	}
	if hasFloat {
		var sum float64
		for _, elem := range slice {
			if i, ok := value.GetInt64(elem); ok {
				sum += float64(i)
				continue
			}
			f, _ := value.GetFloat64(elem)
			sum += f
		}
		return sum, nil
	}
	var sum int64
	for _, elem := range slice {
		i, _ := value.GetInt64(elem)
		next, err := expr.AddInt64(sum, i)
		if err != nil {
			return nil, errors.New("integer overflow in Sum")
		}
		sum = next
	}
	return sum, nil
}

func builtinFirst(_ context.Context, _ builtinEvaluator, lhs any, _ []any, _ []string, _ expr.Expression, _ Scope) (any, error) {
	slice, err := asSlice("First", lhs)
	if err != nil {
		return nil, err
	}

	if len(slice) == 0 {
		return nil, nil //nolint:nilnil // First of empty returns nil per spec
	}
	return slice[0], nil
}

func builtinLast(_ context.Context, _ builtinEvaluator, lhs any, _ []any, _ []string, _ expr.Expression, _ Scope) (any, error) {
	slice, err := asSlice("Last", lhs)
	if err != nil {
		return nil, err
	}

	if len(slice) == 0 {
		return nil, nil //nolint:nilnil // Last of empty returns nil per spec
	}
	return slice[len(slice)-1], nil
}

func builtinSort(_ context.Context, _ builtinEvaluator, lhs any, _ []any, _ []string, _ expr.Expression, _ Scope) (any, error) {
	slice, err := asSlice("Sort", lhs)
	if err != nil {
		return nil, err
	}

	if len(slice) == 0 {
		return []any{}, nil
	}

	// Create a copy to avoid mutating the original
	result := make([]any, len(slice))
	copy(result, slice)

	// Capture first comparison error during sort
	var sortErr error

	// Sort using value.Order
	slices.SortFunc(result, func(a, b any) int {
		if sortErr != nil {
			return 0 // Already have an error, just return 0 to complete sort
		}
		cmp, err := value.Order(a, b)
		if err != nil {
			sortErr = orderError("Sort", err)
			return 0
		}
		return cmp
	})

	if sortErr != nil {
		return nil, sortErr
	}
	return result, nil
}

func builtinReverse(_ context.Context, _ builtinEvaluator, lhs any, _ []any, _ []string, _ expr.Expression, _ Scope) (any, error) {
	slice, err := asSlice("Reverse", lhs)
	if err != nil {
		return nil, err
	}

	if len(slice) == 0 {
		return []any{}, nil
	}

	// Create a reversed copy
	result := make([]any, len(slice))
	for i, v := range slice {
		result[len(slice)-1-i] = v
	}
	return result, nil
}

func builtinFlatten(_ context.Context, _ builtinEvaluator, lhs any, _ []any, _ []string, _ expr.Expression, _ Scope) (any, error) {
	slice, err := asSlice("Flatten", lhs)
	if err != nil {
		return nil, err
	}

	if len(slice) == 0 {
		return []any{}, nil
	}

	// Flatten one level of nesting; an element that is not a list is kept.
	result := make([]any, 0, len(slice))
	for _, elem := range slice {
		if inner, ok := value.ListElems(elem); ok {
			result = append(result, inner...)
		} else {
			result = append(result, elem)
		}
	}
	return result, nil
}

func builtinContains(_ context.Context, _ builtinEvaluator, lhs any, args []any, _ []string, _ expr.Expression, _ Scope) (any, error) {
	slice, err := asSlice("Contains", lhs)
	if err != nil {
		return nil, err
	}

	target := args[0]
	for _, elem := range slice {
		if value.Equal(elem, target) {
			return true, nil
		}
	}
	return false, nil
}

// --- Control Flow Builtin implementations ---

func builtinThen(ctx context.Context, ev builtinEvaluator, lhs any, _ []any, params []string, body expr.Expression, scope Scope) (any, error) {
	if lhs == nil {
		return nil, nil //nolint:nilnil // short-circuit: nothing to evaluate
	}

	paramName := "0"
	if len(params) > 0 {
		paramName = params[0]
	}

	childScope := scope.WithVar(paramName, lhs)
	return ev.evaluate(ctx, body, childScope)
}

func builtinLest(ctx context.Context, ev builtinEvaluator, lhs any, _ []any, _ []string, body expr.Expression, scope Scope) (any, error) {
	if lhs != nil {
		return lhs, nil
	}
	return ev.evaluate(ctx, body, scope)
}

func builtinWith(ctx context.Context, ev builtinEvaluator, lhs any, _ []any, params []string, body expr.Expression, scope Scope) (any, error) {
	paramName := "0"
	if len(params) > 0 {
		paramName = params[0]
	}

	childScope := scope.WithVar(paramName, lhs)
	return ev.evaluate(ctx, body, childScope)
}

// --- Numeric Builtin implementations ---

func builtinAbs(_ context.Context, _ builtinEvaluator, lhs any, _ []any, _ []string, _ expr.Expression, _ Scope) (any, error) {
	if i, ok := value.GetInt64(lhs); ok {
		if i == math.MinInt64 {
			return nil, errors.New("integer overflow in Abs")
		}
		if i < 0 {
			return -i, nil
		}
		return i, nil
	}
	if f, ok := value.GetFloat64(lhs); ok {
		return math.Abs(f), nil
	}
	return nil, receiverError("Abs", "a number", lhs)
}

func builtinFloor(_ context.Context, _ builtinEvaluator, lhs any, _ []any, _ []string, _ expr.Expression, _ Scope) (any, error) {
	if i, ok := value.GetInt64(lhs); ok {
		return i, nil
	}
	if f, ok := value.GetFloat64(lhs); ok {
		return math.Floor(f), nil
	}
	return nil, receiverError("Floor", "a number", lhs)
}

func builtinCeil(_ context.Context, _ builtinEvaluator, lhs any, _ []any, _ []string, _ expr.Expression, _ Scope) (any, error) {
	if i, ok := value.GetInt64(lhs); ok {
		return i, nil
	}
	if f, ok := value.GetFloat64(lhs); ok {
		return math.Ceil(f), nil
	}
	return nil, receiverError("Ceil", "a number", lhs)
}

func builtinRound(_ context.Context, _ builtinEvaluator, lhs any, _ []any, _ []string, _ expr.Expression, _ Scope) (any, error) {
	if i, ok := value.GetInt64(lhs); ok {
		return i, nil
	}
	if f, ok := value.GetFloat64(lhs); ok {
		return math.RoundToEven(f), nil
	}
	return nil, receiverError("Round", "a number", lhs)
}

func builtinMin(_ context.Context, _ builtinEvaluator, lhs any, args []any, _ []string, _ expr.Expression, _ Scope) (any, error) {
	// Two-arg form: Min(a, b)
	if len(args) == 1 {
		if err := refuseListOperand("Min", lhs, args[0]); err != nil {
			return nil, err
		}
		cmp, err := value.Order(lhs, args[0])
		if err != nil {
			return nil, orderError("Min", err)
		}
		if cmp <= 0 {
			return lhs, nil
		}
		return args[0], nil
	}

	// Slice form: [1,2,3].Min()
	slice, err := asSlice("Min", lhs)
	if err != nil {
		return nil, err
	}
	if len(slice) == 0 {
		return nil, errors.New("min of empty sequence")
	}

	result := slice[0]
	for i := 1; i < len(slice); i++ {
		cmp, err := value.Order(slice[i], result)
		if err != nil {
			return nil, orderError("Min", err)
		}
		if cmp < 0 {
			result = slice[i]
		}
	}
	return result, nil
}

func builtinMax(_ context.Context, _ builtinEvaluator, lhs any, args []any, _ []string, _ expr.Expression, _ Scope) (any, error) {
	// Two-arg form: Max(a, b)
	if len(args) == 1 {
		if err := refuseListOperand("Max", lhs, args[0]); err != nil {
			return nil, err
		}
		cmp, err := value.Order(lhs, args[0])
		if err != nil {
			return nil, orderError("Max", err)
		}
		if cmp >= 0 {
			return lhs, nil
		}
		return args[0], nil
	}

	// Slice form: [1,2,3].Max()
	slice, err := asSlice("Max", lhs)
	if err != nil {
		return nil, err
	}
	if len(slice) == 0 {
		return nil, errors.New("max of empty sequence")
	}

	result := slice[0]
	for i := 1; i < len(slice); i++ {
		cmp, err := value.Order(slice[i], result)
		if err != nil {
			return nil, orderError("Max", err)
		}
		if cmp > 0 {
			result = slice[i]
		}
	}
	return result, nil
}

// refuseListOperand is the two-argument form's guard for Min and Max: they
// rank a scalar against a scalar and promise a scalar, where value.Order would
// rank a list above every scalar and hand the list back. nil is a scalar here,
// since it ranks below everything.
func refuseListOperand(name string, lhs, arg any) error {
	if isList(lhs) {
		return fmt.Errorf("%s takes a scalar when it has an argument, and its receiver is a list", name)
	}
	if isList(arg) {
		return argumentError(name, expr.ArgOrderedScalar.String(), 1, arg)
	}
	return nil
}

// isList reports whether v is a list, the empty list among them. A value that
// holds none, a nil slice included, is not one ([value.ListElems]).
func isList(v any) bool {
	_, ok := value.ListElems(v)
	return ok
}

func builtinCompare(_ context.Context, _ builtinEvaluator, lhs any, args []any, _ []string, _ expr.Expression, _ Scope) (any, error) {
	cmp, err := value.Order(lhs, args[0])
	if err != nil {
		return nil, orderError("Compare", err)
	}
	return int64(cmp), nil
}

// --- String Builtin implementations ---

func builtinUpper(_ context.Context, _ builtinEvaluator, lhs any, _ []any, _ []string, _ expr.Expression, _ Scope) (any, error) {
	s, ok := lhs.(string)
	if !ok {
		return nil, receiverError("Upper", "a string", lhs)
	}
	return strings.ToUpper(s), nil
}

func builtinLower(_ context.Context, _ builtinEvaluator, lhs any, _ []any, _ []string, _ expr.Expression, _ Scope) (any, error) {
	s, ok := lhs.(string)
	if !ok {
		return nil, receiverError("Lower", "a string", lhs)
	}
	return strings.ToLower(s), nil
}

func builtinTrim(_ context.Context, _ builtinEvaluator, lhs any, _ []any, _ []string, _ expr.Expression, _ Scope) (any, error) {
	s, ok := lhs.(string)
	if !ok {
		return nil, receiverError("Trim", "a string", lhs)
	}
	return strings.TrimSpace(s), nil
}

func builtinTrimPrefix(_ context.Context, _ builtinEvaluator, lhs any, args []any, _ []string, _ expr.Expression, _ Scope) (any, error) {
	s, ok := lhs.(string)
	if !ok {
		return nil, receiverError("TrimPrefix", "a string", lhs)
	}
	prefix, ok := args[0].(string)
	if !ok {
		return nil, argumentError("TrimPrefix", "a string", 1, args[0])
	}
	return strings.TrimPrefix(s, prefix), nil
}

func builtinTrimSuffix(_ context.Context, _ builtinEvaluator, lhs any, args []any, _ []string, _ expr.Expression, _ Scope) (any, error) {
	s, ok := lhs.(string)
	if !ok {
		return nil, receiverError("TrimSuffix", "a string", lhs)
	}
	suffix, ok := args[0].(string)
	if !ok {
		return nil, argumentError("TrimSuffix", "a string", 1, args[0])
	}
	return strings.TrimSuffix(s, suffix), nil
}

func builtinSplit(_ context.Context, _ builtinEvaluator, lhs any, args []any, _ []string, _ expr.Expression, _ Scope) (any, error) {
	s, ok := lhs.(string)
	if !ok {
		return nil, receiverError("Split", "a string", lhs)
	}
	sep, ok := args[0].(string)
	if !ok {
		return nil, argumentError("Split", "a string", 1, args[0])
	}
	parts := strings.Split(s, sep)
	// Convert to []any for consistency
	result := make([]any, len(parts))
	for i, p := range parts {
		result[i] = p
	}
	return result, nil
}

func builtinJoin(_ context.Context, _ builtinEvaluator, lhs any, args []any, _ []string, _ expr.Expression, _ Scope) (any, error) {
	slice, err := asSlice("Join", lhs)
	if err != nil {
		return nil, err
	}
	sep, ok := args[0].(string)
	if !ok {
		return nil, argumentError("Join", "a string", 1, args[0])
	}
	// Convert elements to strings
	parts := make([]string, len(slice))
	for i, elem := range slice {
		s, ok := elem.(string)
		if !ok {
			return nil, elementError("Join", "a list of strings", i, elem)
		}
		parts[i] = s
	}
	return strings.Join(parts, sep), nil
}

func builtinStartsWith(_ context.Context, _ builtinEvaluator, lhs any, args []any, _ []string, _ expr.Expression, _ Scope) (any, error) {
	s, ok := lhs.(string)
	if !ok {
		return nil, receiverError("StartsWith", "a string", lhs)
	}
	prefix, ok := args[0].(string)
	if !ok {
		return nil, argumentError("StartsWith", "a string", 1, args[0])
	}
	return strings.HasPrefix(s, prefix), nil
}

func builtinEndsWith(_ context.Context, _ builtinEvaluator, lhs any, args []any, _ []string, _ expr.Expression, _ Scope) (any, error) {
	s, ok := lhs.(string)
	if !ok {
		return nil, receiverError("EndsWith", "a string", lhs)
	}
	suffix, ok := args[0].(string)
	if !ok {
		return nil, argumentError("EndsWith", "a string", 1, args[0])
	}
	return strings.HasSuffix(s, suffix), nil
}

func builtinReplace(_ context.Context, _ builtinEvaluator, lhs any, args []any, _ []string, _ expr.Expression, _ Scope) (any, error) {
	s, ok := lhs.(string)
	if !ok {
		return nil, receiverError("Replace", "a string", lhs)
	}
	old, ok := args[0].(string)
	if !ok {
		return nil, argumentError("Replace", "a string", 1, args[0])
	}
	replacement, ok := args[1].(string)
	if !ok {
		return nil, argumentError("Replace", "a string", 2, args[1])
	}
	return strings.ReplaceAll(s, old, replacement), nil
}

func builtinSubstring(_ context.Context, _ builtinEvaluator, lhs any, args []any, _ []string, _ expr.Expression, _ Scope) (any, error) {
	s, ok := lhs.(string)
	if !ok {
		return nil, receiverError("Substring", "a string", lhs)
	}

	start, ok := value.GetInt64(args[0])
	if !ok {
		return nil, argumentError("Substring", "an integer", 1, args[0])
	}

	// Indexes are runes, and every clamp runs in int64: narrowing first would
	// wrap an index no int can hold into range on a 32-bit build.
	runes := []rune(s)
	length := int64(len(runes))

	if start < 0 {
		start += length
	}
	if start < 0 {
		start = 0
	}
	if start > length {
		return "", nil
	}

	end := length
	if len(args) == 2 {
		end, ok = value.GetInt64(args[1])
		if !ok {
			return nil, argumentError("Substring", "an integer", 2, args[1])
		}
		if end < 0 {
			end += length
		}
	}
	if end < start {
		return "", nil
	}
	if end > length {
		end = length
	}

	return string(runes[int(start):int(end)]), nil
}

// --- Pattern Matching Builtin ---

func builtinMatch(_ context.Context, _ builtinEvaluator, lhs any, args []any, _ []string, _ expr.Expression, _ Scope) (any, error) {
	re, ok := args[0].(*regexp.Regexp)
	if !ok {
		return nil, argumentError("Match", "a pattern literal", 1, args[0])
	}

	s, ok := lhs.(string)
	if !ok {
		return nil, receiverError("Match", "a string", lhs)
	}

	matches := re.FindStringSubmatch(s)
	// Match is a list on every string, the empty list when nothing matches.
	result := make([]any, len(matches))
	for i, m := range matches {
		result[i] = m
	}
	return result, nil
}

// --- Utility Builtin implementations ---

func builtinTypeOf(_ context.Context, _ builtinEvaluator, lhs any, _ []any, _ []string, _ expr.Expression, _ Scope) (any, error) {
	return dslTypeName(lhs), nil
}

// predicateValue reads one evaluation of the body of name, a predicate, whose
// every evaluation yields a boolean.
func predicateValue(name string, v any) (bool, error) {
	b, ok := v.(bool)
	if !ok {
		return false, operandError(name, builtinRegistry[name].spec.Body.String(), "its body", v)
	}
	return b, nil
}

// receiverError reports that name takes what as its receiver, and v is of
// another kind. The message is the static check's, with v's kind named.
func receiverError(name, what string, v any) error {
	return fmt.Errorf("%s takes %s, and its receiver is %s", name, what, described(v))
}

// argumentError reports that name takes what at argument position, counted
// from 1, and v is of another kind.
func argumentError(name, what string, position int, v any) error {
	return fmt.Errorf("%s takes %s as its argument, and argument %d is %s", name, what, position, described(v))
}

// elementError reports that name takes what as its receiver, and the element
// at index i, counted from 0 as an index reads it, is v.
func elementError(name, what string, i int, v any) error {
	return fmt.Errorf("%s takes %s, and element %d of its receiver is %s", name, what, i, described(v))
}

// operandError reports that op takes what at position, and v is of another
// kind: "&& takes a boolean as its left operand, and it is a string".
func operandError(op, what, position string, v any) error {
	return fmt.Errorf("%s takes %s as %s, and it is %s", op, what, position, described(v))
}

// operandsError reports that op takes what, and its operands are of other
// kinds: "- takes two numbers, and its operands are a string and an integer".
func operandsError(op, what string, left, right any) error {
	return fmt.Errorf("%s takes %s, and its operands are %s and %s", op, what, described(left), described(right))
}

// orderError reports that name met a pair of values the total order does not
// rank, naming both kinds; any other error from the order is wrapped as is.
func orderError(name string, err error) error {
	if ue, ok := errors.AsType[*value.UnorderedError](err); ok {
		return fmt.Errorf("%s cannot rank %s against %s", name, described(ue.Left), described(ue.Right))
	}
	return fmt.Errorf("%s: %w", name, err)
}

// described names the kind of v with its article, in the vocabulary TypeOf
// reports: "nil", "an integer", "a list".
func described(v any) string {
	switch name := dslTypeName(v); name {
	case "nil":
		return name
	case "integer":
		return "an integer"
	case "unknown":
		return "a value of unknown kind"
	default:
		return "a " + name
	}
}

// dslTypeName maps an evaluator value onto the DSL type vocabulary that TypeOf
// reports: "nil", "boolean", "integer", "float", "string", "list", "map", or
// "unknown" for any shape outside it. A scalar is read the way
// [value.Classify] reads it, so a json.Number is the number it spells and a
// named carrier is its base kind; the vocabulary is finer than
// [value.TypeStrata]'s, which groups every numeric together.
//
// A Timestamp, Date or UUID reports as "string": [value.Coerce] renders all
// three to text, and invariants evaluate on coerced values, so no time.Time or
// uuid.UUID reaches here.
func dslTypeName(v any) string {
	if v == nil {
		return "nil"
	}
	switch v.(type) {
	case immutable.Slice:
		return "list"
	case immutable.Properties:
		return "map"
	}
	switch kind, _ := value.Classify(v); kind {
	case value.BoolKind:
		return "boolean"
	case value.IntKind:
		return "integer"
	case value.FloatKind:
		return "float"
	case value.StringKind:
		return "string"
	case value.UnspecifiedKind:
	}
	if t := reflect.TypeOf(v); t != nil {
		switch t.Kind() {
		case reflect.Slice:
			return "list"
		case reflect.Map:
			return "map"
		}
	}
	return "unknown"
}

func builtinIsNil(_ context.Context, _ builtinEvaluator, lhs any, _ []any, _ []string, _ expr.Expression, _ Scope) (any, error) {
	return value.Absent(lhs), nil
}

func builtinDefault(_ context.Context, _ builtinEvaluator, lhs any, args []any, _ []string, _ expr.Expression, _ Scope) (any, error) {
	if lhs == nil {
		return args[0], nil
	}
	return lhs, nil
}

func builtinCoalesce(_ context.Context, _ builtinEvaluator, lhs any, args []any, _ []string, _ expr.Expression, _ Scope) (any, error) {
	// Check lhs first
	if lhs != nil {
		return lhs, nil
	}
	// Check each argument
	for _, arg := range args {
		if arg != nil {
			return arg, nil
		}
	}
	return nil, nil //nolint:nilnil // all values were nil
}

// asSlice converts a value to []any for iteration. A value that holds none
// ([value.Absent]), a nil slice included, iterates as no element.
func asSlice(funcName string, val any) ([]any, error) {
	if value.Absent(val) {
		return []any{}, nil
	}
	elems, ok := value.ListElems(val)
	if !ok {
		return nil, receiverError(funcName, "a list", val)
	}
	return elems, nil
}
