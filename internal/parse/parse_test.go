package parse

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/expr"
	"github.com/simon-lentz/yammm/internal/source"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
)

// Parse and Lex panic when the grammar or the rule table does not compile.
func TestParsersBuild(t *testing.T) {
	lexerOnce.Do(buildParsers)
	if sharedErr != nil {
		t.Fatalf("build parsers: %v", sharedErr)
	}
	if shared == nil {
		t.Fatal("parsers are nil with no error")
	}
}

const smokeSource = `schema "demo"

import "other.yammm" as other

/* A reusable code. */
type Code = String[1, 8]

/* A vehicle. */
abstract type Vehicle {
	/* Its identity. */
	id String primary
	wheels Integer[1, 18] @index
	kind Enum["car", "truck"]
	ratio Float[-1.5, 2.5]
	made Timestamp
	tag Code
	badge other.Badge
	slug Pattern["^[a-z]+$"]
	vec Vector[128]
	tags List<String>[0, 4]
	when Date
	uid UUID
	ok Boolean
	@@audit(owner, "fleet")
	! "wheels must be positive" wheels > 0
}
`

func TestParse_Smoke(t *testing.T) {
	file, issues := Parse([]byte(smokeSource), yammmtest.Must(location.NewSourceID("demo.yammm")))
	if len(issues) != 0 {
		for _, iss := range issues {
			t.Errorf("unexpected %s at %s: %s", iss.Code(), iss.Span(), iss.Message())
		}
	}
	if file.Name != "demo" {
		t.Errorf("Name = %q, want %q", file.Name, "demo")
	}
	if file.SchemaNameFailed {
		t.Error("SchemaNameFailed = true, want false")
	}
	if file.Doc != "" {
		t.Errorf("Doc = %q, want empty", file.Doc)
	}
	if len(file.Imports) != 1 {
		t.Fatalf("Imports = %d, want 1", len(file.Imports))
	}
	imp := file.Imports[0]
	if imp.Path != "other.yammm" || imp.Alias != "other" || !imp.HasAlias {
		t.Errorf("import = %+v, want path other.yammm alias other", imp)
	}
	if len(file.DataTypes) != 1 {
		t.Fatalf("DataTypes = %d, want 1", len(file.DataTypes))
	}
	if got := file.DataTypes[0]; got.Name != "Code" || got.Doc != "A reusable code." {
		t.Errorf("datatype = %+v, want Code with doc", got)
	}
	if len(file.Types) != 1 {
		t.Fatalf("Types = %d, want 1", len(file.Types))
	}
	assertVehicle(t, file.Types[0])
}

func assertVehicle(t *testing.T, ty *TypeDecl) {
	t.Helper()
	if ty.Name != "Vehicle" || !ty.IsAbstract || ty.IsPart {
		t.Errorf("type = %q abstract=%v part=%v", ty.Name, ty.IsAbstract, ty.IsPart)
	}
	if ty.Doc != "A vehicle." {
		t.Errorf("type doc = %q", ty.Doc)
	}
	if len(ty.Properties) != 13 {
		t.Fatalf("Properties = %d, want 13", len(ty.Properties))
	}
	if len(ty.Annotations) != 1 || len(ty.Invariants) != 1 {
		t.Fatalf("Annotations = %d, Invariants = %d, want 1 and 1",
			len(ty.Annotations), len(ty.Invariants))
	}

	id := ty.Properties[0]
	if id.Name != "id" || !id.IsPrimaryKey || id.Doc != "Its identity." {
		t.Errorf("id = %+v", id)
	}
	if id.Constraint.Kind != ConstraintString {
		t.Errorf("id kind = %v, want String", id.Constraint.Kind)
	}

	wheels := ty.Properties[1]
	if got := wheels.Constraint; got.IntMin == nil || *got.IntMin != 1 || got.IntMax == nil || *got.IntMax != 18 {
		t.Errorf("wheels bounds = %+v, want 1..18", got)
	}
	if len(wheels.Annotations) != 1 || wheels.Annotations[0].Name != "index" {
		t.Errorf("wheels annotations = %+v", wheels.Annotations)
	}

	if got := ty.Properties[2].Constraint.EnumValues(); len(got) != 2 || got[0] != "car" || got[1] != "truck" {
		t.Errorf("kind enum = %v, want [car truck]", got)
	}
	if got := ty.Properties[3].Constraint; got.FloatMin == nil || *got.FloatMin != -1.5 {
		t.Errorf("ratio min = %+v, want -1.5", got.FloatMin)
	}
	if got := ty.Properties[4].Constraint; got.Kind != ConstraintTimestamp {
		t.Errorf("made = %+v, want a Timestamp", got)
	}
	if got := ty.Properties[5].Constraint; got.Kind != ConstraintAlias || got.Alias.Name != "Code" {
		t.Errorf("tag = %+v, want alias Code", got)
	}
	if got := ty.Properties[6].Constraint; got.Alias == nil || got.Alias.Qualifier != "other" {
		t.Errorf("badge = %+v, want qualified alias", got)
	}
	if got := ty.Properties[7].Constraint.PatternRegexp(); got == nil {
		t.Errorf("slug pattern = %v, want one", got)
	}
	if got := ty.Properties[8].Constraint; got.VectorDims == nil || *got.VectorDims != 128 {
		t.Errorf("vec dims = %+v, want 128", got.VectorDims)
	}
	if got := ty.Properties[9].Constraint; got.Elem == nil || got.Elem.Kind != ConstraintString {
		t.Errorf("tags elem = %+v, want String", got.Elem)
	}

	ann := ty.Annotations[0]
	if ann.Name != "audit" || len(ann.Args) != 2 {
		t.Fatalf("type annotation = %+v", ann)
	}
	if ann.Args[0].Kind != ArgIdentifier || ann.Args[0].Text != "owner" {
		t.Errorf("arg 0 = %+v, want identifier owner", ann.Args[0])
	}
	if ann.Args[1].Kind != ArgString || ann.Args[1].Text != "fleet" || ann.Args[1].Raw != `"fleet"` {
		t.Errorf("arg 1 = %+v, want string fleet", ann.Args[1])
	}

	inv := ty.Invariants[0]
	if inv.Message != "wheels must be positive" || inv.Expr == nil {
		t.Errorf("invariant = %+v", inv)
	}
}

