package markdown

import (
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
)

// diagramIDs matches the class ids a class line or an edge line of the diagram names.
var diagramIDs = regexp.MustCompile(`(?m)^    (?:class ([A-Za-z0-9_]+)|([A-Za-z0-9_]+) (?:<\|--|-->|\*--) ([A-Za-z0-9_]+))`)

// Mermaid reads a line ending in "direction" and a next line starting LR as a direction statement, which here
// would turn the diagram and drop both edges.
func TestMarshal_NoClassIDHoldsDirection(t *testing.T) {
	t.Parallel()

	doc := marshal(t, loadTestdata(t, "mermaid/fixtures/redirection"))
	for _, m := range diagramIDs.FindAllStringSubmatch(doc, -1) {
		for _, id := range m[1:] {
			assert.NotContains(t, id, "direction")
		}
	}
	assertLines(t, doc,
		`    class Redirec_tion["Redirection"] {`,
		"    Base <|-- Redirec_tion",
		"    LRUCache --> Redirec_tion : TARGET (one)",
	)
}

// The label codes the two underscores between "dir" and "ection", so no reading of it holds a direction
// statement.
func TestMarshal_EntityCodesNeverSpellDirection(t *testing.T) {
	t.Parallel()

	doc := marshal(t, loadTestdata(t, "mermaid/fixtures/direction_label/main"))
	assertLines(t, doc, `    class Beacon__dir__ection_TB_["Beacon#32;#40;dir#95;#95;ection_TB#41;"] {`)
}

// Mermaid 11 reads a label as Markdown, and Mermaid's render rewrites the sequences it uses as entity
// placeholders.
func TestMarshal_ClassLabelHoldsNoSyntax(t *testing.T) {
	t.Parallel()

	doc := marshal(t, loadTestdata(t, "mermaid/fixtures/label_text/main"))
	assertLines(t, doc, `    class Mark__b__c__direc_tion_LR_["Mark#32;#40;b#95;#95;c#95;#95;direction_LR#41;"] {`)
}

// Mermaid reads "direction" and a direction keyword as a statement only outside a class body, so a member
// line needs no escape for it.
func TestMarshal_PropertyNamedDirectionIsAMember(t *testing.T) {
	t.Parallel()

	doc := marshal(t, loadSchema(t, `schema "s"

type LR = String[1, 2]

type Arrow {
	id String primary
	direction String
	heading LR
	wind_direction Integer
	--> POINTS (one) Winddirection
}

type Winddirection {
	id String primary
}

type Sign {
	id String primary
	direction LR
}
`))
	for _, want := range []string{
		"        direction String\n",
		"        direction LR\n",
		"        heading LR\n",
		"        wind_direction Integer\n",
		"    class Winddirec_tion[\"Winddirection\"] {\n",
		"    Arrow --> Winddirec_tion : POINTS (one)\n",
	} {
		assert.Contains(t, doc, want)
	}
}

// A class label writes every character but an ASCII letter or digit, a dot, and an underscore between two of
// them as an entity code. An edge label writes the multiplicity colon so too, because Mermaid's label token
// ends at a colon.
func TestMarshal_DiagramTextIsMermaidText(t *testing.T) {
	t.Parallel()

	doc := marshal(t, loadSources(t, map[string]string{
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
	}))

	assertLines(t, doc,
		"    class Person__x_y__direc_tion_LR_[\"Person#32;#40;x_y#95;#95;direction_LR#41;\"] {",
		"    m_Hub --> Person__x_y__direc_tion_LR_ : OWNERS (one#58;many)",
	)
}

// The entry's A_B and A_B_2 keep their IDs, and the imported A.B, whose name sanitizes to A_B, takes A_B_3.
func TestMarshal_MermaidClassIdsAreUnique(t *testing.T) {
	t.Parallel()

	doc := marshal(t, loadSources(t, map[string]string{
		"entry.yammm": `schema "app"

import "a.yammm" as A

type A_B {
	id String primary
}

type A_B_2 {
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
	}))

	assertLines(t, doc,
		"    class A_B {",
		"    class A_B_2 {",
		`    class A_B_3["A.B"] {`,
		"    Car --> A_B : OWNER (one)",
		"    Car --> A_B_3 : PART (one)",
	)
}

// A class ID is its display name with every character but an ASCII letter, a digit and an underscore written
// as an underscore, and with "direction" written "direc_tion". A label keeps an underscore only between two
// letters or digits.
func TestMarshal_AClassIDIsItsNameInMermaidsAlphabet(t *testing.T) {
	t.Parallel()

	doc := marshal(t, loadSources(t, map[string]string{
		"entry.yammm": "schema \"e\"\nimport \"r.yammm\" as redirection\nimport \"a.yammm\" as a_b\ntype Fuel_Type {\n\tid String primary\n}\ntype Direction {\n\tid String primary\n}\ntype Directiondirection {\n\tid String primary\n}\n",
		"r.yammm":     "schema \"r\"\ntype Directions {\n\tid String primary\n}\n",
		"a.yammm":     "schema \"a\"\ntype B9 {\n\tid String primary\n}\ntype Z0z {\n\tid String primary\n}\ntype C_2 {\n\tid String primary\n}\ntype C_ {\n\tid String primary\n}\n",
	}))
	assertLines(t, doc,
		"    class Fuel_Type {",
		"    class Direction {",
		`    class Directiondirec_tion["Directiondirection"] {`,
		`    class redirec_tion_Directions["redirection.Directions"] {`,
		`    class a_b_B9["a_b.B9"] {`,
		`    class a_b_Z0z["a_b.Z0z"] {`,
		`    class a_b_C_2["a_b.C_2"] {`,
		`    class a_b_C_["a_b.C#95;"] {`,
	)
}

// A class with no stereotype and no member of its own is one line, though members are on.
func TestMarshal_AClassWithNothingToListIsOneLine(t *testing.T) {
	t.Parallel()

	doc := marshal(t, loadSchema(t, "schema \"s\"\nabstract type A {\n\tid String primary\n}\ntype B extends A {\n}\n"))
	assertLines(t, doc, "    class B", "    A <|-- B")
}
