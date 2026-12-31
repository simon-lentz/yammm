package format_test

import (
	"bytes"
	"fmt"
	"io/fs"
	"maps"
	"math/rand/v2"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/format"
	"github.com/simon-lentz/yammm/internal/gittree"
	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

// The output of a canonical source equals it and is still another slice.
func TestSource_ReturnsAFreshSliceAndLeavesItsInput(t *testing.T) {
	t.Parallel()
	const canonical = typeHead + "\tname String\n}\n"
	for _, src := range []string{"schema \"s\"\ntype T {\n    name   String   \n}", canonical} {
		in := []byte(src)
		out, err := format.Source(in)
		require.NoError(t, err)
		require.Equal(t, canonical, string(out))
		for i := range out {
			out[i] = 'x'
		}
		assert.Equal(t, src, string(in))
	}
}

// The error carries the first failure of the grammar, past text that only a load refuses. Its position is in the
// text as given, and its offset counts a CRLF as one byte.
func TestSource_RefusesASourceThatDoesNotParse(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ name, src, want string }{
		{"an empty file", "", "1:1@0 parse failed: unexpected token \"<EOF>\" in the schema header"},
		{"no schema header", "type T {\n\tid String primary\n}\n", "1:1@0 parse failed: unexpected token \"type\" in the schema header"},
		{"an unclosed body", "schema \"s\"\ntype T {\n\tname String\n", "4:1@33 parse failed: unexpected end of input in a type body"},
		{"a stray bracket", "schema \"s\"\ntype T {\n\tname String]\n}\n", "3:13@32 parse failed: unexpected token \"]\" in a type body"},
		{"a word after the header, behind a byte order mark", "\uFEFFschema \"s\" x\n", "1:13@14 parse failed: unexpected token \"x\" in a declaration"},
		{"an unclosed body over CRLF lines", "schema \"s\"\r\ntype T {\r\n", "3:1@20 parse failed: unexpected end of input in a type body"},
		{"a fault after a NUL and before another fault", "schema \"s\"\n// a \x00 b\ntype T {\n\tid String primary primary\n}\ntype U {\n\tn Integer[0x10, 5]\n}\n", "5:1@56 parse failed: unexpected token \"}\" in a type body"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			out, err := format.Source([]byte(tt.src))
			assert.Nil(t, out)
			require.NotErrorIs(t, err, format.ErrNotPreserved)
			var refused *format.SyntaxError
			require.ErrorAs(t, err, &refused)
			assert.Equal(t, schema.E_SYNTAX, refused.Issue.Code())
			at := refused.Issue.Span().Start
			assert.Equal(t, tt.want, fmt.Sprintf("%d:%d@%d %s", at.Line, at.Column, at.Offset, err))
		})
	}
}

func TestSource_FormatsWhatOnlyALoadRefuses(t *testing.T) {
	t.Parallel()
	for name, member := range map[string]string{
		"inverted bounds":       "age Integer[10, 1]",
		"an unknown annotation": "age Integer @unknown",
		"an unknown type":       "age Unknown",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			src := typeHead + "\tid  String primary\n\t" + member + "\n}\n"
			_, err := schema.LoadString(t.Context(), src, "s.yammm")
			require.Error(t, err)
			got, err := format.Source([]byte(src))
			require.NoError(t, err)
			assert.Equal(t, src, string(got))
		})
	}
}

// Each row of the table is a source whose text may hold a byte that is not UTF-8, a NUL or a byte order mark past
// the start, and its output. A load still refuses such text after it is formatted.
func TestSource_WritesSourceTextAsItStands(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("testdata/source_text.tsv")
	require.NoError(t, err)
	require.NotEmpty(t, data)
	for row := range strings.Lines(string(data)) {
		cells := strings.Split(strings.TrimSuffix(row, "\n"), "\t")
		require.Len(t, cells, 4, row)
		t.Run(cells[0], func(t *testing.T) {
			t.Parallel()
			in, want := yammmtest.Must(strconv.Unquote(cells[1])), yammmtest.Must(strconv.Unquote(cells[3]))
			got, err := format.Source([]byte(in))
			if cells[2] == "refused" {
				var refused *format.SyntaxError
				require.ErrorAs(t, err, &refused)
				return
			}
			require.NoError(t, err)
			require.Equal(t, want, string(got))
			again, err := format.Source(got)
			require.NoError(t, err)
			assert.Equal(t, want, string(again), "the second pass")
			if !utf8.ValidString(want) || strings.ContainsAny(want, "\x00\uFEFF") {
				_, err = schema.LoadString(t.Context(), want, "s.yammm")
				assert.ErrorIs(t, err, schema.E_SYNTAX)
			}
		})
	}
}