// ArgIdentifier is the zero Kind, so a branch that stops recording its text still reads as an identifier, and
// only the text assertion catches it.
func TestParse_AnnotationArgumentsKeepBothIdentifierSpellings(t *testing.T) {
	src := "schema \"s\"\ntype T {\n\tid String primary @audit(Owner, owner)\n}\n"
	file, issues := Parse([]byte(src), yammmtest.Must(location.NewSourceID("s.yammm")))
	if len(issues) != 0 {
		t.Fatalf("unexpected issues: %v", issues)
	}
	args := file.Types[0].Properties[0].Annotations[0].Args
	if len(args) != 2 {
		t.Fatalf("got %d arguments, want 2", len(args))
	}
	for i, want := range []string{"Owner", "owner"} {
		if args[i].Kind != ArgIdentifier || args[i].Text != want {
			t.Errorf("arg %d = %+v, want identifier %q", i, args[i], want)
		}
		if got := src[args[i].Span.Start.Offset:args[i].Span.End.Offset]; got != want {
			t.Errorf("arg %d span covers %q, want %q", i, got, want)
		}
	}
}

// The invariant is dropped, so reporting its expression's literals would ask the author to fix a construct
// that is thrown away.
func TestParse_DiscardedInvariantReportsOnlyItsMessage(t *testing.T) {
	src := "schema \"s\"\ntype T {\n\tid String primary\n\t! \"m\\x\" id == 99999999999999999999999999\n}\n"
	file, issues := Parse([]byte(src), yammmtest.Must(location.NewSourceID("s.yammm")))
	if len(issues) != 1 {
		t.Fatalf("got %d diagnostics, want 1: %v", len(issues), issues)
	}
	if !strings.Contains(issues[0].Message(), "invalid invariant message") {
		t.Errorf("diagnostic = %q, want the message failure", issues[0].Message())
	}
	if got := len(file.Types[0].Invariants); got != 0 {
		t.Errorf("kept %d invariants, want 0", got)
	}
}

// One trailing comma is legal, so f(x,) parses and f(x,,) does not.
func TestParse_CallArgumentsMatchTheGrammarsCommaRule(t *testing.T) {
	for _, tc := range []struct {
		call   string
		reject bool
	}{
		{`f(x,,)`, true},
		{`f(,,)`, true},
		{`f(x,)`, false},
		{`f(,)`, false},
		{`f()`, false},
	} {
		src := "schema \"s\"\ntype T {\n\tid String primary\n\t! \"m\" id -> " + tc.call + "\n}\n"
		_, issues := Parse([]byte(src), yammmtest.Must(location.NewSourceID("s.yammm")))
		if got := len(issues) > 0; got != tc.reject {
			t.Errorf("%s: rejected=%v, want %v (%v)", tc.call, got, tc.reject, issues)
		}
	}
}

// "lower(,)" is the third spelling that reaches an empty argument list.
func TestParse_BareCommaCallHasNonNilArguments(t *testing.T) {
	src := "schema \"s\"\ntype T {\n\tid String primary\n\t! \"m\" id -> lower(,)\n}\n"
	file, issues := Parse([]byte(src), yammmtest.Must(location.NewSourceID("s.yammm")))
	if len(issues) != 0 {
		t.Fatalf("got %v, want a clean parse", issues)
	}
	lists := argsLiterals(file.Types[0].Invariants[0].Expr)
	if len(lists) != 1 {
		t.Fatalf("found %d argument lists, want 1", len(lists))
	}
	if lists[0] == nil {
		t.Error("the bare-comma call carries a nil argument slice, want an empty one")
	}
}

// sexprString renders an SExpr as its operator and children in parentheses, a literal as its Go value, and a
// call's lists as args and params in brackets.
func sexprString(e expr.Expression) string {
	switch v := e.(type) {
	case nil:
		return "<absent>"
	case expr.SExpr:
		parts := []string{v.Op()}
		for _, c := range v.Children() {
			parts = append(parts, sexprString(c))
		}
		return "(" + strings.Join(parts, " ") + ")"
	case *expr.Literal:
		switch val := v.Val.(type) {
		case []expr.Expression:
			parts := make([]string, len(val))
			for i, c := range val {
				parts[i] = sexprString(c)
			}
			return "args[" + strings.Join(parts, " ") + "]"
		case []string:
			return "params" + fmt.Sprint(val)
		default:
			return fmt.Sprintf("%#v", val)
		}
	}
	return fmt.Sprintf("<%T>", e)
}

func TestParse_PostfixOperatorsChainLeftToRight(t *testing.T) {
	cases := []struct{ src, want string }{
		{"$self.tags[0]", `(@ (. ($ "self") "tags") 0)`},
		{"$self.name -> Len", `(Len (. ($ "self") "name") args[] params[] <absent>)`},
		{"$i.sku -> Len > 0", `(> (Len (. ($ "i") "sku") args[] params[] <absent>) 0)`},
		{"LINES[0].qty", `(. (@ (p "LINES") 0) "qty")`},
		{"a.b.c", `(. (. (p "a") "b") "c")`},
		{"xs -> First.name", `(. (First (p "xs") args[] params[] <absent>) "name")`},
		{"-x[0]", `(@ (-x (p "x")) 0)`},
		{"!x[0]", `(! (@ (p "x") 0))`},
		{"!xs -> Len", `(! (Len (p "xs") args[] params[] <absent>))`},
	}
	for _, tc := range cases {
		src := "schema \"s\"\ntype T {\n\tid String primary\n\t! \"m\" " + tc.src + "\n}\n"
		file, issues := Parse([]byte(src), yammmtest.Must(location.NewSourceID("s.yammm")))
		if len(issues) != 0 {
			t.Errorf("%s: unexpected issues %v", tc.src, issues)
			continue
		}
		if got := sexprString(file.Types[0].Invariants[0].Expr); got != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", tc.src, got, tc.want)
		}
	}
}

