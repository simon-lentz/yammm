package schema_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/internal/expr"
	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

func TestLoad_AnEdgePropertyKeepsItsDocumentation(t *testing.T) {
	t.Parallel()
	s := loadOK(t, `schema "s"
type Target {
	id String primary
}
type Source {
	id String primary
	--> TARGET (one) Target {
		/* how strong the link is */
		weight Float
		label String
	}
}
`)
	src, ok := s.Type("Source")
	require.True(t, ok)
	rel, ok := src.Relation("TARGET")
	require.True(t, ok)
	var docs []string
	for p := range rel.Properties() {
		docs = append(docs, p.Name()+": "+p.Documentation())
	}
	assert.Equal(t, []string{"weight: how strong the link is", "label: "}, docs)
}

func TestLoad_AnAnnotationsArgumentsMayEndWithAComma(t *testing.T) {
	t.Parallel()
	s := loadOK(t, `schema "s"
type Document {
	hash String primary
	state String
	@@index(state, hash,)
}
`)
	doc, ok := s.Type("Document")
	require.True(t, ok)
	var got []string
	for a := range doc.Annotations() {
		for _, arg := range a.Args() {
			got = append(got, a.Name()+" "+arg.Text())
		}
	}
	assert.Equal(t, []string{"index state", "index hash"}, got)
}

func TestLoad_AnImportWhoseDerivedAliasIsReservedNamesTheWayOut(t *testing.T) {
	t.Parallel()
	assert.Equal(t, []string{
		"E_IMPORT_NOT_ALLOWED@2:1 import declarations are not allowed in this context",
		"E_INVALID_ALIAS@2:1 import alias \"type\" is a reserved keyword; use 'as <alias>' to choose another",
	}, issueLines(issuesOf(t, "import \"type.yammm\"\n")))
}

func TestDeclaration_SimpleType(t *testing.T) {
	s := loadOK(t, `schema "test"

type Person {
	name String primary
	age Integer required
}
`)
	assert.Equal(t, "test", s.Name())

	typ, ok := s.Type("Person")
	require.True(t, ok, "ok is false")
	assert.Equal(t, "Person", typ.Name())
	assert.Len(t, slices.Collect(typ.Properties()), 2)
}

func TestDeclaration_MultipleTypes(t *testing.T) {
	s := loadOK(t, `schema "multi"

type Person {
	name String primary
}

type Company {
	title String primary
}
`)
	_, ok := s.Type("Person")
	require.True(t, ok, "ok is false")

	_, ok = s.Type("Company")
	require.True(t, ok, "ok is false")
}

func TestDeclaration_OptionalProperty(t *testing.T) {
	s := loadOK(t, `schema "test"

type Person {
	name String primary
	nickname String
}
`)
	typ, ok := s.Type("Person")
	require.True(t, ok, "ok is false")

	for prop := range typ.Properties() {
		if prop.Name() == "nickname" {
			assert.True(t, prop.IsOptional(), "prop.IsOptional() is false")
		} else {
			assert.False(t, prop.IsOptional(), "prop.IsOptional() is true")
		}
	}
}

func TestDeclaration_PrimaryKey(t *testing.T) {
	s := loadOK(t, `schema "test"

type Person {
	id UUID primary
	name String required
}
`)
	typ, ok := s.Type("Person")
	require.True(t, ok, "ok is false")

	for prop := range typ.Properties() {
		if prop.Name() == "id" {
			assert.True(t, prop.IsPrimaryKey(), "prop.IsPrimaryKey() is false")
		} else {
			assert.False(t, prop.IsPrimaryKey(), "prop.IsPrimaryKey() is true")
		}
	}
}

func TestDeclaration_Relation(t *testing.T) {
	s := loadOK(t, `schema "test"

type Person {
	name String primary
	--> EMPLOYER (one) Company
}

type Company {
	title String primary
}
`)
	typ, ok := s.Type("Person")
	require.True(t, ok, "ok is false")

	rels := slices.Collect(typ.Associations())
	require.Len(t, rels, 1)
	assert.Equal(t, "EMPLOYER", rels[0].Name())
}

func TestDeclaration_AbstractType(t *testing.T) {
	s := loadOK(t, `schema "test"

abstract type Base {
	id UUID primary
}

type Person extends Base {
	name String required
}
`)
	base, ok := s.Type("Base")
	require.True(t, ok, "ok is false")
	assert.Equal(t, schema.TypeAbstract, base.Kind())

	person, ok := s.Type("Person")
	require.True(t, ok, "ok is false")
	assert.Equal(t, schema.TypeConcrete, person.Kind())
}

func TestDeclaration_PartType(t *testing.T) {
	s := loadOK(t, `schema "test"

part type Wheel {
	size Integer required
}
`)
	wheel, ok := s.Type("Wheel")
	require.True(t, ok, "ok is false")
	assert.Equal(t, schema.TypePart, wheel.Kind())
}

func TestDeclaration_DataType(t *testing.T) {
	s := loadOK(t, `schema "test"

type Email = Pattern["^[a-z]+@[a-z]+\\.[a-z]+$"]

type Person {
	id String primary
	email Email required
}
`)
	dt, ok := s.DataType("Email")
	require.True(t, ok, "ok is false")
	assert.Equal(t, "Email", dt.Name())
}

func TestDeclaration_Documentation(t *testing.T) {
	s := loadOK(t, `/* This is the test schema. */
schema "test"

/* A person entity. */
type Person {
	name String primary
}
`)
	assert.Equal(t, "This is the test schema.", s.Documentation())

	typ, ok := s.Type("Person")
	require.True(t, ok, "ok is false")
	assert.Equal(t, "A person entity.", typ.Documentation())
}

func TestDeclaration_Composition(t *testing.T) {
	s := loadOK(t, `schema "test"

type Car {
	model String primary
	*-> WHEELS (one:many) Wheel
}

part type Wheel {
	size Integer required
}
`)
	car, ok := s.Type("Car")
	require.True(t, ok, "ok is false")

	rels := slices.Collect(car.Compositions())
	require.Len(t, rels, 1)
	assert.Equal(t, "WHEELS", rels[0].Name())
	assert.Equal(t, schema.RelationComposition, rels[0].Kind())
}

func TestDeclaration_EveryConstraintType(t *testing.T) {
	s := loadOK(t, `schema "test"

type AllConstraints {
	str String[1, 100] required
	num Integer[0, 1000] required
	flt Float[0.0, 1.0] required
	flag Boolean required
	id UUID primary
	created Timestamp required
	born Date required
	status Enum["active", "inactive"] required
	email Pattern["^[a-z]+@[a-z]+\\.[a-z]+$"] required
	embedding Vector[128] required
}
`)
	typ, ok := s.Type("AllConstraints")
	require.True(t, ok, "ok is false")
	assert.Len(t, slices.Collect(typ.Properties()), 10)
}

