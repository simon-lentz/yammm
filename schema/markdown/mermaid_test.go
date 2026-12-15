package markdown

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
)

func TestEmitClassDiagram_SingleSchema(t *testing.T) {
	t.Parallel()

	s := loadSchema(t, `schema "fleet"

type Tag = String [1, 20]

type Person {
	id UUID primary
	name String [1, 100] required
	age Integer [0, 150]
}

type Car {
	vin String primary
	color Enum["red", "green"]
	tag Tag
	--> OWNER (one) Person {
		since Date
	}
	*-> WHEELS (one:many) Wheel
}

part type Wheel {
	position Enum["FL", "FR", "RL", "RR"] required
}
`)
	g := newTestGenerator(t, s)
	g.emitClassDiagram(outlineEntry{md: "Class Diagram"})
	want := "## Class Diagram\n" +
		"\n" +
		"```mermaid\n" +
		"classDiagram\n" +
		"    direction TB\n" +
		"    class Person {\n" +
		"        id UUID\n" +
		"        name String\n" +
		"        age Integer\n" +
		"    }\n" +
		"    class Car {\n" +
		"        vin String\n" +
		"        color Enum\n" +
		"        tag Tag\n" +
		"    }\n" +
		"    class Wheel {\n" +
		"        <<Part>>\n" +
		"        position Enum\n" +
		"    }\n" +
		"    Car --> Person : OWNER (one)\n" +
		"    Car *-- Wheel : WHEELS (one#58;many)\n" +
		"```\n"
	if got := g.buf.String(); got != want {
		t.Errorf("diagram = %q, want %q", got, want)
	}
}

func TestEmitClassDiagram_MembersOff(t *testing.T) {
	t.Parallel()

	s := loadSchema(t, `schema "fleet"

abstract type Vehicle {
	vin String primary
	make String required
}

type Car extends Vehicle {
	color String
}

type Truck extends Vehicle {
}
`)
	g := newTestGenerator(t, s)
	g.cfg.classMembers = false
	g.emitClassDiagram(outlineEntry{md: "Class Diagram"})
	want := "## Class Diagram\n" +
		"\n" +
		"```mermaid\n" +
		"classDiagram\n" +
		"    direction TB\n" +
		"    class Vehicle {\n" +
		"        <<Abstract>>\n" +
		"    }\n" +
		"    class Car\n" +
		"    class Truck\n" +
		"    Vehicle <|-- Car\n" +
		"    Vehicle <|-- Truck\n" +
		"```\n"
	if got := g.buf.String(); got != want {
		t.Errorf("diagram = %q, want %q", got, want)
	}
}

func TestEmitClassDiagram_InheritanceAndAbstract(t *testing.T) {
	t.Parallel()

	s := loadSchema(t, `schema "fleet"

abstract type Vehicle {
	vin String primary
	make String required
}

type Car extends Vehicle {
	color String
}

type Truck extends Vehicle {
}
`)
	g := newTestGenerator(t, s)
	g.emitClassDiagram(outlineEntry{md: "Class Diagram"})
	want := "## Class Diagram\n" +
		"\n" +
		"```mermaid\n" +
		"classDiagram\n" +
		"    direction TB\n" +
		"    class Vehicle {\n" +
		"        <<Abstract>>\n" +
		"        vin String\n" +
		"        make String\n" +
		"    }\n" +
		"    class Car {\n" +
		"        color String\n" +
		"    }\n" +
		"    class Truck\n" +
		"    Vehicle <|-- Car\n" +
		"    Vehicle <|-- Truck\n" +
		"```\n"
	if got := g.buf.String(); got != want {
		t.Errorf("diagram = %q, want %q", got, want)
	}
}