// The grammar takes any STRING there. A name that is no identifier is refused at its span and no usable name
// is produced, while a reserved word and a run of underscores are identifiers.
func TestParse_ASchemaNameIsAnIdentifier(t *testing.T) {
	for _, name := range []string{"", " ", "\\t", "my-schema", "a.b", "3d", "my schema", "caf\u00e9", "_x"} {
		src := "schema \"" + name + "\"\ntype T {\n\tid String primary\n}\n"
		file, issues := Parse([]byte(src), yammmtest.Must(location.NewSourceID("s.yammm")))
		if len(issues) != 1 || issues[0].Code() != diag.E_INVALID_NAME {
			t.Errorf("%q: got %v, want one E_INVALID_NAME", name, issues)
			continue
		}
		if got := src[issues[0].Span().Start.Offset:issues[0].Span().End.Offset]; got != `"`+name+`"` {
			t.Errorf("%q: diagnostic span covers %q, want the name literal", name, got)
		}
		if !file.SchemaNameFailed || file.Name != "" {
			t.Errorf("%q: SchemaNameFailed = %v, Name = %q; want no usable name", name, file.SchemaNameFailed, file.Name)
		}
		if want := "schema name " + diag.QuoteValue(strings.ReplaceAll(name, `\t`, "\t")) + " is not an identifier"; !strings.HasPrefix(issues[0].Message(), want) {
			t.Errorf("%q: message %q, want it to start %q", name, issues[0].Message(), want)
		}
	}
	for _, name := range []string{"a", "Geo", "geo_regions", "a__b", "type", "v2"} {
		src := "schema \"" + name + "\"\ntype T {\n\tid String primary\n}\n"
		if file, issues := Parse([]byte(src), yammmtest.Must(location.NewSourceID("s.yammm"))); len(issues) != 0 || file.Name != name {
			t.Errorf("%q: name %q, issues %v; want the name and none", name, file.Name, issues)
		}
	}
}

func TestParse_MemberPositionHoldsOneName(t *testing.T) {
	for _, src := range []string{"$self.", "$self.(name)", "$self.5", "$self.\"x\""} {
		full := "schema \"s\"\ntype T {\n\tid String primary\n\t! \"m\" " + src + " == nil\n}\n"
		_, issues := Parse([]byte(full), yammmtest.Must(location.NewSourceID("s.yammm")))
		if len(issues) == 0 {
			t.Errorf("%s: parsed clean, want a syntax error at the member position", src)
		}
	}
}

// A property may be named type and a relation IN, so their field names must be writable after '.'.
func TestParse_MemberPositionTakesAnyWord(t *testing.T) {
	for _, name := range []string{
		"type", "schema", "datatype", "required", "primary", "extends",
		"includes", "abstract", "one", "many", "import", "as", "part", "in",
		"nil", "true", "false", "Integer", "String", "ITEM", "worksAt",
	} {
		full := "schema \"s\"\ntype T {\n\tid String primary\n\t! \"m\" $self." + name + " == nil\n}\n"
		file, issues := Parse([]byte(full), yammmtest.Must(location.NewSourceID("s.yammm")))
		if len(issues) != 0 {
			t.Errorf("$self.%s: %v, want a member access", name, issues)
			continue
		}
		want := `(== (. ($ "self") "` + name + `") <nil>)`
		if got := sexprString(file.Types[0].Invariants[0].Expr); got != want {
			t.Errorf("$self.%s parsed as %s, want %s", name, got, want)
		}
	}
}

func TestParse_SpansAreByteExact(t *testing.T) {
	src := "schema \"s\"\ntype T {\n\tid String primary\n}\n"
	file, issues := Parse([]byte(src), yammmtest.Must(location.NewSourceID("s.yammm")))
	if len(issues) != 0 {
		t.Fatalf("unexpected issues: %v", issues)
	}
	ty := file.Types[0]
	if got := src[ty.NameSpan.Start.Offset:ty.NameSpan.End.Offset]; got != "T" {
		t.Errorf("type name span covers %q, want %q", got, "T")
	}
	prop := ty.Properties[0]
	if got := src[prop.Span.Start.Offset:prop.Span.End.Offset]; got != "id String primary" {
		t.Errorf("property span covers %q", got)
	}
	if prop.NameSpan.Start.Line != 3 || prop.NameSpan.Start.Column != 2 {
		t.Errorf("property name at line %d col %d, want 3:2",
			prop.NameSpan.Start.Line, prop.NameSpan.Start.Column)
	}
}

func TestParse_NeverReturnsNilFile(t *testing.T) {
	for _, src := range []string{"", "@@@", "schema", "type {"} {
		file, issues := Parse([]byte(src), location.SourceID{})
		if file == nil {
			t.Fatalf("Parse(%q) returned a nil file", src)
		}
		if len(issues) == 0 {
			t.Errorf("Parse(%q) reported no issues", src)
		}
	}
}

func TestParse_ZeroSourceIDIsSupported(t *testing.T) {
	file, issues := Parse([]byte(smokeSource), location.SourceID{})
	if len(issues) != 0 {
		t.Fatalf("unexpected issues: %v", issues)
	}
	span := file.Types[0].NameSpan
	if !span.Source.IsZero() {
		t.Errorf("span source = %v, want zero", span.Source)
	}
	if span.Start.Offset < 0 || span.Start.Line == 0 {
		t.Errorf("span lost its offsets: %+v", span)
	}
}