func TestDeclaration_GrammarValidNames(t *testing.T) {
	loadOK(t, `schema "t"

type Email2 = String

type Foo_Bar {
	id String primary
	first_name String required
	*-> WHEELS (one:many) Wheel
	*-> WHEELS_2 (many) Wheel
}

part type Wheel {
	id String primary
}
`)
}

func TestDeclaration_CrossSchemaInheritance(t *testing.T) {
	dir := t.TempDir()
	writeHostPathFile(t, filepath.Join(dir, "base.yammm"), "schema \"base\"\n\nabstract type Entity {\n\tid UUID primary\n\tcreated Timestamp required\n}\n")
	writeHostPathFile(t, filepath.Join(dir, "derived.yammm"), "schema \"derived\"\n\nimport \"./base\" as base\n\ntype Person extends base.Entity {\n\tname String required\n}\n")
	derived, err := schema.Load(t.Context(), filepath.Join(dir, "derived.yammm"), schema.WithModuleRoot(dir))
	require.NoError(t, err)

	personType, ok := derived.Type("Person")
	require.True(t, ok, "ok is false")

	var propNames []string
	for p := range personType.AllProperties() {
		propNames = append(propNames, p.Name())
	}
	assert.Contains(t, propNames, "id", "should inherit 'id' from Entity")
	assert.Contains(t, propNames, "created", "should inherit 'created' from Entity")
	assert.Contains(t, propNames, "name", "should have own 'name' property")

	imp, ok := derived.ImportByAlias("base")
	require.True(t, ok, "should have import with alias 'base'")
	base := imp.Schema()
	require.False(t, base.IsZero(), "base.IsZero() is true")
	assert.Equal(t, "base", base.Name())
	assert.Equal(t, base.SourceID(), imp.ResolvedSourceID())
}

func TestDeclaration_CrossSchemaRelation(t *testing.T) {
	dir := t.TempDir()
	writeHostPathFile(t, filepath.Join(dir, "base.yammm"), "schema \"base\"\n\ntype Organization {\n\tname String primary\n}\n")
	writeHostPathFile(t, filepath.Join(dir, "derived.yammm"), "schema \"derived\"\n\nimport \"./base\" as base\n\ntype Person {\n\tname String primary\n\t--> EMPLOYER (_:one) base.Organization\n}\n")
	derived, err := schema.Load(t.Context(), filepath.Join(dir, "derived.yammm"), schema.WithModuleRoot(dir))
	require.NoError(t, err)

	personType, ok := derived.Type("Person")
	require.True(t, ok, "ok is false")

	var employerRel schema.Relation
	for rel := range personType.Associations() {
		if rel.Name() == "EMPLOYER" {
			employerRel = rel
			break
		}
	}
	require.False(t, employerRel.IsZero(), "should have 'employer' relation")
	assert.Equal(t, "Organization", employerRel.Target().Name())
	assert.Equal(t, "base", employerRel.Target().Qualifier())
}

func TestDeclaration_Invariant(t *testing.T) {
	s := loadOK(t, `schema "test"

type Person {
	id String primary
	age Integer required

	/* Validates that age is greater than zero */
	! "age must be positive" age > 0
}
`)
	typ, ok := s.Type("Person")
	require.True(t, ok, "ok is false")

	invariants := slices.Collect(typ.Invariants())
	require.Len(t, invariants, 1)
	assert.Equal(t, "age must be positive", invariants[0].Name())
	assert.Equal(t, "Validates that age is greater than zero", invariants[0].Documentation())
	assert.NotNil(t, expr.InvariantExpression(invariants[0]), "expr.InvariantExpression(invariants[0]) is nil")
}

func TestDeclaration_TwoInvariantsOnOneType(t *testing.T) {
	s := loadOK(t, `schema "test"

type Person {
	id String primary
	age Integer required
	! "age must be positive" age > 0
	! "age must be reasonable" age < 150
}
`)
	typ, ok := s.Type("Person")
	require.True(t, ok, "ok is false")
	assert.Len(t, slices.Collect(typ.Invariants()), 2)
}

const sTHead = "schema \"s\"\ntype T {\n\tid String primary\n\ta String\n"

func TestLoad_AnAnnotationWhoseArgumentsDoNotParseDrawsOneIssue(t *testing.T) {
	t.Parallel()
	for _, member := range []string{
		"\t@@index(-1)", "\t@@index()", "\t@@index(,a)", "\t@@index(a b)",
		"\t@@index(Integer)", "\t@@index(as)", `	@@index("\q")`,
		"\tv Vector[3] @vector()", "\tv Vector[3] @vector(-1)",
		"\tv Vector[3] @vector // c\n\t\t()",
		"\t@@index ()", "\t@@index // c\n\t()", "\tb String @index ()",
	} {
		t.Run(member, func(t *testing.T) {
			t.Parallel()
			src := sTHead + member + "\n}\n"
			_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.LoadString(t.Context(), src, "s.yammm", schema.WithWarnings(warn))
			})
			issues := slices.Collect(res.Issues())
			if assert.Len(t, issues, 1, "%v", res) {
				assert.Equal(t, schema.E_SYNTAX, issues[0].Code(), "%v", res)
			}
		})
	}
}

func TestLoad_ABlockCommentBeforeAnnotationArgumentsIsTheOneIssue(t *testing.T) {
	t.Parallel()
	for member, at := range map[string]int{
		"\tv Vector[3] @vector /* c */ (cosine)": 22,
		"\t@@index /* c */ (a)":                  10,
	} {
		t.Run(member, func(t *testing.T) {
			t.Parallel()
			src := sTHead + member + "\n}\n"
			_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.LoadString(t.Context(), src, "s.yammm", schema.WithWarnings(warn))
			})
			issues := slices.Collect(res.Issues())
			if assert.Len(t, issues, 1, "%v", res) {
				assert.Equal(t, schema.E_SYNTAX, issues[0].Code(), "%v", res)
				assert.Equal(t, at, issues[0].Span().Start.Column, "%v", res)
			}
		})
	}
}

// lineEnd matches a line end of a comment, which a property's copy of the comment follows with a tab.
var lineEnd = regexp.MustCompile("\r\n|\r|\n")