func TestEmitClassDiagram_ImportsSanitizedIDs(t *testing.T) {
	t.Parallel()

	s := loadSources(t, map[string][]byte{
		"entry.yammm": []byte(`schema "geo"

import "common.yammm" as common

type City extends common.Located {
	name String primary
}
`),
		"common.yammm": []byte(`schema "common"

type Region {
	id String primary
}

abstract type Located {
	code String required
	--> IN_REGION (one) Region
}
`),
	})
	g := newTestGenerator(t, s)
	g.emitClassDiagram(outlineEntry{md: "Class Diagram"})
	want := "## Class Diagram\n" +
		"\n" +
		mermaidFloorSentence + "\n" +
		"\n" +
		"```mermaid\n" +
		"classDiagram\n" +
		"    direction TB\n" +
		"    class City {\n" +
		"        name String\n" +
		"    }\n" +
		"    class common_Region[\"common.Region\"] {\n" +
		"        id String\n" +
		"    }\n" +
		"    class common_Located[\"common.Located\"] {\n" +
		"        <<Abstract>>\n" +
		"        code String\n" +
		"    }\n" +
		"    common_Located <|-- City\n" +
		"    common_Located --> common_Region : IN_REGION (one)\n" +
		"```\n"
	if got := g.buf.String(); got != want {
		t.Errorf("diagram = %q, want %q", got, want)
	}
}

// A document with no labelled class keeps rendering on Mermaid 9.
func TestEmitClassDiagram_FloorSentenceOnlyWhenLabelled(t *testing.T) {
	t.Parallel()

	s := loadSchema(t, `schema "fleet"

type Car {
	vin String primary
}
`)
	g := newTestGenerator(t, s)
	g.emitClassDiagram(outlineEntry{md: "Class Diagram"})
	if got := g.buf.String(); strings.Contains(got, "Mermaid 10.1.0") {
		t.Errorf("an import-free diagram carries the floor sentence:\n%s", got)
	}
	if mermaidFloorSentence != "This diagram uses Mermaid's labelled class form and needs Mermaid 10.1.0 or later." {
		t.Errorf("floor sentence = %q; the floor is 10.1.0, the first tag whose grammar has classLabel", mermaidFloorSentence)
	}
}

func TestEmitClassDiagram_RegistersAnchorAndClosesFence(t *testing.T) {
	t.Parallel()

	s := loadSchema(t, `schema "people"

type Person {
	id UUID primary
}
`)
	g := newTestGenerator(t, s)
	g.emitClassDiagram(outlineEntry{md: "Class Diagram"})
	if h := g.outline[1]; h.kind != kindClassDiagram || h.anchor != "class-diagram" {
		t.Errorf("outline[1] = %+v, want the class diagram at #class-diagram", h)
	}
	got := g.buf.String()
	if n := strings.Count(got, "```"); n != 2 {
		t.Errorf("fence marker count = %d, want 2 in %q", n, got)
	}
	if !strings.HasSuffix(got, "```\n") {
		t.Errorf("diagram does not end with closing fence: %q", got)
	}
}

func TestCheckDiagram(t *testing.T) {
	t.Parallel()

	const head = "classDiagram\n    direction TB\n"
	for _, tt := range []struct {
		name, body, want string
	}{
		{"emitted forms", head +
			"    class Car {\n        <<Abstract>>\n        vin String\n        tags List\n    }\n" +
			"    class Wheel\n" +
			"    class a_B[\"a#quot;b (x#58;y direction#32;LR)\"]\n" +
			"    Car <|-- Wheel\n" +
			"    Car *-- Wheel : WHEELS (one#58;many)\n" +
			"    Car --> a_B : TO (_)\n", ""},
		{"no header", "    class Car\n", "header lines"},
		{"another diagram type", "flowchart TD\n    direction TB\n    class Car\n", "header lines"},
		{"no direction line", "classDiagram\n    class Car\n    class Wheel\n", "header lines"},
		{"colon in an edge label", head + "    Car *-- Wheel : WHEELS (one:many)\n", "WHEELS (one:many)"},
		{"semicolon in an edge label", head + "    Car --> Wheel : A;B\n", "A;B"},
		{"quote in a class label", head + "    class a_B[\"a\"b\"]\n", `a\"b`},
		{"non-ASCII class id", head + "    class Foo__\u00e9_\n", "Foo__"},
		{"brace in a member line", head + "    class Car {\n        id{x}\n    }\n", "id{x}"},
		{"comment line", head + "    %% note\n", "%% note"},
		{"direction in a class label", head + "    class P_x_[\"P (x direction LR)\"]\n", "direction LR"},
		{"a member named direction", head + "    class P {\n        direction LR\n        direction String\n    }\n", ""},
		{"direction and no keyword in a class label", head + "    class P_x_[\"P (direction String, direction lr)\"]\n", ""},
		{"direction in an edge label", head + "    Car --> Wheel : x direction TB\n", "direction TB"},
		{"direction before a no-break space", head + "    class P_x_[\"P (direction\u00a0LR)\"]\n", "direction"},
		{"directive in a label", head + "    class a_B[\"%%{init: {}}%%\"]\n", "%%{init"},
		{"open class body", head + "    class Car {\n        vin String\n", "body open"},
		{"unknown arrow", head + "    Car ..> Wheel\n", "..>"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := checkDiagram(tt.body)
			switch {
			case tt.want == "" && err != nil:
				t.Errorf("checkDiagram = %v, want nil", err)
			case tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)):
				t.Errorf("checkDiagram = %v, want an error naming %q", err, tt.want)
			}
		})
	}
}