// unformatted holds the reason of each schema outside this package that a test needs as it stands.
var unformatted = map[string]string{
	"editors/vscode/tests/snapshot/schema.yammm":     "an invariant has no space after its sign",
	"editors/vscode/tests/snapshot/variables.yammm":  "it does not parse",
	"internal/cli/fmtcmd/testdata/unformatted.yammm": "the command formats it",
	"internal/lsp/definition/testdata/parts.yammm":   "a wide rune stands before a name on its line",
	"internal/lsp/symbols/testdata/outline.yammm":    "a wide rune stands before a name on its line",
	"internal/lsp/testdata/unformatted.yammm":        "the language server formats it",
}

func TestSource_LeavesEachTrackedSchemaAsItIs(t *testing.T) {
	t.Parallel()
	const moduleRoot = "../.."
	files, err := gittree.Files(moduleRoot)
	require.NoError(t, err)
	formatted := 0
	var excepted []string
	for _, name := range files {
		if path.Ext(name) != ".yammm" || strings.HasPrefix(name, "internal/format/testdata/") {
			continue
		}
		src, err := os.ReadFile(filepath.Join(moduleRoot, filepath.FromSlash(name)))
		require.NoError(t, err)
		got, err := format.Source(src)
		canonical := bytes.Equal(src, got)
		if reason, ok := unformatted[name]; ok {
			excepted = append(excepted, name)
			assert.False(t, canonical, "%s is formatted, so it is no exception: %s", name, reason)
			continue
		}
		formatted++
		if assert.NoError(t, err, name) {
			assert.True(t, canonical, "%s is not formatted: run yammm fmt -w on it", name)
		}
	}
	assert.Greater(t, formatted, 200)
	assert.ElementsMatch(t, slices.Collect(maps.Keys(unformatted)), excepted, "an exception names no tracked schema")
}

// fixtures returns the paths under testdata that end in suffix.
func fixtures(t *testing.T, suffix string) []string {
	t.Helper()
	var paths []string
	require.NoError(t, filepath.WalkDir("testdata", func(path string, d fs.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(path, suffix) {
			paths = append(paths, filepath.ToSlash(path))
		}
		return err
	}))
	require.NotEmpty(t, paths)
	return paths
}

// A fixture under roundtrip has no golden, since [TestSource_KeepsWhatASchemaMeans] holds it.
func TestSource_WritesTheGoldenOfEachFixture(t *testing.T) {
	t.Parallel()
	for _, path := range fixtures(t, ".yammm") {
		if strings.HasPrefix(path, "testdata/roundtrip/") {
			continue
		}
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			src, err := os.ReadFile(path)
			require.NoError(t, err)
			got, err := format.Source(src)
			require.NoError(t, err)
			yammmtest.Golden(t, strings.TrimPrefix(path, "testdata/"), got)
			again, err := format.Source(got)
			require.NoError(t, err)
			assert.Equal(t, string(got), string(again), "the second pass")
		})
	}
	for _, golden := range fixtures(t, ".golden") {
		assert.FileExists(t, strings.TrimSuffix(golden, ".golden"))
	}
}

// Each fixture and its output load to one structural hash, which a golden does not show.
func TestSource_KeepsWhatASchemaMeans(t *testing.T) {
	t.Parallel()
	for _, path := range fixtures(t, ".yammm") {
		if !strings.HasPrefix(path, "testdata/roundtrip/") {
			continue
		}
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			src, err := os.ReadFile(path)
			require.NoError(t, err)
			before, err := schema.LoadString(t.Context(), string(src), "s.yammm")
			require.NoError(t, err)
			got, err := format.Source(src)
			require.NoError(t, err)
			after, err := schema.LoadString(t.Context(), string(got), "s.yammm")
			require.NoError(t, err)
			assert.Equal(t, schema.StructuralHash(before), schema.StructuralHash(after), "%s", got)
		})
	}
}