// The Comments section of docs/SPEC.md states the rules.
func TestLoad_DocTextLosesTheIndentationItsContinuationLinesShare(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, comment, want string
	}{
		{"one line", "/*   Only.   */", "Only."},
		{"aligned continuation", "/* First.\n   Second. */", "First.\nSecond."},
		{"a paragraph after a blank line", "/* First.\n\n   Para.\n     Deeper. */", "First.\n\nPara.\n  Deeper."},
		{"a blank line shorter than the indent", "/* First.\n  \n   Text. */", "First.\n\nText."},
		{"a blank line longer than the indent", "/* First.\n       \n   Text. */", "First.\n\nText."},
		{"a tab and spaces share nothing", "/* First.\n\tTabbed.\n    Spaced. */", "First.\n\tTabbed.\n    Spaced."},
		{"a shared tab after a tab", "/*\tFirst.\n\t\tTwo.\n\tOne. */", "First.\n\tTwo.\nOne."},
		{"a shared tab past the text", "/* First.\n\t\tTwo.\n\tOne. */", "First.\n\t\tTwo.\n\tOne."},
		{"lines short of the text", "/* First.\n Second.\n  Third. */", "First.\nSecond.\n Third."},
		{"a list past the text", "/* Steps:\n     - one\n     - two */", "Steps:\n  - one\n  - two"},
		{"a code block past the text", "/* Call it as:\n\n       t.Drive() */", "Call it as:\n\n    t.Drive()"},
		{"a first line indented after the delimiter", "/*\n    Body.\n    More.\n*/", "Body.\nMore."},
		{"CR LF line ends", "/* First.\r\n   Second. */", "First.\nSecond."},
		{"CR line ends", "/* First.\r\r   Second.\r   Third. */", "First.\n\nSecond.\nThird."},
		{"an LF CR pair is two line ends", "/* First.\n\r   Second. */", "First.\n\nSecond."},
		{"blanks that end a line", "/* First.  \n   Second.\t\r\n   Third. \t */", "First.\nSecond.\nThird."},
		{"a backslash that ends a line is text", "/* First.\\\n   Second. */", "First.\\\nSecond."},
		{"blank lines around the text", "/*\n  \n\t\n    Body.\n \n\t\n*/", "Body."},
		{"a no-break space is text", "/* \u00a0First.\u00a0 */", "\u00a0First.\u00a0"},
		{"a form feed is text", "/* A.\n  \fX.\n  \fY. */", "A.\n\fX.\n\fY."},
		{"indents that differ past their first byte", "/*\tA.\n\t  X.\n\t\tY. */", "A.\n  X.\n\tY."},
		{"a delimiter alone on its line and a deeper line", "/*\n    Call it as:\n\n        t.Drive()\n*/", "Call it as:\n\n    t.Drive()"},
		{"a delimiter alone on its line and a deeper first line", "/*\n      Deeper.\n    Next.\n*/", "  Deeper.\nNext."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			shifted := lineEnd.ReplaceAllString(c.comment, "$0\t")
			src := c.comment + "\nschema \"s\"\n\n" + c.comment + "\ntype T {\n\t" + shifted + "\n\tid String primary\n}\n"
			s, err := schema.LoadString(t.Context(), src, "s.yammm")
			require.NoError(t, err)
			typ, ok := s.Type("T")
			require.True(t, ok, "type T missing")
			id, ok := typ.Property("id")
			require.True(t, ok, "property id missing")
			for what, got := range map[string]string{"schema": s.Documentation(), "type": typ.Documentation(), "property": id.Documentation()} {
				assert.Equal(t, c.want, got, what)
			}
		})
	}
}

type sourceBytes struct {
	id      location.SourceID
	content []byte
}

func (s sourceBytes) Content(span location.Span) ([]byte, bool) {
	return s.content, span.Source == s.id
}

// The parser counts a span's columns in runes and the renderer turns them into terminal columns, so the marks
// must sit under the text the parser spanned.
func TestExcerpt_MarksTheParsersSpan(t *testing.T) {
	t.Parallel()

	// Each line is line 5 of its schema. A type spans its name, 5 columns after the tab, an invariant its
	// line, and a pattern its literal, 13 columns after the tab.
	rows := []struct {
		name  string
		line  string
		code  diagnostic.Code
		marks string
	}{
		{"a tab-indented property of an unknown type", "\tname Strin", schema.E_UNKNOWN_TYPE, "\t" + strings.Repeat(" ", 5) + strings.Repeat("^", 5)},
		{"an invariant holding wide runes and a combining mark", "\t! \"\u6f22\u5b57 cafe\u0301\" nme -> Len > 0", schema.E_UNKNOWN_PROPERTY, "\t" + strings.Repeat("^", 28)},
		{"an invalid pattern holding wide runes, mid-line", "\tname Pattern[\"\u6f22\u5b57(\"] required", schema.E_INVALID_CONSTRAINT, "\t" + strings.Repeat(" ", 13) + strings.Repeat("^", 7)},
		{"an invalid pattern holding a combining mark, mid-line", "\tname Pattern[\"cafe\u0301(\"] required", schema.E_INVALID_CONSTRAINT, "\t" + strings.Repeat(" ", 13) + strings.Repeat("^", 7)},
	}

	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			content := "schema \"x\"\n\ntype A {\n\tid String primary\n" + row.line + "\n}\n"
			dir := t.TempDir()
			p := filepath.Join(dir, "x.yammm")
			writeHostPathFile(t, p, content)

			_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), p, schema.WithModuleRoot(dir), schema.WithWarnings(warn))
			})
			var issue diagnostic.Issue
			found := false
			for is := range res.Issues() {
				if is.Code() == row.code {
					issue, found = is, true
					break
				}
			}
			require.True(t, found, "no spanned %s in %v", row.code, issueCodes(res))
			require.True(t, issue.HasSpan(), "no spanned %s in %v", row.code, issueCodes(res))

			c := diagnostic.NewCollector(0)
			c.Collect(issue)
			out := diagnostic.NewRenderer(
				diagnostic.WithSourceProvider(sourceBytes{id: issue.Span().Source, content: []byte(content)}),
				diagnostic.WithExcerpts(true),
			).FormatResult(c.Result())
			want := "\n  |\n5 | " + row.line + "\n  | " + row.marks
			assert.True(t, strings.HasSuffix(out, want), "span %v renders\n%q\nwant suffix\n%q", issue.Span(), out, want)
		})
	}
}

const (
	invalidUTF8 = "E_SYNTAX invalid UTF-8 encoding"
	strayMark   = "E_SYNTAX byte order mark (U+FEFF) past the start of the source"
	strayNUL    = `E_SYNTAX NUL character (U+0000) in the source; a string writes it as \0`
)

func typeBody(members ...string) string {
	return "schema \"s\"\ntype T {\n\tid String primary\n\t" + strings.Join(members, "\n\t") + "\n}\n"
}

// loadIssues returns every issue as "CODE message", with the directory written as <dir> in either form a
// message gives it: host path or identity. The directory's name holds a decomposed character, so the two
// forms differ on every host.
func loadIssues(t *testing.T, source string, siblings map[string]string) []string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "cafe\u0301")
	require.NoError(t, os.Mkdir(dir, 0o750))
	dir = canonicalPath(t, dir)
	for name, text := range siblings {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600))
	}
	path := filepath.Join(dir, "main.yammm")
	require.NoError(t, os.WriteFile(path, []byte(source), 0o600))
	_, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(context.Background(), path, schema.WithWarnings(warn))
	})
	placeholder := strings.NewReplacer(rootIdentity(t, dir), "<dir>", dir, "<dir>")
	var issues []string
	for iss := range result.Issues() {
		issues = append(issues, placeholder.Replace(iss.Code().String()+" "+iss.Message()))
	}
	return issues
}

