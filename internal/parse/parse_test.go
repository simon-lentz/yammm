package parse_test

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/internal/source"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
)

// goldenDir holds a golden per schema of the module that parses with no failure, at the schema's own path.
const goldenDir = "internal/parse/testdata/golden/valid/"

// To write the golden of a new schema, stage the schema, run this test with -update, and stage the golden.
func TestParse_EachCleanSchemaHasItsGolden(t *testing.T) {
	t.Parallel()
	var want, goldens []string
	for _, name := range trackedFiles(t) {
		if golden, ok := strings.CutPrefix(name, goldenDir); ok {
			goldens = append(goldens, golden)
		}
		if path.Ext(name) != ".yammm" {
			continue
		}
		src, err := os.ReadFile(filepath.Join(moduleRoot, filepath.FromSlash(name)))
		require.NoError(t, err)
		got, issues := project(name, string(src))
		if slices.ContainsFunc(issues, func(iss diagnostic.Issue) bool {
			return iss.Severity() == diagnostic.Fatal || iss.Severity() == diagnostic.Error
		}) {
			continue
		}
		want = append(want, name+".golden")
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			yammmtest.GoldenJSON(t, path.Join("golden", "valid", name), got)
		})
	}
	assert.Greater(t, len(want), 100)
	assert.Equal(t, want, goldens)
}

// Each is one E_SYNTAX, at the token the parser stops on. The grammar does not match its text, so Unparsed holds it
// too.
func TestParse_RefusesAMember(t *testing.T) {
	t.Parallel()
	for member, want := range map[string]string{
		"! true":                              `4:4 [true] unexpected token "true" in a type body`,
		"! x > 0":                             `4:4 [x] unexpected token "x" in a type body`,
		"x Vector[]":                          `4:4 [Vector] unexpected token "Vector" in a type body`,
		"x Vector[abc]":                       `4:4 [Vector] unexpected token "Vector" in a type body`,
		"x Vector(5)":                         `4:4 [Vector] unexpected token "Vector" in a type body`,
		"x String[invalid]":                   `4:11 [invalid] unexpected token "invalid" in a type body`,
		"x String[-1, 2]":                     `4:11 [-] unexpected token "-" in a type body`,
		"x List<String>[-1, 2]":               `4:17 [-] unexpected token "-" in a type body`,
		"x Integer[abc, 2]":                   `4:12 [abc] unexpected token "abc" in a type body`,
		"x Integer[1.5, 3]":                   `4:12 [1.5] unexpected token "1.5" in a type body`,
		"x Integer[0x10, 5]":                  `4:12 [0x10] malformed numeric literal "0x10": numeric literals are decimal (hexadecimal and suffixed forms are not supported)`,
		"x Integer[0x10, 0x20]":               `4:12 [0x10] malformed numeric literal "0x10": numeric literals are decimal (hexadecimal and suffixed forms are not supported)`,
		"x Float[1e999, 2]":                   `4:10 [1e999] malformed numeric literal "1e999": numeric literals are decimal (hexadecimal and suffixed forms are not supported)`,
		"x Pattern[]":                         `4:4 [Pattern] unexpected token "Pattern" in a type body`,
		`x Enum["a", "b]`:                     `4:14 ["] unexpected token "\"" in a type body`,
		"x String[1, 2":                       `5:1 [}] unexpected token "}" in a type body`,
		"x Integer[1, 2":                      `5:1 [}] unexpected token "}" in a type body`,
		`x Enum["a", "b"`:                     `5:1 [}] unexpected token "}" in a type body`,
		`x Pattern["^a$"`:                     `5:1 [}] unexpected token "}" in a type body`,
		"x Vector[128":                        `5:1 [}] unexpected token "}" in a type body`,
		"x List<String":                       `5:1 [}] unexpected token "}" in a type body`,
		"x String @a(x":                       `4:13 [(] unexpected token "(" in a type body`,
		"x String @a()":                       `4:13 [(] unexpected token "(" in a type body`,
		"x String @a(*)":                      `4:13 [(] unexpected token "(" in a type body`,
		`x Timestamp["2006-01-02"]`:           `4:13 [[] unexpected token "[" in a type body`,
		`x Timestamp ["2006-01-02"] required`: `4:14 [[] unexpected token "[" in a type body`,
		"x Timestamp[]":                       `4:13 [[] unexpected token "[" in a type body`,
		"x Timestamp[1, 3]":                   `4:13 [[] unexpected token "[" in a type body`,
		`x List<Timestamp["2006"]>`:           `4:18 [[] unexpected token "[" in a type body`,
		`--> R B { x Timestamp["2006"] }`:     `4:23 [[] unexpected token "[" in a type body`,
		`x Date["2006-01-02"]`:                `4:8 [[] unexpected token "[" in a type body`,
		"x Enum[,]":                           `4:4 [Enum] unexpected token "Enum" in a type body`,
		"x Pattern[,]":                        `4:4 [Pattern] unexpected token "Pattern" in a type body`,
		"x Vector[,]":                         `4:4 [Vector] unexpected token "Vector" in a type body`,
		`x Enum[,"a"]`:                        `4:4 [Enum] unexpected token "Enum" in a type body`,
		"x /*/":                               `4:4 [/*/] unexpected token "/*/" in a type body`,
		`x Pattern["a", "b"]`:                 `4:15 [,] unexpected token "," in a type body`,
		`x Pattern["a", "b", "c"]`:            `4:15 [,] unexpected token "," in a type body`,
		`x Pattern["a",]`:                     `4:15 [,] unexpected token "," in a type body`,
		"x Integer[_, 0x5]":                   `4:15 [0x5] malformed numeric literal "0x5": numeric literals are decimal (hexadecimal and suffixed forms are not supported)`,
		"@@index()":                           `4:9 [(] unexpected token "(" in a type body`,
		"x Integer primary primary":           `5:1 [}] unexpected token "}" in a type body`,
		"id primary\n\tx String":              `4:5 [primary] unexpected token "primary" in a type body`,
		"--> R B { nil String }":              `4:12 [nil] unexpected token "nil" in a type body`,
		"--> R B { Integer required }":        `4:12 [Integer] unexpected token "Integer" in a type body`,
		"--> R lib.":                          `5:1 [}] unexpected token "}" in a type body`,
		"--> R":                               `5:1 [}] unexpected token "}" in a type body`,
		"--> R 123":                           `4:8 [123] unexpected token "123" in a type body`,
		"--> UUID (one) B":                    `4:6 [UUID] unexpected token "UUID" in a type body`,
		"--> R (many B":                       `4:8 [(] unexpected token "(" in a type body`,
		"--> R (one) B / back":                `4:16 [/] unexpected token "/" in a type body`,
		"--> R B /":                           `4:10 [/] unexpected token "/" in a type body`,
		"*-> R .":                             `4:8 [.] unexpected token "." in a type body`,
		"*-> R (one) B / back":                `4:16 [/] unexpected token "/" in a type body`,
		"(":                                   `4:2 [(] unexpected token "(" in a type body`,
		"@":                                   `4:2 [@] unexpected token "@" in a type body`,
		"!":                                   `5:1 [}] unexpected token "}" in a type body`,
		";":                                   `4:2 [;] unexpected token ";" in a type body`,
	} {
		src := inType(member)
		file, issues := parseString(src)
		assert.Equal(t, []string{"E_SYNTAX@" + want}, lines(src, issues), member)
		assert.Equal(t, issues, file.Unparsed, member)
	}
}

func TestParse_RefusesADeclaration(t *testing.T) {
	t.Parallel()
	for declaration, want := range map[string]string{
		"import":                         `3:1 [] unexpected token "<EOF>" in an import declaration`,
		`import "a" as String`:           `2:15 [String] unexpected token "String" in an import declaration`,
		`import "a" as one`:              `2:15 [one] unexpected token "one" in an import declaration`,
		"import 3":                       `2:8 [3] unexpected token "3" in an import declaration`,
		"type 3 {}":                      `2:6 [3] unexpected token "3" in a declaration`,
		"type = String":                  `2:6 [=] unexpected token "=" in a declaration`,
		"type B extends . {}":            `2:8 [extends] unexpected token "extends" in a declaration`,
		"type D = ?":                     `2:10 [?] unexpected token "?" in a declaration`,
		"type D = Enum[,]":               `2:15 [,] unexpected token "," in a declaration`,
		"type D = Pattern[,]":            `2:18 [,] unexpected token "," in a declaration`,
		`type D = Timestamp["2006"]`:     `2:19 [[] unexpected token "[" in a declaration`,
		"type D = Vector[,]":             `2:17 [,] unexpected token "," in a declaration`,
		"type List {}":                   `2:6 [List] unexpected token "List" in a declaration`,
		"type String = Integer":          `2:6 [String] unexpected token "String" in a declaration`,
		"type X =":                       `3:1 [] unexpected token "<EOF>" in a declaration`,
		"type B {\n\tString required\n}": `3:2 [String] unexpected token "String" in a type body`,
		// An invalid byte is a token of its own, which an editor underlines.
		"\xe2\x82": "2:1 [\xe2] unexpected token \"\\xe2\" in a declaration",
		"\x82":     "2:1 [\x82] unexpected token \"\\x82\" in a declaration",
	} {
		src := "schema \"s\"\n" + declaration + "\n"
		file, issues := parseString(src)
		assert.Equal(t, []string{"E_SYNTAX@" + want}, lines(src, issues), declaration)
		assert.Equal(t, issues, file.Unparsed, declaration)
	}
}

const (
	// typeA is left open, so a row adds members and the closing brace.
	typeA = "type A {\n\tid String primary\n"
	typeB = "type B {\n\tid String primary\n}\n"
)

