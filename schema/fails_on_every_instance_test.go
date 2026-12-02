package schema_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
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
// empty list literal, and a list function's result over either.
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
	})
	// A seed, an argument, or a list that may hold an element loads.
	wantLoads(t,
		`([] -> Reduce(0) |$a, $x| { $a }) == 0`,
		`(nil -> Reduce(0) |$a, $x| { $a }) == 0`,
		`(nil -> Min(1)) == nil`,
		`(tags -> Min) != ""`,
		`([1] -> Max) == 1`,
		`(tags -> Filter { $0 != "" } -> Min) != ""`,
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
// integer constant too. A float divided by zero is ±Inf, and the check tells
// no Integer property from a Float one, so `/` by zero with any other left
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
// and a negated zero is the constant zero. The negation of the least integer
// overflows when evaluated, so it is no constant.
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
	wantLoads(t, `(MAIN_LINE.qty % -(2)) == 1`, `(-(1) / 2) == 0`, `(-(-9223372036854775808) / 0) == 0`)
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
