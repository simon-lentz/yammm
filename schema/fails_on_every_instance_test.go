package schema_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/schema"
)

// invariantIssues renders each issue of res as its code and the message before
// " in invariant", so a row states every issue the load draws.
func invariantIssues(res diag.Result) []string {
	var got []string
	for is := range res.Issues() {
		msg, _, _ := strings.Cut(is.Message(), " in invariant")
		got = append(got, is.Code().String()+" "+msg)
	}
	return got
}

// wantIssues loads each row's invariant and holds it to exactly the issues the
// row names, in order.
func wantIssues(t *testing.T, rows map[string][]string) {
	t.Helper()
	for inv, want := range rows {
		t.Run(inv, func(t *testing.T) {
			t.Parallel()
			if got := invariantIssues(loadInvariant(t, inv)); !slices.Equal(got, want) {
				t.Errorf("issues:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
			}
		})
	}
}

// wantLoads holds each invariant to a clean load.
func wantLoads(t *testing.T, invs ...string) {
	t.Helper()
	for _, inv := range invs {
		t.Run(inv, func(t *testing.T) {
			t.Parallel()
			if res := loadInvariant(t, inv); diagtest.Err(res) != nil {
				t.Errorf("refused: %v", res)
			}
		})
	}
}

// Min and Max with no argument and Reduce with no seed error on a list of no
// element, so a receiver the check knows is empty is refused as nil is: the
// empty list literal, and what a function or a guard makes of one.
func TestStaticInvariant_AnEmptyReceiverIsRefusedAsNilIs(t *testing.T) {
	t.Parallel()
	const (
		minEmpty    = "E_INVALID_INVARIANT Min takes a list that holds an element, and its receiver is not one"
		maxEmpty    = "E_INVALID_INVARIANT Max takes a list that holds an element, and its receiver is not one"
		reduceEmpty = "E_INVALID_INVARIANT Reduce takes a list that holds an element, and its receiver is not one"
	)
	wantIssues(t, map[string][]string{
		`([] -> Min) == nil`:                     {minEmpty},
		`([] -> Max) == nil`:                     {maxEmpty},
		`([] -> Reduce |$a, $x| { $a }) == nil`:  {reduceEmpty},
		`(nil -> Min) == nil`:                    {minEmpty},
		`(nil -> Reduce |$a, $x| { $a }) == nil`: {reduceEmpty},
		`(nil -> Sort -> Min) == nil`:            {minEmpty},
		`(nil -> Filter { true } -> Max) == nil`: {maxEmpty},
		`([] -> Map { $0 } -> Min) == nil`:       {minEmpty},
		`(nil -> Flatten -> Max) == nil`:         {maxEmpty},
		// an element that is nil, or that is the empty list, leaves nothing
		`([[]] -> Flatten -> Min) == nil`:                 {minEmpty},
		`([nil] -> Compact -> Min) == nil`:                {minEmpty},
		`([[nil]] -> Flatten -> Compact -> Min) == nil`:   {minEmpty},
		`([[], nil] -> Flatten -> Compact -> Min) == nil`: {minEmpty},
		`(tags -> Map { nil } -> Compact -> Min) == nil`:  {minEmpty},
		`(tags -> Map { [] } -> Flatten -> Min) == nil`:   {minEmpty},
		`([] -> Reverse -> Unique -> Sort -> Max) == nil`: {maxEmpty},
		`(([] + []) -> Min) == nil`:                       {minEmpty},
		`((f1 ? { [] : nil }) -> Min) == nil`:             {minEmpty},
		// a predicate that is always false keeps no element
		`(tags -> Filter { false } -> Min) == nil`:                                {minEmpty},
		`(tags -> Filter { 1 > 2 } -> Min) == nil`:                                {minEmpty},
		`(tags -> Filter { (2 - 1) != 1 } -> Min) == nil`:                         {minEmpty},
		`($0 -> Filter { false } -> Min) == nil`:                                  {minEmpty},
		`((tags -> Reduce(0) |$a, $x| { $x }) -> Filter { false } -> Min) == nil`: {minEmpty},
		// a guard yields its receiver when that is never nil
		`([] -> Default([1]) -> Min) == nil`:                         {minEmpty},
		`([] -> Coalesce([1], [2]) -> Min) == nil`:                   {minEmpty},
		`([] -> Lest { [1] } -> Min) == nil`:                         {minEmpty},
		`(nil -> Default([]) -> Min) == nil`:                         {minEmpty},
		`(nil -> Coalesce(nil, [], [1]) -> Min) == nil`:              {minEmpty},
		`(tags -> Filter { false } -> Default(["a"]) -> Min) == nil`: {minEmpty},
		// with no element, a seeded Reduce is its seed
		`([] -> Reduce([]) |$a, $x| { [1] } -> Min) == nil`:  {minEmpty},
		`([] -> Reduce("a") |$a, $x| { $a } -> Abs) == nil`:  {"E_INVALID_INVARIANT Abs takes a number, and its receiver is not one"},
		`(nil -> Reduce(0) |$a, $x| { $a } -> Upper) == nil`: {"E_INVALID_INVARIANT Upper takes a string, and its receiver is not one"},
	})
	// A seed, an argument, or a list that may hold an element loads.
	wantLoads(t,
		`([] -> Reduce(0) |$a, $x| { $a }) == 0`,
		`(nil -> Reduce(0) |$a, $x| { $a }) == 0`,
		`(nil -> Min(1)) == nil`,
		`(tags -> Min) != ""`,
		`([1] -> Max) == 1`,
		`(tags -> Filter { $0 != "" } -> Min) != ""`,
		`(tags -> Filter { true } -> Min) != ""`,
		`(tags -> Filter { 2 > 1 } -> Min) != ""`,
		// an element of no settled kind may be a list that holds nil
		`([[[nil], 1] -> Flatten -> Min -> Then { [] }] -> Flatten -> Min) == nil`,
		`([tags + (tags -> Reduce { $0 })] -> Flatten -> Map |$v| { $v -> Then { [] } } -> Flatten -> Min) == nil`,
		// nil among the elements is an element until Compact removes it
		`([nil] -> Min) == nil`,
		`([[], nil] -> Flatten -> Min) == nil`,
		`([[1], nil] -> Flatten -> Compact -> Min) == 1`,
		`([[1], []] -> Flatten -> Min) == 1`,
		// an optional receiver may be nil, so the fallback may be what it yields
		`(tags -> Default([]) -> Min) != ""`,
		`(tags -> Coalesce([], ["a"]) -> Min) != ""`,
		`((f1 ? { [] : ["a"] }) -> Min) != ""`,
		// Map's body over no element names no element kind
		`([] -> Map { 1 } -> Join(",")) == ""`,
		// Reduce makes no claim over a receiver that may hold an element
		`(tags -> Reduce([]) |$a, $x| { $a } -> Min) == nil`,
	)
}

// Filter, Count, All, Any and AllOrNone read each evaluation of their body as
// a boolean, so a body of another known kind is refused at load, nil among
// them; a body of unknown kind loads.
func TestStaticInvariant_APredicateBodyIsABoolean(t *testing.T) {
	t.Parallel()
	wantIssues(t, map[string][]string{
		`tags -> All { ["a", "b"] }`:            {"E_INVALID_INVARIANT All takes a boolean as its body, and it is not one"},
		`tags -> Any |$t| { $t }`:               {"E_INVALID_INVARIANT Any takes a boolean as its body, and it is not one"},
		`(tags -> Filter { nil } -> Len) == 0`:  {"E_INVALID_INVARIANT Filter takes a boolean as its body, and it is not one"},
		`(tags -> Count { 1 }) == 0`:            {"E_INVALID_INVARIANT Count takes a boolean as its body, and it is not one"},
		`LINES -> AllOrNone |$l| { $l }`:        {"E_INVALID_INVARIANT AllOrNone takes a boolean as its body, and it is not one"},
		`LINES -> All |$l| { $l.qty }`:          {"E_INVALID_INVARIANT All takes a boolean as its body, and it is not one"},
		`CUSTOMERS -> Any |$c| { $c -> Upper }`: {"E_INVALID_INVARIANT Any takes a boolean as its body, and it is not one"},
	})
	wantLoads(t,
		`tags -> All { $0 != "" }`,
		`LINES -> Any |$l| { $l.qty > 0 }`,
		`[] -> All { $0 }`,
		`tags -> All { f1 }`,
		`(tags -> Count { true }) >= 0`,
		`tags -> All { (tags -> Reduce(0) |$a, $b| { $a }) }`,
		// the bodies of Map and Reduce yield any value
		`(tags -> Map { $0 -> Len } -> Sum) >= 0`,
	)
}

// Min and Max with an argument rank a scalar against a scalar, so a list
// argument is refused as a list receiver is: the order would rank the list
// above every scalar and hand it back.
func TestStaticInvariant_MinAndMaxTakeAScalarArgument(t *testing.T) {
	t.Parallel()
	wantIssues(t, map[string][]string{
		`(name -> Max(tags)) != nil`: {"E_INVALID_INVARIANT Max takes a scalar the total order ranks as its argument, and argument 1 is not one"},
		`(name -> Min([1])) != nil`:  {"E_INVALID_INVARIANT Min takes a scalar the total order ranks as its argument, and argument 1 is not one"},
		// a composite key is a list of strings
		`(name -> Max(REGION)) != nil`:      {"E_INVALID_INVARIANT Max takes a scalar the total order ranks as its argument, and argument 1 is not one"},
		`(name -> Min(nil -> Sort)) != nil`: {"E_INVALID_INVARIANT Min takes a scalar the total order ranks as its argument, and argument 1 is not one"},
	})
	wantLoads(t,
		`(name -> Max("a")) != nil`,
		`(name -> Min(nil)) == nil`,
		`(name -> Max(PLACED_BY)) != nil`,
		`(name -> Max(tags[0])) != nil`,
		`(name -> Max(tags -> Reduce(0) |$a, $b| { $a })) != nil`,
	)
}

// An integer division or modulo by the constant zero errors on every
// instance: `%` whatever its left operand, `/` when that operand is an
// integer constant too. A float divided by zero is ±Inf, and the check does not
// know that an Integer property is no float, so `/` by zero with any other left
// operand loads; a divisor read from the data may be zero on one instance alone.
func TestStaticInvariant_AConstantIntegerDivisionByZeroIsRefused(t *testing.T) {
	t.Parallel()
	const (
		div = "E_INVALID_INVARIANT integer division by zero"
		mod = "E_INVALID_INVARIANT modulo by zero"
	)
	wantIssues(t, map[string][]string{
		`1 / 0 == 0`:                 {div},
		`-1 / -0 == 0`:               {div},
		`1 % 0 == 0`:                 {mod},
		`MAIN_LINE.qty % 0 == 0`:     {mod},
		`MAIN_LINE.qty % -0 == 0`:    {mod},
		`(1 / 0 + 2 % 0) == 0`:       {div, mod},
		`LINES -> All { 1 / 0 > 0 }`: {div},
	})
	wantLoads(t,
		`(1.0 / 0) > 0`,
		`(1 / 0.0) > 0`,
		`(MAIN_LINE.qty / 0) == 0`,
		`(1 / MAIN_LINE.qty) > 0`,
		`(MAIN_LINE.qty % MAIN_LINE.qty) == 0`,
		`(1 / 2) == 0`,
		`(1 % 2) == 1`,
	)
}

// A modulo by zero whose left operand `%` already refuses is that one break,
// and a negated zero is the constant zero.
func TestStaticInvariant_ADivisionByZeroIsJudgedOnce(t *testing.T) {
	t.Parallel()
	const (
		integerLeft = "E_INVALID_INVARIANT % takes an integer as its left operand, and it is not one"
		mod         = "E_INVALID_INVARIANT modulo by zero"
		div         = "E_INVALID_INVARIANT integer division by zero"
	)
	wantIssues(t, map[string][]string{
		`1.5 % 0 == 0`:              {integerLeft},
		`"a" % 0 == 0`:              {integerLeft},
		`nil % 0 == 0`:              {integerLeft},
		`MAIN_LINE.qty % -(0) == 0`: {mod},
		`-(1) / -(-(0)) == 0`:       {div},
		// a literal the check reports on its own is the one break
		`/a/ % 0 == 0`:       {"E_INVALID_INVARIANT a pattern literal stands only on the right of =~ or !~ and as the argument of Match"},
		`(/(/ % 0) == 0`:     {"E_INVALID_INVARIANT invalid regexp literal: error parsing regexp: missing closing ): `(`"},
		"\"a\xff\" % 0 == 0": {"E_SYNTAX invalid UTF-8 encoding"},
	})
	wantLoads(t, `(MAIN_LINE.qty % -(2)) == 1`, `(-(1) / 2) == 0`)
}

// The right of `in` is named as every other operand is, in the form the
// evaluator's message takes too.
func TestStaticInvariant_InNamesItsRightOperand(t *testing.T) {
	t.Parallel()
	wantIssues(t, map[string][]string{
		`"a" in name`:      {"E_INVALID_INVARIANT in takes a list as its right operand, and it is not one"},
		`"a" in MAIN_LINE`: {"E_INVALID_INVARIANT in takes a list as its right operand, and it is not one"},
	})
	wantLoads(t, `"a" in tags`, `("a" in nil) == false`)
}

// The check folds integer constants by the evaluator's own arithmetic, so a fold
// that overflows or divides by zero is refused wherever it is written, and once.
func TestStaticInvariant_AnIntegerConstantIsFolded(t *testing.T) {
	t.Parallel()
	const (
		mod      = "E_INVALID_INVARIANT modulo by zero"
		div      = "E_INVALID_INVARIANT integer division by zero"
		overflow = "E_INVALID_INVARIANT integer overflow in "
	)
	wantIssues(t, map[string][]string{
		`MAIN_LINE.qty % (1 - 1) == 0`:                   {mod},
		`MAIN_LINE.qty % (9223372036854775807 + 1) == 0`: {overflow + "+"},
		// A refused fold is no known fact, so nothing is refused by it.
		`(["z"] -> Filter |$z| { ((9223372036854775807 + 1) -> Then { 0 }) != 0 } -> Min) == "z"`: {overflow + "+"},
		`MAIN_LINE.qty % (4 % 2) == 0`:                                         {mod},
		`MAIN_LINE.qty % (2 * 3 - 6) == 0`:                                     {mod},
		`1 / (2 + -2) == 0`:                                                    {div},
		`9223372036854775807 + 1 > 0`:                                          {overflow + "+"},
		`-9223372036854775808 - 1 < 0`:                                         {overflow + "-"},
		`9223372036854775807 * 2 > 0`:                                          {overflow + "*"},
		`-9223372036854775808 / -1 > 0`:                                        {overflow + "/"},
		`-(-9223372036854775808) > 0`:                                          {overflow + "unary -"},
		`MAIN_LINE.qty % -(-9223372036854775808) == 0`:                         {overflow + "unary -"},
		`MAIN_LINE.qty % (9223372036854775807 + 1 - 9223372036854775807) == 0`: {overflow + "+"},
		`f1 == nil || 9223372036854775807 + 1 > 0`:                             {overflow + "+"},
		// a value that is one constant whichever alternative it takes
		`MAIN_LINE.qty % (f1 ? { 0 : 1 - 1 }) == 0`:              {mod},
		`MAIN_LINE.qty % (0 -> Default(5)) == 0`:                 {mod},
		`MAIN_LINE.qty % (nil -> Default(0)) == 0`:               {mod},
		`MAIN_LINE.qty % ([] -> Reduce(0) |$a, $x| { $a }) == 0`: {mod},
		`MAIN_LINE.qty % (5 -> With { 0 }) == 0`:                 {mod},
		`MAIN_LINE.qty % (5 -> Then { 0 }) == 0`:                 {mod},
	})
	wantLoads(t,
		`MAIN_LINE.qty % (2 - 1) == 0`,
		`-9223372036854775808 % -1 == 0`,
		`9223372036854775807 + -1 > 0`,
		`MAIN_LINE.qty % (f1 ? { 0 : 1 }) == 0`,
		`(MAIN_LINE.qty + 9223372036854775807) > 0`,
		// a float is never folded
		`(1.0e308 * 10.0) > 0`,
		`(9223372036854775807 + 1.0) > 0`,
		`(1 / (1.0 - 1.0)) > 0`,
		// a function's result, a list's element and a lambda's parameter are no constants
		`MAIN_LINE.qty % (0 -> Abs) == 0`,
		`MAIN_LINE.qty % ([0] -> Min) == 0`,
		`0 -> With |$z| { MAIN_LINE.qty % $z == 0 }`,
		`MAIN_LINE.qty % (0 -> Min(0)) == 0`,
		`MAIN_LINE.qty % (1.5 -> Min(1)) == 0`,
		`tags[1.5 -> Min(1)] == nil`,
		`(tags -> Filter { (false -> Min(1)) } -> Min) == nil`,
		`(tags -> Filter { (1 -> Min(false)) } -> Min) == nil`,
		`(tags -> Filter { (false -> Max(false)) } -> Min) == nil`,
		// nor is a value that is the constant or nil
		`MAIN_LINE.qty % (f1 -> Then { 0 }) == 0`,
		`MAIN_LINE.qty % (f1 ? { 0 : nil }) == 0`,
		// a boolean operator is not folded
		`(tags -> Filter { !true } -> Min) == nil`,
	)
}

// A numeric variable no lambda binds is nil, so it is judged as the nil literal
// is, and one a misspelt function might bind is not judged beside the name.
func TestStaticInvariant_AnUnboundNumericVariableIsNil(t *testing.T) {
	t.Parallel()
	wantIssues(t, map[string][]string{
		`$0 + 1 > 0`:                                      {"E_INVALID_INVARIANT + takes two numbers, two strings or two lists"},
		`$0 -> Upper != ""`:                               {"E_INVALID_INVARIANT Upper takes a string, and its receiver is not one"},
		`$7[0] != nil`:                                    {"E_INVALID_INVARIANT nil cannot be indexed"},
		`tags -> All |$t| { $0 -> Upper != "" }`:          {"E_INVALID_INVARIANT Upper takes a string, and its receiver is not one"},
		`tags -> All { $1 -> Upper != "" }`:               {"E_INVALID_INVARIANT Upper takes a string, and its receiver is not one"},
		`(tags -> reduce { $0 + $1 }) == nil`:             {`E_INVALID_INVARIANT unknown function "reduce"`},
		`(tags -> reduce |$a| { $a + $1 }) == nil`:        {`E_INVALID_INVARIANT unknown function "reduce"`},
		`(tags -> reduce |$a| { $0 + $a }) == nil`:        {`E_INVALID_INVARIANT unknown function "reduce"`},
		`(tags -> reduce |$a, $b, $c| { $c + 1 }) == nil`: {`E_INVALID_INVARIANT unknown function "reduce"`},
		`(tags -> Len { $0 + 1 }) == nil`:                 {"E_INVALID_INVARIANT Len does not accept a lambda"},
	})
	wantLoads(t,
		`$0 == nil`,
		`$0 -> Len == 0`,
		`tags -> All { $0 -> Upper != "" }`,
		`(tags -> Reduce("") { $0 + $1 }) != ""`,
	)
}

// A lambda whose shape its builtin refuses is one mistake, so no parameter in
// its body is judged; a name nothing binds is a mistake of its own.
func TestStaticInvariant_AMisshapenLambdaIsOneIssue(t *testing.T) {
	t.Parallel()
	wantIssues(t, map[string][]string{
		`(tags -> Reduce("") |$1| { $0 + $1 }) != ""`:              {"E_INVALID_INVARIANT Reduce binds $1 twice"},
		`(tags -> Reduce("") |$a, $b, $c| { $a + $b + $c }) != ""`: {"E_INVALID_INVARIANT Reduce accepts at most 2 lambda parameter(s)"},
		`tags -> All |$0, $1| { $1 -> Upper != "" }`:               {"E_INVALID_INVARIANT All accepts at most 1 lambda parameter(s)"},
		`tags -> All |$a, $b| { $b -> Upper != "" }`:               {"E_INVALID_INVARIANT All accepts at most 1 lambda parameter(s)"},
		`(name -> Lest |$0| { $0 -> Upper }) != ""`:                {"E_INVALID_INVARIANT Lest accepts at most 0 lambda parameter(s)"},
		`tags -> All |$a, $b| { $zz == $b }`:                       {"E_INVALID_INVARIANT All accepts at most 1 lambda parameter(s)", "E_INVALID_INVARIANT undefined variable $zz"},
	})
}

// A value that is a scalar or a list, the check knows not which, has no member
// whatever order its alternatives are written in, and any other position takes
// it.
func TestStaticInvariant_AScalarOrAListHasNoMember(t *testing.T) {
	t.Parallel()
	const none = `E_INVALID_INVARIANT "b" is read from a value that has no members`
	wantIssues(t, map[string][]string{
		`(f1 ? { 1 : tags }).b == nil`:                   {none},
		`(f1 ? { tags : 1 }).b == nil`:                   {none},
		`([1, tags, nil] -> First).b == nil`:             {none},
		`(f1 ? { (f1 ? { tags : 1 }) : "a" }).b == nil`:  {none},
		`([[1], "a"] -> Compact -> All { $0.b == nil })`: {none},
	})
	wantLoads(t,
		`((f1 ? { 1 : tags }) -> Len) == 1`,
		`((f1 ? { 1 : tags }) -> Abs) == 1`,
		`((f1 ? { 1 : tags }) + 1) == 1`,
		`([1] + (f1 ? { 1 : tags })) -> Len == 1`,
		`([1] + (tags -> Reduce(0) |$a, $x| { $x })) -> Len == 1`,
		`(f1 ? { 1 : tags })[0] == 1`,
		`f1 ? { true : tags }`,
		`(f1 ? { (f1 ? { 1 : tags }) : MAIN_LINE }).b == nil`,
		`(f1 ? { MAIN_LINE : (f1 ? { 1 : tags }) }).b == nil`,
	)
}

// A list that stands beside a scalar holds what it holds: flattened, an
// instance in it keeps its members, and no instance in it leaves none.
func TestStaticInvariant_AMixedListFlattensToWhatItsListsHold(t *testing.T) {
	t.Parallel()
	const none = `E_INVALID_INVARIANT "b" is read from a value that has no members`
	wantIssues(t, map[string][]string{
		`([["a"], 1] -> Flatten -> First).b == nil`:                {none},
		`([tags, 1] -> Flatten -> First).b == nil`:                 {none},
		`([[["a"], 1]] -> Flatten -> Flatten -> First).b == nil`:   {none},
		`([[[1], 1], [["a"]]] -> Flatten -> Flatten -> First).b`:   {none},
		`([[1, []], "a"] -> Flatten -> Flatten -> First).b == nil`: {none},
		`([PLACED_BY, ["a"]] -> Flatten -> First).b == nil`:        {`E_INVALID_INVARIANT "b" is read through an association`},
	})
	wantLoads(t,
		`([[MAIN_LINE], 1] -> Flatten -> First).qty != nil || true`,
		`([1, [MAIN_LINE]] -> Flatten -> First).qty != nil || true`,
		`[LINES, 1] -> Flatten -> Filter |$l| { $l != 1 } -> All |$l| { $l.qty != nil }`,
		`([LINES, name] -> Flatten -> First).qty != nil || true`,
		`([LINES, PLACED_BY] -> Flatten -> First).qty != nil || true`,
		`([[MAIN_LINE], 1] -> Flatten -> First) -> Default(MAIN_LINE) != nil`,
		`([[[MAIN_LINE], 1]] -> Flatten -> Flatten -> First).qty != nil || true`,
		`(([[MAIN_LINE], 1] + [tags]) -> Flatten -> First).qty != nil || true`,
	)
}

// The check knows a value is never nil where a Then body over it is the constant
// 0 and not nil: the filter then keeps nothing, and Min refuses it.
func TestStaticInvariant_AValueIsKnownNeverNil(t *testing.T) {
	t.Parallel()
	position := func(v string) string {
		return `(["z"] -> Filter |$z| { ((` + v + `) -> Then { 0 }) != 0 } -> Min) == "z"`
	}
	refused := map[string][]string{}
	for _, v := range []string{
		`1`, `"a"`, `1.5`, `true`, `[]`, `[nil]`, `-(1.5)`, `!f1`, `f1 && f1`, `name == nil`, `name =~ /a/`, `1 in tags`, `1 + 1.5`, `"a" + "b"`, `tags + []`, `$self`,
		`MAIN_LINE.qty + 1`, `MAIN_LINE.qty % 2`, `name < "b"`, `MAIN_LINE.qty + 1.5`, `(f1 ? { 1 : "a" }) + 1`, `(tags -> Reduce(0) |$a, $x| { $x }) + 1`,
		`-(MAIN_LINE.qty)`, `-(tags -> Reduce(0) |$a, $x| { $x })`, `vec -> Min`, `(tags -> Reduce(0) |$a, $x| { $x }) -> Filter { true }`,
		`tags -> Len`, `1.5 -> Abs`, `1 -> Abs`, `"a" -> Upper`, `nil -> IsNil`, `tags -> Map { $0 }`, `tags -> Sort`, `tags -> Filter { true }`,
		`tags -> Compact -> Min`, `tags -> Min`, `"a" -> Match(/b/)`, `"a" -> Split(",")`, `"a" -> Split(",") -> Min`,
		`[[1]] -> Flatten`, `[[1]] -> Flatten -> Min`, `[1, ["a"]] -> Flatten -> Min`, `(f1 ? { ["a"] : ([[]] -> Flatten) }) -> Min`, `[1] -> Flatten -> Min`, `[] -> Reduce("a") |$a, $x| { $a }`, `nil -> With { 1 }`, `1 -> Then { 2 }`,
		`name -> Default("a")`, `name -> Coalesce(nil, "a", name)`, `name -> Lest { "a" }`, `f1 ? { 1 : 2 }`,
		`name -> Max(1)`, `1 -> Max(name)`, `1 -> Min("a")`, `"a" -> Min(1)`, `1 -> Min(2)`,
	} {
		refused[position(v)] = []string{"E_INVALID_INVARIANT Min takes a list that holds an element, and its receiver is not one"}
	}
	wantIssues(t, refused)
	var loads []string
	for _, v := range []string{
		`nil`, `name`, `tags`, `f1`, `LINES`, `MAIN_LINE`, `MAIN_LINE.qty`, `tags -> First`, `tags -> Last`, `tags[0]`, `"a"[0]`, `[nil] -> Min`,
		`[["a"], nil] -> Flatten -> Min`, `[[nil], 1] -> Flatten -> Min`, `tags -> Reduce("a") |$a, $x| { $a }`, `nil -> With |$v| { $v }`, `name -> Then { 1 }`,
		`MAIN_LINE.id`, `[1, "a"][0]`, `[1, "a"][0][0]`, `vec`, `1 -> Then { name }`, `name -> Default(name)`, `name -> Lest { nil }`, `f1 ? { 1 : nil }`, `f1 ? { nil : 1 }`,
		`MAIN_LINE.qty -> Min(3)`, `3 -> Min(MAIN_LINE.qty)`, `name -> Min(1)`, `1 -> Min(name)`, `name -> Max(name)`,
	} {
		loads = append(loads, position(v))
	}
	wantLoads(t, loads...)
	wantIssues(t, map[string][]string{
		// the parameter of a Then body
		`(tags -> Then |$t| { ` + position(`$t`) + ` }) == nil`: {"E_INVALID_INVARIANT Min takes a list that holds an element, and its receiver is not one"},
	})
}

// A list a function leaves empty keeps its element's kind, so a guard's
// fallback of another kind is refused over it; and a guard compares each pair
// of its alternatives, its receiver among them or not.
func TestStaticInvariant_AGuardComparesEveryAlternative(t *testing.T) {
	t.Parallel()
	const (
		def      = "E_INVALID_INVARIANT Default takes a fallback of its receiver's kind"
		coalesce = "E_INVALID_INVARIANT Coalesce takes a fallback of its receiver's kind"
	)
	wantIssues(t, map[string][]string{
		`(tags -> Filter { false } -> Default([1])) == nil`:            {def},
		`(tags -> Filter { false } -> Compact -> Default([1])) == nil`: {def},
		`(tags -> Filter { false } -> Flatten -> Default([1])) == nil`: {def},
		`(nil -> Coalesce("a", 1)) == "a"`:                             {coalesce},
	})
	wantLoads(t,
		`(tags -> Filter { false } -> Default(["b"])) == nil`,
		`([nil] -> Compact -> Default([1])) == nil`,
		`([[]] -> Flatten -> Default([1])) == nil`,
	)
}

// loadBoundedLists loads inv on a type whose lists are bounded to length 0.
func loadBoundedLists(t *testing.T, inv string) diag.Result {
	t.Helper()
	src := `schema "s"
type None = List<String>[_, 0]
type T {
    id String primary
    none List<String>[_, 0]
    aliased None
    nested List<List<String>[_, 0]>
    always List<String>[0, 0] required
    few List<String>[0, 1]
    ! "m" ` + inv + "\n}\n"
	_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadString(t.Context(), src, "s.yammm", schema.WithWarnings(warn))
	})
	return res
}