// participle renders its expected-set as the EBNF of this package's node structs, which names nothing in the
// language.
func TestParse_DiagnosticsNameNoGrammarTypes(t *testing.T) {
	sources := []string{
		"type A {\n\tid String primary\n}\n",
		"schema \"s\"\nimport\n",
		"schema \"s\"\ntype X = \n",
		"schema \"s\"\ntype T {\n\t(\n}\n",
		"schema \"s\"\ntype T {\n\ta Pattern[]\n}\n",
		"schema \"s\"\ntype T {\n\ts String[-1, 2]\n}\n",
		"schema \"s\"\ntype T {\n\t--> REL 123\n}\n",
		"schema \"s\"\nimport \"a.yammm\" as one\n",
		"schema \"s\"\ntype T {\n\tn Integer[99999999999999999999, 5]\n}\n",
		// The Pratt parser's failures reach syntaxErr's participle.Error branch, which passes a message
		// through untouched.
		"schema \"s\"\ntype T {\n\tid String primary\n\t! \"m\" +\n}\n",
		"schema \"s\"\ntype T {\n\tid String primary\n\t! \"m\" id ->\n}\n",
		"schema \"s\"\ntype T {\n\tid String primary\n\t! \"m\" 1 +* 2\n}\n",
		"schema \"s\"\ntype T {\n\tf Float[1e999, 2]\n}\n",
		"schema \"s\"\ntype T {\n\ts String[99999999999999999999, 2]\n}\n",
		"schema \"s\"\ntype T {\n\tv Vector(99999999999999999999)\n}\n",
	}
	banned := map[string]string{}
	for _, name := range grammarTypeNames() {
		banned[strings.ToLower(name)] = name
	}
	if len(banned) == 0 {
		t.Fatal("no grammar type names found — the extractor is broken, not the parser")
	}
	for _, src := range sources {
		_, issues := Parse([]byte(src), location.SourceID{})
		if len(issues) == 0 {
			t.Errorf("%q reported nothing, so it guards nothing", src)
		}
		for _, iss := range issues {
			for _, word := range identifierWords(iss.Message()) {
				if name, ok := banned[word]; ok {
					t.Errorf("%q: diagnostic names the Go type %s: %s", src, name, iss.Message())
				}
			}
		}
	}
}

// A declaration that stopped forwarding would turn String[1, 8] into an unbounded Integer and report no
// inverted bounds.
func TestParse_DataTypeConstraintIsForwarded(t *testing.T) {
	src := "schema \"s\"\ntype Code = String[1, 8]\ntype Bad = Integer[9, 2]\n"

	file, issues := Parse([]byte(src), yammmtest.Must(location.NewSourceID("s.yammm")))

	if len(file.DataTypes) != 2 {
		t.Fatalf("DataTypes = %d, want 2", len(file.DataTypes))
	}
	code := file.DataTypes[0].Constraint
	if code == nil || code.Kind != ConstraintString {
		t.Fatalf("Code constraint = %+v, want a String", code)
	}
	if code.LenMin == nil || *code.LenMin != 1 || code.LenMax == nil || *code.LenMax != 8 {
		t.Errorf("Code bounds = %+v/%+v, want 1..8", code.LenMin, code.LenMax)
	}
	if len(issues) != 1 || issues[0].Code() != diag.E_INVALID_CONSTRAINT {
		t.Fatalf("got %v, want one E_INVALID_CONSTRAINT for Bad", issues)
	}
}

// A consumer that tells @name from @name(args) reads a wrong flag as bare.
func TestParse_AnnotationWithArgumentsRecordsItsParens(t *testing.T) {
	src := "schema \"s\"\ntype T {\n\tid String primary @a(1)\n}\n"
	file, issues := Parse([]byte(src), yammmtest.Must(location.NewSourceID("s.yammm")))
	if len(issues) != 0 {
		t.Fatalf("unexpected issues: %v", issues)
	}
	if len(file.Types) != 1 {
		t.Fatalf("got %d types, want 1", len(file.Types))
	}
	if got := len(file.Types[0].Properties); got != 1 {
		t.Fatalf("got %d properties, want 1", got)
	}
	anns := file.Types[0].Properties[0].Annotations
	if len(anns) != 1 {
		t.Fatalf("Annotations = %d, want 1", len(anns))
	}
	if !anns[0].HasParens {
		t.Error("HasParens = false for @a(1), want true")
	}
	if len(anns[0].Args) != 1 {
		t.Errorf("Args = %d, want 1", len(anns[0].Args))
	}
}

// A widened span would make an LSP rename replace the whole import statement.
func TestParse_ImportAliasSpanCoversTheAlias(t *testing.T) {
	src := "schema \"s\"\nimport \"x.yammm\" as alpha\n"
	file, issues := Parse([]byte(src), yammmtest.Must(location.NewSourceID("s.yammm")))
	if len(issues) != 0 {
		t.Fatalf("unexpected issues: %v", issues)
	}
	if len(file.Imports) != 1 {
		t.Fatalf("Imports = %d, want 1", len(file.Imports))
	}
	sp := file.Imports[0].AliasSpan
	if got := src[sp.Start.Offset:sp.End.Offset]; got != "alpha" {
		t.Errorf("AliasSpan covers %q, want %q", got, "alpha")
	}
}

// A trailing annotation binds to the property above it even across a line break, and the tree records which
// property it left.
func TestParse_DetachedAnnotationRecordsItsPropertyLine(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want int
	}{
		{
			"on its own line",
			"schema \"s\"\ntype T {\n\tid String primary\n\t@index\n}\n",
			3,
		},
		{
			"on the property's line",
			"schema \"s\"\ntype T {\n\tid String primary @index\n}\n",
			0,
		},
		{
			"after a property that spans lines",
			"schema \"s\"\ntype T {\n\tid Enum[\n\t\t\"a\",\n\t\t\"b\",\n\t] primary @index\n}\n",
			0,
		},
		{
			"on its own line, indented deeper",
			"schema \"s\"\ntype T {\n\tid Enum[\"a\", \"b\"] primary\n\t\t@index\n}\n",
			3,
		},
		{
			// A bare CR is a line break to internal/source and to the LSP, but not to the lexer.
			"on its own line, bare CR",
			"schema \"s\"\rtype T {\r\tid String primary\r\t@index\r}\r",
			3,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			file, issues := Parse([]byte(tc.src), yammmtest.Must(location.NewSourceID("s.yammm")))
			if len(issues) != 0 {
				t.Fatalf("unexpected issues: %v", issues)
			}
			anns := file.Types[0].Properties[0].Annotations
			if len(anns) != 1 {
				t.Fatalf("Annotations = %d, want 1", len(anns))
			}
			if got := anns[0].DetachedFromLine; got != tc.want {
				t.Errorf("DetachedFromLine = %d, want %d", got, tc.want)
			}
		})
	}
}