// Mermaid reads "direction" and a direction keyword as a statement only outside a class body, so a member
// line needs no escape for it.
func TestMarshal_PropertyNamedDirectionIsAMember(t *testing.T) {
	t.Parallel()

	out, err := Marshal(loadSchema(t, `schema "s"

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
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	doc := string(out)
	for _, want := range []string{
		"        direction String\n",
		"        direction LR\n",
		"        heading LR\n",
		"        wind_direction Integer\n",
		"    class Winddirec_tion[\"Winddirection\"] {\n",
		"    Arrow --> Winddirec_tion : POINTS (one)\n",
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("document has no member line %q:\n%s", want, doc)
		}
	}
}

// jsSpace is the set a JavaScript regular expression's \s matches, which is how Mermaid's lexer reads white
// space.
const jsSpace = "\t\n\v\f\r \u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff"

// The line forms the emitter writes, a subset of Mermaid's class-diagram grammar from 10.1.0 on and stricter
// than it.
var (
	mermaidEntity     = regexp.MustCompile(`#\w+;`)
	mermaidNumeric    = regexp.MustCompile(`^\d+$`)
	diagramClassLine  = regexp.MustCompile(`^    class [A-Za-z0-9_]+(\["[^"]*"\])?( \{)?$`)
	diagramEdgeLine   = regexp.MustCompile(`^    [A-Za-z0-9_]+ (<\|--|-->|\*--) [A-Za-z0-9_]+( : [^:;]+)?$`)
	diagramMemberLine = regexp.MustCompile(`^        [^{}]+$`)
	// Mermaid's direction rule reads white space across line breaks, so the keyword can start a later line.
	directionFrom = regexp.MustCompile(`^[^\n]*direction[` + jsSpace + `]+(TB|BT|RL|LR)`)
)

// encodeEntities replaces each entity code as Mermaid's render does before it parses a diagram. No
// placeholder holds white space or joins letters around it.
func encodeEntities(body string) string {
	return mermaidEntity.ReplaceAllStringFunc(body, func(code string) string {
		inner := code[1 : len(code)-1]
		if mermaidNumeric.MatchString(inner) {
			return "ﬂ°°" + inner + "¶ß"
		}
		return "ﬂ°" + inner + "¶ß"
	})
}

// checkDiagram reports a line of the diagram's body that is no form the emitter writes, or a class body left
// open. It also refuses "%%", which Mermaid's render reads as a directive or a comment, and a direction
// statement outside a class body.
func checkDiagram(body string) error {
	encoded := strings.TrimSuffix(encodeEntities(body), "\n")
	lines := strings.Split(encoded, "\n")
	written := strings.Split(strings.TrimSuffix(body, "\n"), "\n")
	if len(lines) < 2 || lines[0] != "classDiagram" || lines[1] != "    direction TB" {
		return errors.New("the class diagram does not open with its header lines")
	}
	inClass := false
	at := len(lines[0]) + 1 + len(lines[1]) + 1
	for i, line := range lines[2:] {
		ok := false
		switch {
		case strings.Contains(line, "%%"), !inClass && directionFrom.MatchString(encoded[at:]):
		case inClass && line == "    }":
			inClass, ok = false, true
		case inClass:
			ok = diagramMemberLine.MatchString(line)
		case diagramClassLine.MatchString(line):
			inClass, ok = strings.HasSuffix(line, " {"), true
		default:
			ok = diagramEdgeLine.MatchString(line)
		}
		if !ok {
			return fmt.Errorf("class diagram line %q is not a form the emitter writes", written[i+2])
		}
		at += len(line) + 1
	}
	if inClass {
		return errors.New("the class diagram leaves a class body open")
	}
	return nil
}