// A list bounded to length 0 is the empty list or nil, so it is known empty,
// and it keeps its element's kind. A required one is never nil, so a guard
// over it yields it.
func TestStaticInvariant_AListBoundedToLengthZeroIsEmpty(t *testing.T) {
	t.Parallel()
	const minEmpty = "E_INVALID_INVARIANT Min takes a list that holds an element, and its receiver is not one"
	for inv, want := range map[string][]string{
		`(none -> Min) == nil`:                          {minEmpty},
		`(aliased -> Min) == nil`:                       {minEmpty},
		`($self.none -> Sort -> Min) == nil`:            {minEmpty},
		`(nested -> Flatten -> Min) == nil`:             {minEmpty},
		`(always -> Default(["a"]) -> Min) == nil`:      {minEmpty},
		`($self.always -> Lest { ["a"] } -> Min) == ""`: {minEmpty},
		`(none[0] -> Upper) == ""`:                      {"E_INVALID_INVARIANT Upper takes a string, and its receiver is not one"},
		`(none -> Sum) == 0`:                            {"E_INVALID_INVARIANT Sum takes a list of numbers, and its receiver is not one"},
		`(none -> Default([1])) == nil`:                 {"E_INVALID_INVARIANT Default takes a fallback of its receiver's kind"},
		`none -> All { $0 % 2 == 0 }`:                   {"E_INVALID_INVARIANT % takes an integer as its left operand, and it is not one"},
		`(few -> Min) == nil`:                           nil,
		`(always -> Compact -> Sum) == 0`:               {"E_INVALID_INVARIANT Sum takes a list of numbers, and its receiver is not one"},
		`(always -> Flatten -> Sum) == 0`:               {"E_INVALID_INVARIANT Sum takes a list of numbers, and its receiver is not one"},
		`([always] -> Flatten -> Compact -> Sum) == 0`:  {"E_INVALID_INVARIANT Sum takes a list of numbers, and its receiver is not one"},
		`([none] -> Flatten -> Compact -> Sum) == 0`:    {"E_INVALID_INVARIANT Sum takes a list of numbers, and its receiver is not one"},
		`(nested -> Flatten -> Sum) == 0`:               {"E_INVALID_INVARIANT Sum takes a list of numbers, and its receiver is not one"},
		`((few + ([] -> Compact)) -> Sum) == 0`:         {"E_INVALID_INVARIANT Sum takes a list of numbers, and its receiver is not one"},
		`always -> Compact -> All { $0 -> Abs > 0 }`:    {"E_INVALID_INVARIANT Abs takes a number, and its receiver is not one"},
		`(always -> Compact -> Min) == ""`:              {minEmpty},
		`(none -> Default(["a"]) -> Min) == "a"`:        nil,
		`none -> Len == 0`:                              nil,
	} {
		t.Run(inv, func(t *testing.T) {
			t.Parallel()
			if got := invariantIssues(loadBoundedLists(t, inv)); !slices.Equal(got, want) {
				t.Errorf("issues:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
			}
		})
	}
}