func TestSource_SpacesTokens(t *testing.T) {
	t.Parallel()
	checkLayouts(t, []layout{
		{"a List", typeHead + "\ttags List <String>\n}\n", typeHead + "\ttags List<String>\n}\n"},
		{"a List whose element has bounds", typeHead + "\ttags List <String[_, 6]>\n}\n", typeHead + "\ttags List<String[_, 6]>\n}\n"},
		{"a List with bounds", typeHead + "\ttags List <String> [1, 5]\n}\n", typeHead + "\ttags List<String>[1, 5]\n}\n"},
		{"a List of Lists", typeHead + "\tmatrix List <List <Integer>>\n}\n", typeHead + "\tmatrix List<List<Integer>>\n}\n"},
		{
			"annotations",
			typeHead + "\tstate String @ index\n\tv Vector[768] @ vector (cosine)\n\t@@ index (state,id)\n}\n",
			typeHead + "\tstate String      @index\n\tv     Vector[768] @vector(cosine)\n\t@@index(state, id)\n}\n",
		},
		{
			"a multiplicity stands one space after its name, and an annotation's arguments at it",
			typeHead + "\tstate String @index\n\t@@index (state)\n\t-->  WORKS_AT(one) C\n\t*->HAS (many)  C\n}\n",
			typeHead + "\tstate String @index\n\t@@index(state)\n\t--> WORKS_AT (one) C\n\t*-> HAS      (many) C\n}\n",
		},
		{"an expression against its invariant's message", typeHead + "\t! \"m\"a > 0\n}\n", typeHead + "\t! \"m\" a > 0\n}\n"},
		{"an invariant keeps its expression's spacing", typeHead + "\t!\"m\"   a  >  0\n}\n", typeHead + "\t! \"m\" a  >  0\n}\n"},
	})
}

// Two declarations on one line would move on a second pass, or leave a column unaligned.
func TestSource_BeginsEachDeclarationOnALine(t *testing.T) {
	t.Parallel()
	long := func(c string, n int) string { return "\"" + strings.Repeat(c, n) + "\"" }
	checkLayouts(t, []layout{
		{
			"a wrapped enum on the header's line",
			`schema "s" type A = Enum[` + long("a", 30) + `, ` + long("b", 39) + `, ` + long("c", 33) + "]\n",
			fileHead + "type A = Enum[\n\t" + long("a", 30) + ",\n\t" + long("b", 39) + ",\n\t" + long("c", 33) + ",\n]\n",
		},
		{
			"two aliases on the header's line",
			"schema \"s\" type A = Integer type Bb = String\n",
			fileHead + "type A  = Integer\ntype Bb = String\n",
		},
		{
			"an import and a type on the header's line",
			"schema \"s\" import \"./x\" as x type T {}\n",
			fileHead + "import \"./x\" as x\n\ntype T {\n}\n",
		},
		{
			"a documented type after an alias",
			fileHead + "type A = Integer /** doc */ abstract type T {}\n",
			fileHead + "type A = Integer\n/** doc */\nabstract type T {\n}\n",
		},
		{
			"a multi-line doc comment on the header's line",
			"schema \"s\" /* a\n b */ type A = Integer\n",
			fileHead + "/* a\n b */\ntype A = Integer\n",
		},
		{
			"a multi-line doc comment on the last import's line",
			fileHead + "import \"./x\" as x /* a\nb */ type A = Integer\n",
			fileHead + "import \"./x\" as x\n\n/* a\nb */\ntype A = Integer\n",
		},
		{
			"a doc comment and a line comment on an alias's line",
			fileHead + "type A = Integer /* d */ // n\ntype B = String\n",
			fileHead + "type A = Integer\n/* d */ // n\ntype B = String\n",
		},
		kept("a line comment after a declaration", fileHead+"type A = Integer // c\ntype B = String\n"),
		{
			"two properties on one line",
			typeHead + "\ta Integer bb String\n\tc Integer\n}\n",
			typeHead + "\ta  Integer\n\tbb String\n\tc  Integer\n}\n",
		},
		{
			"a property and a relation with an edge property",
			"schema\"0\"type A{a A-->A(one)A{a A b B}}",
			"schema \"0\"\n\ntype A {\n\ta A\n\t--> A (one) A {\n\t\ta A\n\t\tb B\n\t}\n}\n",
		},
		{
			"a type annotation after a property",
			typeHead + "\ta Integer @@index(a)\n}\n",
			typeHead + "\ta Integer\n\t@@index(a)\n}\n",
		},
		{
			"an invariant whose message has no value",
			typeHead + "\tk Enum[\"a\", \"b\"] ! \"\\xff\" x == [\n1,\n2]\n\tn Integer\n}\n",
			typeHead + "\tk Enum[\"a\", \"b\"]\n\t! \"\\xff\" x == [\n1,\n2]\n\tn Integer\n}\n",
		},
		{
			"an annotated property, a documented composition, a type annotation and an invariant",
			typeHead + "\ta Integer @index --> R (one) T /** d */ *-> P (many) T\n\t@@index(a) ! \"m\" a > 0 b String\n}\n",
			typeHead + "\ta Integer @index\n\t--> R (one) T  /** d */\n\t*-> P (many) T\n\t@@index(a)\n\t! \"m\" a > 0\n\tb String\n}\n",
		},
	})
}