// A failed header is fatal, and the declarations after it are read. A malformed number owns the failure of the
// construct that holds it, and not the header's.
func TestParse_RefusesAHeader(t *testing.T) {
	t.Parallel()
	for src, tc := range map[string]struct{ want, outline []string }{
		typeA + "}\n": {
			[]string{`fatal E_SYNTAX@1:1 [type] unexpected token "type" in the schema header`},
			[]string{"type A 1:1-3:2", "id"},
		},
		"abstract " + typeA + "}\n": {
			[]string{`fatal E_SYNTAX@1:1 [abstract] unexpected token "abstract" in the schema header`},
			[]string{"type A 1:1-3:2", "id"},
		},
		"import \"a\" as al\n" + typeB: {
			[]string{`fatal E_SYNTAX@1:1 [import] unexpected token "import" in the schema header`},
			[]string{"import a", "type B 2:1-4:2", "id"},
		},
		"type A {\n\tx Integer[0x10, 5]\n}\n": {
			[]string{`fatal E_SYNTAX@1:1 [type] unexpected token "type" in the schema header`, `E_SYNTAX@2:12 [0x10] malformed numeric literal "0x10": numeric literals are decimal (hexadecimal and suffixed forms are not supported)`},
			[]string{"type A 1:1-3:2 lost a member"},
		},
		"schema\n" + typeB: {
			[]string{`fatal E_SYNTAX@2:1 [type] unexpected token "type" in the schema header`},
			[]string{"type B 2:1-4:2", "id"},
		},
		"schema\n\ty Integer[0x10, 5]\n": {
			[]string{`fatal E_SYNTAX@2:2 [y] unexpected token "y" in the schema header`},
			nil,
		},
		"schema x\n/* c */\nfoo bar\n" + typeB: {
			[]string{`fatal E_SYNTAX@1:8 [x] unexpected token "x" in the schema header`},
			[]string{"type B 4:1-6:2", "id"},
		},
		"schema \"s\n" + typeB: {
			[]string{`fatal E_SYNTAX@1:8 ["] unexpected token "\"" in the schema header`},
			[]string{"type B 2:1-4:2", "id"},
		},
		"": {
			[]string{`fatal E_SYNTAX@1:1 [] unexpected token "<EOF>" in the schema header`},
			nil,
		},
		"// a\n": {
			[]string{`fatal E_SYNTAX@2:1 [] unexpected token "<EOF>" in the schema header`},
			nil,
		},
		"@@@": {
			[]string{`fatal E_SYNTAX@1:1 [@@] unexpected token "@@" in the schema header`},
			nil,
		},
	} {
		file, issues := parseString(src)
		assert.Equal(t, tc.want, lines(src, issues), src)
		assert.Equal(t, issues, file.Unparsed, src)
		assert.Equal(t, tc.outline, outline(file), src)
		assert.True(t, file.SchemaNameFailed, src)
		assert.Empty(t, file.Name, src)
	}
}

// The comment directly before the header is its doc comment, and one before that is before nothing.
func TestParse_AStrayCommentBeforeTheHeader(t *testing.T) {
	t.Parallel()
	src := "/* one */\n/* two */\nschema \"s\"\n"
	file, issues := parseString(src)
	assert.Equal(t, []string{"E_SYNTAX@1:1 [/* one */] block comment is not directly before a declaration that takes one"}, lines(src, issues))
	assert.Equal(t, issues, file.Unparsed)
	assert.Equal(t, "s", file.Name)
	assert.Equal(t, "two", file.Doc)
}