// refusedRuns counts the runs of text the source rules refuse: adjacent bytes that are not valid UTF-8,
// adjacent NULs and adjacent byte order marks are one run each, and a mark at the first byte is none.
func refusedRuns(source string) int {
	const none, invalid, nul, mark = 0, 1, 2, 3
	runs, last := 0, none
	for i := 0; i < len(source); {
		r, size := utf8.DecodeRuneInString(source[i:])
		kind := none
		switch {
		case r == utf8.RuneError && size == 1:
			kind = invalid
		case r == 0:
			kind = nul
		case r == '\uFEFF' && i > 0:
			kind = mark
		}
		if kind != none && kind != last {
			runs++
		}
		last = kind
		i += size
	}
	return runs
}

// A load reports nothing about a value the source did not write: no duplicate, no shortfall, no file that was
// not found, and no unknown alias.
func TestLoad_OneBreakInALiteralIsOneIssue(t *testing.T) {
	t.Parallel()
	const (
		badValue   = "E_SYNTAX invalid enum value: unquote string: the value its escapes write is not valid UTF-8"
		badPath    = "E_SYNTAX invalid import path: unquote string: the value its escapes write is not valid UTF-8"
		badMessage = "E_SYNTAX invalid invariant message: unquote string: the value its escapes write is not valid UTF-8"
		badString  = "E_INVALID_INVARIANT invalid string literal: the value its escapes write is not valid UTF-8"
		oneValue   = "E_INVALID_CONSTRAINT enum must have at least two values (got 1)"
		outOfRange = `E_INVALID_INVARIANT invalid integer literal: strconv.ParseInt: parsing "99999999999999999999": value out of range`
	)
	rows := []struct {
		name, source string
		// written holds bytes the row's refused literal writes, where the row's answer turns on whether they
		// are UTF-8.
		written string
		want    []string
	}{
		// Text the source rules refuse, inside a literal.
		{"enum: two raw invalid values", typeBody("e Enum[\"\xff\", \"\xfe\"]"), "", []string{invalidUTF8, invalidUTF8}},
		{"enum: one raw invalid value of two", typeBody("e Enum[\"\xff\", \"b\"]"), "", []string{invalidUTF8}},
		{"enum: the same raw NUL value twice", typeBody("e Enum[\"a\x00\", \"a\x00\"]"), "", []string{strayNUL, strayNUL}},
		{"enum: a raw mark value of two", typeBody("e Enum[\"\uFEFF\", \"b\"]"), "", []string{strayMark}},
		{"enum: one raw invalid value alone", typeBody("e Enum[\"\xff\"]"), "", []string{oneValue, invalidUTF8}},
		{"enum: a raw invalid value and a repeat", typeBody("e Enum[\"a\", \"a\", \"\xff\"]"), "", []string{`E_INVALID_CONSTRAINT duplicate enum value "a"`, invalidUTF8}},
		{"enum: an escape and a raw byte, one rune", typeBody("e Enum[\"\\xc3\xa9\", \"b\"]"), "\xc3\xa9", []string{invalidUTF8}},
		{"expression: an escape and a raw byte, one rune", typeBody("! \"m\" id != \"\\xc3\xa9\""), "\xc3\xa9", []string{invalidUTF8}},
		{"expression: a raw byte and an escape, one rune", typeBody("! \"m\" id != \"\xc3\\xa9\""), "\xc3\xa9", []string{invalidUTF8}},
		{"expression: an escape no byte completes, and a raw byte", typeBody("! \"m\" id != \"\\xff\xfe\""), "\xff\xfe", []string{badString, invalidUTF8}},
		{"expression: a raw invalid byte", typeBody("! \"m\" id != \"a\xffb\""), "", []string{invalidUTF8}},
		{"expression: a malformed escape and a raw byte", typeBody("! \"m\" id != \"\\xZZ\xff\""), "", []string{"E_INVALID_INVARIANT invalid string literal: invalid syntax", invalidUTF8}},
		{"expression: a refused literal as an operand of +", typeBody("! \"m\" id + \"a\x00\" == \"x\""), "", []string{strayNUL}},
		{"expression: an invalid byte as an operand of +", typeBody("! \"m\" id + \"a\xff\" == \"x\""), "", []string{invalidUTF8}},
		{"expression: an escape not UTF-8 as an operand of +", typeBody(`! "m" id + "\xff" == "x"`), "\xff", []string{badString}},
		{"enum: a raw lead byte, an escape completing it, and an escape that breaks", typeBody("e Enum[\"\xc3\\xa9\\xff\", \"b\"]"), "\xc3\xa9\xff", []string{badValue, invalidUTF8}},
		{"messages: two raw invalid messages", typeBody("! \"\xff\" id != \"\"", "! \"\xfe\" id == \"\""), "", []string{invalidUTF8, invalidUTF8}},
		{"message: raw invalid, expression literal out of range", typeBody("! \"\xff\" id == 99999999999999999999"), "", []string{invalidUTF8, outOfRange}},
		// The literal is of no known kind, so its own issue is its one break. Inherited definitions conflict
		// only when no value would make them all one.
		{"expression: a literal out of range in a duplicate invariant", typeBody("! \"m\" id != \"\"", "! \"m\" id == 99999999999999999999"), "", []string{`E_DUPLICATE_INVARIANT type "T" declares invariant "m" twice`, outOfRange}},
		{"expression: a literal out of range beside an unknown property", typeBody("! \"m\" nosuch < 99999999999999999999"), "", []string{`E_UNKNOWN_PROPERTY unknown property "nosuch" in invariant "m" on type "T"`, outOfRange}},
		{"expression: a literal out of range beside a type fault", typeBody("n Integer", "! \"m\" (n -> Upper) == \"x\" && n < 99999999999999999999"), "", []string{`E_INVALID_INVARIANT Upper takes a string, and its receiver is not one in invariant "m" on type "T"`, outOfRange}},
		{"expression: a literal out of range under an empty message", typeBody("! \"\" id == 99999999999999999999"), "", []string{`E_INVALID_INVARIANT invariant message must not be empty in type "T"`, outOfRange}},
		{"expression: an inherited string with no value against a written nil", "schema \"s\"\nabstract type P {\n\tn Integer\n\tname String\n\t! \"m\" name == \"\xff\"\n}\nabstract type Q {\n\tn Integer\n\tname String\n\t! \"m\" name == nil\n}\ntype T extends P, Q {\n\tid String primary\n}\n", "", []string{invalidUTF8, `E_INVARIANT_CONFLICT type "T" inherits definitions of invariant "m" with different expressions, "name == \"\xff\"" and "name == nil"; expressions are compared structurally`}},
		{"expression: an inherited integer and float, each with no value", "schema \"s\"\nabstract type P {\n\tn Integer\n\tname String\n\t! \"m\" n == 99999999999999999999\n}\nabstract type Q {\n\tn Integer\n\tname String\n\t! \"m\" n == 1.0e999\n}\ntype T extends P, Q {\n\tid String primary\n}\n", "", []string{outOfRange, `E_INVALID_INVARIANT invalid float literal: strconv.ParseFloat: parsing "1.0e999": value out of range`, `E_INVARIANT_CONFLICT type "T" inherits definitions of invariant "m" with different expressions, "n == 99999999999999999999" and "n == 1.0e999"; expressions are compared structurally`}},
		{"expression: an inherited string with no value against a string", "schema \"s\"\nabstract type P {\n\tn Integer\n\tname String\n\t! \"m\" name == \"\xff\"\n}\nabstract type Q {\n\tn Integer\n\tname String\n\t! \"m\" name == \"x\"\n}\ntype T extends P, Q {\n\tid String primary\n}\n", "", []string{invalidUTF8}},
		{"expression: a string with no value as an operand of + beside a number", typeBody("n Integer", "! \"m\" \"\xff\" + n == \"x\""), "", []string{invalidUTF8}},
		{"expression: an integer with no value indexed", typeBody("! \"m\" 99999999999999999999[0] == 1"), "", []string{outOfRange}},
		{"expression: a string with no value right of in", typeBody("! \"m\" id in \"\xff\""), "", []string{invalidUTF8}},
		{"expression: an inherited string against a string with no value", "schema \"s\"\nabstract type P {\n\tn Integer\n\tname String\n\t! \"m\" name == \"x\"\n}\nabstract type Q {\n\tn Integer\n\tname String\n\t! \"m\" name == \"\xff\"\n}\ntype T extends P, Q {\n\tid String primary\n}\n", "", []string{invalidUTF8}},
		{"expression: an inherited integer with no value in both", "schema \"s\"\nabstract type P {\n\tn Integer\n\tname String\n\t! \"m\" n == 99999999999999999999\n}\nabstract type Q {\n\tn Integer\n\tname String\n\t! \"m\" n == 99999999999999999999\n}\ntype T extends P, Q {\n\tid String primary\n}\n", "", []string{outOfRange, outOfRange}},
		{"expression: an inherited list holding a string with no value against a list", "schema \"s\"\nabstract type P {\n\tn Integer\n\tname String\n\t! \"m\" name in [\"a\", \"\xff\"]\n}\nabstract type Q {\n\tn Integer\n\tname String\n\t! \"m\" name in [\"a\", \"b\"]\n}\ntype T extends P, Q {\n\tid String primary\n}\n", "", []string{invalidUTF8}},
		{"expression: an inherited list holding a string with no value against a shorter list", "schema \"s\"\nabstract type P {\n\tn Integer\n\tname String\n\t! \"m\" name in [\"a\", \"\xff\"]\n}\nabstract type Q {\n\tn Integer\n\tname String\n\t! \"m\" name in [\"a\"]\n}\ntype T extends P, Q {\n\tid String primary\n}\n", "", []string{invalidUTF8, `E_INVARIANT_CONFLICT type "T" inherits definitions of invariant "m" with different expressions, "name in [\"a\", \"\xff\"]" and "name in [\"a\"]"; expressions are compared structurally`}},
		{"expression: an inherited integer with no value against a property", "schema \"s\"\nabstract type P {\n\tn Integer\n\tname String\n\t! \"m\" n == 99999999999999999999\n}\nabstract type Q {\n\tn Integer\n\tname String\n\t! \"m\" n == n\n}\ntype T extends P, Q {\n\tid String primary\n}\n", "", []string{outOfRange, `E_INVARIANT_CONFLICT type "T" inherits definitions of invariant "m" with different expressions, "n == 99999999999999999999" and "n == n"; expressions are compared structurally`}},
		{"expression: a regex with no value as an operand of +", typeBody("! \"m\" id + /(/ == \"x\""), "", []string{"E_INVALID_INVARIANT invalid regexp literal: error parsing regexp: missing closing ): `(`"}},
		{"expression: a regex with no value piped where no pattern goes", typeBody("! \"m\" (/(/ -> Len) > 0"), "", []string{"E_INVALID_INVARIANT invalid regexp literal: error parsing regexp: missing closing ): `(`"}},
		{"expression: an inherited written nil against a string with no value", "schema \"s\"\nabstract type P {\n\tn Integer\n\tname String\n\t! \"m\" name == nil\n}\nabstract type Q {\n\tn Integer\n\tname String\n\t! \"m\" name == \"\xff\"\n}\ntype T extends P, Q {\n\tid String primary\n}\n", "", []string{invalidUTF8, `E_INVARIANT_CONFLICT type "T" inherits definitions of invariant "m" with different expressions, "name == nil" and "name == \"\xff\""; expressions are compared structurally`}},
		{"expression: an inherited integer with no value against a float", "schema \"s\"\nabstract type P {\n\tn Integer\n\tname String\n\t! \"m\" n == 99999999999999999999\n}\nabstract type Q {\n\tn Integer\n\tname String\n\t! \"m\" n == 1.5\n}\ntype T extends P, Q {\n\tid String primary\n}\n", "", []string{outOfRange, `E_INVARIANT_CONFLICT type "T" inherits definitions of invariant "m" with different expressions, "n == 99999999999999999999" and "n == 1.5"; expressions are compared structurally`}},
		{"expression: an inherited call argument with no value against a string argument", "schema \"s\"\nabstract type P {\n\tn Integer\n\tname String\n\t! \"m\" (name -> Default(\"\xff\")) == \"a\"\n}\nabstract type Q {\n\tn Integer\n\tname String\n\t! \"m\" (name -> Default(\"x\")) == \"a\"\n}\ntype T extends P, Q {\n\tid String primary\n}\n", "", []string{invalidUTF8}},
		{"expression: an inherited call argument with no value against a nil argument", "schema \"s\"\nabstract type P {\n\tn Integer\n\tname String\n\t! \"m\" (name -> Default(\"\xff\")) == \"a\"\n}\nabstract type Q {\n\tn Integer\n\tname String\n\t! \"m\" (name -> Default(nil)) == \"a\"\n}\ntype T extends P, Q {\n\tid String primary\n}\n", "", []string{invalidUTF8, `E_INVARIANT_CONFLICT type "T" inherits definitions of invariant "m" with different expressions, "(name -> Default(\"\xff\")) == \"a\"" and "(name -> Default(nil)) == \"a\""; expressions are compared structurally`}},
		{"expression: an inherited call argument with no value against no argument", "schema \"s\"\nabstract type P {\n\tn Integer\n\tname String\n\t! \"m\" (name -> Default(\"\xff\")) == \"a\"\n}\nabstract type Q {\n\tn Integer\n\tname String\n\t! \"m\" (name -> Default()) == \"a\"\n}\ntype T extends P, Q {\n\tid String primary\n}\n", "", []string{invalidUTF8, `E_INVALID_INVARIANT Default requires at least 1 argument(s) in invariant "m" on type "Q"`, `E_INVARIANT_CONFLICT type "T" inherits definitions of invariant "m" with different expressions, "(name -> Default(\"\xff\")) == \"a\"" and "(name -> Default()) == \"a\""; expressions are compared structurally`}},
		{"expression: three inherited definitions, the one with no value first", "schema \"s\"\nabstract type S {\n\tx Integer\n\t! \"m\" x == 99999999999999999999\n}\nabstract type A {\n\tx Integer\n\t! \"m\" x == 1\n}\nabstract type C {\n\tx Integer\n\t! \"m\" x == 2\n}\ntype D extends S, A, C {\n\tid String primary\n}\n", "", []string{outOfRange, `E_INVARIANT_CONFLICT type "D" inherits definitions of invariant "m" with different expressions, "x == 1" and "x == 2"; expressions are compared structurally`}},
		{"expression: three inherited definitions, the one with no value between", "schema \"s\"\nabstract type S {\n\tx Integer\n\t! \"m\" x == 99999999999999999999\n}\nabstract type A {\n\tx Integer\n\t! \"m\" x == 1\n}\nabstract type C {\n\tx Integer\n\t! \"m\" x == 2\n}\ntype D extends A, S, C {\n\tid String primary\n}\n", "", []string{outOfRange, `E_INVARIANT_CONFLICT type "D" inherits definitions of invariant "m" with different expressions, "x == 1" and "x == 2"; expressions are compared structurally`}},
		{"expression: an inherited view that gave a literal with no value its value", "schema \"s\"\nabstract type S {\n\tx Integer\n\t! \"m\" x == 99999999999999999999\n}\nabstract type A {\n\tx Integer\n\t! \"m\" x == 1\n}\nabstract type C {\n\tx Integer\n\t! \"m\" x == 2\n}\nabstract type M extends S, A {\n\tx Integer\n}\ntype D extends M, C {\n\tid String primary\n}\n", "", []string{outOfRange, `E_INVARIANT_CONFLICT type "D" inherits definitions of invariant "m" with different expressions, "x == 99999999999999999999" and "x == 2"; expressions are compared structurally`}},
		{"expression: three inherited call arguments, the one with no value first", "schema \"s\"\nabstract type S {\n\tx Integer\n\t! \"m\" (x -> Default(99999999999999999999)) == 1\n}\nabstract type A {\n\tx Integer\n\t! \"m\" (x -> Default(1)) == 1\n}\nabstract type C {\n\tx Integer\n\t! \"m\" (x -> Default(2)) == 1\n}\ntype D extends S, A, C {\n\tid String primary\n}\n", "", []string{outOfRange, `E_INVARIANT_CONFLICT type "D" inherits definitions of invariant "m" with different expressions, "(x -> Default(1)) == 1" and "(x -> Default(2)) == 1"; expressions are compared structurally`}},
		{"expression: an inherited view whose literal with no value is still open", "schema \"s\"\nabstract type S {\n\tx Integer\n\t! \"m\" x == 99999999999999999999\n}\nabstract type U {\n\tx Integer\n\t! \"m\" x == 99999999999999999999\n}\nabstract type C {\n\tx Integer\n\t! \"m\" x == 2\n}\nabstract type M extends S, U {\n\tx Integer\n}\ntype D extends M, C {\n\tid String primary\n}\n", "", []string{outOfRange, outOfRange}},
		{"expression: a literal out of range in an inherited conflict", "schema \"s\"\nabstract type P {\n\tn Integer\n\t! \"m\" n > 0\n}\nabstract type Q {\n\tn Integer\n\t! \"m\" n < 99999999999999999999\n}\ntype T extends P, Q {\n\tid String primary\n}\n", "", []string{outOfRange, `E_INVARIANT_CONFLICT type "T" inherits definitions of invariant "m" with different expressions, "n > 0" and "n < 99999999999999999999"; expressions are compared structurally`}},
		{"pattern: a raw invalid byte", typeBody("p Pattern[\"a\xff\"]"), "", []string{invalidUTF8}},
		{"pattern: a NUL", typeBody("p Pattern[\"c\x00\"]"), "", []string{strayNUL}},
		{"schema name: a raw invalid byte", "schema \"s\xff\"\ntype T {\n\tid String primary\n}\n", "", []string{invalidUTF8}},
		{"import: a raw invalid path with an alias, used", "schema \"s\"\nimport \"./\xff\" as b\ntype T {\n\tid String primary\n\tk b.K\n\t--> REL (one) b.U\n}\n", "", []string{invalidUTF8}},
		{"import: a raw invalid path with no alias", "schema \"s\"\nimport \"./\xff\"\ntype T {\n\tid String primary\n}\n", "", []string{invalidUTF8}},
		{"import: a raw invalid path with no alias, and a reference through n", "schema \"s\"\nimport \"./\xff\"\ntype T {\n\tid String primary\n\tk n.K\n}\n", "", []string{invalidUTF8, `E_UNKNOWN_TYPE unknown type "n.K" in datatype reference: no import declared with alias "n"`}},
		{"import: a raw NUL path with an alias", "schema \"s\"\nimport \"./a\x00\" as b\ntype T {\n\tid String primary\n\tk b.K\n}\n", "", []string{strayNUL}},
		{"import: a raw mark path with an alias", "schema \"s\"\nimport \"./a\uFEFF\" as b\ntype T {\n\tid String primary\n\tk b.K\n}\n", "", []string{strayMark}},
		// An escape whose value is not UTF-8: no text the source rules refuse.
		{"enum: one escape not UTF-8 of two", typeBody(`e Enum["\xff", "b"]`), "\xff", []string{badValue}},
		{"enum: two escapes not UTF-8", typeBody(`e Enum["\xff", "\xfe"]`), "\xff", []string{badValue, badValue}},
		{"enum: one escape not UTF-8 alone", typeBody(`e Enum["\xff"]`), "\xff", []string{oneValue, badValue}},
		{"enum: an escape not UTF-8 and a repeat", typeBody(`e Enum["a", "a", "\xff"]`), "\xff", []string{`E_INVALID_CONSTRAINT duplicate enum value "a"`, badValue}},
		{"datatype: one escape not UTF-8 of two", "schema \"s\"\ntype E = Enum[\"\\xff\", \"b\"]\ntype T {\n\tid String primary\n\te E\n}\n", "\xff", []string{badValue}},
		{"import: an escape not UTF-8 with an alias, used", "schema \"s\"\nimport \"./d\\xff\" as d\ntype T {\n\tid String primary\n\tk d.K\n}\n", "d\xff", []string{badPath}},
		{"import: an escape not UTF-8 with no alias", "schema \"s\"\nimport \"./d\\xff\"\ntype T {\n\tid String primary\n}\n", "d\xff", []string{badPath}},
		{"message: an escape not UTF-8, expression literal out of range", typeBody(`! "\xff" id == 99999999999999999999`), "\xff", []string{badMessage}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			got := loadIssues(t, row.source, nil)
			assert.Equal(t, row.want, got, "%s %s", strings.Join(got, "\n  "), strings.Join(row.want, "\n  "))
			atTheBytes := 0
			escapeBreaks := false
			for _, issue := range row.want {
				switch {
				case issue == invalidUTF8 || issue == strayMark || issue == strayNUL:
					atTheBytes++
				case strings.Contains(issue, "the value its escapes write is not valid UTF-8"):
					escapeBreaks = true
				}
			}
			assert.Equal(t, refusedRuns(row.source), atTheBytes)
			if row.written != "" {
				assert.NotEqual(t, utf8.ValidString(row.written), escapeBreaks, "an escape diagnostic is wanted exactly when the bytes written, %q, are not UTF-8", row.written)
			}
		})
	}
}

