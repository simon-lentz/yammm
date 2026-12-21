package eval_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/eval"
	"github.com/simon-lentz/yammm/internal/expr"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

// A collection function reads a nil receiver as empty, and a receiver that is no list is an error.
func TestCollectionFunctions_ReadNilAsEmpty(t *testing.T) {
	t.Parallel()
	var rows []row
	for _, call := range []string{
		"Reduce(0) |$a, $x| { $a }", "Map |$x| { $x }", "Filter |$x| { true }", "Count |$x| { true }",
		"All |$x| { true }", "Any |$x| { true }", "AllOrNone |$x| { true }", "Compact", "Unique", "Sum", "First",
		"Last", "Sort", "Reverse", "Flatten", "Contains(1)", "Join(\",\")", "Min", "Max",
	} {
		name := strings.FieldsFunc(call, func(r rune) bool { return r == ' ' || r == '(' })[0]
		rows = append(rows, row{anInteger + " -> " + call + " == nil", name + " takes a list, and its receiver is an integer"})
	}
	rows = append(rows,
		row{"absentList -> Map |$x| { $x } == []", "true"},
		row{"absentList -> Filter |$x| { true } == []", "true"},
		row{"absentList -> Count |$x| { true } == 0", "true"},
		row{"absentList -> All |$x| { false }", "true"},
		row{"absentList -> Any |$x| { true }", "false"},
		row{"absentList -> AllOrNone |$x| { false }", "true"},
		row{"absentList -> Compact == []", "true"},
		row{"absentList -> Unique == []", "true"},
		row{"absentList -> Sum == 0", "true"},
		row{"absentList -> Sum -> TypeOf == \"integer\"", "true"},
		row{"absentList -> First == nil", "true"},
		row{"absentList -> Last == nil", "true"},
		row{"absentList -> Sort == []", "true"},
		row{"absentList -> Reverse == []", "true"},
		row{"absentList -> Flatten == []", "true"},
		row{"absentList -> Contains(1)", "false"},
		row{"absentList -> Reduce(5) |$a, $x| { $a } == 5", "true"},
		row{"absentList -> Reduce |$a, $x| { $a } == nil", "reduce of empty sequence with no initial value"},
		row{"absentList -> Min == nil", "min of empty sequence"},
		row{"absentList -> Max == nil", "max of empty sequence"},
	)
	check(t, rows)
}

// Reduce starts from its initial value, or else from the first element, and binds $0 and $1 to any
// parameter a call leaves unnamed.
func TestReduce(t *testing.T) {
	t.Parallel()
	check(t, []row{
		{"xs -> Reduce(0) |$a, $x| { $a + $x } == 6", "true"},
		{"xs -> Reduce(10) { $0 + $1 } == 16", "true"},
		{"xs -> Reduce |$a, $x| { $a + $x } == 6", "true"},
		{"xs -> Reduce |$a| { $a + $1 } == 6", "true"},
		{"[1] -> Reduce |$a, $x| { $a + $x } == 1", "true"},
		{"ss -> Reduce |$a, $x| { $x + $a } == \"cba\"", "true"},
		{"xs -> Reduce(absentInt) |$a, $x| { $a + $x } == 0", plusNil},
	})
}

// Map, Filter and Count bind $0 to an element when the call names no parameter. A predicate's body is a
// boolean.
func TestMapFilterCount(t *testing.T) {
	t.Parallel()
	check(t, []row{
		{"xs -> Map |$x| { $x * 2 } == [6, 2, 4]", "true"},
		{"xs -> Map { $0 * 2 } == [6, 2, 4]", "true"},
		{"xs -> Filter |$x| { $x > 1 } == [3, 2]", "true"},
		{"xs -> Filter { $0 > 1 } == [3, 2]", "true"},
		{"xs -> Filter { $0 > 5 } == []", "true"},
		{"xs -> Count |$x| { $x > 1 } == 2", "true"},
		{"xs -> Count { $0 % 2 == 0 } == 1", "true"},
		{"xs -> Map |$x| { $x + absentInt } == []", "+ takes two numbers, two strings or two lists, and its operands are an integer and nil"},
		{"xs -> Filter { absentFlag } == []", "Filter takes a boolean as its body, and it is nil"},
		{"xs -> Filter |$x| { [$x] -> Reduce(0) |$a, $y| { $y } } == []", "Filter takes a boolean as its body, and it is an integer"},
		{"xs -> Filter |$x| { $x + absentInt > 0 } == []", "+ takes two numbers, two strings or two lists, and its operands are an integer and nil"},
		{"xs -> Count { absentFlag } == 0", "Count takes a boolean as its body, and it is nil"},
		{"xs -> Count |$x| { $x + absentInt > 0 } == 0", "+ takes two numbers, two strings or two lists, and its operands are an integer and nil"},
	})
}