// One break draws one issue, and the failed construct alone is not kept: the construct parsing resumes at, the
// declaration before it and the group it skips are each kept as written. Each issue is an E_SYNTAX that Unparsed
// holds too.
func TestParse_WhereParsingResumes(t *testing.T) {
	t.Parallel()
	const head = "schema \"s\"\n\n"
	for name, tc := range map[string]struct {
		src     string
		want    []string
		outline []string
	}{
		"a type named for a built-in declares no name": {
			"type Integer {\n}\n" + typeA + "}\n",
			[]string{`3:6 [Integer] unexpected token "Integer" in a declaration`},
			[]string{"type A 5:1-7:2", "id"},
		},
		"a built-in name after type in a body begins a member": {
			typeA + "\tx !!!\ntype String = Integer\n}\n",
			[]string{
				`5:4 [!] unexpected token "!" in a type body`,
				`6:13 [=] unexpected token "=" in a type body`,
			},
			[]string{"type A 3:1-7:2 lost a member", "id", "type"},
		},
		"extends with no parent after it makes no declaration of the property before it": {
			typeA + "\ttype B\n\textends 5\n}\n",
			[]string{`6:10 [5] unexpected token "5" in a type body`},
			[]string{"type A 3:1-7:2 lost a member", "id", "type"},
		},
		"a word in parentheses that close is no lost member": {
			typeA + "\t5 (n)\n}\n",
			[]string{`5:2 [5] unexpected token "5" in a type body`},
			[]string{"type A 3:1-6:2", "id"},
		},
		"import after the imports begins nothing": {
			typeA + "}\ngarbage here\nimport \"x\"\n" + typeB,
			[]string{`6:1 [garbage] unexpected token "garbage" in a declaration`},
			[]string{"type A 3:1-5:2", "id", "type B 8:1-10:2", "id"},
		},
		"a failure before the first declaration resumes at an import": {
			"\x00\nimport \"x\"\n" + typeA + "}\n",
			[]string{"3:1 [\u0000] unexpected token \"\\x00\" in a declaration"},
			[]string{"import x", "type A 5:1-7:2", "id"},
		},
		"a failure between two imports resumes at the second": {
			"import \"a\"\ngarbage here\nimport \"b\"\n" + typeA + "}\n",
			[]string{`4:1 [garbage] unexpected token "garbage" in a declaration`},
			[]string{"import a", "import b", "type A 6:1-8:2", "id"},
		},
		"a failed declaration ends the imports": {
			"type D = Integer[0 5]\nimport \"x\"\n" + typeA + "}\n",
			[]string{`3:20 [5] unexpected token "5" in a declaration`},
			[]string{"type A 5:1-7:2", "id", "lost datatype D"},
		},
		"a failed declaration that begins with a modifier ends the imports": {
			"abstract typo B {\n}\nimport \"x\"\n" + typeA + "}\n",
			[]string{`3:10 [typo] unexpected token "typo" in a declaration`},
			[]string{"type A 6:1-8:2", "id"},
		},
		"a declaration resumes after an annotation named abstract": {
			typeA + "\tx String @abstract\n" + typeB,
			[]string{`6:1 [type] type body has no closing "}" before this declaration`},
			[]string{"type A 3:1-5:20 lost a member", "id", "x @abstract", "type B 6:1-8:2", "id"},
		},
		"a declaration resumes after a type annotation named abstract": {
			typeA + "\t@@abstract\n" + typeB,
			[]string{`6:1 [type] type body has no closing "}" before this declaration`},
			[]string{"type A 3:1-5:12 lost a member", "@@abstract", "id", "type B 6:1-8:2", "id"},
		},
		"a declaration resumes after an invariant ending in a property named abstract": {
			typeA + "\tabstract Boolean\n\t! \"m\" abstract\n" + typeB,
			[]string{`7:1 [type] type body has no closing "}" before this declaration`},
			[]string{"type A 3:1-6:16 lost a member", "id", "abstract", "! m", "type B 7:1-9:2", "id"},
		},
		"a datatype resumes after an annotation named abstract": {
			typeA + "\tx String @abstract\ntype B = String\n",
			[]string{`6:1 [type] type body has no closing "}" before this declaration`},
			[]string{"datatype B", "type A 3:1-5:20 lost a member", "id", "x @abstract"},
		},
		"a declaration resumes after a refused annotation named part": {
			typeA + "\tx String @part\n" + typeB,
			[]string{
				`5:11 [@] unexpected token "@" in a type body`,
				`6:1 [type] type body has no closing "}" before this declaration`,
			},
			[]string{"type A 3:1-5:16 lost a member", "id", "x", "type B 6:1-8:2", "id"},
		},
		"a declaration resumes after a refused type annotation named part": {
			typeA + "\t@@part\n" + typeB,
			[]string{
				`5:4 [part] unexpected token "part" in a type body`,
				`6:1 [type] type body has no closing "}" before this declaration`,
			},
			[]string{"type A 3:1-5:8 lost a member", "id", "type B 6:1-8:2", "id"},
		},
		"a declaration resumes after a failed member's annotation named abstract": {
			typeA + "\tx 5 @abstract\n" + typeB,
			[]string{
				`5:4 [5] unexpected token "5" in a type body`,
				`6:1 [type] type body has no closing "}" before this declaration`,
			},
			[]string{"type A 3:1-5:15 lost a member", "id", "type B 6:1-8:2", "id"},
		},
		"a property named type after a stray modifier": {
			typeA + "\tabstract\n\ttype Foo\n\ty String\n}\n",
			[]string{`6:2 [type] unexpected token "type" in a type body`},
			[]string{"type A 3:1-8:2 lost a member", "id", "type", "y"},
		},
		"a run that begins with part is one declaration": {
			"part abstract " + typeB + typeA + "}\n",
			[]string{`3:6 [abstract] unexpected token "abstract" in a declaration`},
			[]string{"type A 6:1-8:2", "id", "lost type B"},
		},
		"a run that begins with part after a failed member": {
			typeA + "\tx !!!\npart abstract " + typeB,
			[]string{
				`5:4 [!] unexpected token "!" in a type body`,
				`6:1 [part] type body has no closing "}" before this declaration`,
				`6:6 [abstract] unexpected token "abstract" in a declaration`,
			},
			[]string{"type A 3:1-5:7 lost a member", "id", "lost type B"},
		},
		"a declaration resumes after an import aliased abstract": {
			"import \"a.yammm\" as abstract\n" + typeB,
			[]string{`3:21 [abstract] unexpected token "abstract" in an import declaration`},
			[]string{"import a.yammm", "type B 4:1-6:2", "id"},
		},
		"a modifier that begins the line after a refused alias begins the declaration": {
			"import \"./b\" as\nabstract type B {\n\tname String\n}\n",
			[]string{`4:1 [abstract] unexpected token "abstract" in an import declaration`},
			[]string{"import ./b", "type B 4:1-6:2", "name"},
		},
		"a run of abstract and part after a refused alias is refused whole": {
			"import \"./b\" as\nabstract part type B {\n\tname String\n}\n",
			[]string{
				`4:1 [abstract] unexpected token "abstract" in an import declaration`,
				`4:10 [part] unexpected token "part" in a declaration`,
			},
			[]string{"import ./b", "lost type B"},
		},
		"a modifier that begins the line after a stray as begins the declaration": {
			typeA + "}\nas\nabstract type B {\n\tname String\n}\n",
			[]string{`6:1 [as] unexpected token "as" in a declaration`},
			[]string{"type A 3:1-5:2", "id", "type B 7:1-9:2", "name"},
		},
		"a modifier that begins the line after a failed member's @ begins the declaration": {
			typeA + "\tx 5 @\npart " + typeB,
			[]string{
				`5:4 [5] unexpected token "5" in a type body`,
				`6:1 [part] type body has no closing "}" before this declaration`,
			},
			[]string{"type A 3:1-5:7 lost a member", "id", "type B 6:1-8:2", "id"},
		},
		"a modifier on the line of a stray as is its alias": {
			typeA + "}\nas abstract type B {\n\tname String\n}\n",
			[]string{`6:1 [as] unexpected token "as" in a declaration`},
			[]string{"type A 3:1-5:2", "id", "type B 6:13-8:2", "name"},
		},
		"a modifier on the line of a stray @ is its annotation's name": {
			typeA + "}\n@ abstract type B {\n\tname String\n}\n",
			[]string{`6:1 [@] unexpected token "@" in a declaration`},
			[]string{"type A 3:1-5:2", "id", "type B 6:12-8:2", "name"},
		},
		"a datatype ends at a declaration that fails": {
			"type D = Integer\ntype E extends\n",
			[]string{`4:8 [extends] unexpected token "extends" in a declaration`},
			[]string{"datatype D", "lost type E"},
		},
		"a datatype ends at an import": {
			"type D = Integer\nimport \"x\"\n",
			[]string{`4:1 [import] unexpected token "import" in a declaration`},
			[]string{"datatype D"},
		},
		"a datatype ends at a stray brace": {
			"type D = Integer }\n",
			[]string{`3:18 [}] unexpected token "}" in a declaration`},
			[]string{"datatype D"},
		},
		"extends in a body without a parent list begins a member": {
			typeA + "\ttype Foo\n\textends String\n}\n",
			nil,
			[]string{"type A 3:1-7:2", "id", "type", "extends"},
		},
		"a body a declaration closes ends at its last token": {
			typeA + typeB,
			[]string{`5:1 [type] type body has no closing "}" before this declaration`},
			[]string{"type A 3:1-4:19 lost a member", "id", "type B 5:1-7:2", "id"},
		},
		"a declaration inside a brace body recovery skips is not lost": {
			"typo A {\n\ttype C extends D\n\tx Integer\n}\ntype E {\n\tid String primary\n}\n",
			[]string{`3:1 [typo] unexpected token "typo" in a declaration`},
			[]string{"type E 7:1-9:2", "id"},
		},
		"a declaration closes a brace body recovery opened": {
			"typo A {\n" + typeB,
			[]string{`3:1 [typo] unexpected token "typo" in a declaration`},
			[]string{"type B 4:1-6:2", "id"},
		},
		"an invariant before part fails whole": {
			typeA + "\t! \"m\" true\n\tpart Foo\n}\n",
			[]string{`6:2 [part] unexpected token "part" in a type body`},
			[]string{"type A 3:1-7:2 lost a member", "id"},
		},
		"an invariant before a modified declaration is kept": {
			typeA + "\t! \"m\" true\nabstract " + typeB,
			[]string{`6:1 [abstract] type body has no closing "}" before this declaration`},
			[]string{"type A 3:1-5:12 lost a member", "id", "! m", "type B 6:1-8:2", "id"},
		},
		"an invariant the input ends in is kept": {
			typeA + "\t! \"m\" true",
			[]string{"5:12 [] unexpected end of input in a type body"},
			[]string{"type A 3:1-5:12 lost a member", "id", "! m"},
		},
		"an invariant before a qualified property is kept": {
			typeA + "\t! \"m\" true\n\tx lib.Foo\n}\n",
			nil,
			[]string{"type A 3:1-7:2", "id", "x", "! m"},
		},
		"a brace ends a group open before it": {
			"type A {\n\tid String primary @a(1\n}\n) " + typeB,
			[]string{
				`4:22 [(] unexpected token "(" in a type body`,
				`6:1 [)] unexpected token ")" in a declaration`,
			},
			[]string{"type A 3:1-5:2", "id", "type B 6:3-8:2", "id"},
		},
		"a closer ends the innermost open group of its kind": {
			typeA + "\tbad [ ( [ )\n\ty String\n\t]\n\tz Integer\n}\n",
			[]string{`5:6 [[] unexpected token "[" in a type body`},
			[]string{"type A 3:1-9:2 lost a member", "id", "z"},
		},
		"a closer ends a group of its kind past an open one": {
			typeA + "\tbad [ (\n\ty String\n\t]\n\tz Integer\n}\n",
			[]string{`5:6 [[] unexpected token "[" in a type body`},
			[]string{"type A 3:1-9:2 lost a member", "id", "z"},
		},
		"a failed member before a modified declaration": {
			typeA + "\tx !!!\nabstract " + typeB,
			[]string{
				`5:4 [!] unexpected token "!" in a type body`,
				`6:1 [abstract] type body has no closing "}" before this declaration`,
			},
			[]string{"type A 3:1-5:7 lost a member", "id", "type B 6:1-8:2", "id"},
		},
		"a body closed by a declaration with a parent": {
			"type P {\n\tid String primary\n}\n" + typeA + "type B extends P {\n}\n",
			[]string{`8:1 [type] type body has no closing "}" before this declaration`},
			[]string{"type P 3:1-5:2", "id", "type A 6:1-7:19 lost a member", "id", "type B 8:1-9:2"},
		},
		"a body closed by a declaration with two parents": {
			"type P {\n\tid String primary\n}\ntype Q {\n\tid String primary\n}\n" + typeA + "type B extends P, Q {\n}\n",
			[]string{`11:1 [type] type body has no closing "}" before this declaration`},
			[]string{"type P 3:1-5:2", "id", "type Q 6:1-8:2", "id", "type A 9:1-10:19 lost a member", "id", "type B 11:1-12:2"},
		},
		"a body closed by a declaration whose parent list ends in a comma": {
			"type P {\n\tid String primary\n}\n" + typeA + "type B extends P, {\n}\n",
			[]string{`8:1 [type] type body has no closing "}" before this declaration`},
			[]string{"type P 3:1-5:2", "id", "type A 6:1-7:19 lost a member", "id", "type B 8:1-9:2"},
		},
		"a body closed by a declaration with a qualified parent": {
			typeA + "type B extends lib.P {\n}\n",
			[]string{`5:1 [type] type body has no closing "}" before this declaration`},
			[]string{"type A 3:1-4:19 lost a member", "id", "type B 5:1-6:2"},
		},
		"a member after a failed one, then the end of input": {
			typeA + "\tx Integer[1, 2\n\ty String\n",
			[]string{
				`6:2 [y] unexpected token "y" in a type body`,
				"7:1 [] unexpected end of input in a type body",
			},
			[]string{"type A 3:1-7:1 lost a member", "id", "y"},
		},
		"a brace ends a group opened inside it": {
			typeA + "\tx !!! { ( } y String\n}\n",
			[]string{`5:4 [!] unexpected token "!" in a type body`},
			[]string{"type A 3:1-6:2 lost a member", "id", "y"},
		},
		"an edge body the input ends in": {
			"type T {\n\tid String primary\n}\n\ntype A { id String primary --> REL T { a Integer\n",
			[]string{`8:1 [] unexpected token "<EOF>" in a type body`},
			[]string{"type T 3:1-5:2", "id", "type A 7:1-8:1 lost a member", "id"},
		},
		"an invariant that reads a word as an operator": {
			typeA + "\tflag Boolean\n\t! \"m\" not flag\n}\n",
			[]string{`6:12 [flag] unexpected token "flag" in a type body`},
			[]string{"type A 3:1-7:2 lost a member", "id", "flag"},
		},
		"an invariant that calls a function": {
			typeA + "\tname String\n\t! \"m\" Len(name) >= 0\n}\n",
			[]string{`6:11 [(] unexpected token "(" in a type body`},
			[]string{"type A 3:1-7:2 lost a member", "id", "name"},
		},
		"an invariant message that holds a raw line break": {
			typeA + "\t! \"a\r\nb\" true\n}\n",
			[]string{`5:4 ["] unexpected token "\"" in a type body`},
			[]string{"type A 3:1-7:2 lost a member", "id"},
		},
		"an invariant with an operator the language lacks": {
			typeA + "\tn Integer\n\t! \"m\" n ^ n\n}\n",
			[]string{`6:10 [^] unexpected token "^" in a type body`},
			[]string{"type A 3:1-7:2 lost a member", "id", "n"},
		},
		"an invariant whose operand is an exclamation": {
			typeA + "\tflag Boolean\n\t! \"m\" flag ^ !flag\n}\n",
			[]string{`6:13 [^] unexpected token "^" in a type body`},
			[]string{"type A 3:1-7:2 lost a member", "id", "flag"},
		},
		"an invariant with a slash read as a regular expression": {
			typeA + "\tn Integer\n\t! \"m\" n / 2 + n / 2 == n\n}\n",
			[]string{`6:10 [/ 2 + n /] unexpected token "/ 2 + n /" in a type body`},
			[]string{"type A 3:1-7:2 lost a member", "id", "n"},
		},
		"an invariant broken over lines that begin with a name": {
			typeA + "\tn Integer\n\t! \"m\" n > 0 * &&\n\t\tn < 10 &&\n\t\tn != 5\n}\n",
			[]string{`6:16 [&&] unexpected token "&&" in an expression`},
			[]string{"type A 3:1-9:2 lost a member", "id", "n"},
		},
		"an invariant that opens a brace it never closes": {
			typeA + "\tn Integer\n\t! \"m\" n -> Then {\n}\n\n" + typeB,
			[]string{`7:1 [}] unexpected token "}" in an expression`},
			[]string{"type A 3:1-7:2 lost a member", "id", "n", "type B 9:1-11:2", "id"},
		},
		"brackets after a Timestamp, a modifier on the next line": {
			typeA + "\tat Timestamp[\"2006-01-02 15:04:05\"]\n\t\trequired\n\tb String\n}\n",
			[]string{`5:14 [[] unexpected token "[" in a type body`},
			[]string{"type A 3:1-8:2 lost a member", "id", "at", "b"},
		},
		"an exclamation inside brackets": {
			typeA + "\tat Timestamp[! \"x\"] required\n}\n",
			[]string{`5:14 [[] unexpected token "[" in a type body`},
			[]string{"type A 3:1-6:2 lost a member", "id", "at"},
		},
		"an association marker inside brackets": {
			"type X {\n\tid String primary\n}\n\ntype T {\n\tid String primary\n\tat Timestamp[--> X] required\n}\n",
			[]string{`9:14 [[] unexpected token "[" in a type body`},
			[]string{"type X 3:1-5:2", "id", "type T 7:1-10:2 lost a member", "id", "at"},
		},
		"a type annotation marker inside brackets": {
			typeA + "\tat Timestamp[@@x] required\n}\n",
			[]string{`5:14 [[] unexpected token "[" in a type body`},
			[]string{"type A 3:1-6:2 lost a member", "id", "at"},
		},
		"the type keyword inside an alias's brackets": {
			"type At = Timestamp[type]\n\ntype T {\n\tid String primary\n}\n",
			[]string{`3:20 [[] unexpected token "[" in a declaration`},
			[]string{"type T 5:1-7:2", "id", "lost datatype At"},
		},
		"a datatype's bounds with no comma": {
			"type Money = Integer[0 5]\n\ntype T {\n\tid String primary\n\ta Money\n}\n",
			[]string{`3:24 [5] unexpected token "5" in a declaration`},
			[]string{"type T 5:1-8:2", "id", "a", "lost datatype Money"},
		},
		"a declaration with two modifiers": {
			"abstract part type B {\n\tx String\n}\n\ntype S extends B {\n\tid String primary\n}\n",
			[]string{`3:10 [part] unexpected token "part" in a declaration`},
			[]string{"type S 7:1-9:2", "id", "lost type B"},
		},
		"an annotation's argument list the input ends in": {
			typeA + "\tx String @index(",
			[]string{`5:17 [(] unexpected token "(" in a type body`},
			[]string{"type A 3:1-5:18 lost a member", "id", "x"},
		},
		"an annotation's argument list a declaration ends": {
			typeA + "\tx String @index(a\n\n" + typeB,
			[]string{`5:17 [(] unexpected token "(" in a type body`},
			[]string{"type A 3:1-5:19 lost a member", "id", "x", "type B 7:1-9:2", "id"},
		},
		// Recovery stops at the declaration inside the edge body's "{", so the body's missing "}" is that break's too.
		"an edge body left open, then a declaration": {
			typeA + "\t--> R (one) T { w Integer[1 2]\n\n" + typeB,
			[]string{`5:27 [[] unexpected token "[" in a type body`},
			[]string{"type A 3:1-5:32 lost a member", "id", "type B 7:1-9:2", "id"},
		},
		// A "(" or "[" that never closes runs to the next brace, so the text after it is its break.
		"an annotation's argument list left open, a line, then a declaration": {
			typeA + "\t@@index(id\n\t\"junk\"\n\n" + typeB,
			[]string{`5:9 [(] unexpected token "(" in a type body`},
			[]string{"type A 3:1-6:8 lost a member", "id", "type B 8:1-10:2", "id"},
		},
		"a bound list left open, a line, then a declaration": {
			typeA + "\tn Integer[1\n\t\"junk\"\n\n" + typeB,
			[]string{`6:2 ["junk"] unexpected token "\"junk\"" in a type body`},
			[]string{"type A 3:1-6:8 lost a member", "id", "type B 8:1-10:2", "id"},
		},
		"an annotation's argument list left open, then a line the input ends in": {
			typeA + "\t@@index(id\n\t\"junk\"\n",
			[]string{`5:9 [(] unexpected token "(" in a type body`},
			[]string{"type A 3:1-7:1 lost a member", "id"},
		},
		"two Timestamps with brackets on one line": {
			typeA + "\ta Timestamp[\"2006-01-02 15:04:05\"] b Timestamp[\"2006-01-02 15:04:05\"]\n}\n",
			[]string{
				`5:13 [[] unexpected token "[" in a type body`,
				`5:48 [[] unexpected token "[" in a type body`,
			},
			[]string{"type A 3:1-6:2", "id", "a", "b"},
		},
		"a body left open at a declaration": {
			typeA + "\n" + typeB,
			[]string{`6:1 [type] type body has no closing "}" before this declaration`},
			[]string{"type A 3:1-4:19 lost a member", "id", "type B 6:1-8:2", "id"},
		},
		"a body left open at a declaration, after a failed member": {
			typeA + "\tn Integer[\n\n" + typeB,
			[]string{`7:1 [type] unexpected token "type" in a type body`},
			[]string{"type A 3:1-5:12 lost a member", "id", "type B 7:1-9:2", "id"},
		},
		"a body left open at the end of input": {
			typeA,
			[]string{"5:1 [] unexpected end of input in a type body"},
			[]string{"type A 3:1-5:1 lost a member", "id"},
		},
		// The edge body's "}" closes it, so the body's own "}" is missing too.
		"a body left open at a declaration, after an edge body that closes": {
			typeA + "\t--> R (one) T { w Integer[1 2] }\n\n" + typeB,
			[]string{
				`5:27 [[] unexpected token "[" in a type body`,
				`7:1 [type] type body has no closing "}" before this declaration`,
			},
			[]string{"type A 3:1-5:34 lost a member", "id", "type B 7:1-9:2", "id"},
		},
		"a body left open at the end of input, after an edge body that closes": {
			typeA + "\t--> R (one) T { w Integer[1 2] }\n",
			[]string{
				`5:27 [[] unexpected token "[" in a type body`,
				"6:1 [] unexpected end of input in a type body",
			},
			[]string{"type A 3:1-6:1 lost a member", "id"},
		},
		"a body left open at a declaration, after an invariant that fails past a closed brace": {
			typeA + "\t! \"m\" id != \"\" ? { 1 : 2 } + * 3\n\n" + typeB,
			[]string{
				`5:31 [*] unexpected token "*" in an expression`,
				`7:1 [type] type body has no closing "}" before this declaration`,
			},
			[]string{"type A 3:1-5:34 lost a member", "id", "type B 7:1-9:2", "id"},
		},
		"independent defects in two types": {
			typeA + "\tx @\n}\ntype B {\n\tid String primary\n\ty @\n}\ntype C {\n\tid String primary\n}\n",
			[]string{
				`5:4 [@] unexpected token "@" in a type body`,
				`9:4 [@] unexpected token "@" in a type body`,
			},
			[]string{"type A 3:1-6:2 lost a member", "id", "type B 7:1-10:2 lost a member", "id", "type C 11:1-13:2", "id"},
		},
		"a member of each kind after a failed one": {
			typeA + "\tbad\n\t--> R B\n\tbad\n\t*-> C B\n\tbad\n\t/* d */ x String\n\t/* d */ bad\n\t@@audit\n\tbad\n\t! \"m\" id != \"\"\n\tbad\n\ty String\n}\n",
			[]string{
				`6:2 [-->] unexpected token "-->" in a type body`,
				`8:2 [*->] unexpected token "*->" in a type body`,
				`10:10 [x] unexpected token "x" in a type body`,
				`12:2 [@@] unexpected token "@@" in a type body`,
				`14:2 [!] unexpected token "!" in a type body`,
				`15:2 [bad] unexpected token "bad" in a type body`,
			},
			[]string{"type A 3:1-17:2 lost a member", "@@audit", "id", "x", "y", "R", "C"},
		},
		"a relation with a refused multiplicity": {
			typeA + "\t--> R (many:one) B\n\tx String\n}\n",
			[]string{`5:8 [(] unexpected token "(" in a type body`},
			[]string{"type A 3:1-7:2 lost a member", "id", "x"},
		},
		"a relation with no name": {
			typeA + "\t-->\n\t--> R B\n\tx String\n}\n",
			[]string{`6:2 [-->] unexpected token "-->" in a type body`},
			[]string{"type A 3:1-8:2 lost a member", "id", "x", "R"},
		},
		"a slash after a relation's target": {
			typeA + "\t--> R B /\n\t--> Q C\n}\n",
			[]string{`5:10 [/] unexpected token "/" in a type body`},
			[]string{"type A 3:1-7:2", "id", "R", "Q"},
		},
		"a composition with a body": {
			typeA + "\t*-> R B { x String }\n\ty String\n}\n",
			[]string{`5:10 [{] unexpected token "{" in a type body`},
			[]string{"type A 3:1-7:2 lost a member", "id", "y", "R"},
		},
		"a bracket left open before a property": {
			typeA + "\tx List<String\n\ty String\n}\n",
			[]string{`6:2 [y] unexpected token "y" in a type body`},
			[]string{"type A 3:1-7:2 lost a member", "id", "y"},
		},
		"a bound the constraint does not take": {
			typeA + "\tx Integer[1.5, 3]\n\ty String\n}\n",
			[]string{`5:12 [1.5] unexpected token "1.5" in a type body`},
			[]string{"type A 3:1-7:2 lost a member", "id", "y"},
		},
		"modifiers inside a failed member": {
			typeA + "\tx 123 primary\n\ty String\n\tz 123 required\n}\n",
			[]string{
				`5:4 [123] unexpected token "123" in a type body`,
				`7:4 [123] unexpected token "123" in a type body`,
			},
			[]string{"type A 3:1-8:2 lost a member", "id", "y"},
		},
		"a regex that reads as a comment in a body": {
			typeA + "\tx @\n\t/*/\n\ty String\n}\n",
			[]string{`5:4 [@] unexpected token "@" in a type body`},
			[]string{"type A 3:1-8:2 lost a member", "id", "y"},
		},
		"a regex that reads as a comment between declarations": {
			"type D =\n/*/\n" + typeB,
			[]string{`4:1 [/*/] unexpected token "/*/" in a declaration`},
			[]string{"type B 5:1-7:2", "id", "lost datatype D"},
		},
		"a failure after a doc comment at the end of input": {
			"/* d */ @\nA ",
			[]string{`3:9 [@] unexpected token "@" in a declaration`},
			nil,
		},
		"an argument list left open after a property's modifier": {
			"type A {\n\tid String primary @a(x,\n}\n",
			[]string{`5:1 [}] unexpected token "}" in a type body`},
			[]string{"type A 3:1-5:2 lost a member"},
		},
		"an import with no path": {
			"import 123\nimport \"b\"\n" + typeB,
			[]string{`3:8 [123] unexpected token "123" in an import declaration`},
			[]string{"import b", "type B 5:1-7:2", "id"},
		},
		"an import with no path at the end of input": {
			"import 123\n",
			[]string{`3:8 [123] unexpected token "123" in an import declaration`},
			nil,
		},
		"a datatype named as another's constraint": {
			"type D = String[1, 8]\ntype E = D\n" + typeB,
			[]string{`4:10 [D] unexpected token "D" in a declaration`},
			[]string{"datatype D", "type B 5:1-7:2", "id", "lost datatype E"},
		},
		"a bound list left open in a datatype": {
			"type D = String [5, 5\n" + typeB + "type C {\n\tid String primary\n}\n",
			[]string{`4:1 [type] unexpected token "type" in a declaration`},
			[]string{"type B 4:1-6:2", "id", "type C 7:1-9:2", "id", "lost datatype D"},
		},
		"a type that extends nothing": {
			"type A extends {\n\tid String primary\n}\n" + typeB,
			[]string{`3:8 [extends] unexpected token "extends" in a declaration`},
			[]string{"type B 6:1-8:2", "id", "lost type A"},
		},
		"a type that extends a number": {
			"type A extends 3 {\n\tid String primary\n}\n" + typeB,
			[]string{`3:8 [extends] unexpected token "extends" in a declaration`},
			[]string{"type B 6:1-8:2", "id", "lost type A"},
		},
		"a type with a lower-case name": {
			"type a {\n\tid String primary\n}\n" + typeB,
			[]string{`3:6 [a] unexpected token "a" in a declaration`},
			[]string{"type B 6:1-8:2", "id"},
		},
		"a brace too many in a body": {
			typeA + "}\n\tx String\n}\n" + typeB,
			[]string{`6:2 [x] unexpected token "x" in a declaration`},
			[]string{"type A 3:1-5:2", "id", "type B 8:1-10:2", "id"},
		},
		"junk between members": {
			typeA + "\t??? 12abc $$\n\tx String\n}\n",
			[]string{`5:6 [12abc] malformed numeric literal "12abc": numeric literals are decimal (hexadecimal and suffixed forms are not supported)`},
			[]string{"type A 3:1-7:2", "id", "x"},
		},
		"an argument list left open before the closing brace": {
			"type A {\n\tid String primary @a(x\n}\n",
			[]string{`4:22 [(] unexpected token "(" in a type body`},
			[]string{"type A 3:1-5:2 lost a member", "id"},
		},
		"an annotation before any property": {
			"type A {\n\t@index\n\tid String primary\n}\n",
			[]string{`4:2 [@] unexpected token "@" in a type body`},
			[]string{"type A 3:1-6:2", "id"},
		},
		"a modifier after an annotation": {
			typeA + "\tx String @index primary\n}\n",
			[]string{`6:1 [}] unexpected token "}" in a type body`},
			[]string{"type A 3:1-6:2 lost a member", "id", "x @index"},
		},
		"an arrow the language lacks": {
			typeA + "\t-> owner B\n}\n" + typeB,
			[]string{`5:2 [->] unexpected token "->" in a type body`},
			[]string{"type A 3:1-6:2", "id", "owner", "type B 7:1-9:2", "id"},
		},
		"an edge property with a primary modifier": {
			typeA + "\t--> R B {\n\t\tx Timestamp primary\n\t}\n}\n" + typeB,
			[]string{`6:15 [primary] unexpected token "primary" in a type body`},
			[]string{"type A 3:1-8:2 lost a member", "id", "type B 9:1-11:2", "id"},
		},
		"a composition with no target": {
			typeA + "\t*-> B\n}\n" + typeB,
			[]string{`6:1 [}] unexpected token "}" in a type body`},
			[]string{"type A 3:1-6:2 lost a member", "id", "type B 7:1-9:2", "id"},
		},
		"an invariant message with no value": {
			typeA + "\t! \"\\xZZ\" id == 99999999999999999999\n}\n",
			[]string{`5:4 ["\xZZ"] invalid invariant message: unquote string: invalid syntax`},
			[]string{"type A 3:1-6:2", "id", `! refused "\xZZ"`},
		},
		"a stray comment inside a bound": {
			typeA + "\tx Integer[- /* c */ 5, 10]\n}\n",
			[]string{"5:14 [/* c */] block comment is not directly before a declaration that takes one"},
			[]string{"type A 3:1-6:2", "id", "x"},
		},
		"a stray comment before an import": {
			"/* c */\nimport \"a\"\n" + typeB,
			[]string{"3:1 [/* c */] block comment is not directly before a declaration that takes one"},
			[]string{"import a", "type B 5:1-7:2", "id"},
		},
		"a stray comment after a property": {
			typeA + "\tx String /* c */\n}\n",
			[]string{"5:11 [/* c */] block comment is not directly before a declaration that takes one"},
			[]string{"type A 3:1-6:2", "id", "x"},
		},
		"a stray comment inside a parent list": {
			"type A extends C, /* c */ D {\n\tid String primary\n}\n",
			[]string{"3:19 [/* c */] block comment is not directly before a declaration that takes one"},
			[]string{"type A 3:1-5:2", "id"},
		},
		"a stray comment inside a qualified name": {
			"type A extends lib./* c */C {\n\tid String primary\n}\n",
			[]string{"3:20 [/* c */] block comment is not directly before a declaration that takes one"},
			[]string{"type A 3:1-5:2", "id"},
		},
		"a stray comment inside an enum's values": {
			typeA + "\tx Enum[\"a\", /* c */ \"b\"]\n}\n",
			[]string{"5:14 [/* c */] block comment is not directly before a declaration that takes one"},
			[]string{"type A 3:1-6:2", "id", "x"},
		},
		"a stray comment inside an expression": {
			typeA + "\t! \"m\" 1 > - /* c */ 5\n}\n",
			[]string{"5:14 [/* c */] block comment is not directly before a declaration that takes one"},
			[]string{"type A 3:1-6:2", "id", "! m"},
		},
		"two stray comments in a body": {
			typeA + "\t/* a */\n\t/* b */\n}\n",
			[]string{
				"5:2 [/* a */] block comment is not directly before a declaration that takes one",
				"6:2 [/* b */] block comment is not directly before a declaration that takes one",
			},
			[]string{"type A 3:1-7:2", "id"},
		},
		"two stray comments after the last declaration": {
			typeB + "/* a */\n/* b */\n",
			[]string{
				"6:1 [/* a */] block comment is not directly before a declaration that takes one",
				"7:1 [/* b */] block comment is not directly before a declaration that takes one",
			},
			[]string{"type B 3:1-5:2", "id"},
		},
		"a stray comment before a failure": {
			"/* a */\n/* b */\n" + typeA + "\tx Integer[,]\n}\n",
			[]string{
				"3:1 [/* a */] block comment is not directly before a declaration that takes one",
				`7:12 [,] unexpected token "," in a type body`,
			},
			[]string{"type A 5:1-8:2 lost a member", "id"},
		},
		"a comment inside a failed member's brackets": {
			typeA + "\tx Timestamp[/* c */] required\n}\n",
			[]string{`5:13 [[] unexpected token "[" in a type body`},
			[]string{"type A 3:1-6:2 lost a member", "id", "x"},
		},
		"a comment inside a failed datatype's brackets": {
			"type D = Timestamp[/* c */]\n" + typeB,
			[]string{`3:19 [[] unexpected token "[" in a declaration`},
			[]string{"type B 4:1-6:2", "id", "lost datatype D"},
		},
		"the doc comment of an invariant whose message has no value": {
			typeA + "\t/* d */\n\t! \"\\xZZ\" id != \"\"\n}\n",
			[]string{`6:4 ["\xZZ"] invalid invariant message: unquote string: invalid syntax`},
			[]string{"type A 3:1-7:2", "id", `! refused "\xZZ"`},
		},
		"the doc comment of an invariant that fails": {
			typeA + "\t/* d */ ! \"m\" String\n}\n",
			[]string{`5:16 [String] unexpected keyword "String" in an expression`},
			[]string{"type A 3:1-6:2 lost a member", "id"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			file, issues := parseString(head + tc.src)
			got := lines(head+tc.src, issues)
			for i := range got {
				got[i] = strings.TrimPrefix(got[i], "E_SYNTAX@")
			}
			assert.Equal(t, tc.want, got)
			assert.Equal(t, tc.outline, outline(file))
			assert.Equal(t, issues, file.Unparsed)
		})
	}
}