func TestSource_IndentsTheLinesInsideABracket(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("a", 100)
	checkLayouts(t, []layout{
		{
			"a type annotation's arguments",
			typeHead + "\t@@fulltext(\ntitle, // first\n\t\t\tstate,\n\t\t)\n}\n",
			typeHead + "\t@@fulltext(\n\t\ttitle, // first\n\t\tstate,\n\t)\n}\n",
		},
		kept("a property annotation's argument", typeHead+"\tv Vector[3] @vector(\n\t\tcosine\n\t)\n}\n"),
		kept("a bound", typeHead+"\tn Integer[\n\t\t1, // low\n\t\t9\n\t] required\n}\n"),
		kept("a multiplicity", typeHead+"\t--> R (\n\t\tone\n\t) T\n}\n"),
		kept("an element type", typeHead+"\tx List<\n\t\tList<\n\t\t\tString\n\t\t>\n\t>\n}\n"),
		kept("two brackets opened on one line", typeHead+"\tx List<Enum[\n\t\t\"a\", // c\n\t\t\"b\"\n\t]>\n}\n"),
		kept("a bracket on an edge property", typeHead+"\t--> R (one) T {\n\t\tn Integer[\n\t\t\t1, 9\n\t\t]\n\t}\n}\n"),
		kept("a bracket on a data type", fileHead+"type A = Pattern[\n\t\"a\" // re\n]\n"),
		kept("a bracket opened on a closer's line", typeHead+"\tv Vector[\n\t\t3\n\t] @vector(\n\t\tcosine\n\t)\n}\n"),
		{
			"a bracket opened after an Enum that is joined",
			typeHead + "\tk Enum[\n\t\t\"a\", \"b\"] @x(\n\t\tcosine\n\t)\n}\n",
			typeHead + "\tk Enum[\"a\", \"b\"] @x(\n\t\tcosine\n\t)\n}\n",
		},
		{
			"a bracket opened after an Enum that is wrapped",
			typeHead + "\tk Enum[\n\t\t\"" + long + "\", \"b\"] @x(\n\t\tcosine\n\t)\n}\n",
			typeHead + "\tk Enum[\n\t\t\"" + long + "\",\n\t\t\"b\",\n\t] @x(\n\t\tcosine\n\t)\n}\n",
		},
	})
}

func TestSource_AlignsPastBlanksThatEndTheFile(t *testing.T) {
	t.Parallel()
	checkLayouts(t, []layout{{
		"blanks after the last declaration",
		fileHead + "type A = Integer // c\ntype Bb = String \t\n",
		fileHead + "type A  = Integer // c\ntype Bb = String\n",
	}})
}