// The sibling is named with U+FFFD, the character that would stand in for the byte, and does not compile.
func TestLoad_ARefusedImportPathIsNotLookedUp(t *testing.T) {
	t.Parallel()
	source := "schema \"s\"\nimport \"./\xff\" as b\ntype T {\n\tid String primary\n}\n"
	got := loadIssues(t, source, map[string]string{"\uFFFD.yammm": "this is no schema\n"})
	assert.Equal(t, []string{invalidUTF8}, got, strings.Join(got, "\n  "))
}

// testdata/source_text_v0210.tsv holds the issues the v0.21.0 release reported for each source. The rows
// named in moved differ, each by a rule the row states.
func TestLoad_ASourceWithNoRefusedTextAnswersAsV0210(t *testing.T) {
	t.Parallel()
	const (
		noAlias   = `E_UNKNOWN_TYPE unknown type "d.K" in datatype reference: no import declared with alias "d"`
		noFile    = `E_IMPORT_RESOLVE cannot read import "./nope": import file "nope.yammm" not found; module root <dir>, defaulted to the entry schema's directory`
		oneValue  = "E_INVALID_CONSTRAINT enum must have at least two values (got 1)"
		noValue   = "E_INVALID_CONSTRAINT enum must have at least two values (got 0)"
		comma     = `E_SYNTAX unexpected token "," in a type body`
		lossy     = `W_TIMESTAMP_LOSSY_FORMAT timestamp format "2006-01-02" cannot represent an instant: a value stored through it loses its UTC offset, its fractional second, or both`
		badEscape = "E_SYNTAX invalid timestamp format: unquote string: invalid syntax"
		bracket   = `E_SYNTAX unexpected token "[" in a type body`
	)
	// A move with every set replaces the whole of v0.21.0's answer by added.
	type move struct {
		gone, added []string
		every       bool
	}
	moved := map[string]move{
		// The minimum counts every value the source wrote, so a value
		// dropped for its own fault draws its own diagnostic alone.
		"plain: enum with a malformed escape of two": {gone: []string{oneValue}},
		"plain: enum with a malformed escape alone":  {gone: []string{noValue}, added: []string{oneValue}},
		"plain: enum with a repeat":                  {gone: []string{oneValue}},
		"plain: enum with an empty value":            {gone: []string{oneValue}},
		// An import whose path has no value still declares its alias.
		"plain: an import with a malformed escape, used": {gone: []string{noAlias}},
		// A relative path names the same file under every root.
		"plain: an import that names no file": {gone: []string{noFile + "; a yammm.mod in an ancestor directory would widen resolution"}, added: []string{noFile}},
		// Pattern takes one pattern, so the comma is a token the grammar does
		// not match.
		"plain: pattern of two":                            {every: true, added: []string{comma}},
		"plain: pattern of three":                          {every: true, added: []string{comma}},
		"plain: pattern of three, one not compiling":       {every: true, added: []string{comma}},
		"plain: pattern of three, one a malformed escape":  {every: true, added: []string{comma}},
		"plain: pattern of four, one not compiling":        {every: true, added: []string{comma}},
		"surrogate: first of two":                          {every: true, added: []string{comma}},
		"surrogate: first of three":                        {every: true, added: []string{comma}},
		"surrogate: second of three":                       {every: true, added: []string{comma}},
		"surrogate: third of three":                        {every: true, added: []string{comma}},
		"surrogate: two of three":                          {every: true, added: []string{comma}},
		"surrogate: one of three beside one not compiling": {every: true, added: []string{comma}},
		"surrogate: one of four beside one not compiling":  {every: true, added: []string{comma}},
		// Timestamp takes no format, so the bracket is a token the grammar
		// does not match.
		"plain: timestamp with a lossy layout":     {gone: []string{lossy}, added: []string{bracket}},
		"plain: timestamp with a malformed escape": {gone: []string{badEscape}, added: []string{bracket}},
	}
	data, err := os.ReadFile("testdata/source_text_v0210.tsv")
	require.NoError(t, err)
	seen := 0
	for line := range strings.Lines(string(data)) {
		cells := strings.Split(strings.TrimSuffix(line, "\n"), "\t")
		require.Len(t, cells, 3, line)
		name := cells[0]
		source, err := strconv.Unquote(cells[1])
		require.NoError(t, err, name)
		joined, err := strconv.Unquote(cells[2])
		require.NoError(t, err, name)
		require.Zero(t, refusedRuns(source), "%s: the source holds text the source rules refuse", name)
		var want []string
		if joined != "" {
			want = strings.Split(joined, "\n")
		}
		m := moved[name]
		if m.every {
			want = nil
		}
		for _, gone := range m.gone {
			at := slices.Index(want, gone)
			require.GreaterOrEqual(t, at, 0, "%s: v0.21.0 did not report %q", name, gone)
			want = slices.Delete(want, at, at+1)
		}
		want = append(want, m.added...)
		seen++
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := loadIssues(t, source, nil)
			slices.Sort(got)
			slices.Sort(want)
			assert.Equal(t, want, got)
		})
	}
	assert.GreaterOrEqual(t, seen, 30, "the whole table")
}