// Recovery asks at every word of the run where the run ends, so a scan per question costs the square of the
// run's length, which at this size outlasts the test's timeout.
func TestParse_ARunOfModifiersCostsItsLengthOnce(t *testing.T) {
	t.Parallel()
	const n = 100_000
	for src, want := range map[string]string{
		"schema \"s\"\n" + strings.Repeat("abstract ", n) + "\n": `E_SYNTAX@2:10 [abstract] unexpected token "abstract" in a declaration`,
		"schema \"s\"\n" + strings.Repeat("part ", n) + typeB:    `E_SYNTAX@2:6 [part] unexpected token "part" in a declaration`,
		inType(strings.Repeat("abstract ", n)):                   `E_SYNTAX@4:11 [abstract] unexpected token "abstract" in a type body`,
	} {
		_, issues := parseString(src)
		assert.Equal(t, []string{want}, lines(src, issues))
	}
}

// Unparsed leaves out an issue on text the grammar matches: the source rules', an escape that writes no UTF-8, and
// a constraint's.
func TestParse_UnparsedHoldsTheGrammarFailuresAlone(t *testing.T) {
	t.Parallel()
	src := "schema \"s\"\n// \x00\ntype T {\n\tid String primary\n\ta Enum[\"\xff\", \"\\xff\", \"c\", \"d\"]\n\tn Integer[9, 2]\n\t@\n}\n"
	file, issues := parseString(src)
	assert.Equal(t, []string{"E_SYNTAX@2:4", "E_SYNTAX@5:10", "E_SYNTAX@5:14", "E_INVALID_CONSTRAINT@6:4", "E_SYNTAX@7:2"}, sites(issues))
	assert.Equal(t, issues[4:], file.Unparsed)
}