// The second annotation does not follow the property's last token, though another annotation precedes it.
func TestParse_DetachedAnnotationDetachesTheRestOfItsLine(t *testing.T) {
	for _, tc := range []struct {
		name string
		src  string
		want []int
	}{
		{"two on a detached line", "schema \"s\"\ntype T {\n\tid String primary\n\t@index @fulltext\n}\n", []int{3, 3}},
		{"one trailing, two on the next line", "schema \"s\"\ntype T {\n\tid String primary @index\n\t@fulltext @writeOnce\n}\n", []int{0, 3, 3}},
		{"two trailing a property that spans lines", "schema \"s\"\ntype T {\n\tid Enum[\n\t\t\"a\",\n\t\t\"b\",\n\t] primary @index @fulltext\n}\n", []int{0, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file, issues := Parse([]byte(tc.src), yammmtest.Must(location.NewSourceID("s.yammm")))
			if len(issues) != 0 {
				t.Fatalf("unexpected issues: %v", issues)
			}
			var got []int
			for _, a := range file.Types[0].Properties[0].Annotations {
				got = append(got, a.DetachedFromLine)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("DetachedFromLine = %v, want %v", got, tc.want)
			}
		})
	}
}

// A clean source's Expressions holds one extent for each invariant, in the tree's order, inside the
// invariant's Span and after its message. A collapsed extent would let the formatter respace the expression.
func TestParse_ExpressionsPairWithTheTreesInvariants(t *testing.T) {
	src := "schema \"s\"\n" +
		"type T {\n\tn Integer primary\n\t! \"m\" n > 0\n\t! \"two\"  n  <  9\n}\n" +
		"type U {\n\tid String primary\n\t/* why */\n\t! 'q' id =~ /a b/\n}\n"
	want := []string{"n > 0", "n  <  9", "id =~ /a b/"}

	file, issues := Parse([]byte(src), yammmtest.Must(location.NewSourceID("s.yammm")))

	if len(issues) != 0 {
		t.Fatalf("unexpected issues: %v", issues)
	}
	var invariants []*Invariant
	for _, ty := range file.Types {
		invariants = append(invariants, ty.Invariants...)
	}
	if len(file.Expressions) != len(want) || len(invariants) != len(want) {
		t.Fatalf("%d extents and %d invariants, want %d of each", len(file.Expressions), len(invariants), len(want))
	}
	for i, extent := range file.Expressions {
		if got := src[extent.Start.Offset:extent.End.Offset]; got != want[i] {
			t.Errorf("Expressions[%d] covers %q, want %q", i, got, want[i])
		}
		inv := invariants[i]
		if extent.Start.Offset < inv.MessageSpan.End.Offset || extent.End.Offset > inv.Span.End.Offset {
			t.Errorf("Expressions[%d] is [%d,%d), outside its invariant: the message ends at %d and the invariant at %d",
				i, extent.Start.Offset, extent.End.Offset, inv.MessageSpan.End.Offset, inv.Span.End.Offset)
		}
	}
}

// cmp and reflect.DeepEqual tell a nil argument slice from an empty one.
func TestParse_EmptyCallArgumentsAreNonNil(t *testing.T) {
	// Two sites build the empty list: exprListUntil when the parentheses are written, and fcall when they are
	// not.
	tests := []struct{ name, call string }{
		{"empty parentheses", "id->lower()"},
		{"no parentheses", "id->lower"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			src := "schema \"s\"\ntype T {\n\tid String primary\n\t! \"m\" " + tc.call + "\n}\n"

			file, issues := Parse([]byte(src), yammmtest.Must(location.NewSourceID("s.yammm")))

			if len(issues) != 0 {
				t.Fatalf("unexpected issues: %v", issues)
			}
			lists := argsLiterals(file.Types[0].Invariants[0].Expr)
			if len(lists) != 1 {
				t.Fatalf("found %d argument lists, want 1", len(lists))
			}
			if lists[0] == nil {
				t.Error("a zero-argument call carries a nil argument slice, want an empty one")
			}
			if len(lists[0]) != 0 {
				t.Errorf("argument list = %v, want empty", lists[0])
			}
		})
	}
}

// argsLiterals collects every call-argument slice in an expression tree, in walk order.
func argsLiterals(e expr.Expression) [][]expr.Expression {
	var out [][]expr.Expression
	var walk func(expr.Expression)
	walk = func(n expr.Expression) {
		if n == nil {
			return
		}
		if args, ok := expr.ArgsLiteral(n); ok {
			out = append(out, args)
			for _, a := range args {
				walk(a)
			}
			return
		}
		if s, ok := n.(expr.SExpr); ok {
			for _, c := range s.Children() {
				walk(c)
			}
		}
	}
	walk(e)
	return out
}

// Every other yammm position comes from internal/source. The participle lexer breaks lines on "\n" alone, so
// a bare "\r" read by it puts every span on line 1.
func TestParse_PositionsMatchTheSourceRegistry(t *testing.T) {
	sources := []struct{ name, src string }{
		{"LF", "schema \"s\"\ntype T {\n\tid String primary\n}\n"},
		{"CRLF", "schema \"s\"\r\ntype T {\r\n\tid String primary\r\n}\r\n"},
		{"bare CR", "schema \"s\"\rtype T {\r\tid String primary\r}\r"},
		{"mixed", "schema \"s\"\r\ntype T {\r\tid String primary\n}\r\n"},
		{"multi-byte runes", "schema \"s\"\ntype T {\n\tid Enum[\"café\", \"thé\"] primary\n}\n"},
	}
	for _, tc := range sources {
		t.Run(tc.name, func(t *testing.T) {
			id := yammmtest.Must(location.NewSourceID("s.yammm"))
			reg := source.NewRegistry()
			if err := reg.Register(id, []byte(tc.src)); err != nil {
				t.Fatal(err)
			}
			file, issues := Parse([]byte(tc.src), id)
			if len(issues) != 0 {
				t.Fatalf("unexpected issues: %v", issues)
			}

			prop := file.Types[0].Properties[0]
			spans := []struct {
				what string
				span location.Span
			}{
				{"schema name", file.NameSpan},
				{"type name", file.Types[0].NameSpan},
				{"property name", prop.NameSpan},
				{"property extent end", prop.Span},
			}
			// Enum literals put a multi-byte rune before a later span on the same line.
			for i, lit := range prop.Constraint.EnumLits {
				spans = append(spans, struct {
					what string
					span location.Span
				}{fmt.Sprintf("enum literal %d", i), lit.Span})
			}
			// Both ends, since an end taking the start's line and column agrees on any span within one line.
			for _, s := range spans {
				for _, end := range []struct {
					which string
					pos   location.Position
				}{{"start", s.span.Start}, {"end", s.span.End}} {
					want := reg.PositionAt(id, end.pos.Offset)
					if end.pos.Line != want.Line || end.pos.Column != want.Column {
						t.Errorf("%s %s at byte %d: parse says %d:%d, the registry says %d:%d",
							s.what, end.which, end.pos.Offset,
							end.pos.Line, end.pos.Column, want.Line, want.Column)
					}
				}
			}
		})
	}
}

