package markdown

import (
	"slices"
	"strings"
	"testing"
)

func marshalSources(t *testing.T, sources map[string]string) string {
	t.Helper()
	m := make(map[string][]byte, len(sources))
	for name, src := range sources {
		m[name] = []byte(src)
	}
	out, err := Marshal(loadSources(t, m))
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	return string(out)
}

func assertLines(t *testing.T, doc string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains("\n"+doc, "\n"+w+"\n") {
			t.Errorf("document has no line %q:\n%s", w, doc)
		}
	}
}

func assertAbsent(t *testing.T, doc string, unwanted ...string) {
	t.Helper()
	for _, u := range unwanted {
		if strings.Contains(doc, u) {
			t.Errorf("document holds %q:\n%s", u, doc)
		}
	}
}

// A type the entry imports directly is written alias.Name, the name a data file uses. One it reaches only
// through another import is written "Name (schema)", never as a tag.
func TestMarshal_ImportedTypeIsNamedByTheEntrysTag(t *testing.T) {
	t.Parallel()

	doc := marshalSources(t, map[string]string{
		"entry.yammm": `schema "app"

import "common.yammm" as c

type Order {
	id String primary
	--> BUYER (one) c.Person
}
`,
		"common.yammm": `schema "common"

import "base.yammm" as b

type Person extends b.Named {
	id String primary
}
`,
		"base.yammm": `schema "base"

abstract type Named {
	name String
}
`,
	})

	assertLines(t, doc,
		"### c.Person",
		"### Named (base)",
		"-   `--> BUYER (one)` [c.Person](#cperson)",
		"Extends: [Named (base)](#named-base).",
		"| `name` | `String` | from Named (base) |  |",
		`    class c_Person["c.Person"] {`,
		`    class Named__base_["Named#32;#40;base#41;"] {`,
		"    Order --> c_Person : BUYER (one)",
		"    Named__base_ <|-- c_Person",
	)
	assertAbsent(t, doc, "common.Person", "base.Named", "b.Named")
}

// The entry and its import each declare a Shared, and T's bare "Shared" names the entry's own.
func TestMarshal_ExtendsResolvesInTheDeclaringSchema(t *testing.T) {
	t.Parallel()

	doc := marshalSources(t, map[string]string{
		"entry.yammm": `schema "main"

import "b.yammm" as b

abstract type Shared {
	tag String
}

type T extends b.A, Shared {
	id String primary
}
`,
		"b.yammm": `schema "b"

abstract type Shared {
	z String
}

abstract type A extends Shared {
	y String
}
`,
	})

	assertLines(t, doc,
		"Extends: [b.A](#ba), [Shared](#shared).",
		"    Shared <|-- T",
		"    b_Shared <|-- b_A",
	)
	assertAbsent(t, doc, "b_Shared <|-- T")
}

// b.Shared is A's parent, and T names it again beside b.A.
func TestMarshal_ExtendsLinksAQualifiedAncestorAParentAlsoReaches(t *testing.T) {
	t.Parallel()

	doc := marshalSources(t, map[string]string{
		"entry.yammm": `schema "main"

import "b.yammm" as b

type T extends b.A, b.Shared {
	id String primary
}
`,
		"b.yammm": `schema "b"

abstract type Shared {
	z String
}

abstract type A extends Shared {
	y String
}
`,
	})

	assertLines(t, doc,
		"Extends: [b.A](#ba), [b.Shared](#bshared).",
		"    b_A <|-- T",
		"    b_Shared <|-- T",
	)
}

// "## Types" comes first and takes #types, so the type Types takes #types-1.
func TestMarshal_TypeNamedLikeASectionLinksItsOwnHeading(t *testing.T) {
	t.Parallel()

	out, err := Marshal(loadSchema(t, `schema "main"

type Types {
	id String primary
}

type Other {
	id String primary
	--> LINK (one) Types
}
`))
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	doc := string(out)
	assertLines(t, doc, "## Types", "### Types", "-   `--> LINK (one)` [Types](#types-1)")
	assertAbsent(t, doc, "](#types)")
}

func TestMarshal_SchemaNameIsWrittenLiterally(t *testing.T) {
	t.Parallel()

	doc := marshalSources(t, map[string]string{
		"entry.yammm": `schema "app_"

import "mid.yammm" as m

type Car {
	id String primary
	--> AT (one) m.Hub
}
`,
		"mid.yammm": `schema "mid"

import "odd.yammm" as o

type Hub {
	id String primary
	--> OWNER (one) o.Person
}
`,
		"odd.yammm": `schema "co_m__z_"

type Person {
	id String primary
}
`,
	})

	assertLines(t, doc,
		`# Schema app\_`,
		`## Schema co_m\_\_z\_`,
		`### Person (co_m\_\_z\_)`,
		"-   `--> OWNER (one)` [Person (co_m\\_\\_z\\_)](#person-co_m__z_)",
		`    class Person__co_m__z__["Person#32;#40;co_m#95;#95;z#95;#41;"] {`,
	)
}