// All and Any stop at the first element that decides, and All and AllOrNone hold on an empty list.
func TestAllAnyAllOrNone(t *testing.T) {
	t.Parallel()
	check(t, []row{
		{"xs -> All |$x| { $x > 0 }", "true"},
		{"xs -> All |$x| { $x > 1 }", "false"},
		{"xs -> All |$x| { $x < 3 ? { absentFlag : false } }", "false"},
		{"xs -> Any |$x| { $x > 2 }", "true"},
		{"xs -> Any |$x| { $x > 3 }", "false"},
		{"xs -> Any |$x| { $x > 2 ? { true : absentFlag } }", "true"},
		{"xs -> AllOrNone |$x| { $x > 0 }", "true"},
		{"xs -> AllOrNone |$x| { $x > 5 }", "true"},
		{"xs -> AllOrNone |$x| { $x > 1 }", "false"},
		{"xs -> All { absentFlag }", "All takes a boolean as its body, and it is nil"},
		{"xs -> Any { absentFlag }", "Any takes a boolean as its body, and it is nil"},
		{"xs -> AllOrNone { absentFlag }", "AllOrNone takes a boolean as its body, and it is nil"},
		{"xs -> All |$x| { $x + absentInt > 0 }", "+ takes two numbers, two strings or two lists, and its operands are an integer and nil"},
		{"xs -> Any |$x| { $x + absentInt > 0 }", "+ takes two numbers, two strings or two lists, and its operands are an integer and nil"},
		{"xs -> AllOrNone |$x| { $x + absentInt > 0 }", "+ takes two numbers, two strings or two lists, and its operands are an integer and nil"},
	})
}

// Unique compares by ==, keeping each first occurrence in order.
func TestListFunctions(t *testing.T) {
	t.Parallel()
	check(t, []row{
		{"[1, nil, 2, nil] -> Compact == [1, 2]", "true"},
		{"xs -> Compact == [3, 1, 2]", "true"},
		{"[1, 1.0, 2, 1] -> Unique == [1, 2]", "true"},
		{"[LINES[0], LINES[1], LINES[0]] -> Unique == LINES", "true"},
		{"xs -> First == 3", "true"},
		{"xs -> Last == 2", "true"},
		{"xs -> Sort == [1, 2, 3]", "true"},
		{"[\"b\", \"c\", \"a\"] -> Sort == [\"a\", \"b\", \"c\"]", "true"},
		{"[\"two\", 1, nil, 3] -> Sort == [nil, 1, 3, \"two\"]", "true"},
		{"xs -> Reverse == [2, 1, 3]", "true"},
		{"matrix -> Flatten == [1, 2, 3]", "true"},
		{"[xs, [4]] -> Flatten == [3, 1, 2, 4]", "true"},
		{"[[1], 2, [[3]]] -> Flatten == [1, 2, [3]]", "true"},
		{"xs -> Contains(2)", "true"},
		{"xs -> Contains(2.0)", "true"},
		{"xs -> Contains(5)", "false"},
		{maps + " -> Sort == []", "Sort cannot rank a map against a map"},
		{"(" + maps + " + " + maps + ") -> Sort == []", "Sort cannot rank a map against a map"},
		{"xs -> Contains(" + anError + ")", plusNil},
	})
}

// Len counts runes, elements or members, and reads nil as zero.
func TestLen(t *testing.T) {
	t.Parallel()
	check(t, []row{
		{"s -> Len == 5", "true"},
		{"\"日本\" -> Len == 2", "true"},
		{"xs -> Len == 3", "true"},
		{"[1, 2] -> Len == 2", "true"},
		{"LINES[1] -> Len == 3", "true"},
		{"absent -> Len == 0", "true"},
		{anInteger + " -> Len == 0", "Len takes a string, a list or a map, and its receiver is an integer"},
	})
}

// One float makes the sum a float, and integers sum exactly within int64.
func TestSum(t *testing.T) {
	t.Parallel()
	check(t, []row{
		{"xs -> Sum == 6", "true"},
		{"xs -> Sum -> TypeOf == \"integer\"", "true"},
		{"fs -> Sum == 4.0", "true"},
		{"fs -> Sum -> TypeOf == \"float\"", "true"},
		{"vec -> Sum == 7.0", "true"},
		{"[1, 2.5] -> Sum == 3.5", "true"},
		{"[big, big, 0.5] -> Sum == big * 2.0", "true"},
		{"[0.5, big, big] -> Sum == big * 2.0", "true"},
		{"[big, 1] -> Sum == 0", "integer overflow in Sum"},
		{"[1, absentInt] -> Sum == 0", "Sum takes a list of numbers, and element 1 of its receiver is nil"},
		{"[1, " + aString + "] -> Sum == 0", "Sum takes a list of numbers, and element 1 of its receiver is a string"},
	})
}