// participle reads its elide set off the PeekingLexer Parse builds, so a kind missing there reaches the
// grammar as an unexpected token.
func TestParse_ElidedTokensNeverReachTheGrammar(t *testing.T) {
	src := "// leading\nschema \"s\"\n// between\ntype T {\n\tid String primary // trailing\n}\n"

	file, issues := Parse([]byte(src), location.SourceID{})

	if len(issues) != 0 {
		t.Fatalf("a source carrying line comments reported %v", issues)
	}
	if len(file.Types) != 1 || len(file.Types[0].Properties) != 1 {
		t.Errorf("the comments reached the tree: %+v", file.Types)
	}
}

// The guard on grammar type names is negative, and stays true for text that is empty or names the wrong
// construct.
func TestParse_SyntaxDiagnosticsPinTheirComposedText(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{
			"schema header",
			"type A {\n\tid String primary\n}\n",
			`unexpected token "type" in the schema header`,
		},
		{
			"import declaration",
			"schema \"s\"\nimport\n",
			`unexpected token "<EOF>" in an import declaration`,
		},
		{
			"declaration",
			"schema \"s\"\ntype X = \n",
			`unexpected token "<EOF>" in a declaration`,
		},
		{
			"type body",
			"schema \"s\"\ntype T {\n\t(\n}\n",
			`unexpected token "(" in a type body`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, issues := Parse([]byte(tc.src), location.SourceID{})
			var got []string
			for _, iss := range issues {
				if iss.Message() == tc.want {
					return
				}
				got = append(got, iss.Message())
			}
			t.Errorf("no diagnostic reads %q; got %q", tc.want, got)
		})
	}
}

// exprCapture is the one grammar type participle renders into an expected-set, and a struct-only walk never
// reaches it.
func TestParse_GrammarTypeNamesReachesInterfaces(t *testing.T) {
	if !slices.Contains(grammarTypeNames(), "exprCapture") {
		t.Error("grammarTypeNames omits exprCapture, so an expected-set naming it would pass")
	}
}

// identifierWords splits text into lowercased runs of letters and digits. Matching whole words keeps strC
// from matching a reported strconv error.
func identifierWords(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// grammarTypeNames returns every node type reachable from the parser roots, interfaces included.
func grammarTypeNames() []string {
	seen := map[reflect.Type]bool{}
	var names []string
	var walk func(reflect.Type)
	walk = func(rt reflect.Type) {
		for rt.Kind() == reflect.Pointer || rt.Kind() == reflect.Slice {
			rt = rt.Elem()
		}
		if seen[rt] {
			return
		}
		seen[rt] = true
		if rt.Name() != "" && strings.HasSuffix(rt.PkgPath(), "/internal/parse") {
			names = append(names, rt.Name())
		}
		if rt.Kind() != reflect.Struct {
			return
		}
		for f := range rt.Fields() {
			walk(f.Type)
		}
	}
	for _, rt := range grammarRoots() {
		walk(rt)
	}
	return names
}

func TestParse_SyntaxCodeSeparatesSyntaxFromConstraints(t *testing.T) {
	src := "schema \"s\"\ntype T {\n\tn Integer[9, 2]\n\t@\n}\n"
	_, issues := Parse([]byte(src), location.SourceID{})

	var syntax, rest []diag.Issue
	for _, iss := range issues {
		if iss.Code() == diag.E_SYNTAX {
			syntax = append(syntax, iss)
			continue
		}
		rest = append(rest, iss)
	}
	if len(syntax) != 1 || syntax[0].Code() != diag.E_SYNTAX {
		t.Errorf("syntax issues = %v, want exactly one E_SYNTAX", syntax)
	}
	if len(rest) != 1 || rest[0].Code() != diag.E_INVALID_CONSTRAINT {
		t.Errorf("other issues = %v, want exactly one E_INVALID_CONSTRAINT", rest)
	}
}

func TestParse_ReportsEveryDocumentedCode(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want diag.Code
	}{
		{
			"E_SYNTAX",
			"schema \"s\"\ntype T {\n\t@\n}\n",
			diag.E_SYNTAX,
		},
		{
			"E_INVALID_CONSTRAINT",
			"schema \"s\"\ntype T {\n\tn Integer[9, 2]\n}\n",
			diag.E_INVALID_CONSTRAINT,
		},
		{
			// The lexer's STRING rule admits a hex escape short of its two digits, and the unquoter rejects
			// it.
			"E_INVALID_INVARIANT",
			"schema \"s\"\ntype T {\n\tid String primary\n\t! \"m\" id != \"\\x4\"\n}\n",
			diag.E_INVALID_INVARIANT,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, issues := Parse([]byte(tc.src), location.SourceID{})
			if len(issues) != 1 || issues[0].Code() != tc.want {
				t.Fatalf("got %v, want exactly one %s", issues, tc.want)
			}
		})
	}
}