// A class label writes every character but an ASCII letter or digit, a dot, and an underscore between two of
// them as an entity code. An edge label writes the multiplicity colon so too, because Mermaid's label token
// ends at a colon.
func TestMarshal_DiagramTextIsMermaidText(t *testing.T) {
	t.Parallel()

	doc := marshalSources(t, map[string]string{
		"entry.yammm": `schema "app"

import "mid.yammm" as m

type Car {
	id String primary
	--> AT (one) m.Hub
}
`,
		"mid.yammm": `schema "mid"

import "odd.yammm" as o

type Hub {
	id String primary
	--> OWNERS (one:many) o.Person
}
`,
		"odd.yammm": `schema "x_y__direction_LR"

type Person {
	id String primary
}
`,
	})

	assertLines(t, doc,
		"    class Person__x_y__direc_tion_LR_[\"Person#32;#40;x_y#95;#95;direction_LR#41;\"] {",
		"    m_Hub --> Person__x_y__direc_tion_LR_ : OWNERS (one#58;many)",
	)
}

// The entry's A_B keeps A_B and the imported A.B takes A_B_2.
func TestMarshal_MermaidClassIdsAreUnique(t *testing.T) {
	t.Parallel()

	doc := marshalSources(t, map[string]string{
		"entry.yammm": `schema "app"

import "a.yammm" as A

type A_B {
	id String primary
}

type Car {
	id String primary
	--> OWNER (one) A_B
	--> PART (one) A.B
}
`,
		"a.yammm": `schema "a"

type B {
	id String primary
}
`,
	})

	assertLines(t, doc,
		"    class A_B {",
		`    class A_B_2["A.B"] {`,
		"    Car --> A_B : OWNER (one)",
		"    Car --> A_B_2 : PART (one)",
	)
}

// A code span doubles no backslash, and a value a code span cannot carry exactly takes an entity-escaped
// <code> element.
func TestMarshal_TypeCellShowsTheConstraintAsDeclared(t *testing.T) {
	t.Parallel()

	out, err := Marshal(loadSchema(t, `schema "main"

type T {
	id String primary
	code Pattern["^\\d+$"]
	pipe Pattern["a|b\\|c"]
	kind Enum["a\"b", "x*y*z"]
}
`))
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	assertLines(t, string(out),
		"| `code` | `Pattern[\"^\\\\d+$\"]` |  |  |",
		"| `pipe` | <code>Pattern&#91;\"a\\|b&#92;&#92;\\|c\"&#93;</code> |  |  |",
		"| `kind` | `Enum[\"a\\\"b\", \"x*y*z\"]` |  |  |",
	)
}

// A heading a doc comment writes as raw HTML is text and takes no anchor, so "### Nested" keeps its slug.
func TestMarshal_AnchorsAreGitHubs(t *testing.T) {
	t.Parallel()

	nested := marshalString(t, "schema \"s\"\n/* <h2><div><h3>Nested</h3>tail</div></h2> */\ntype A {\n  id String primary\n  --> TO (one) Nested\n}\ntype Nested {\n  id String primary\n}\n")
	assertLines(t, nested, "\\<h2>\\<div>\\<h3>Nested\\</h3>tail\\</div>\\</h2>", "-   `--> TO (one)` [Nested](#nested)")
	assertAbsent(t, nested, "#nested-1")
}

// A type whose doc comment holds a heading of the type's own name keeps its slug's anchor, and that heading
// takes the next.
func TestMarshal_ATypesOwnDocHeadingTakesTheAnchorAfterIt(t *testing.T) {
	t.Parallel()

	doc := marshalString(t, "schema \"s\"\ntype A {\n  id String primary\n  --> TO (one) B\n}\n/* # B */\ntype B {\n  id String primary\n}\n")
	assertLines(t, doc, "-   `--> TO (one)` [B](#b)")
	assertAbsent(t, doc, "(#b-1)")
}

// Ob keeps "ob", so o.B, whose heading slugs alike, is linked at #ob-1.
func TestMarshal_HTMLADocCommentLeavesOpenLosesNoHeading(t *testing.T) {
	t.Parallel()

	doc := marshalSources(t, map[string]string{
		"entry.yammm": "schema \"s\"\n\nimport \"o.yammm\" as o\n\n/* <div>\n<select><option x=\" */\ntype A {\n\tid String primary\n\t--> TO (one) Ob\n}\n\ntype Ob {\n\tid String primary\n}\n",
		"o.yammm":     "/* <div>\n<i x=\"1\"><input> */\nschema \"o\"\n\ntype B {\n\tid String primary\n\t--> LOOP (one) B\n}\n",
	})
	assertLines(t, doc, "-   `--> TO (one)` [Ob](#ob)", "-   `--> LOOP (one)` [o.B](#ob-1)")
}

// The doc comment's raw HTML is escaped first, which opens the fence an HTML block held, and then that fence
// is closed.
func TestMarshal_AFenceAnHTMLBlockHidesIsClosed(t *testing.T) {
	t.Parallel()

	doc := marshalSources(t, map[string]string{
		"entry.yammm": "schema \"s\"\n\n/* <b>\n```\n</b> */\ntype A {\n\tid String primary\n\t--> TO (one) B\n}\n\ntype B {\n\tid String primary\n}\n",
	})
	assertLines(t, doc, "\\<b>", "```", "</b>", "### B", "-   `--> TO (one)` [B](#b)")
	md := newParser()
	heads, err := documentHeadings(md, parseDocument(md, []byte(doc)), []byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(heads, func(h parsedHeading) bool { return h.text == "B" }) {
		t.Errorf("the document reads no heading B:\n%s", doc)
	}
}