// A backslash before a raw newline must not extend the literal onto the next line.
func TestLoad_RegexLiteralCannotCrossALine(t *testing.T) {
	t.Parallel()
	_, err := schema.LoadString(t.Context(), "schema \"s\"\n\ntype T {\n\tid String primary\n\tcode String\n\t! \"code shape\" code =~ /a\\\nb/\n}\n", "re.yammm")
	require.ErrorIs(t, err, schema.E_SYNTAX)
}

// escaped writes every byte of v as a \xHH escape, so the DSL can write any byte string as a literal, whether
// or not it then accepts it.
func escaped(v string) string {
	var b strings.Builder
	for i := range len(v) {
		fmt.Fprintf(&b, `\x%02x`, v[i])
	}
	return b.String()
}

// jsonKeeps reports whether v survives a JSON round trip byte for byte, which every generator and wire a
// string value reaches requires of it.
func jsonKeeps(t *testing.T, v string) bool {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	var back string
	require.NoError(t, json.Unmarshal(b, &back))
	return back == v
}

// The second reading is encoding/json, which writes back unchanged every valid UTF-8 string and no other.
func TestStringValues_TheDSLAcceptsWhatJSONKeeps(t *testing.T) {
	values := []string{"café", "a\xffb", "a\xe2\x82", "\xc3", "a\x00b", "a\uFEFFb", "\U0001F600"}
	places := []struct {
		name string
		dsl  func(lit string) string
	}{
		{"enum value", func(lit string) string {
			return "schema \"s\"\n\ntype Car {\n\tid String primary\n\tk Enum[\"" + lit + "\", \"zz\"]\n}\n"
		}},
		{"invariant message", func(lit string) string {
			return "schema \"s\"\n\ntype Car {\n\tid String primary\n\t! \"" + lit + "\" id != \"x\"\n}\n"
		}},
		{"expression literal", func(lit string) string {
			return "schema \"s\"\n\ntype Car {\n\tid String primary\n\t! \"m\" id != \"" + lit + "\"\n}\n"
		}},
	}
	for _, place := range places {
		for _, v := range values {
			t.Run(fmt.Sprintf("%s %q", place.name, v), func(t *testing.T) {
				want := jsonKeeps(t, v)
				_, err := schema.LoadString(context.Background(), place.dsl(escaped(v)), "s.yammm")
				assert.Equal(t, want, err == nil, "%q: %v", v, err)
			})
		}
	}
}