func TestSource_RewritesTheWhiteSpaceADocumentationLeavesOut(t *testing.T) {
	t.Parallel()
	above := func(comment string) string { return fileHead + comment + "\ntype T {\n}\n" }
	inside := func(comment string) string { return typeHead + comment + "\n\tid String primary\n}\n" }
	checkLayouts(t, []layout{
		kept("one line", above("/* One.   */")),
		{"blanks that end a line", above("/* First.  \n   Second.\t\n*/"), above("/* First.\n   Second.\n*/")},
		{"shared spaces become tabs", above("/*\n        Eight.\n          Ten.\n*/"), above("/*\n\t\tEight.\n\t\t  Ten.\n*/")},
		kept("lines that share no indentation keep their own", above("/* A.\n\tB.\n    C. */")),
		{"a line of blanks is empty", above("/* A.\n   \n   B. */"), above("/* A.\n\n   B. */")},
		{"a closer on its own line", above("/* A.\n   B.\n    */"), above("/* A.\n   B.\n\t*/")},
		{"a line past the text keeps the difference", above("/* A.\n    B.\n    */"), above("/* A.\n    B.\n\t*/")},
		{"a shared tab past the text", above("/* A:\n\t- b\n\t- c */"), above("/* A:\n   \t- b\n   \t- c */")},
		{"lines around the text", above("/*  \n\n    A.\n\n  */"), above("/*\n\n\tA.\n\n  */")},
		{"white space alone", above("/* \t\n  */"), above("/*\n  */")},
		kept("an empty comment", above("/**/")),
		{"a list past the text follows it left", inside("        /* Steps:\n             - one\n             - two */"), inside("\t/* Steps:\n\t     - one\n\t     - two */")},
		{"a list past the text follows it right", inside("/* Steps:\n     - one */"), inside("\t/* Steps:\n\t     - one */")},
		{"lines level with the text stay when it moves right", inside("/* A.\n   B. */"), inside("\t/* A.\n   B. */")},
		{"lines level with the text follow it left", inside("        /* A.\n           B. */"), inside("\t/* A.\n\t   B. */")},
		{"lines short of the text stay", inside("                /* A.\n\tB. */"), inside("\t/* A.\n\tB. */")},
		{"a tab after the opener", above("\t/*\tA.\n\t\t- b */"), above("/*\tA.\n\t- b */")},
	})
}

// The comments are drawn, and stand above the schema and the type, before a member and after one.
func TestSource_KeepsTheDocumentationOfEveryDocComment(t *testing.T) {
	t.Parallel()
	// The sources are formatted on one goroutine, and the detector multiplies each lex.
	raceskip.Skip(t)
	const alphabet = "   \t\t\n\n\rab\\"
	indents := []string{"\t", "  ", "        ", " \t", "\t ", "      "}
	rng := rand.New(rand.NewPCG(20261128, 1)) //nolint:gosec // a seeded generator makes the draws repeatable
	for range 5_000 {
		b := make([]byte, rng.IntN(18))
		for i := range b {
			b[i] = alphabet[rng.IntN(len(alphabet))]
		}
		c := "/*" + string(b) + "*/"
		in, pad := indents[rng.IntN(len(indents))], strings.Repeat(" ", 1+rng.IntN(6))
		src := c + "\nschema \"s\"\n\n" + c + "\ntype T {\n" + in + c + "\n" + in + "id String primary" + pad + c + "\n" + in + "name String\n}\n"
		out, err := format.Source([]byte(src))
		require.NoError(t, err, "%q", src)
		require.Equal(t, docsOf(t, src), docsOf(t, string(out)), "%q", src)
		again, err := format.Source(out)
		require.NoError(t, err, "%q", src)
		require.Equal(t, string(out), string(again), "%q", src)
	}
}

// docsOf returns the documentation of src's schema, of its one type and of each property.
func docsOf(t *testing.T, src string) []string {
	t.Helper()
	file, _, _ := parse.LexAndParse(src, location.SourceID{})
	require.Empty(t, file.Unparsed, "%q", src)
	require.Len(t, file.Types, 1, "%q", src)
	docs := []string{file.Doc, file.Types[0].Doc}
	for _, p := range file.Types[0].Properties {
		docs = append(docs, p.Doc)
	}
	return docs
}
