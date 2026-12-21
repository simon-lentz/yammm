package markdown

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

func TestMarshal_PanicsOnAZeroSchema(t *testing.T) {
	t.Parallel()
	assert.PanicsWithValue(t, "markdown.Marshal: zero Schema", func() { _, _ = Marshal(schema.Schema{}) })
}

func TestMarshal_Golden(t *testing.T) {
	cases := []struct {
		name string
		opts []Option
	}{
		{name: "scalars"},
		{name: "named"},
		{name: "relations"},
		{name: "edge_props"},
		{name: "inheritance"},
		{name: "abstract"},
		{name: "imports/main"},
		{name: "invariants"},
		{name: "docs"},
		{name: "escaping"},
		{name: "no_diagram", opts: []Option{WithClassDiagram(false)}},
		{name: "no_members", opts: []Option{WithClassMembers(false)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			yammmtest.Golden(t, tc.name+".md", []byte(marshal(t, loadTestdata(t, tc.name), tc.opts...)))
		})
	}
}

// Entry "County" and imported "co.Unty" both slug to "county".
func TestMarshal_SlugCollisionTakesGitHubSuffix(t *testing.T) {
	t.Parallel()

	doc := marshal(t, loadSources(t, map[string]string{
		"entry.yammm": `schema "geo"

import "co.yammm" as co

type County {
	id String primary
	--> PAIRED (one) co.Unty
}
`,
		"co.yammm": `schema "co"

type Unty {
	id String primary
}
`,
	}))
	assert.Contains(t, doc, "[co.Unty](#county-1)")
}

// A type the entry imports directly is written alias.Name, the name a data file uses. One it reaches only
// through another import is written "Name (schema)", never as a tag.
func TestMarshal_ImportedTypeIsNamedByTheEntrysTag(t *testing.T) {
	t.Parallel()

	doc := marshal(t, loadSources(t, map[string]string{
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
	}))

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
	assert.NotContains(t, doc, "common.Person")
	assert.NotContains(t, doc, "base.Named")
	assert.NotContains(t, doc, "b.Named")
}

// The entry and its import each declare a Shared, and T's bare "Shared" names the entry's own.
func TestMarshal_ExtendsResolvesInTheDeclaringSchema(t *testing.T) {
	t.Parallel()

	doc := marshal(t, loadSources(t, map[string]string{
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
	}))

	assertLines(t, doc,
		"Extends: [b.A](#ba), [Shared](#shared).",
		"    Shared <|-- T",
		"    b_Shared <|-- b_A",
	)
	assert.NotContains(t, doc, "b_Shared <|-- T")
}

// b.Shared is A's parent, and T names it again beside b.A.
func TestMarshal_ExtendsLinksAQualifiedAncestorAParentAlsoReaches(t *testing.T) {
	t.Parallel()

	doc := marshal(t, loadSources(t, map[string]string{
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
	}))

	assertLines(t, doc,
		"Extends: [b.A](#ba), [b.Shared](#bshared).",
		"    b_A <|-- T",
		"    b_Shared <|-- T",
	)
}

// "## Types" comes first and takes #types, so the type Types takes #types-1.
func TestMarshal_TypeNamedLikeASectionLinksItsOwnHeading(t *testing.T) {
	t.Parallel()

	doc := marshal(t, loadSchema(t, `schema "main"

type Types {
	id String primary
}

type Other {
	id String primary
	--> LINK (one) Types
}
`))
	assertLines(t, doc, "## Types", "### Types", "-   `--> LINK (one)` [Types](#types-1)")
	assert.NotContains(t, doc, "](#types)")
}

func TestMarshal_SchemaNameIsWrittenLiterally(t *testing.T) {
	t.Parallel()

	doc := marshal(t, loadSources(t, map[string]string{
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
	}))

	assertLines(t, doc,
		`# Schema app\_`,
		`## Schema co_m\_\_z\_`,
		`### Person (co_m\_\_z\_)`,
		"-   `--> OWNER (one)` [Person (co_m\\_\\_z\\_)](#person-co_m__z_)",
		`    class Person__co_m__z__["Person#32;#40;co_m#95;#95;z#95;#41;"] {`,
	)
}