// "f(,)" is a legal empty argument list, and the list and index forms admit no bare comma.
func TestParse_CallArgumentsAcceptOneBareComma(t *testing.T) {
	body := func(e string) string {
		return "schema \"s\"\ntype T {\n\tid String primary\n\t! \"m\" " + e + "\n}\n"
	}
	t.Run("accepted in a call", func(t *testing.T) {
		_, issues := Parse([]byte(body("id -> f(,)")), yammmtest.Must(location.NewSourceID("s.yammm")))
		if len(issues) != 0 {
			t.Errorf("f(,) drew %v, want none", issues)
		}
	})
	for _, tc := range []struct{ name, expr, want string }{
		// The message is pinned because the member loop's fallback anchors a token later.
		{"two commas in a call", "id -> f(,,)", "expected a closing delimiter after ','"},
		{"a bare comma in a list literal", "[,] != nil", ""},
		{"a bare comma in an index", "id[,] != nil", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, issues := Parse([]byte(body(tc.expr)), yammmtest.Must(location.NewSourceID("s.yammm")))
			if len(issues) != 1 {
				t.Fatalf("%s drew %d diagnostics, want 1: %v", tc.expr, len(issues), issues)
			}
			if tc.want != "" && issues[0].Message() != tc.want {
				t.Errorf("message = %q, want %q", issues[0].Message(), tc.want)
			}
		})
	}
}

// malformedStreamSources are broken inputs, where the parse view is the one that gives up and the two token
// streams could most easily diverge.
var malformedStreamSources = []string{
	"schema \"s\"\ntype T {\n\tid String primary\n",
	"schema \"s\"\ntype T {\n\tid String[\n}\n",
	"schema \"s\"\ntype T extends 3 {\n\tid String primary\n}\n",
	"schema \"s\"\ntype T {\n\t! \"m\" id ->\n}\n",
	"schema \"s\"\ntype T {\n\tid String primary\n\t--> R B /\n}\n",
	"\x00\xff not yammm at all \x00",
	"",
}

// The formatter's correctness rests on the tokens of LexAndParse being exactly those of Lex.
func TestLexAndParse_StreamEqualsLex(t *testing.T) {
	entries := walkCorpus(t, trackedFiles(t))
	if len(entries) < 100 {
		t.Fatalf("corpus walk found %d fixtures, floor is 100", len(entries))
	}

	check := func(label, src string) {
		t.Helper()
		_, stream, _ := LexAndParse(src, yammmtest.Must(location.NewSourceID("s.yammm")))
		want := Lex(src)
		if !slices.Equal(stream, want) {
			t.Errorf("%s: LexAndParse stream diverges from Lex (%d vs %d tokens)",
				label, len(stream), len(want))
		}
	}

	for _, e := range entries {
		check(e.Path, e.Src)
	}

	var sawFailedParse bool
	for i, src := range malformedStreamSources {
		check(fmt.Sprintf("malformed[%d]", i), src)
		if _, issues := Parse([]byte(src), yammmtest.Must(location.NewSourceID("s.yammm"))); len(issues) > 0 {
			sawFailedParse = true
		}
	}
	if !sawFailedParse {
		t.Error("no malformed source drew a diagnostic — the malformed arm proves nothing")
	}
}

// A two-operand conditional could never evaluate.
func TestParse_ConditionalRequiresElse(t *testing.T) {
	body := func(e string) string {
		return "schema \"s\"\ntype T {\n\tid String primary\n\t! \"m\" " + e + "\n}\n"
	}
	t.Run("with else accepted", func(t *testing.T) {
		_, issues := Parse([]byte(body("id != nil ? { true : false }")), yammmtest.Must(location.NewSourceID("s.yammm")))
		if len(issues) != 0 {
			t.Errorf("ternary with else drew %v, want none", issues)
		}
	})
	t.Run("without else rejected", func(t *testing.T) {
		_, issues := Parse([]byte(body("id != nil ? { true }")), yammmtest.Must(location.NewSourceID("s.yammm")))
		if len(issues) != 1 {
			t.Fatalf("else-less ternary drew %d diagnostics, want 1: %v", len(issues), issues)
		}
		if issues[0].Code() != diag.E_SYNTAX {
			t.Errorf("code = %v, want %v", issues[0].Code(), diag.E_SYNTAX)
		}
		const want = "expected ':' and an else branch in a conditional"
		if issues[0].Message() != want {
			t.Errorf("message = %q, want %q", issues[0].Message(), want)
		}
	})
}

// An Integer bound that took FLOAT would parse and then fail a constraint check under another code.
func TestParse_IntegerBoundsRejectAFloat(t *testing.T) {
	prop := func(p string) string {
		return "schema \"s\"\ntype T {\n\tid String primary\n\t" + p + "\n}\n"
	}
	t.Run("Integer rejects a float bound as syntax", func(t *testing.T) {
		_, issues := Parse([]byte(prop("n Integer[1.5, 3]")), yammmtest.Must(location.NewSourceID("s.yammm")))
		if len(issues) != 1 {
			t.Fatalf("got %d issues, want 1: %v", len(issues), issues)
		}
		if issues[0].Code() != diag.E_SYNTAX {
			t.Errorf("code = %s, want E_SYNTAX — a constraint code leaves the syntax category",
				issues[0].Code())
		}
	})
	for _, tc := range []struct{ name, prop string }{
		{"Float takes a float bound", "n Float[1.5, 3.5]"},
		{"Float takes an integer bound", "n Float[1, 3]"},
		{"Integer takes an integer bound", "n Integer[1, 3]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, issues := Parse([]byte(prop(tc.prop)), yammmtest.Must(location.NewSourceID("s.yammm")))
			if len(issues) != 0 {
				t.Errorf("%s drew %v, want none", tc.prop, issues)
			}
		})
	}
}

