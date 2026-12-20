package parse_test

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/expr"
	"github.com/simon-lentz/yammm/internal/parse"
)

// reservedWords reads the reserved vocabulary, the lower-case words apart from the built-in type names.
func reservedWords(t *testing.T) (lower, builtin []string) {
	t.Helper()
	data, err := os.ReadFile("testdata/reserved_words.txt")
	require.NoError(t, err)
	for word := range strings.FieldsSeq(string(data)) {
		if strings.ToLower(word) == word {
			lower = append(lower, word)
		} else {
			builtin = append(builtin, word)
		}
	}
	return lower, builtin
}

func TestIsReserved(t *testing.T) {
	t.Parallel()
	lower, builtin := reservedWords(t)
	for _, word := range append(lower, builtin...) {
		assert.True(t, parse.IsReserved(word), word)
	}
	for _, word := range []string{"parts", "User", "my_alias", "Schema", "TYPE", ""} {
		assert.False(t, parse.IsReserved(word), word)
	}
}

func TestIsIdentifier(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"parts", "PARTS", "MyAlias", "my_alias", "parts2", "a", "A", "Az09", "zone", "Zone"} {
		assert.True(t, parse.IsIdentifier(name), name)
	}
	// The last four hold the characters beside each range's ends.
	for _, name := range []string{"", "2parts", "_parts", "my-alias", "my.alias", "my alias", "my@alias", "A[", "a:", "a`", "{a"} {
		assert.False(t, parse.IsIdentifier(name), name)
	}
}

// Postfix operators chain left to right. A minus before a number's digits is the literal's sign, and elsewhere
// it is an operator.
func TestParse_Expressions(t *testing.T) {
	t.Parallel()
	for expression, want := range map[string]string{
		"$self.tags[0]":                   `(@ (. ($ "self") "tags") 0)`,
		"$self.name -> Len":               `(Len (. ($ "self") "name") (args ) (params ) <nil>)`,
		"$i.sku -> Len > 0":               `(> (Len (. ($ "i") "sku") (args ) (params ) <nil>) 0)`,
		"LINES[0].qty":                    `(. (@ (p "LINES") 0) "qty")`,
		"a.b.c":                           `(. (. (p "a") "b") "c")`,
		"xs -> First.name":                `(. (First (p "xs") (args ) (params ) <nil>) "name")`,
		"-x[0]":                           `(@ (-x (p "x")) 0)`,
		"!x[0]":                           `(! (@ (p "x") 0))`,
		"!xs -> Len":                      `(! (Len (p "xs") (args ) (params ) <nil>))`,
		"-5 < 0":                          "(< -5 0)",
		"- 5 < 0":                         "(< -5 0)",
		"-\n5 < 0":                        "(< -5 0)",
		"-5.5 < 0.0":                      "(< -5.5 0.0)",
		"-0 == -0.0":                      "(== 0 -0.0)",
		"-9223372036854775808 < 0":        "(< -9223372036854775808 0)",
		"--5 < 0":                         "(< (-x -5) 0)",
		"-(5) < 0":                        "(< (-x 5) 0)",
		"-n < 0":                          `(< (-x (p "n")) 0)`,
		"n - 5 < 0":                       `(< (- (p "n") 5) 0)`,
		"n -5 < 0":                        `(< (- (p "n") 5) 0)`,
		"n - -5 < 0":                      `(< (- (p "n") -5) 0)`,
		"[-1, 1] -> Len == 2":             "(== (Len ([] -1 1) (args ) (params ) <nil>) 2)",
		"-5 -> Abs == 5":                  "(== (Abs -5 (args ) (params ) <nil>) 5)",
		"xs[0] == nil":                    `(== (@ (p "xs") 0) nil)`,
		"xs[0][1] == nil":                 `(== (@ (@ (p "xs") 0) 1) nil)`,
		"xs[n - 1] == nil":                `(== (@ (p "xs") (- (p "n") 1)) nil)`,
		"xs[[1] -> Len] == 1":             `(== (@ (p "xs") (Len ([] 1) (args ) (params ) <nil>)) 1)`,
		"xs[f1 ? {0 : 1}] > 0":            `(> (@ (p "xs") (? (p "f1") 0 1)) 0)`,
		"n == Alias":                      `(== (p "n") (p "Alias"))`,
		"id != nil ? { true : false }":    `(? (!= (p "id") nil) true false)`,
		"xs -> f":                         `(f (p "xs") (args ) (params ) <nil>)`,
		"xs -> f()":                       `(f (p "xs") (args ) (params ) <nil>)`,
		"xs -> f(,)":                      `(f (p "xs") (args ) (params ) <nil>)`,
		"xs -> f(n,)":                     `(f (p "xs") (args (p "n")) (params ) <nil>)`,
		"xs -> f(n, 2)":                   `(f (p "xs") (args (p "n") 2) (params ) <nil>)`,
		"xs -> All |$x, $y,| { $x > $y }": `(All (p "xs") (args ) (params x y) (> ($ "x") ($ "y")))`,
		"xs -> f(1) |$x| { $x }":          `(f (p "xs") (args 1) (params x) ($ "x"))`,
		`[] == [1, "a",]`:                 `(== ([]) ([] 1 "a"))`,
		"n + 2 * 3 - 4":                   `(- (+ (p "n") (* 2 3)) 4)`,
		"a || b && c == d":                `(|| (p "a") (&& (p "b") (== (p "c") (p "d"))))`,
		"id =~ /a b/ && id !~ /c/":        `(&& (=~ (p "id") /a b/) (!~ (p "id") /c/))`,
		"n in [1, 2]":                     `(in (p "n") ([] 1 2))`,
		"a ? { b : c ? { d : e } }":       `(? (p "a") (p "b") (? (p "c") (p "d") (p "e")))`,
	} {
		file := parseClean(t, invariant(expression))
		assert.Equal(t, want, renderExpr(file.Types[0].Invariants[0].Expr), expression)
	}
}