func TestLoad_RefusesADocHoldingWhatTheSourceRulesRefuse(t *testing.T) {
	for _, doc := range []string{"a\uFEFFb", "a\x00b", "a\xffb", "a\xe2\x82"} {
		src := "schema \"s\"\n\n/* " + doc + " */\ntype Car {\n\tid String primary\n}\n"
		_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
			return schema.LoadString(context.Background(), src, "s.yammm", schema.WithWarnings(warn))
		})
		assert.True(t, res.HasCode(schema.E_SYNTAX), "the DSL loads a doc comment holding %q: %s", doc, res.String())
	}
}

// The escape compiles under regexp.Compile and matches no string.
func TestPattern_ASurrogateEscapeLoads(t *testing.T) {
	c := constraintOf(t, `Pattern["a\\x{D800}"]`)
	assert.NoError(t, schema.CheckConstraint(c))
}

// multibyteSource holds ASCII, two-byte Greek, three-byte kanji and a four-byte emoji. Names stay ASCII,
// since the language admits no others.
var multibyteSource = testdataSchema("nihongo")

func TestSpans_TokenOffsetsAreBytes(t *testing.T) {
	t.Parallel()
	for _, tok := range parse.Lex(multibyteSource) {
		assert.Equal(t, tok.Value, multibyteSource[tok.Start:tok.End], "%s %d %d", tok.Kind, tok.Start, tok.End)
	}
}

