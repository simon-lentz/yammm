package schema_test

import (
	"testing"
)

// A stage the check knows is always nil is judged as the nil literal is: Min
// with a nil side, Then over nil, First, Last and an index over a list the
// check knows is empty. Map and Flatten over nil or the empty list are the
// empty list. An always-nil value is no error by itself; the position after
// it judges it.
func TestStaticInvariant_AnAlwaysNilStageIsJudgedAsNil(t *testing.T) {
	t.Parallel()
	const (
		upper = "E_INVALID_INVARIANT Upper takes a string, and its receiver is not one"
		abs   = "E_INVALID_INVARIANT Abs takes a number, and its receiver is not one"
	)
	wantIssues(t, map[string][]string{
		`(name -> Min(nil)) -> Upper != ""`:     {upper},
		`(nil -> Min(name)) -> Upper != ""`:     {upper},
		`(nil -> Then { name }) -> Upper != ""`: {upper},
		`([] -> First) -> Upper == "A"`:         {upper},
		`([] -> Last) -> Abs > 0`:               {abs},
		`(nil -> Last) -> Abs > 0`:              {abs},
		`[][0] -> Upper != ""`:                  {upper},
		`(nil -> Sort)[0] -> Abs > 0`:           {abs},
		`[][0][0] != nil`:                       {"E_INVALID_INVARIANT nil cannot be indexed"},
		`([] -> First)[0] != nil`:               {"E_INVALID_INVARIANT nil cannot be indexed"},
		`([] -> Map { $0 } -> Min) == nil`:      {"E_INVALID_INVARIANT Min takes a list that holds an element, and its receiver is not one"},
		`([] -> Flatten -> Max) == nil`:         {"E_INVALID_INVARIANT Max takes a list that holds an element, and its receiver is not one"},
		`(nil -> Map { $0 })[0] -> Abs > 0`:     {abs},
	})
	// The always-nil value loads where nil does, and Max is the join, since it
	// yields the present side.
	wantLoads(t,
		`(name -> Min(nil)) == nil`,
		`(nil -> Then { name }) == nil`,
		`([] -> First) == nil`,
		`[][0] == nil`,
		`(name -> Max(nil)) -> Upper != ""`,
		`(nil -> Max(name)) -> Upper != ""`,
		`(name -> Then { name }) -> Upper != ""`,
		`(name -> With { name }) -> Upper != ""`,
		`(tags -> First) -> Upper != ""`,
		`([] -> Map { $0 } -> Len) == 0`,
		`([[1]] -> Flatten -> Min) == 1`,
	)
}

// A lambda written on a builtin that takes none draws its own issue, and its
// body is still read as an unknown function's is: its parameters, or $0, of
// no known kind.
func TestStaticInvariant_ALambdaOnABuiltinThatTakesNoneIsRead(t *testing.T) {
	t.Parallel()
	const lenLambda = "E_INVALID_INVARIANT Len does not accept a lambda"
	wantIssues(t, map[string][]string{
		`(tags -> Len { $0.nope + undefinedName }) > 0`: {lenLambda, `E_UNKNOWN_PROPERTY unknown property "undefinedName"`},
		`(tags -> Len |$x| { $x + $nope }) > 0`:         {lenLambda, "E_INVALID_INVARIANT undefined variable $nope"},
		`(tags -> Len { name -> Abs }) > 0`:             {"E_INVALID_INVARIANT Abs takes a number, and its receiver is not one", lenLambda},
		`(tags -> Len |$x| { $x -> Upper }) > 0`:        {lenLambda},
		`(tags -> Len { $0 -> Upper }) > 0`:             {lenLambda},
		// the body's $0 is its own, of no known kind, not the outer string
		`tags -> All { ($0 -> Len { $0 -> Abs }) > 0 }`: {lenLambda},
		// the body reads the enclosing lambda's variables
		`LINES -> All |$l| { (tags -> Len { $l.qty -> Upper }) > 0 }`: {lenLambda, "E_INVALID_INVARIANT Upper takes a string, and its receiver is not one"},
	})
}

// A position that takes a pattern literal draws one issue for what stands
// there instead, however many pattern literals it holds.
func TestStaticInvariant_APatternPositionDrawsOneIssue(t *testing.T) {
	t.Parallel()
	const (
		matchRight = "E_INVALID_INVARIANT =~ takes a pattern literal as its right operand, and it is not one"
		matchArg   = "E_INVALID_INVARIANT Match takes a pattern literal as its argument, and argument 1 is not one"
		stray      = "E_INVALID_INVARIANT a pattern literal stands only on the right of =~ or !~ and as the argument of Match"
	)
	wantIssues(t, map[string][]string{
		`name =~ (f1 ? { /a/ : /b/ })`:                   {matchRight},
		`name !~ [/a/, /b/][0]`:                          {"E_INVALID_INVARIANT !~ takes a pattern literal as its right operand, and it is not one"},
		`(name -> Match(f1 ? { /a/ : /b/ }) -> Len) > 0`: {matchArg},
		`(name -> Match([/a/] -> First) -> Len) > 0`:     {matchArg},
		// a pattern literal elsewhere still draws its issue, once per invariant
		`(f1 ? { /a/ : /b/ }) == nil`:                {stray},
		`name =~ /a/ && /b/ == nil`:                  {stray},
		`name =~ (f1 ? { /a/ : /b/ }) && /c/ == nil`: {matchRight, stray},
		// a literal with no value is the one break at a pattern position too
		"name =~ \"a\xff\"":                     {"E_SYNTAX invalid UTF-8 encoding"},
		"(name -> Match(\"a\xff\") -> Len) > 0": {"E_SYNTAX invalid UTF-8 encoding"},
		`name !~ /(/`:                           {"E_INVALID_INVARIANT invalid regexp literal: error parsing regexp: missing closing ): `(`"},
	})
}