// Sum classifies in one pass and adds in another, so it allocates nothing for each element.
func TestSum_AllocatesNothingPerElement(t *testing.T) {
	// AllocsPerRun refuses to run in a parallel test.
	s := yammmtest.Must(schema.LoadString(t.Context(), `schema "sum"

type T {
	id String primary
	ns List<Integer>
	fs List<Float>
	! "ns" ns -> Sum >= 0
	! "fs" fs -> Sum >= 0
	! "sum" [0, 0, 0] -> Sum >= 0
	! "len" [0, 0, 0] -> Len >= 0
}
`, "sum.yammm"))
	typ, ok := s.ResolveTypeName("T")
	require.True(t, ok)
	trees := map[string]expr.Expression{}
	for inv := range typ.Invariants() {
		trees[inv.Name()] = expr.InvariantExpression(inv)
	}
	scope := func(n int) *eval.Scope {
		ns, fs := make([]any, n), make([]any, n)
		for i := range n {
			ns[i], fs[i] = int64(0), float64(i)+0.5
		}
		inst, err := instance.NewValidator(s).ValidateOne(t.Context(), "T", instance.RawInstance{Properties: map[string]any{"id": "t", "ns": ns, "fs": fs}})
		require.NoError(t, err)
		return eval.PropertyScopeOf(inst.Properties())
	}
	ev := eval.NewEvaluator()
	allocs := func(tree expr.Expression, scope *eval.Scope) float64 {
		return testing.AllocsPerRun(100, func() {
			holds, err := ev.EvaluateBool(t.Context(), tree, scope)
			if err != nil || !holds {
				t.Fatal(holds, err)
			}
		})
	}
	small, large := scope(3), scope(300)
	for name, tree := range trees {
		assert.Equal(t, allocs(tree, small), allocs(tree, large), name)
	}
	assert.Equal(t, allocs(trees["len"], small), allocs(trees["sum"], small), "Sum allocates no more than Len over a list literal")
}

// Then and Lest evaluate their body only when they yield it, and With always does.
func TestThenLestWith(t *testing.T) {
	t.Parallel()
	check(t, []row{
		{"s -> Then |$v| { $v + \"!\" } == \"north!\"", "true"},
		{"s -> Then { $0 + \"!\" } == \"north!\"", "true"},
		{"absent -> Then |$v| { absentInt + 1 } == nil", "true"},
		{"absent -> Lest { \"d\" } == \"d\"", "true"},
		{"s -> Lest { absent + \"x\" } == \"north\"", "true"},
		{"i -> With |$v| { $v * 2 } == 14", "true"},
		{"i -> With { $0 * 2 } == 14", "true"},
		{"absent -> With |$v| { $v == nil }", "true"},
	})
}

// Floor, Ceil and Round leave an integer one, and Round rounds half to even.
func TestNumericFunctions(t *testing.T) {
	t.Parallel()
	check(t, []row{
		{"i -> Abs == 7 && i -> Abs -> TypeOf == \"integer\"", "true"},
		{"-i -> Abs == 7 && -i -> Abs -> TypeOf == \"integer\"", "true"},
		{"-f -> Abs == 2.5", "true"},
		{"(small + 1) -> Abs == big", "true"},
		{"small -> Abs == 0", "integer overflow in Abs"},
		{"i -> Floor == 7 && i -> Floor -> TypeOf == \"integer\"", "true"},
		{"f -> Floor == 2.0 && f -> Floor -> TypeOf == \"float\"", "true"},
		{"-f -> Floor == -3.0", "true"},
		{"i -> Ceil == 7 && i -> Ceil -> TypeOf == \"integer\"", "true"},
		{"f -> Ceil == 3.0", "true"},
		{"i -> Round == 7 && i -> Round -> TypeOf == \"integer\"", "true"},
		{"f -> Round == 2.0", "true"},
		{"(f + 1) -> Round == 4.0", "true"},
		{"(f + 0.1) -> Round == 3.0", "true"},
		{"absentInt -> Abs == 0", "Abs takes a number, and its receiver is nil"},
		{"absentInt -> Floor == 0", "Floor takes a number, and its receiver is nil"},
		{"absentInt -> Ceil == 0", "Ceil takes a number, and its receiver is nil"},
		{"absentInt -> Round == 0", "Round takes a number, and its receiver is nil"},
		{aString + " -> Abs == 0", "Abs takes a number, and its receiver is a string"},
		{aBoolean + " -> Floor == 0", "Floor takes a number, and its receiver is a boolean"},
		{aList + " -> Ceil == 0", "Ceil takes a number, and its receiver is a list"},
		{aMap + " -> Round == 0", "Round takes a number, and its receiver is a map"},
	})
}