// The name is recorded whether the parser fails at its own declaration or resumes at it after an earlier
// failure.
func TestParse_AFailedDeclarationRecordsItsNameAndKeywords(t *testing.T) {
	t.Parallel()
	src := "schema \"s\"\ntype D = Integer[0 5]\nabstract part type B {\n}\ntype C extends {\n}\n"
	file, _ := parseString(src)
	var got []string
	for _, lost := range file.Lost {
		got = append(got, fmt.Sprintf("%s %t %s", lost.Name, lost.DataType, textAt(src, lost.Span)))
	}
	assert.Equal(t, []string{"D true type D", "B false abstract part type B", "C false type C"}, got)
}

// A property that kept only part of a bound beside a comment would hold a constraint nobody wrote.
func TestParse_AStrayBlockCommentLeavesItsConstraintWhole(t *testing.T) {
	t.Parallel()
	file, _ := parseString(inType("n Integer[- /* c */ 5, 10]\n\te Enum[\"a\", /* c */ \"b\"]"))
	props := file.Types[0].Properties
	assert.Equal(t, int64(-5), *props[1].Constraint.IntMin)
	assert.Equal(t, int64(10), *props[1].Constraint.IntMax)
	assert.Equal(t, []string{"a", "b"}, props[2].Constraint.EnumValues())
}