// A heading a doc comment writes as raw HTML is text and takes no anchor, so "### Nested" keeps its slug.
func TestMarshal_AnchorsAreGitHubs(t *testing.T) {
	t.Parallel()

	nested := marshal(t, loadSchema(t, "schema \"s\"\n/* <h2><div><h3>Nested</h3>tail</div></h2> */\ntype A {\n  id String primary\n  --> TO (one) Nested\n}\ntype Nested {\n  id String primary\n}\n"))
	assertLines(t, nested, "\\<h2\\>\\<div\\>\\<h3\\>Nested\\</h3\\>tail\\</div\\>\\</h2\\>", "-   `--> TO (one)` [Nested](#nested)")
	assert.NotContains(t, nested, "#nested-1")
}

// A type whose doc comment holds a heading of the type's own name keeps its slug's anchor, and that heading
// takes the next.
func TestMarshal_ATypesOwnDocHeadingTakesTheAnchorAfterIt(t *testing.T) {
	t.Parallel()

	doc := marshal(t, loadSchema(t, "schema \"s\"\ntype A {\n  id String primary\n  --> TO (one) B\n}\n/* # B */\ntype B {\n  id String primary\n}\n"))
	assertLines(t, doc, "-   `--> TO (one)` [B](#b)")
	assert.NotContains(t, doc, "(#b-1)")
}

// Ob keeps "ob", so o.B, whose heading slugs alike, is linked at #ob-1.
func TestMarshal_HTMLADocCommentLeavesOpenLosesNoHeading(t *testing.T) {
	t.Parallel()

	doc := marshal(t, loadSources(t, map[string]string{
		"entry.yammm": "schema \"s\"\n\nimport \"o.yammm\" as o\n\n/* <div>\n<select><option x=\" */\ntype A {\n\tid String primary\n\t--> TO (one) Ob\n}\n\ntype Ob {\n\tid String primary\n}\n",
		"o.yammm":     "/* <div>\n<i x=\"1\"><input> */\nschema \"o\"\n\ntype B {\n\tid String primary\n\t--> LOOP (one) B\n}\n",
	}))
	assertLines(t, doc, "-   `--> TO (one)` [Ob](#ob)", "-   `--> LOOP (one)` [o.B](#ob-1)")
}

// A doc comment's heading takes its anchor in document order, so a type's section after it takes the next.
func TestMarshal_ADocCommentHeadingTakesItsAnchor(t *testing.T) {
	t.Parallel()

	doc := marshal(t, loadSchema(t, "schema \"s\"\n/* Intro.\n\n# B\n\nMore. */\ntype A {\n\tid String primary\n\t/* # B */\n\t--> TO (one) B\n}\ntype B {\n\tid String primary\n}\n"))
	require.Contains(t, doc, "\n#### B\n\nMore.\n")
	require.Contains(t, doc, "-   `--> TO (one)` [B](#b-2)\n\n    #### B\n")

	hashes := marshal(t, loadSchema(t, "schema \"s\"\n/* Intro.\n\n# B #\n\n# $B\n\nMore. */\ntype A {\n\tid String primary\n\t--> TO (one) B\n}\ntype B {\n\tid String primary\n}\n"))
	require.Contains(t, hashes, "\n#### B \\#\n\n#### <span>$</span>B\n")
	require.Contains(t, hashes, "[B](#b-1)")
}

// The alias www would otherwise make GitHub read www.Person as a link.
func TestMarshal_AnAliasIsSchemaText(t *testing.T) {
	t.Parallel()

	doc := marshal(t, loadSources(t, map[string]string{
		"entry.yammm": "schema \"e\"\nimport \"w.yammm\" as www\ntype T {\n  id String primary\n  --> AT (one) www.Person\n}\n",
		"w.yammm":     "schema \"w\"\ntype Person {\n  id String primary\n}\n",
	}))
	assertLines(t, doc, "### www<span></span>.Person", "-   `--> AT (one)` [www<span></span>.Person](#wwwperson)")
}
