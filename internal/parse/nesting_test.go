package parse_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/internal/raceskip"
)

const (
	expressionTooDeep = "expression nests deeper than 1000 levels"
	listTooDeep       = "List nests deeper than 1000 levels"
)

// repeated writes n openers, the operand, and n closers.
func repeated(opener, operand, closer string, n int) string {
	return strings.Repeat(opener, n) + operand + strings.Repeat(closer, n)
}

func memberChain(height int) string {
	return repeated("", "v", ".v", height-1)
}

// deepShapes builds an expression of height n per shape. refusedAt finds the token the refusal stands at in an
// expression one level past the bound: the first token nested past it, before any operand is read.
var deepShapes = map[string]struct {
	build     func(n int) string
	refusedAt func(e string) int
}{
	"a pipeline":       {func(n int) string { return repeated("", "v", " -> Compact", n-1) }, last("->")},
	"a member chain":   {memberChain, last(".")},
	"an index chain":   {func(n int) string { return repeated("", "v", "[0]", n-1) }, last("[")},
	"a left operand":   {func(n int) string { return repeated("", "v", " + v", n-1) }, last("+")},
	"a signed literal": {func(n int) string { return repeated("", "-5", " + v", n-1) }, last("+")},
	"a right operand": {func(n int) string {
		innermost := []string{"v == v", "v"}[n%2]
		return repeated("v == (", innermost, ")", (n-1)/2)
	}, last("v")},
	"parentheses":        {func(n int) string { return repeated("(", "v", ")", n-1) }, last("v")},
	"not":                {func(n int) string { return repeated("!", "v", "", n-1) }, last("v")},
	"minus":              {func(n int) string { return repeated("-", "v", "", n-1) }, last("v")},
	"a list":             {func(n int) string { return repeated("[", "v", "]", n-1) }, last("v")},
	"an argument":        {func(n int) string { return repeated("v -> Default(", "v", ")", n-1) }, last("v")},
	"a body":             {func(n int) string { return repeated("v -> Then { ", "v", " }", n-1) }, last("v")},
	"a conditional":      {func(n int) string { return repeated("v ? { v : ", "v", " }", n-1) }, last("v : v }")},
	"an index's operand": {func(n int) string { return repeated("v[", "0", "]", n-1) }, last("0")},
}

func last(token string) func(string) int {
	return func(e string) int { return strings.LastIndex(e, token) }
}

func TestParse_ExpressionNestsAtMostMaxNestingLevels(t *testing.T) {
	t.Parallel()
	// The text is read on one goroutine, and the detector multiplies each lex.
	raceskip.Skip(t)
	for name, shape := range deepShapes {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			parseClean(t, invariant(shape.build(parse.MaxNesting)))

			e := shape.build(parse.MaxNesting + 1)
			src := invariant(e)
			_, issues := parseString(src)
			require.Equal(t, []string{expressionTooDeep}, messages(issues))
			assert.Equal(t, parse.E_SYNTAX, issues[0].Code())
			assert.Equal(t, shape.refusedAt(e), issues[0].Span().Start.Offset-strings.Index(src, e))
		})
	}
}

func TestParse_AnExpressionFarOverTheBoundIsRefusedOnce(t *testing.T) {
	t.Parallel()
	// The text is read on one goroutine, and the detector multiplies each lex.
	raceskip.Skip(t)
	for name, shape := range deepShapes {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, issues := parseString(invariant(shape.build(100_000)))
			assert.Equal(t, []string{expressionTooDeep}, messages(issues))
		})
	}
}