// A declaration's span starts at its first token and not at its doc comment, and its name's covers the name.
func TestParse_DocsAndSpansOfEachDeclaration(t *testing.T) {
	t.Parallel()
	src := `/* S. */
schema "s"
import "./lib" as lib
/* D. */
type D = Integer
/* T. */
// A line comment changes nothing.
abstract type T {
	/* A. */
	@@audit(owner, Owner, "x")
	/* P. */id String primary @index
	/* R. */
	--> R (one) lib.T {
		/* E. */
		w Integer
	}
	/* C. */
	*-> C (many) T
	/* I. */
	! "m" id != ""
}
`
	file := parseClean(t, src)
	_, typeText, _ := strings.Cut(src, "changes nothing.\n")
	typ := file.Types[0]
	prop, rel, comp, inv, ann := typ.Properties[0], typ.Relations[0], typ.Relations[1], typ.Invariants[0], typ.Annotations[0]
	assert.Equal(t, "S.", file.Doc)
	for _, tc := range []struct {
		doc, gotDoc, text, name string
		span, nameSpan          location.Span
	}{
		{"D.", file.DataTypes[0].Doc, "type D = Integer", "D", file.DataTypes[0].Span, file.DataTypes[0].NameSpan},
		{"T.", typ.Doc, strings.TrimSpace(typeText), "T", typ.Span, typ.NameSpan},
		{"A.", ann.Doc, `@@audit(owner, Owner, "x")`, "audit", ann.Span, ann.NameSpan},
		{"P.", prop.Doc, "id String primary @index", "id", prop.Span, prop.NameSpan},
		{"R.", rel.Doc, src[strings.Index(src, "-->"):strings.Index(src, "\n\t/* C.")], "R", rel.Span, rel.NameSpan},
		{"E.", rel.Properties[0].Doc, "w Integer", "w", rel.Properties[0].Span, rel.Properties[0].NameSpan},
		{"C.", comp.Doc, "*-> C (many) T", "C", comp.Span, comp.NameSpan},
		{"I.", inv.Doc, `! "m" id != ""`, `"m"`, inv.Span, inv.MessageSpan},
		{"", "", `import "./lib" as lib`, "lib", file.Imports[0].Span, file.Imports[0].AliasSpan},
		{"", "", "lib.T", "T", rel.Target.Span, rel.Target.NameSpan},
	} {
		assert.Equal(t, tc.doc, tc.gotDoc, tc.text)
		assert.Equal(t, tc.text, textAt(src, tc.span))
		assert.Equal(t, tc.name, textAt(src, tc.nameSpan))
	}
}

func TestParse_AnnotationArguments(t *testing.T) {
	t.Parallel()
	for written, want := range map[string]parse.Arg{
		"owner":             {Kind: parse.ArgIdentifier, Text: "owner"},
		"Owner":             {Kind: parse.ArgIdentifier, Text: "Owner"},
		`"fleet"`:           {Kind: parse.ArgString, Text: "fleet", Raw: `"fleet"`},
		"16":                {Kind: parse.ArgLiteral, Text: "16"},
		"1.5":               {Kind: parse.ArgLiteral, Text: "1.5"},
		"true":              {Kind: parse.ArgLiteral, Text: "true"},
		"\"a\xff\"":         {Kind: parse.ArgLiteral, Text: "\"a\xff\""},
		"\"a\x00\"":         {Kind: parse.ArgLiteral, Text: "\"a\x00\""},
		"\"a\xef\xbb\xbf\"": {Kind: parse.ArgLiteral, Text: "\"a\xef\xbb\xbf\""},
	} {
		src := inType("n Integer @a(" + written + ") @b")
		file, issues := parseString(src)
		anns := file.Types[0].Properties[1].Annotations
		// The source rules refuse the text, and the argument draws no issue of its own.
		if want.Kind == parse.ArgLiteral && written[0] == '"' {
			assert.Len(t, issues, 1, "%q", written)
		} else {
			assert.Empty(t, issues, written)
		}
		require.Len(t, anns, 2, "%q", written)
		assert.True(t, anns[0].HasParens, "%q", written)
		assert.False(t, anns[1].HasParens, "%q", written)
		require.Len(t, anns[0].Args, 1, "%q", written)
		assert.Equal(t, written, textAt(src, anns[0].Args[0].Span))
		want.Span = anns[0].Args[0].Span
		assert.Equal(t, want, anns[0].Args[0])
	}
}

// A trailing annotation binds to the property above it even across a line break, and records the line that
// property left. One that begins a line is detached, with the rest of its line, and a block comment is read as
// absent.
func TestParse_ADetachedAnnotationRecordsItsPropertysLine(t *testing.T) {
	t.Parallel()
	for members, want := range map[string][]int{
		"n Integer @a @b":                            {0, 0},
		"n Integer\n\t@a @b":                         {4, 4},
		"n Integer\n\t\t@a":                          {4},
		"n Integer\r\t@a":                            {4},
		"n Integer @a\n\t@b @c":                      {0, 4, 4},
		"n Enum[\n\t\t\"a\",\n\t\t\"b\",\n\t] @a @b": {0, 0},
		"n Integer /* c */ @a":                       {0},
		"n Integer\n\t/* c */ @a":                    {4},
		"n Integer /* c\n\t*/ @a":                    {0},
		"n Integer /* c */ /* d\n\t*/ @a":            {0},
		"n Integer @a /* c */ @b":                    {0, 0},
	} {
		file, _ := parseString(inType(members))
		var got []int
		for _, ann := range file.Types[0].Properties[1].Annotations {
			got = append(got, ann.DetachedFromLine)
		}
		assert.Equal(t, want, got, members)
	}
}