// Nil ranks below every value, so a -> Min(nil) is nil and a -> Max(nil) is a. With an argument both sides
// are scalars.
func TestMinMaxCompare(t *testing.T) {
	t.Parallel()
	check(t, []row{
		{"i -> Min(3) == 3", "true"},
		{"i -> Min(9) == 7", "true"},
		{"i -> Min(7.0) -> TypeOf == \"integer\"", "true"},
		{"i -> Max(9) == 9", "true"},
		{"i -> Max(3) == 7", "true"},
		{"i -> Max(7.0) -> TypeOf == \"integer\"", "true"},
		{"\"a\" -> Min(1) == 1", "true"},
		{"absentInt -> Min(3) == nil", "true"},
		{"i -> Max(absentInt) == 7", "true"},
		{"xs -> Min == 1", "true"},
		{"xs -> Max == 3", "true"},
		{"fs -> Min == 1.5", "true"},
		{"[\"b\", 2] -> Max == \"b\"", "true"},
		{"[1, 3, 2] -> Max == 3", "true"},
		{"i -> Compare(8) == -1", "true"},
		{"i -> Compare(7.0) == 0", "true"},
		{"\"b\" -> Compare(\"a\") == 1", "true"},
		{"[1, 2] -> Compare([1]) == 1", "true"},
		{aList + " -> Min(1) == 1", "Min takes a scalar when it has an argument, and its receiver is a list"},
		{aList + " -> Max(1) == 1", "Max takes a scalar when it has an argument, and its receiver is a list"},
		{"i -> Min(" + aList + ") == 1", "Min takes a scalar the total order ranks as its argument, and argument 1 is a list"},
		{"i -> Max(" + aList + ") == 1", "Max takes a scalar the total order ranks as its argument, and argument 1 is a list"},
		{aMap + " -> Min(1) == 1", "Min cannot rank a map against an integer"},
		{aMap + " -> Max(1) == 1", "Max cannot rank a map against an integer"},
		{maps + " -> Min == nil", "Min cannot rank a map against a map"},
		{maps + " -> Max == nil", "Max cannot rank a map against a map"},
		{aMap + " -> Compare(1) == 0", "Compare cannot rank a map against an integer"},
	})
}

// A string function errs on a receiver or an argument that is no string, nil included.
func TestStringFunctions(t *testing.T) {
	t.Parallel()
	check(t, []row{
		{"s -> Upper == \"NORTH\"", "true"},
		{"\"NoRth\" -> Lower == \"north\"", "true"},
		{"\" x \" -> Trim == \"x\"", "true"},
		{"s -> TrimPrefix(\"no\") == \"rth\"", "true"},
		{"s -> TrimSuffix(\"th\") == \"nor\"", "true"},
		{"\"a,b\" -> Split(\",\") == [\"a\", \"b\"]", "true"},
		{"ss -> Join(\"-\") == \"a-b-c\"", "true"},
		{"[] -> Join(\"-\") == \"\"", "true"},
		{"s -> StartsWith(\"no\")", "true"},
		{"s -> StartsWith(\"th\")", "false"},
		{"s -> EndsWith(\"th\")", "true"},
		{"s -> EndsWith(\"no\")", "false"},
		{"\"aXbX\" -> Replace(\"X\", \"-\") == \"a-b-\"", "true"},
		{"absent -> Upper == \"\"", "Upper takes a string, and its receiver is nil"},
		{"absent -> Lower == \"\"", "Lower takes a string, and its receiver is nil"},
		{"absent -> Trim == \"\"", "Trim takes a string, and its receiver is nil"},
		{"absent -> TrimPrefix(\"a\") == \"\"", "TrimPrefix takes a string, and its receiver is nil"},
		{"absent -> TrimSuffix(\"a\") == \"\"", "TrimSuffix takes a string, and its receiver is nil"},
		{"absent -> Split(\",\") == []", "Split takes a string, and its receiver is nil"},
		{"absent -> StartsWith(\"a\")", "StartsWith takes a string, and its receiver is nil"},
		{"absent -> EndsWith(\"a\")", "EndsWith takes a string, and its receiver is nil"},
		{"absent -> Replace(\"a\", \"b\") == \"\"", "Replace takes a string, and its receiver is nil"},
		{aFloat + " -> Upper == \"\"", "Upper takes a string, and its receiver is a float"},
		{"s -> TrimPrefix(absent) == \"\"", "TrimPrefix takes a string as its argument, and argument 1 is nil"},
		{"s -> TrimSuffix(absent) == \"\"", "TrimSuffix takes a string as its argument, and argument 1 is nil"},
		{"s -> Split(absent) == []", "Split takes a string as its argument, and argument 1 is nil"},
		{"ss -> Join(absent) == \"\"", "Join takes a string as its argument, and argument 1 is nil"},
		{"s -> StartsWith(absent)", "StartsWith takes a string as its argument, and argument 1 is nil"},
		{"s -> EndsWith(absent)", "EndsWith takes a string as its argument, and argument 1 is nil"},
		{"s -> Replace(absent, \"-\") == \"\"", "Replace takes a string as its argument, and argument 1 is nil"},
		{"s -> Replace(\"X\", absent) == \"\"", "Replace takes a string as its argument, and argument 2 is nil"},
		{"[s, absent] -> Join(\",\") == \"\"", "Join takes a list of strings, and element 1 of its receiver is nil"},
	})
}