// Each wrapper adds one level to its highest operand, whichever operand that is, and a wrapper of two adds two.
func TestParse_ExpressionHeightReadsEveryOperand(t *testing.T) {
	t.Parallel()
	// The text is read on one goroutine, and the detector multiplies each lex.
	raceskip.Skip(t)
	for adds, wrappers := range map[int][]string{
		1: {
			"v[@]", "@[0]", "v -> Default(@)", "v -> Default(@, v)", "v -> Default(@) { v }", "v -> Then { @ }",
			"v -> Default(v) { @ }", "@ ? { v : v }", "v ? { @ : v }", "v ? { v : @ }", "v == @", "!@", "(@)", "[@]", "[@, v]",
		},
		2: {"-(@)", "(@).v"},
	} {
		for _, wrapper := range wrappers {
			t.Run(wrapper, func(t *testing.T) {
				t.Parallel()
				wrapped := func(height int) string {
					return invariant(strings.Replace(wrapper, "@", memberChain(height), 1))
				}
				parseClean(t, wrapped(parse.MaxNesting-adds))
				_, issues := parseString(wrapped(parse.MaxNesting - adds + 1))
				assert.Equal(t, []string{expressionTooDeep}, messages(issues))
			})
		}
	}
}

// No token of the expression is taken for a member, and no token of the next member for the expression, which
// starts on the next line or on the expression's own.
func TestParse_ATooDeepExpressionIsOneIssueAndTheNextMemberIsRead(t *testing.T) {
	t.Parallel()
	// The text is read on one goroutine, and the detector multiplies each lex.
	raceskip.Skip(t)
	const over = parse.MaxNesting + 200
	chain := memberChain(parse.MaxNesting)
	for name, e := range map[string]string{
		"a member chain":                   memberChain(over),
		"a left operand one level over":    repeated("", "v", " + v", parse.MaxNesting),
		"a chain in parentheses":           "(" + chain + ")",
		"a negated chain":                  "!" + chain,
		"a chain in a list":                "[" + chain + "]",
		"a chain as an argument":           "v -> Default(" + chain + ")",
		"parentheses":                      repeated("(", "v", ")", over),
		"a comparison":                     repeated("", "v", " -> Trim", over) + ` == "a"`,
		"a body":                           "v" + repeated(" -> Map { v", "", " }", over),
		"an index at last":                 repeated("", "v", " && !v", over) + "[0]",
		"negated terms":                    repeated("", "!v", " && !v", over),
		"not and minus":                    repeated("!-", "v", "", over),
		"not and parentheses":              repeated("!(", "v", ")", over),
		"parentheses and not":              repeated("(!", "v", ")", over),
		"a list and not":                   repeated("[!", "v", "]", over),
		"a right operand of nots":          "v == " + repeated("(!", "v", ")", over),
		"nots before a negated group":      strings.Repeat("!", over) + "(!v)",
		"one not per line":                 repeated("!\n\t", "v", "", over),
		"one not and a comment per line":   repeated("! // c\n\t", "v", "", over),
		"terms after a deep group":         repeated("(", "v", ")", over) + " && !v && !v && !v",
		"a negated operand in a group":     repeated("(", "!v", ")", over),
		"a trailing operator per line":     repeated("", "v", " &&\n\tv", over),
		"a leading operator per line":      repeated("", "v", "\n\t&& v", over),
		"a stage per line":                 repeated("", "v", "\n\t-> Compact", over),
		"an argument per line":             repeated("v -> Default(\n\t", "v", ")", over),
		"an index per line":                repeated("v[\n\t", "0", "]", over),
		"a body with a parameter per line": repeated("v -> Map |$x| {\n\t", "$x", " }", over),
		"a conditional per line":           repeated("v ? {\n\tv :\n\t", "v", " }", over),
		"a call with no parentheses":       repeated("", "v", " -> Compact |$x,| { $x }", over) + ".v[0] in v",
	} {
		for start, next := range map[string]string{"the next line": "\n\t", "its own line": " "} {
			t.Run(name+" before a member on "+start, func(t *testing.T) {
				t.Parallel()
				file, issues := parseString(invariant(e + next + "w String x Integer\n\t! \"kept\" !v\n\t! \"broken\" v == String"))
				assert.Equal(t, []string{expressionTooDeep, `unexpected keyword "String" in an expression`}, messages(issues))
				assert.Equal(t, []string{"id", "n", "w", "x", "! kept"}, outline(file)[1:])
			})
		}
	}
}