func TestParse_AnInvariantWithNoMessageValueIsKept(t *testing.T) {
	t.Parallel()
	for written, value := range map[string]string{
		`"a"`:       "a",
		`""`:        "",
		`"a\xff"`:   "",
		`"a\xZZ"`:   "",
		"'a\xff'":   "",
		"\"a\x00\"": "",
	} {
		src := inType("/* d */ ! " + written + " id  ==  99999999999999999999")
		file, _ := parseString(src)
		require.Len(t, file.Types[0].Invariants, 1, "%q", written)
		inv := file.Types[0].Invariants[0]
		assert.Equal(t, value, inv.Message, "%q", written)
		assert.Equal(t, value == "" && written != `""`, inv.MessageRefused, "%q", written)
		assert.Equal(t, written, inv.MessageRaw)
		assert.Equal(t, written, textAt(src, inv.MessageSpan))
		assert.Equal(t, "id  ==  99999999999999999999", textAt(src, inv.ExprSpan), "%q", written)
		assert.Equal(t, "id == 99999999999999999999", inv.Text, "%q", written)
		assert.Len(t, valuelessLiterals(t, file), 1, "%q", written)
		assert.Equal(t, "d", inv.Doc, "%q", written)
	}
}

func TestParse_AnImportWithNoPathValueKeepsItsAlias(t *testing.T) {
	t.Parallel()
	for _, written := range []string{"\"./a\xff\"", `"./a\xff"`, `"./a\xZZ"`} {
		file, _ := parseString("schema \"s\"\nimport " + written + " as a\nimport \"./b\" as b\n")
		require.Len(t, file.Imports, 2, "%q", written)
		first, second := file.Imports[0], file.Imports[1]
		assert.True(t, first.PathRefused, "%q", written)
		assert.Empty(t, first.Path, "%q", written)
		assert.Equal(t, written, first.PathRaw)
		assert.Equal(t, "a", first.Alias, "%q", written)
		assert.False(t, second.PathRefused, "%q", written)
		assert.Equal(t, "./b", second.Path, "%q", written)
	}
}

// spansIn returns every span that v holds in an exported field.
func spansIn(v reflect.Value) []location.Span {
	if v.Type() == reflect.TypeFor[location.Span]() {
		return []location.Span{v.Interface().(location.Span)}
	}
	var out []location.Span
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			return spansIn(v.Elem())
		}
	case reflect.Slice:
		for _, elem := range v.Seq2() {
			out = append(out, spansIn(elem)...)
		}
	case reflect.Struct:
		for field, value := range v.Fields() {
			if field.IsExported() {
				out = append(out, spansIn(value)...)
			}
		}
	}
	return out
}

// Every other position of the module comes from the source registry, and Parse has its own rune count.
func TestParse_EachSpanIsInTheSourceWhereTheRegistryPlacesIt(t *testing.T) {
	t.Parallel()
	const everyNode = "schema \"s\"\nimport \"a.yammm\" as al\ntype C = Pattern[\"^a$\"]\ntype T extends A, al.B {\n" +
		"\tid String primary @a(1, \"x\") @b\n\tx al.Thing\n\ty List<String>[1, 2]\n\te Enum[\"café\", \"thé\"] required\n" +
		"\tv Vector[3]\n\t--> R B { w Float[-1.5, 2] }\n\t*-> C D\n\t! \"m\" id =~ /é/\n\t@@t(y)\n}\n"
	var long strings.Builder
	for i := range 300 {
		fmt.Fprintf(&long, " /* é%d 🎉 */ p%d Integer[5, 1] q%d Enum[\"é\", \"\\xff\", \"ü%d\"]", i, i, i, i)
	}
	for _, src := range []string{
		everyNode,
		strings.ReplaceAll(everyNode, "\n", "\r\n"),
		strings.ReplaceAll(everyNode, "\n", "\r"),
		"\uFEFF" + everyNode,
		// Faults and members along one line, with characters of every width and bytes that are no character.
		inType("// é" + strings.Repeat("\x00a\uFEFF🎉\xffü\xe2\x82", 200)),
		inType("e Enum[\"é" + strings.Repeat("\x00a\uFEFF🎉\xffü", 200) + "\", \"b\"]"),
		inType("n Integer" + long.String()),
		inType("/* é \x00\n🎉 \xff ü \uFEFF\r\n \x00 */ n Integer"),
		// A construct that the input or a brace ends.
		"", "{", "}", "@@@", "))))", "schema", "type {", "schema \"s\"\ntype", "schema \"s\"\nimport", "schema \"s\"\nimport \"a\" as",
		"schema \"s\"\ntype T {", "schema \"s\"\ntype T {\n\t}\n\tx String\n}", "schema \"s\"\ntype T extends A, {\n\t--> R B\n}\n",
		inType("x"), inType("! \"m\""), inType("n Integer["), inType("v Vector["), inType("l List<"), inType("--> R"), inType("--> R B /"),
	} {
		file, issues := parseString(src)
		registry := source.NewRegistry()
		require.NoError(t, registry.Register(yammmtest.Must(location.NewSourceID("s.yammm")), []byte(src)))
		spans := spansIn(reflect.ValueOf(file))
		for _, iss := range issues {
			spans = append(spans, iss.Span())
		}
		for _, span := range spans {
			if span.IsZero() {
				continue
			}
			require.LessOrEqual(t, span.Start.Offset, span.End.Offset, "%q", src)
			require.LessOrEqual(t, span.End.Offset, len(src), "%q", src)
			require.Equal(t, registry.PositionAt(span.Source, span.Start.Offset), span.Start, "%q", src)
			require.Equal(t, registry.PositionAt(span.Source, span.End.Offset), span.End, "%q", src)
		}
	}
}

func TestParse_ASourceWithNoID(t *testing.T) {
	t.Parallel()
	file, issues := parse.Parse([]byte(inType("n Integer[9, 2]")), location.SourceID{})
	require.Len(t, issues, 1)
	assert.True(t, issues[0].Span().Source.IsZero())
	assert.Equal(t, location.Position{Line: 2, Column: 6, Offset: 16}, file.Types[0].NameSpan.Start)
}

// The formatter's correctness rests on it.
func TestLexAndParse_GivesTheTokensOfLexAndTheTreeOfParse(t *testing.T) {
	t.Parallel()
	sources := []string{"", "\x00\xff not yammm at all \x00", "\uFEFF" + inType("n Integer"), inType("n Integer["), inType("! \"m\" id ->")}
	for _, name := range trackedFiles(t) {
		if path.Ext(name) == ".yammm" {
			src, err := os.ReadFile(filepath.Join(moduleRoot, filepath.FromSlash(name)))
			require.NoError(t, err)
			sources = append(sources, string(src))
		}
	}
	for _, src := range sources {
		wantFile, wantIssues := parseString(src)
		file, tokens, issues := parse.LexAndParse(src, yammmtest.Must(location.NewSourceID("s.yammm")))
		require.Equal(t, parse.Lex(src), tokens, "%q", src)
		require.Equal(t, wantFile, file, "%q", src)
		require.Equal(t, wantIssues, issues, "%q", src)
	}
}

// The test means nothing without -race: the parsers are built once and shared.
func TestParse_ConcurrentCalls(t *testing.T) {
	t.Parallel()
	for _, src := range []string{
		"schema \"s\"\nimport \"./a\" as a\ntype D = Integer[1, 2]\ntype T extends a.B {\n\tid String primary\n\td D\n}\n",
		inType("k Enum[\"a\", \"b\"] @index\n\tp Pattern[\"^a$\"]\n\t--> R (many) T { w Integer[1, 2] }\n\t! \"m\" id -> F(1) |$x| { $x =~ /a/ }"),
		inType("broken @"),
		"not a schema at all",
	} {
		wantFile, wantIssues := parseString(src)
		yammmtest.RunConcurrent(8, 25, func() {
			file, issues := parseString(src)
			assert.Equal(t, wantFile, file)
			assert.Equal(t, wantIssues, issues)
		})
	}
}

func TestColumn(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		src          string
		offset, want int
	}{
		{"ab", 2, 2},
		{"a\tb", 2, 4},
		{"abcd\tb", 5, 8},
		{"x\n\t\ty", 4, 8},
		{"x\r  y", 4, 2},
		{"\uFEFF/*", 3, 1},
		{"日本/*", 6, 2},
	} {
		assert.Equal(t, tc.want, parse.Column(tc.src, tc.offset), "%q at %d", tc.src, tc.offset)
	}
}