// Each is one E_SYNTAX at the token the parser refuses, and the invariant is not kept.
func TestParse_RefusesAnExpression(t *testing.T) {
	t.Parallel()
	for expression, want := range map[string]string{
		"n ^ n":                `5:10 [^] unexpected token "^" in a type body`,
		"true ^ true":          `5:13 [^] unexpected token "^" in a type body`,
		"^n":                   `5:8 [^] unexpected token "^" in an expression`,
		"xs[] == nil":          "5:11 []] expected an index before ']'",
		"xs[0, 1] == nil":      "5:12 [,] expected ']' after one index",
		"xs[0,] == nil":        "5:12 [,] expected ']' after one index",
		"xs[,] == nil":         `5:11 [,] unexpected token "," in an expression`,
		"[,] != nil":           `5:9 [,] unexpected token "," in an expression`,
		"n -> _ == nil":        "5:13 [_] expected function name after '->'",
		"n -> 5 == nil":        "5:13 [5] expected function name after '->'",
		`n -> "Len" == nil`:    `5:13 ["Len"] expected function name after '->'`,
		"n -> (Len) == nil":    "5:13 [(] expected function name after '->'",
		"$self.":               "6:1 [}] expected a member name after '.'",
		"$self.(name)":         "5:14 [(] expected a member name after '.'",
		"$self.5":              "5:14 [5] expected a member name after '.'",
		`$self."x"`:            `5:14 ["x"] expected a member name after '.'`,
		"n -> f(n,,)":          `5:17 [,] unexpected token "," in an expression`,
		"n -> f(,,)":           "5:16 [,] expected a closing delimiter after ','",
		"n -> f(1 2)":          "5:17 [2] expected ',' or closing delimiter in an expression list",
		"id != nil ? { true }": "5:27 [}] expected ':' and an else branch in a conditional",
		"id != nil ? true":     "5:20 [true] expected '{' after '?'",
		"n >":                  `6:1 [}] unexpected token "}" in an expression`,
		"((n":                  "6:1 [}] expected ')'",
		"+":                    `5:8 [+] unexpected token "+" in an expression`,
		"n ->":                 "6:1 [}] expected function name after '->'",
		"1 +* 2":               `5:11 [*] unexpected token "*" in an expression`,
		"in":                   "5:8 [in] unexpected 'in' in an expression",
		")":                    `5:8 [)] unexpected token ")" in an expression`,
		"as > 1":               `5:8 [as] unexpected keyword "as" in an expression`,
		"n -> All |$x { $x }":  "5:21 [{] expected closing '|'",
		"n -> All |x| { x }":   "5:18 [x] expected lambda parameter",
		"42abc > 1":            `5:8 [42abc] malformed numeric literal "42abc": numeric literals are decimal (hexadecimal and suffixed forms are not supported)`,
		"n > 1 && n < 0x10":    `5:21 [0x10] malformed numeric literal "0x10": numeric literals are decimal (hexadecimal and suffixed forms are not supported)`,
		"n -> All |,| { 1 }":   "5:18 [,] expected lambda parameter",
	} {
		src := invariant(expression)
		file, issues := parseString(src)
		assert.Equal(t, []string{"E_SYNTAX@" + want}, lines(src, issues), expression)
		assert.Equal(t, []string{"id", "n"}, outline(file)[1:], expression)
	}
}