// Every token after the wide runes must sit at a byte offset the rune index does not reach, or the test above
// would pass on a byte-blind lexer too.
func TestSpans_ByteOffsetsAreNotRuneIndices(t *testing.T) {
	t.Parallel()
	toks := parse.Lex(multibyteSource)
	last := toks[len(toks)-1]

	runes := utf8.RuneCountInString(multibyteSource[:last.Start])
	assert.Less(t, runes, last.Start, "the fixture must tell a byte offset from a rune index")
}

func TestSpans_EndIsExclusive(t *testing.T) {
	t.Parallel()
	file, issues := parse.Parse([]byte(multibyteSource), yammmtest.Must(location.NewSourceID("m.yammm")))
	require.Empty(t, issues)

	span := file.Types[0].Properties[1].Constraint.EnumLits[0].Span
	width := span.End.Offset - span.Start.Offset
	assert.Equal(t, len(`"日"`), width, "End is exclusive")
	assert.Equal(t, `"日"`, multibyteSource[span.Start.Offset:span.End.Offset])
}

// A three-byte rune precedes the second enum value on its own line, the only shape where the byte and rune
// counts disagree.
func TestSpans_ColumnsCountRunes(t *testing.T) {
	t.Parallel()
	file, issues := parse.Parse([]byte(multibyteSource), yammmtest.Must(location.NewSourceID("m.yammm")))
	require.Empty(t, issues)

	var status *parse.Property
	for _, decl := range file.Types {
		for _, prop := range decl.Properties {
			if prop.Name == "status" {
				status = prop
			}
		}
	}
	require.NotNil(t, status, "the two-value enum property did not parse")
	require.NotNil(t, status.Constraint, "the two-value enum property did not parse")
	require.Len(t, status.Constraint.EnumLits, 2, "the two-value enum property did not parse")

	span := status.Constraint.EnumLits[1].Span
	line := lineOf(multibyteSource, span.Start.Line)
	byteInLine := strings.Index(line, `"🎉"`)
	wantColumn := utf8.RuneCountInString(line[:byteInLine]) + 1

	assert.Equal(t, wantColumn, span.Start.Column)
	assert.NotEqual(t, wantColumn, byteInLine+1, "the fixture must tell a rune column from a byte column")
}

// A formatter reads whitespace and comments from the lexical stream, since the node tree does not carry them.
func TestSpans_LexElidesNothing(t *testing.T) {
	t.Parallel()
	seen := make(map[string]bool)
	for _, tok := range parse.Lex(multibyteSource) {
		seen[tok.Kind] = true
	}
	for _, kind := range []string{"WS", "SL_COMMENT", "STRING", "UC_WORD", "LC_WORD"} {
		assert.True(t, seen[kind], "Lex elided %s; the un-elided stream must carry it", kind)
	}
	assert.False(t, seen["EOF"], "Lex returned an EOF token; the stream ends without one")
}

// The newline belongs to the whitespace that follows, so a formatter can re-indent without eating it.
func TestSpans_LineCommentExcludesItsNewline(t *testing.T) {
	t.Parallel()
	var found bool
	for _, tok := range parse.Lex(multibyteSource) {
		if tok.Kind != "SL_COMMENT" {
			continue
		}
		found = true
		assert.False(t, strings.ContainsAny(tok.Value, "\r\n"), "SL_COMMENT %q contains a line break", tok.Value)
	}
	require.True(t, found, "fixture carries no line comment")
}

// The LSP converts the byte offset to an editor range.
func TestSpans_DiagnosticSpansSliceBackToSource(t *testing.T) {
	t.Parallel()
	src := multibyteSource + "type Broken {\n\tx Vector[0]\n}\n"
	_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadString(context.Background(), src, "m.yammm", schema.WithWarnings(warn))
	})

	var checked int
	for iss := range res.Issues() {
		span := iss.Span()
		if span.IsZero() {
			continue
		}
		if !assert.True(t, span.Start.IsValid(), "%s span has no byte offset: %v", iss.Code(), span) ||
			!assert.True(t, 0 <= span.Start.Offset && span.Start.Offset <= span.End.Offset && span.End.Offset <= len(src),
				"%s span [%d,%d) is out of range for a %d-byte source", iss.Code(), span.Start.Offset, span.End.Offset, len(src)) {
			continue
		}
		assert.True(t, utf8.ValidString(src[span.Start.Offset:span.End.Offset]), "%s span [%d,%d) splits a rune", iss.Code(), span.Start.Offset, span.End.Offset)
		checked++
	}
	require.NotZero(t, checked, "no span-bearing diagnostic to check")
}

func lineOf(src string, line int) string {
	lines := strings.Split(src, "\n")
	if line < 1 || line > len(lines) {
		return ""
	}
	return lines[line-1]
}