// docTextBySentence applies the Comments rules of docs/SPEC.md one at a time, with no code of [DocText], to a
// content that starts at column col.
func docTextBySentence(content string, col int) string {
	// A line ends at a newline, U+000A or U+000D, a CR LF pair counting as one.
	var lines []string
	for rest := content; ; {
		i := strings.IndexAny(rest, "\r\n")
		if i < 0 {
			lines = append(lines, rest)
			break
		}
		lines = append(lines, rest[:i])
		if rest[i] == '\r' && i+1 < len(rest) && rest[i+1] == '\n' {
			i++
		}
		rest = rest[i+1:]
	}
	// A line's text leaves out the spaces and tabs that end it.
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " \t")
	}
	// The comment's trailing white space is removed.
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 {
		return ""
	}
	// Its leading white space is removed up to the first text, or up to the
	// start of that text's line when a newline comes before it.
	continuation := lines[1:]
	textAfterOpener := strings.TrimLeft(lines[0], " \t") != ""
	open := ""
	if textAfterOpener {
		open = lines[0][:len(lines[0])-len(strings.TrimLeft(lines[0], " \t"))]
		lines[0] = strings.TrimLeft(lines[0], " \t")
	} else {
		for lines[0] == "" {
			lines = lines[1:]
		}
		continuation = lines
	}
	// Each continuation line loses the leading spaces and tabs that every
	// continuation line holding text shares, compared byte by byte.
	shared, found := "", false
	for _, line := range continuation {
		if line == "" {
			continue
		}
		lead := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
		if !found {
			shared, found = lead, true
			continue
		}
		n := 0
		for n < len(shared) && n < len(lead) && shared[n] == lead[n] {
			n++
		}
		shared = shared[:n]
	}
	// When text follows "/*" on its line, a line loses them only up to the column where that text starts. A tab
	// moves to the next multiple of four columns, and any other character moves one column.
	if textAfterOpener {
		limit, n := columnBySentence(col, open), 0
		for n < len(shared) && columnBySentence(0, shared[:n+1]) <= limit {
			n++
		}
		shared = shared[:n]
	}
	for i, line := range continuation {
		continuation[i] = strings.TrimPrefix(line, shared)
	}
	// The documentation is the lines joined by U+000A.
	return strings.Join(lines, "\n")
}

// columnBySentence returns the column after s written from column from, as docs/SPEC.md counts it.
func columnBySentence(from int, s string) int {
	for _, r := range s {
		if r == '\t' {
			from = from/4*4 + 4
		} else {
			from++
		}
	}
	return from
}

// docText returns the text of a comment holding content, written after prefix on the first line of a source.
func docText(prefix, content string) string {
	src := prefix + "/*" + content + "*/"
	return parse.DocText(src, len(prefix)+len("/*"), len(src)-len("*/"))
}

func TestDocText(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ content, want string }{
		"one line":                            {"   Only.   ", "Only."},
		"LF":                                  {" First.\n   Second. ", "First.\nSecond."},
		"CR LF":                               {" First.\r\n   Second. ", "First.\nSecond."},
		"a lone CR":                           {" First.\r   Second. ", "First.\nSecond."},
		"two CRs are two line ends":           {" First.\r\r   Second.\r   Third. ", "First.\n\nSecond.\nThird."},
		"LF CR is two line ends":              {" First.\n\r   Second. ", "First.\n\nSecond."},
		"mixed line ends":                     {" A.\r\n  B.\r  C.\n  D. ", "A.\nB.\nC.\nD."},
		"spaces that end the first line":      {" First.  \n   Second. ", "First.\nSecond."},
		"a tab that ends a continuation line": {" First.\n   Second.\t\n   Third. ", "First.\nSecond.\nThird."},
		"blanks before a CR LF":               {" First. \t\r\n   Second. ", "First.\nSecond."},
		"a line of blanks shorter than the indentation":    {" First.\n  \n   Text. ", "First.\n\nText."},
		"a line of blanks longer than the indentation":     {" First.\n       \n   Text. ", "First.\n\nText."},
		"a line of one tab between a CR and an LF":         {"bb\t\r\t\n\n\ta ab", "bb\n\n\n\ta ab"},
		"a line past the text keeps the difference":        {" Steps:\n     - one\n     - two ", "Steps:\n  - one\n  - two"},
		"lines short of the text lose what they share":     {" First.\n Second.\n  Third. ", "First.\nSecond.\n Third."},
		"a tab past the text is kept":                      {" First.\n\tSecond. ", "First.\n\tSecond."},
		"a tab after the opener reaches the next tab stop": {"\tFirst.\n\tSecond. ", "First.\nSecond."},
		"a backslash that ends a line stays":               {" First.\\\n   Second. ", "First.\\\nSecond."},
		"a backslash before blanks ends the line's text":   {" First.\\  \n   Second. ", "First.\\\nSecond."},
		"blanks inside a line stay":                        {" A  B\t C.\n   D \t E. ", "A  B\t C.\nD \t E."},
		"a deeper line keeps the difference":               {"\r\n    Call it as:\r\n\r\n        t.Drive()  \r\n", "Call it as:\n\n    t.Drive()"},
		"a tab and spaces share nothing":                   {" First.\r\n\tTabbed.\r\n    Spaced. ", "First.\n\tTabbed.\n    Spaced."},
		"a no-break space is text":                         {" A.\u00a0\n   B.\u00a0 ", "A.\u00a0\nB.\u00a0"},
		"a form feed is text":                              {" A.\f\n  \fX. \n  \fY. ", "A.\f\n\fX.\n\fY."},
		"a vertical tab is text":                           {" A.\v\n   B. ", "A.\v\nB."},
		"white space alone":                                {" \t\r\n \r \n", ""},
		"empty":                                            {"", ""},
	} {
		assert.Equal(t, tc.want, docText("", tc.content), name)
		assert.Equal(t, tc.want, docTextBySentence(tc.content, len("/*")), name)
	}
}

// The text is the same under LF, CR LF and CR, and the same with no blank ending a line.
func TestDocText_DoesNotDependOnLineEndsOrOnBlanksThatEndALine(t *testing.T) {
	t.Parallel()
	const alphabet = "  \t\t\n\nab\\\f"
	rng := rand.New(rand.NewPCG(20261004, 1)) //nolint:gosec // a seeded generator makes the draws repeatable
	for range 20_000 {
		lf := randomText(rng, alphabet, 14)
		prefix := randomText(rng, " \tx", 7)
		want := docTextBySentence(lf, columnBySentence(0, prefix)+len("/*"))
		for _, content := range []string{
			lf,
			strings.ReplaceAll(lf, "\n", "\r\n"),
			strings.ReplaceAll(lf, "\n", "\r"),
			strings.ReplaceAll(lf, "\n", "\t\r\n"),
			withoutEndingBlanks(lf),
		} {
			require.Equal(t, want, docText(prefix, content), "%q after %q", content, prefix)
		}
	}
}

func randomText(rng *rand.Rand, alphabet string, below int) string {
	b := make([]byte, rng.IntN(below))
	for i := range b {
		b[i] = alphabet[rng.IntN(len(alphabet))]
	}
	return string(b)
}

// withoutEndingBlanks writes every line end of content as an LF and drops the spaces and tabs before each.
func withoutEndingBlanks(content string) string {
	lines := strings.Split(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(content), "\n")
	for i := range len(lines) - 1 {
		lines[i] = strings.TrimRight(lines[i], " \t")
	}
	return strings.Join(lines, "\n")
}

func TestLayoutDoc(t *testing.T) {
	t.Parallel()
	for content, want := range map[string]parse.DocLayout{
		"  One. \t":                       {Open: "  ", Lines: []string{"One."}, First: 1, Close: " \t"},
		" Title\n   a\n     b \n   c\n  ": {Open: " ", Lines: []string{"Title", "a", "  b", "c"}, First: 1, Indent: "   ", After: 1, Close: "  "},
		" \t\r\n\n\ta\n\t  b\n":           {Before: 2, Lines: []string{"a", "  b"}, Indent: "\t", After: 1},
		"\n    a\n  b ":                   {Before: 1, Lines: []string{"  a", "b"}, Indent: "  ", Close: " "},
		"a\n\tb\n  c":                     {Lines: []string{"a", "\tb", "  c"}, First: 1},
		" a\n   b\n     \n   c":           {Open: " ", Lines: []string{"a", "b", "", "c"}, First: 1, Indent: "   "},
		" a\n     b\n      c":             {Open: " ", Lines: []string{"a", "  b", "   c"}, First: 1, Indent: "   "},
		"  \n \t\r\n   ":                  {After: 2, Close: "   "},
		"   ":                             {Close: "   "},
		"":                                {},
	} {
		assert.Equal(t, want, parse.LayoutDoc(content, len("/*")), "%q", content)
	}
}

// written returns the content a layout divides, with every line end an LF and no blank before one.
func written(l parse.DocLayout) string {
	lines := slices.Clone(l.Lines)
	for i := l.First; i < len(lines); i++ {
		if lines[i] != "" {
			lines[i] = l.Indent + lines[i]
		}
	}
	return strings.Repeat("\n", l.Before) + l.Open + strings.Join(lines, "\n") + strings.Repeat("\n", l.After) + l.Close
}

func TestLayoutDoc_HoldsTheWholeContent(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(20261004, 2)) //nolint:gosec // a seeded generator makes the draws repeatable
	for range 20_000 {
		content := randomText(rng, "   \t\t\n\n\rab\\", 16)
		col := len("/*") + rng.IntN(9)
		l := parse.LayoutDoc(content, col)
		require.Equal(t, withoutEndingBlanks(content), written(l), "%q", content)
		text := strings.Join(l.Lines, "\n")
		require.Equal(t, docTextBySentence(content, col), text, "%q", content)
		require.Equal(t, text, docText(strings.Repeat(" ", col-len("/*")), content), "%q", content)
		// First is 0 exactly when a line end precedes the text, and Open is empty then.
		if l.Before > 0 {
			require.Zero(t, l.First, "%q", content)
			require.Empty(t, l.Open, "%q", content)
		} else if text != "" {
			require.Equal(t, 1, l.First, "%q", content)
		}
	}
}