// A property may be named type and a relation IN, so any word is a member name after ".". The catalogue decides
// whether a word is a function, so any word is one after "->".
func TestParse_AnyWordNamesAMemberOrAFunction(t *testing.T) {
	t.Parallel()
	lower, builtin := reservedWords(t)
	for _, word := range append(append(lower, builtin...), "Len", "len", "p", "ITEM", "worksAt", "WORKS_AT") {
		file := parseClean(t, invariant("$self."+word+" -> "+word))
		assert.Equal(t, "("+word+` (. ($ "self") "`+word+`") (args ) (params ) <nil>)`, renderExpr(file.Types[0].Invariants[0].Expr))
	}
}

func TestParse_ABuiltInTypeNameIsNoOperand(t *testing.T) {
	t.Parallel()
	_, builtin := reservedWords(t)
	for _, word := range builtin {
		for _, expression := range []string{"@", "n =~ @", "n !~ @", "n == @", "[@] -> Len == 1", `@ -> TypeOf == "x"`, "@[0] == nil"} {
			src := invariant(strings.Replace(expression, "@", word, 1))
			_, issues := parseString(src)
			require.Equal(t, []string{`unexpected keyword "` + word + `" in an expression`}, messages(issues), src)
			assert.Equal(t, word, textAt(src, issues[0].Span()))
		}
	}
}

// Each spelling of no arguments gives an empty list and not a nil one, which a comparison of trees tells apart.
func TestParse_ACallWithNoArgumentsHoldsAnEmptyList(t *testing.T) {
	t.Parallel()
	for _, call := range []string{"f", "f()", "f(,)"} {
		file := parseClean(t, invariant("n -> "+call))
		tree, ok := file.Types[0].Invariants[0].Expr.(expr.SExpr)
		require.True(t, ok, call)
		args, ok := expr.ArgsLiteral(tree.Children()[1])
		assert.True(t, ok, call)
		assert.NotNil(t, args, call)
		assert.Empty(t, args, call)
	}
}

// The invariant stays in the tree with a nil literal in the literal's place, which NoValue names, so a later
// check can tell it from a nil the source wrote.
func TestParse_AnInvariantNamesALiteralWithNoValue(t *testing.T) {
	t.Parallel()
	for expression, want := range map[string]struct {
		kind parse.LiteralKind
		line string
	}{
		"-9223372036854775809 < 0":     {parse.IntegerLiteral, `5:8 [-9223372036854775809] invalid integer literal: strconv.ParseInt: parsing "-9223372036854775809": value out of range`},
		"- 9223372036854775809 < 0":    {parse.IntegerLiteral, `5:8 [- 9223372036854775809] invalid integer literal: strconv.ParseInt: parsing "-9223372036854775809": value out of range`},
		"-1.0e999 < 0.0":               {parse.FloatLiteral, `5:8 [-1.0e999] invalid float literal: strconv.ParseFloat: parsing "-1.0e999": value out of range`},
		"n + 99999999999999999999 > 0": {parse.IntegerLiteral, `5:12 [99999999999999999999] invalid integer literal: strconv.ParseInt: parsing "99999999999999999999": value out of range`},
		"n + 1.0e999 > 0":              {parse.FloatLiteral, `5:12 [1.0e999] invalid float literal: strconv.ParseFloat: parsing "1.0e999": value out of range`},
		"id =~ /(/":                    {parse.RegexLiteral, "5:14 [/(/] invalid regexp literal: error parsing regexp: missing closing ): `(`"},
		`id + "\xff" == "x"`:           {parse.StringLiteral, `5:13 ["\xff"] invalid string literal: the value its escapes write is not valid UTF-8`},
		`id + "\xZZ" == "x"`:           {parse.StringLiteral, `5:13 ["\xZZ"] invalid string literal: invalid syntax`},
	} {
		src := invariant(expression)
		file, issues := parseString(src)
		assert.Equal(t, []string{"E_INVALID_INVARIANT@" + want.line}, lines(src, issues), expression)
		assert.Equal(t, []parse.LiteralKind{want.kind}, valuelessLiterals(t, file), expression)
	}
	// Text the source rules refuse draws their issue alone.
	for expression, kind := range map[string]parse.LiteralKind{
		"id + \"a\x00\" == nil": parse.StringLiteral,
		"id + \"a\xff\" == nil": parse.StringLiteral,
		"id =~ /a\xff/":         parse.RegexLiteral,
	} {
		file, issues := parseString(invariant(expression))
		assert.Len(t, issues, 1, "%q", expression)
		assert.Equal(t, []parse.LiteralKind{kind}, valuelessLiterals(t, file), "%q", expression)
	}
	assert.Empty(t, valuelessLiterals(t, parseClean(t, invariant("id != nil && id =~ /a/ && 1 + 2.5 > 0"))))
}