// The file draws the depth issue and then the issues it draws with true in the expression's place, and it
// keeps the same members.
func TestParse_WhatFollowsAWholeTooDeepExpressionIsReadAsItStands(t *testing.T) {
	t.Parallel()
	// The text is read on one goroutine, and the detector multiplies each lex.
	raceskip.Skip(t)
	for name, follower := range map[string]string{
		"a member":                           " w String x Integer",
		"nothing":                            "",
		"a token that starts no member":      " 5 x String",
		"a closing bracket":                  " ) w String",
		"a malformed number":                 " 1x",
		"the type's closing brace":           " }\n\ntype V {\n\tid String primary",
		"a declaration that closes the body": "\n\ntype V {\n\tid String primary",
		"an operator and a name, then a type on the next line": " +\n\tv String",
		"a stray token on the next line":                       "\n\t5 x String",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			read := func(e string) (kept string, _ []string) {
				file, issues := parseString(invariant(e+follower+"\n\ty Integer\n\t! \"kept\" y > 0") + "\ntype U {\n\tid String primary\n}\n")
				kept = strings.ReplaceAll(strings.Join(outline(file), "\n"), " lost a member", "")
				return strings.Replace(kept, "\n! m", "", 1), messages(issues)
			}
			deep := repeated("(", "v", ")", parse.MaxNesting+200)
			wantKept, want := read(fmt.Sprintf("%*s", len(deep), "true"))
			kept, got := read(deep)
			assert.Equal(t, append([]string{expressionTooDeep}, want...), got)
			assert.Equal(t, wantKept, kept)
		})
	}
}

// Recovery resumes at the token the expression parser refuses, so a name on the expression's line is no
// member start, as it is none in the shallow one.
func TestParse_ATooDeepExpressionWithAnOpenBracketRecoversAsAShallowOne(t *testing.T) {
	t.Parallel()
	// The text is read on one goroutine, and the detector multiplies each lex.
	raceskip.Skip(t)
	for name, tc := range map[string]struct {
		opener, operand, closer string
		keeps                   bool // the members after the expression are read
	}{
		"parentheses":      {"(", "v", ")", true},
		"a list":           {"[", "v", "]", true},
		"an argument list": {"v -> Default(v, ", "v", ")", true},
		"an index":         {"v[", "v", "]", true},
		// Recovery counts braces, so an open one takes the type's own.
		"a body":        {"v -> Map { ", "v", " }", false},
		"a conditional": {"v ? { v : ", "v", " }", false},
	} {
		for _, follower := range []string{"", " x Integer"} {
			t.Run(name+follower, func(t *testing.T) {
				t.Parallel()
				read := func(n int) ([]string, []string) {
					open := strings.Repeat(tc.opener, n) + tc.operand + strings.Repeat(tc.closer, n-1)
					file, issues := parseString(invariant(open+follower+"\n\tw String\n\t! \"kept\" !v") + "\ntype U {\n\tid String primary\n}\n")
					return outline(file), messages(issues)
				}
				wantKept, shallow := read(3)
				kept, deep := read(parse.MaxNesting + 200)
				assert.Equal(t, append([]string{expressionTooDeep}, shallow[1:]...), deep)
				assert.Equal(t, wantKept, kept)
				if tc.keeps {
					assert.Len(t, deep, 1)
					assert.Equal(t, []string{"id", "n", "w", "! kept", "type U 10:1-12:2", "id"}, kept[1:])
				} else {
					assert.NotContains(t, kept, "w")
				}
			})
		}
	}
}

// requireListRefused holds a List nested n levels past the bound to one refusal, on the first List past it.
func requireListRefused(t *testing.T, opener string, n int) {
	t.Helper()
	src := inType("v " + repeated(opener, "String", ">", n))
	_, issues := parseString(src)
	require.Equal(t, []string{listTooDeep}, messages(issues))
	assert.Equal(t, strings.Index(src, opener)+parse.MaxNesting*len(opener), issues[0].Span().Start.Offset)
}