// The message is what the invariant shows when it fails, so keeping it would put blank text before the user.
func TestParse_InvariantWithAnUnquotableMessageIsNotKept(t *testing.T) {
	src := "schema \"s\"\ntype T {\n\tid String primary\n\t! \"m\\x\" id != nil\n}\n"
	file, issues := Parse([]byte(src), yammmtest.Must(location.NewSourceID("s.yammm")))
	if len(issues) != 1 {
		t.Fatalf("got %d issues, want 1: %v", len(issues), issues)
	}
	if len(file.Types) != 1 {
		t.Fatalf("got %d types, want 1", len(file.Types))
	}
	if got := len(file.Types[0].Invariants); got != 0 {
		t.Errorf("recorded %d invariants, want 0 — one was kept with no message", got)
	}
}

// An editor shows nothing for a zero-width range.
func TestParse_ExpressionFailuresCarryAnExtent(t *testing.T) {
	for _, tc := range []struct{ name, src string }{
		{"a binary operator with no right operand", "schema \"s\"\ntype T {\n\tid String primary\n\t! \"m\" id >\n}\n"},
		{"an unclosed group", "schema \"s\"\ntype T {\n\tid String primary\n\t! \"m\" ((id\n}\n"},
		{"a datatype declaration whose constraint is junk", "schema \"s\"\ntype A = ?\ntype B {\n\tid String primary\n}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, issues := Parse([]byte(tc.src), yammmtest.Must(location.NewSourceID("s.yammm")))
			if len(issues) == 0 {
				t.Fatal("no diagnostic")
			}
			sp := issues[0].Span()
			if sp.Start.Offset >= len(tc.src) {
				t.Fatalf("span starts at %d, past the end of a %d-byte source — the row asserts nothing",
					sp.Start.Offset, len(tc.src))
			}
			if sp.End.Offset <= sp.Start.Offset {
				t.Errorf("span [%d,%d) is zero-width inside the source — nothing is underlined",
					sp.Start.Offset, sp.End.Offset)
			}
		})
	}
}

func TestParse_ARelationTakesNoClauseAfterItsTarget(t *testing.T) {
	for _, rel := range []string{"--> R (one) B / back", "--> R B / back (one)", "*-> R (one) B / back", "--> R B /"} {
		src := "schema \"s\"\ntype A {\n\tid String primary\n\t" + rel + "\n}\n"
		_, issues := Parse([]byte(src), yammmtest.Must(location.NewSourceID("s.yammm")))
		if len(issues) != 1 || issues[0].Code() != diag.E_SYNTAX {
			t.Errorf("%s: got %v, want one E_SYNTAX", rel, issues)
			continue
		}
		if got := src[issues[0].Span().Start.Offset:issues[0].Span().End.Offset]; got != "/" {
			t.Errorf("%s: the error covers %q, want the \"/\"", rel, got)
		}
	}
}

// A malformed declaration draws one syntax issue, at the token the parser stopped on. A reserved word is no
// declared name, though a relation or a property may be spelled as one in another case.
func TestParse_AMalformedDeclarationDrawsOneSyntaxIssue(t *testing.T) {
	for src, want := range map[string]string{
		"schema \"s\"\ntype Foo {\n\tid UUID primary\n\t! true\n}\n":                                 "E_SYNTAX@4:4 unexpected token \"true\" in a type body",
		"schema \"s\"\ntype Foo {\n\tid UUID primary\n\tvalue Integer\n\t! value > 0\n}\n":           "E_SYNTAX@5:4 unexpected token \"value\" in a type body",
		"schema \"s\"\ntype Foo {\n\tid UUID primary\n\tvec Vector[]\n}\n":                           "E_SYNTAX@4:6 unexpected token \"Vector\" in a type body",
		"schema \"s\"\ntype Foo {\n\tid UUID primary\n\tvec Vector[abc]\n}\n":                        "E_SYNTAX@4:6 unexpected token \"Vector\" in a type body",
		"schema \"s\"\ntype = String\n":                                                              "E_SYNTAX@2:6 unexpected token \"=\" in a declaration",
		"schema \"s\"\ntype Foo {\n\tString required\n}\n":                                           "E_SYNTAX@3:2 unexpected token \"String\" in a type body",
		"schema \"s\"\ntype Foo {\n\tname String[invalid]\n}\n":                                      "E_SYNTAX@3:14 unexpected token \"invalid\" in a type body",
		"schema \"s\"\ntype Foo {\n\t--> T (one) Foo {\n\t\tInteger required\n\t}\n}\n":              "E_SYNTAX@4:3 unexpected token \"Integer\" in a type body",
		"schema \"s\"\ntype Foo {}\ntype Bar extends . {}\n":                                         "E_SYNTAX@3:10 unexpected token \"extends\" in a declaration",
		"schema \"s\"\ntype Foo {\n\t--> T other.\n}\n":                                              "E_SYNTAX@4:1 unexpected token \"}\" in a type body",
		"schema \"s\"\ntype Foo {\n\t*-> T .\n}\n":                                                   "E_SYNTAX@3:8 unexpected token \".\" in a type body",
		"schema \"s\"\ntype Foo {\n\t--> Foo\n}\n":                                                   "E_SYNTAX@4:1 unexpected token \"}\" in a type body",
		"schema \"s\ntype Foo {}\n":                                                                  "E_SYNTAX@1:8 unexpected token \"\\\"\" in the schema header",
		"schema \"s\"\ntype Car {\n\tvin String primary\n\tschema String\n\t--> LIST (one) Car\n}\n": "",
		"schema \"s\"\ntype Car {\n\tvin String primary\n\t--> UUID (one) Car\n}\n":                  "E_SYNTAX@4:6 unexpected token \"UUID\" in a type body",
		"schema \"s\"\ntype String = Integer\n":                                                      "E_SYNTAX@2:6 unexpected token \"String\" in a declaration",
		"schema \"s\"\ntype List {\n\tid String primary\n}\n":                                        "E_SYNTAX@2:6 unexpected token \"List\" in a declaration",
	} {
		_, issues := Parse([]byte(src), yammmtest.Must(location.NewSourceID("s.yammm")))
		var got []string
		for _, is := range issues {
			got = append(got, fmt.Sprintf("%s@%s %s", is.Code(), is.Span().Start, is.Message()))
		}
		if want == "" {
			assert.Empty(t, got, src)
			continue
		}
		assert.Equal(t, []string{want}, got, src)
	}
}