// An index counts runes, a negative one counts from the end, and an index out of range clamps.
func TestSubstring(t *testing.T) {
	t.Parallel()
	check(t, []row{
		{"s -> Substring(1) == \"orth\"", "true"},
		{"s -> Substring(1, 3) == \"or\"", "true"},
		{"s -> Substring(-3) == \"rth\"", "true"},
		{"s -> Substring(1, -1) == \"ort\"", "true"},
		{"s -> Substring(-99) == \"north\"", "true"},
		{"s -> Substring(0, 99) == \"north\"", "true"},
		{"s -> Substring(7, 9) == \"\"", "true"},
		{"s -> Substring(3, 1) == \"\"", "true"},
		{"s -> Substring(big) == \"\"", "true"},
		{"s -> Substring(0, big) == \"north\"", "true"},
		{"s -> Substring(small) == \"north\"", "true"},
		{"s -> Substring(0, small) == \"\"", "true"},
		{"\"日本語\" -> Substring(1, 2) == \"本\"", "true"},
		{"absent -> Substring(0) == \"\"", "Substring takes a string, and its receiver is nil"},
		{"s -> Substring(absentInt) == \"\"", "Substring takes an integer as its argument, and argument 1 is nil"},
		{"s -> Substring(0, absentInt) == \"\"", "Substring takes an integer as its argument, and argument 2 is nil"},
	})
}

// Match is the matched text and then each group, "" for a group that took no part, and empty when nothing
// matches.
func TestMatch(t *testing.T) {
	t.Parallel()
	check(t, []row{
		{"s -> Match(/n(o)(x)?/) == [\"no\", \"o\", \"\"]", "true"},
		{"s -> Match(/z/) == []", "true"},
		{"absent -> Match(/z/) == []", "Match takes a string, and its receiver is nil"},
		{anInteger + " -> Match(/z/) == []", "Match takes a string, and its receiver is an integer"},
	})
}

// TypeOf names a Timestamp, a Date and a UUID "string", since an invariant reads stored values.
func TestTypeOf(t *testing.T) {
	t.Parallel()
	var rows []row
	for value, kind := range map[string]string{
		"absent": "nil", "b": "boolean", "i": "integer", "f": "float", "s": "string", "when": "string",
		"day": "string", "uid": "string", "xs": "list", "vec": "list", "[1]": "list", "LINES": "list",
		"LINES[0]": "map", "PLACED_BY": "string", "REGION": "list",
	} {
		rows = append(rows, row{value + " -> TypeOf == \"" + kind + "\"", "true"})
	}
	check(t, rows)
}

// IsNil holds for nil alone, so an empty list and an empty string are present.
func TestNilGuards(t *testing.T) {
	t.Parallel()
	check(t, []row{
		{"absent -> IsNil", "true"},
		{"absentList -> IsNil", "true"},
		{"s -> IsNil", "false"},
		{"[] -> IsNil", "false"},
		{"\"\" -> IsNil", "false"},
		{"absent -> Default(\"d\") == \"d\"", "true"},
		{"s -> Default(\"d\") == \"north\"", "true"},
		{"absent -> Coalesce(nil, \"c\", \"d\") == \"c\"", "true"},
		{"s -> Coalesce(\"c\") == \"north\"", "true"},
		{"absent -> Coalesce(absent, nil) == nil", "true"},
		{anError + " -> IsNil", plusNil},
	})
}