func TestParse_ListNestsAtMostMaxNestingLevels(t *testing.T) {
	t.Parallel()
	// The text is read on one goroutine, and the detector multiplies each lex.
	raceskip.Skip(t)
	for _, opener := range []string{"List<", "List <", "List< ", "List< // an element\n\t", "List // a list\n\t<"} {
		t.Run(opener, func(t *testing.T) {
			t.Parallel()
			parseClean(t, inType("v "+repeated(opener, "String", ">", parse.MaxNesting)))
			requireListRefused(t, opener, parse.MaxNesting+1)
		})
	}
}

func TestParse_AListFarOverTheBoundIsRefusedAtTheBound(t *testing.T) {
	t.Parallel()
	// The text is read on one goroutine, and the detector multiplies each lex.
	raceskip.Skip(t)
	requireListRefused(t, "List<", 100_000)
}

func TestParse_AMemberAfterATooDeepListIsRead(t *testing.T) {
	t.Parallel()
	src := inType("v " + repeated("List<", "String", ">", parse.MaxNesting+1) + " b String\n\t! \"m\" b != \"\"")
	file, issues := parseString(src)
	assert.Equal(t, []string{listTooDeep}, messages(issues))
	assert.Equal(t, []string{"type T 2:1-6:2 lost a member", "id", "b", "! m"}, outline(file))
}

// The bound's message is given to a construct that fails to parse and holds a List nested past the bound, and
// to no other.
func TestParse_ListLevelMessageNamesANestPastTheBoundAlone(t *testing.T) {
	t.Parallel()
	// The text is read on one goroutine, and the detector multiplies each lex.
	raceskip.Skip(t)
	list := func(levels int) string { return repeated("List<", "String", ">", levels) }
	over, half := list(parse.MaxNesting+1), list(parse.MaxNesting/2+1)
	unexpected := func(token string) string { return fmt.Sprintf("unexpected token %q in a type body", token) }
	for name, tc := range map[string]struct {
		members string
		want    []string
	}{
		"two nests under the bound":     {"a " + half + "\n\tb " + half, nil},
		"another word nested as deep":   {"v " + repeated("V<", "String", ">", parse.MaxNesting+2), []string{unexpected("<")}},
		"a nest after a stray List":     {"v List " + over, []string{listTooDeep}},
		"List keywords with no bracket": {"v " + strings.Repeat("List ", parse.MaxNesting+1), []string{unexpected("List")}},
		"a nest under the bound after List keywords with no bracket": {
			"v " + strings.Repeat("List ", parse.MaxNesting) + "List<List<String>>", []string{unexpected("List")},
		},
		"two brackets in a nest under the bound": {
			"v " + strings.Repeat("List<", 600) + "<" + strings.Repeat("List<", 600) + "String", []string{unexpected("List")},
		},
		"two nests under the bound in one failed construct": {
			"--> R (one) T {\n\t\ta " + half + "\n\t\tb " + half + "\n\t\tc Strin g\n\t}", []string{unexpected("g")},
		},
		"a nest in the member after a failed one": {"v Strin g\n\tw " + over, []string{unexpected("w"), listTooDeep}},
		"a malformed number in the nest": {
			"v " + repeated("List<", "Integer[0x10, 5]", ">", parse.MaxNesting+1), []string{parse.InvalidNumberMessage("0x10")},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, issues := parseString(inType(tc.members))
			assert.Equal(t, tc.want, messages(issues))
		})
	}
}

// A body that does not parse takes its relation with it, whatever refused the body.
func TestParse_ATooDeepListInAnEdgeBodyDropsTheRelation(t *testing.T) {
	t.Parallel()
	tooDeep := repeated("List<", "String", ">", parse.MaxNesting+1)
	for _, body := range []string{"a " + tooDeep, "a String b " + tooDeep, "a List<5>"} {
		file, issues := parseString(inType("--> R (one) T { " + body + " }\n\tz String"))
		assert.Len(t, issues, 1, "%.20s", body)
		assert.Equal(t, []string{"type T 2:1-6:2 lost a member", "id", "z"}, outline(file), "%.20s", body)
	}
}
