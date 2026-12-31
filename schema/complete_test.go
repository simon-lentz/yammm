package schema_test

import (
	"context"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"runtime/debug"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/schema"
)

func TestLoad_ALaterDeclarationOfANameIsRefused(t *testing.T) {
	t.Parallel()
	const tDecl = "type T {\n    id String primary\n    code A\n}\n"
	const (
		typeA      = "type A {\n    id String primary\n}\n"
		thenType   = `E_DUPLICATE_TYPE@3:1 type "A" is defined multiple times; the name is first defined as a datatype; first defined here@2:1`
		thenData   = `E_DUPLICATE_TYPE@5:1 datatype "A" is defined multiple times; the name is first defined as a type; first defined here@2:1`
		stringType = "type A = String\n" + typeA
		typeList   = typeA + "type A = List<String>\n"
	)
	for name, tt := range map[string]struct {
		body string
		want []string
	}{
		"a type, then a datatype": {typeList, []string{thenData}},
		"a datatype, then a type": {stringType, []string{thenType}},
		"two types": {
			typeA + "type A {\n    id UUID primary\n}\n",
			[]string{`E_DUPLICATE_TYPE@5:1 type "A" is defined multiple times; first defined here@2:1`},
		},
		// An Integer at the key would be refused, so the reference reads the first.
		"two datatypes, the first one read at a key": {
			"type M = String\ntype M = Integer\ntype T {\n    id M primary\n}\n",
			[]string{`E_DUPLICATE_TYPE@3:1 datatype "M" is defined multiple times; first defined here@2:1`},
		},
		"every later declaration names the first": {
			stringType + "type A = Integer\n" + typeA,
			[]string{
				thenType,
				`E_DUPLICATE_TYPE@6:1 datatype "A" is defined multiple times; first defined here@2:1`,
				`E_DUPLICATE_TYPE@7:1 type "A" is defined multiple times; the name is first defined as a datatype; first defined here@2:1`,
			},
		},
		"a reference to the first declaration": {stringType + tDecl, []string{thenType}},
		"a refused association target":         {stringType + "type T {\n    id String primary\n    --> LINK (one) A\n}\n", []string{thenType}},
		"a refused composition target":         {stringType + "type T {\n    id String primary\n    *-> PARTS (many) A\n}\n", []string{thenType}},
		"a refused supertype":                  {stringType + "type T extends A {\n    name String\n}\n", []string{thenType}},
		"a refused property type":              {typeList + tDecl, []string{thenData}},
		"a refused primary key type":           {typeList + "type T {\n    id A primary\n}\n", []string{thenData}},
		"a refused edge property type":         {typeList + "type T {\n    id String primary\n    --> LINK (one) T {\n        w A\n    }\n}\n", []string{thenData}},
		"a refused list element":               {typeList + "type Codes = List<A>\n", []string{thenData}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, issueLines(issuesOf(t, tt.body)))
		})
	}
}

func TestLoad_ANameOfTheOtherKindIsUnknown(t *testing.T) {
	t.Parallel()

	const (
		pair    = "type A = String\ntype A {\n    id String primary\n}\n"
		libOnly = "import \"./lib\" as lib\n"
	)
	unknown := map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1}
	afterDuplicate := map[diagnostic.Code]int{schema.E_DUPLICATE_TYPE: 1, schema.E_UNKNOWN_TYPE: 1}
	tests := map[string]struct {
		body string
		want map[diagnostic.Code]int
	}{
		"a datatype as an association target": {
			body: "type A = String\ntype T {\n    id String primary\n    --> LINK (one) A\n}\n",
			want: unknown,
		},
		"a datatype in an extends clause": {
			body: "type A = String\ntype T extends A {\n    id String primary\n}\n",
			want: unknown,
		},
		"a type as a property type": {
			body: "type A {\n    id String primary\n}\ntype T {\n    id String primary\n    code A\n}\n",
			want: unknown,
		},
		"a type as a list element": {
			body: "type A {\n    id String primary\n}\ntype Codes = List<A>\n",
			want: unknown,
		},
		"a datatype declared twice, as an association target": {
			body: "type M = String\ntype M = Integer\ntype T {\n    id String primary\n    --> LINK (one) M\n}\n",
			want: afterDuplicate,
		},
		"a datatype declared twice, in an extends clause": {
			body: "type M = String\ntype M = Integer\ntype T extends M {\n    id String primary\n}\n",
			want: afterDuplicate,
		},
		"a type declared twice, as a property type": {
			body: "type P {\n    id String primary\n}\ntype P {\n    id String primary\n}\ntype T {\n    id String primary\n    p P\n}\n",
			want: afterDuplicate,
		},
		"a qualified association target beside a refused local type": {
			body: libOnly + pair + "type T {\n    id String primary\n    --> LINK (one) lib.A\n}\n",
			want: afterDuplicate,
		},
		"a qualified supertype beside a refused local type": {
			body: libOnly + pair + "type T extends lib.A {\n    id String primary\n}\n",
			want: afterDuplicate,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, res := loadWithLib(t, tt.body, "type Other {\n    id String primary\n}\n")
			wantCounts(t, res, tt.want)
		})
	}
}

func TestLoad_AnImportedNameIsOutsideTheLocalNamespace(t *testing.T) {
	t.Parallel()
	s, res := loadWithLib(t,
		"import \"./lib\" as lib\ntype Code {\n    id String primary\n    code lib.Code\n    --> OWNER (one) lib.Region\n}\ntype Region = String\ntype Codes = List<lib.Codes>\n",
		"type Code = String[1, 5]\ntype Region {\n    id String primary\n}\ntype Codes = List<String>\n")
	assert.False(t, s.IsZero())
	wantCounts(t, res, nil)
}

func TestLoad_AnImportAliasCollisionNamesTheLocalKind(t *testing.T) {
	t.Parallel()
	const collision = `E_IMPORT_ALIAS_COLLISION@2:1 import alias "Geo" collides with local `
	for name, tt := range map[string]struct {
		local string
		want  []string
	}{
		"a type":     {"type Geo {\n    id String primary\n}\n", []string{collision + "type name"}},
		"a datatype": {"type Geo = String\n", []string{collision + "datatype name"}},
		"a datatype and then a type: the first declaration's kind": {
			"type Geo = String\ntype Geo {\n    id String primary\n}\n",
			[]string{
				collision + "datatype name",
				`E_DUPLICATE_TYPE@4:1 type "Geo" is defined multiple times; the name is first defined as a datatype; first defined here@3:1`,
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, res := loadWithLib(t, "import \"./lib\" as Geo\n"+tt.local, "")
			assert.Equal(t, tt.want, issueLines(res))
		})
	}
}

// A declaration that is a syntax error after its name still declares the name, and a body that lost a member
// may hold the member an invariant reads.
func TestLoad_ALostDeclarationIsReportedOnce(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		body string
		want map[diagnostic.Code]int
	}{
		"a datatype lost after its name, named by two properties": {
			body: "type Age = Integer[0 5]\ntype T {\n    id String primary\n    a Age\n    b List<Age>\n}\n",
			want: map[diagnostic.Code]int{schema.E_SYNTAX: 1},
		},
		"a type lost after its name, the target of three relations": {
			body: "type T extends {\n    id String primary\n}\ntype A {\n    id String primary\n    --> R1 (one) T\n    --> R2 (one) T\n    --> R3 (one) T\n}\n",
			want: map[diagnostic.Code]int{schema.E_SYNTAX: 1},
		},
		"a type lost after its modifiers and name, extended": {
			body: "abstract part type B {\n    x String\n}\ntype S extends B {\n    id String primary\n}\n",
			want: map[diagnostic.Code]int{schema.E_SYNTAX: 1},
		},
		"a type with two modifiers, after a lost datatype": {
			body: "type A = Integer[0 5]\nabstract part type B {\n    x String\n}\ntype S extends B {\n    id String primary\n    a A\n}\n",
			want: map[diagnostic.Code]int{schema.E_SYNTAX: 2},
		},
		"an edge body lost, read by an invariant": {
			body: "type B {\n    id String primary\n}\ntype A {\n    id String primary\n    --> OWNER (one) B { since }\n    ! \"owned\" OWNER != nil\n}\n",
			want: map[diagnostic.Code]int{schema.E_SYNTAX: 1},
		},
		"a lost member, read through a supertype": {
			body: "abstract type P {\n    n Integer[0 5]\n}\ntype C extends P {\n    id String primary\n    ! \"pos\" n > 0\n}\n",
			want: map[diagnostic.Code]int{schema.E_SYNTAX: 1},
		},
		"a lost member read as a variable": {
			body: "type T {\n    id String primary\n    y Integer[1 2]\n    ! \"pos\" $y > 0\n}\n",
			want: map[diagnostic.Code]int{schema.E_SYNTAX: 1},
		},
		"a member read through a composition to a type that lost one": {
			body: "part type Aa {\n    n String\n    y Integer[1 2]\n}\ntype T {\n    id String primary\n    *-> PA (one) Aa\n    ! \"u\" PA.name == \"z\"\n}\n",
			want: map[diagnostic.Code]int{schema.E_SYNTAX: 1},
		},
		"a member one alternative lacks, after one that lost a member": {
			body: partsReadByChoice("Aa", "Bb"),
			want: map[diagnostic.Code]int{schema.E_SYNTAX: 1, schema.E_UNKNOWN_PROPERTY: 1},
		},
		"a member one alternative lacks, before one that lost a member": {
			body: partsReadByChoice("Zz", "Bb"),
			want: map[diagnostic.Code]int{schema.E_SYNTAX: 1, schema.E_UNKNOWN_PROPERTY: 1},
		},
		"a type and its lost duplicate, named as a datatype": {
			body: "type Money {\n    id String primary\n}\ntype Money extends {\ntype A {\n    id String primary\n    m Money\n}\n",
			want: map[diagnostic.Code]int{schema.E_SYNTAX: 1, schema.E_DUPLICATE_TYPE: 1, schema.E_UNKNOWN_TYPE: 1},
		},
		"a datatype and its lost duplicate, named as a relation target": {
			body: "type Money = Integer\ntype Money = Integer[0 5]\ntype A {\n    id String primary\n    --> R (one) Money\n}\n",
			want: map[diagnostic.Code]int{schema.E_SYNTAX: 1, schema.E_DUPLICATE_TYPE: 1, schema.E_UNKNOWN_TYPE: 1},
		},
		"a member one alternative lacks, beside ones that lost a member or a supertype": {
			body: "part type A extends Nope {\n    k String primary\n}\npart type L {\n    k String primary\n    y Integer[1 2]\n}\n" +
				"part type B {\n    k String primary\n}\ntype H {\n    id String primary\n" +
				"    *-> A_SLOT (one) A\n    *-> L_SLOT (one) L\n    *-> B_SLOT (one) B\n" +
				"    ! \"v\" ((L_SLOT -> Default(B_SLOT)) -> Default(A_SLOT)).x > 0\n}\n",
			want: map[diagnostic.Code]int{schema.E_SYNTAX: 1, schema.E_UNKNOWN_TYPE: 1, schema.E_UNKNOWN_PROPERTY: 1},
		},
		"a member read beside a type that lost one is of unknown kind": {
			body: "part type L {\n    k String primary\n    y Integer[1 2]\n}\npart type B {\n    k String primary\n    x Integer\n}\n" +
				"type H {\n    id String primary\n    *-> L_SLOT (one) L\n    *-> B_SLOT (one) B\n" +
				"    ! \"v\" ((L_SLOT -> Default(B_SLOT)).x -> Upper) == \"A\"\n}\n",
			want: map[diagnostic.Code]int{schema.E_SYNTAX: 1},
		},
		"a member one alternative lacks, which has a supertype that did not resolve": {
			body: "part type A extends Nope {\n    k String primary\n}\npart type B {\n    k String primary\n    x Integer\n}\n" +
				"type H {\n    id String primary\n    *-> A_SLOT (one) A\n    *-> B_SLOT (one) B\n" +
				"    ! \"v\" (A_SLOT -> Default(B_SLOT)).x > 0\n}\n",
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1},
		},
		"an unknown name beside a lost declaration": {
			body: "type Age = Integer[0 5]\ntype T {\n    id String primary\n    a Nope\n}\n",
			want: map[diagnostic.Code]int{schema.E_SYNTAX: 1, schema.E_UNKNOWN_TYPE: 1},
		},
		"an unknown member read on a type that lost none": {
			body: "type Age = Integer[0 5]\ntype T {\n    id String primary\n    ! \"pos\" n > 0\n}\n",
			want: map[diagnostic.Code]int{schema.E_SYNTAX: 1, schema.E_UNKNOWN_PROPERTY: 1},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			wantCounts(t, issuesOf(t, tt.body), tt.want)
		})
	}
}

// The issue stands at the later declaration and names the first, whichever of the two did not parse.
func TestLoad_ALostDeclarationTakesItsName(t *testing.T) {
	t.Parallel()
	const parsedType = "type B {\n    k String primary\n}\n"
	for name, tt := range map[string]struct {
		body string
		want []string
	}{
		"a lost datatype, then a type": {"type B = Integer[0 5]\n" + parsedType, []string{"E_SYNTAX@2:20", "E_DUPLICATE_TYPE@3:1 first 2:1"}},
		"a type, then a lost datatype": {parsedType + "type B = Integer[0 5]\n", []string{"E_DUPLICATE_TYPE@5:1 first 2:1", "E_SYNTAX@5:20"}},
		"a lost type, then a type":     {"type B extends {\n}\n" + parsedType, []string{"E_SYNTAX@2:8", "E_DUPLICATE_TYPE@4:1 first 2:1"}},
		"two lost types":               {"type B extends {\n}\ntype B extends {\n}\n", []string{"E_SYNTAX@2:8", "E_DUPLICATE_TYPE@4:1 first 2:1", "E_SYNTAX@4:8"}},
		"a datatype that lost a bound, then a lost datatype": {
			"type B = Integer[" + tooBig + ", 5]\ntype B = Integer[0 5]\n",
			[]string{"E_INVALID_CONSTRAINT@2:18", "E_DUPLICATE_TYPE@3:1 first 2:1", "E_SYNTAX@3:20"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var got []string
			for issue := range issuesOf(t, tt.body).Issues() {
				parts := []string{issue.Code().String() + "@" + place(issue.Span())}
				for _, r := range issue.Related() {
					parts = append(parts, "first "+place(r.Span))
				}
				got = append(got, strings.Join(parts, " "))
			}
			assert.ElementsMatch(t, tt.want, got)
		})
	}
}

// partsReadByChoice reads name from the part type lost, which loses a member, or kept, which lacks name, as a
// choice selects. The names decide which of the two the checker visits first.
func partsReadByChoice(lost, kept string) string {
	return "part type " + lost + " {\n    n String\n    y Integer[1 2]\n}\npart type " + kept + " {\n    n String\n}\n" +
		"type T {\n    id String primary\n    flag Boolean\n    *-> PA (one) " + lost + "\n    *-> PB (one) " + kept + "\n" +
		"    ! \"u\" (flag ? { PA : PB }).name == \"z\"\n}\n"
}

// Each refused member holds a second fault, for which it is not judged.
func TestLoad_ARefusedMemberDrawsOneIssueAtItsLine(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct{ members, want string }{
		"a property declared twice": {
			"id Float primary",
			`E_DUPLICATE_PROPERTY@4:2 property "id" is defined multiple times in type "T"; first defined here@3:2`,
		},
		"an edge property declared twice": {
			"--> R (one) T {\n\t\tw String\n\t\tw List<String>\n\t}",
			`E_DUPLICATE_PROPERTY@6:3 edge property "w" is defined multiple times on relation "R" in type "T"; first defined here@5:3`,
		},
		"an invariant declared twice": {
			"! \"v\" id != \"\"\n\t! \"v\" nope != \"\"",
			`E_DUPLICATE_INVARIANT@5:2 type "T" declares invariant "v" twice; first declared here@4:2`,
		},
		"an invariant with no message": {
			"! \"\" nope != \"\"",
			`E_INVALID_INVARIANT@4:2 invariant message must not be empty in type "T"`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, []string{tt.want}, issueLines(issuesOf(t, openTypeT+tt.members+"\n}\n")))
		})
	}
}

// A type that inherits the property draws no issue of its own.
func TestLoad_APropertyNamedSelfIsRefusedWhereItIsDeclared(t *testing.T) {
	t.Parallel()
	want := `E_INVALID_NAME@4:2 property "self" in type "T" cannot be named self: the bare name and $self resolve to the instance first, so the member is unreachable by its own name and readable only as self.self`
	assert.Equal(t, []string{want}, issueLines(issuesOf(t, "abstract type T {\n\tid String primary\n\tself String\n}\ntype A extends T {}\ntype B extends T {}\n")))
}

// Resolution follows the references, not the declaration order.
func TestLoad_ResolvesDatatypesInAnyDeclarationOrder(t *testing.T) {
	t.Parallel()
	var hashes []string
	for _, datatypes := range []string{
		"type A = List<B>\ntype B = List<C>\ntype C = Integer[0, 9]\n",
		"type C = Integer[0, 9]\ntype B = List<C>\ntype A = List<B>\n",
	} {
		s := loadOK(t, "schema \"s\"\n"+datatypes+"type T {\n\tid String primary\n\tv A\n\tw List<B>\n}\n")
		ty := schemaType(t, s, "T")
		constraints := []schema.Constraint{typeProperty(t, ty, "v").Constraint(), typeProperty(t, ty, "w").Constraint()}
		for dt := range s.DataTypes() {
			constraints = append(constraints, dt.Constraint())
		}
		for _, c := range constraints {
			require.NoError(t, schema.CheckConstraint(c), "%v", c)
			for list, ok := schema.ResolveAlias(c).(schema.ListConstraint); ok; list, ok = schema.ResolveAlias(c).(schema.ListConstraint) {
				c = list.Element()
			}
			assert.Equal(t, "Integer[0, 9]", schema.ResolveAlias(c).String())
		}
		hashes = append(hashes, schema.StructuralHash(s))
	}
	assert.Equal(t, hashes[0], hashes[1])
}

// The issue stands at the cycle's first-declared member. A datatype that only reaches a cycle is not on it
// and draws nothing of its own.
func TestLoad_ADatatypeCycleIsOneIssue(t *testing.T) {
	t.Parallel()
	const key = typeTSpaced
	for name, tt := range map[string]struct {
		datatypes string
		want      []string
	}{
		"one that names itself": {"type Z = List<Z>\n", []string{
			`E_INVALID_CONSTRAINT@2:1 datatype "Z" forms a cycle: Z -> Z; Z names Z@2:15`,
		}},
		"two datatypes": {"type X = List<Y>\ntype Y = List<X>\n", []string{
			`E_INVALID_CONSTRAINT@2:1 datatype "X" forms a cycle: X -> Y -> X; X names Y@2:15; Y names X@3:15`,
		}},
		"a cycle through a nested List": {"type A = List<List<B>[1, 2]>\ntype B = List<A>\n", []string{
			`E_INVALID_CONSTRAINT@2:1 datatype "A" forms a cycle: A -> B -> A; A names B@2:20; B names A@3:15`,
		}},
		"a cycle entered from its last member": {"type W = List<X>\ntype Y = List<X>\ntype X = List<Y>\n", []string{
			`E_INVALID_CONSTRAINT@3:1 datatype "Y" forms a cycle: Y -> X -> Y; Y names X@3:15; X names Y@4:15`,
		}},
		"two cycles": {"type X = List<Y>\ntype Y = List<X>\ntype Z = List<Z>\n", []string{
			`E_INVALID_CONSTRAINT@2:1 datatype "X" forms a cycle: X -> Y -> X; X names Y@2:15; Y names X@3:15`,
			`E_INVALID_CONSTRAINT@4:1 datatype "Z" forms a cycle: Z -> Z; Z names Z@4:15`,
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, issueLines(issuesOf(t, tt.datatypes+key)))
		})
	}
	for name, tt := range map[string]struct{ members, levels int }{
		"a cycle past the issue limit": {150, 1},
		"a cycle past the List bound":  {60, parse.MaxNesting/60 + 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var b strings.Builder
			for i := range tt.members {
				fmt.Fprintf(&b, "type D%d = %sD%d%s\n", i, strings.Repeat("List<", tt.levels), (i+1)%tt.members, strings.Repeat(">", tt.levels))
			}
			got := issueLines(issuesOf(t, b.String()+key))
			require.Len(t, got, 1)
			assert.Contains(t, got[0], `E_INVALID_CONSTRAINT@2:1 datatype "D0" forms a cycle: D0 -> D1`)
		})
	}
}

// A List datatype is refused on an edge and at a key whether or not its element resolved. The cause is
// reported once, at the datatype.
func TestLoad_AFailedDatatypeKeepsItsShape(t *testing.T) {
	t.Parallel()
	const (
		onEdge = "type T {\n\tid String primary\n\t--> R (one) T {\n\t\tp X\n\t}\n}\n"
		atKey  = "type T {\n\tid X primary\n}\n"
		edge   = ` relationship property "p" cannot use List type`
		pk     = ` property "id": List cannot be used as a primary key (allowed: String, UUID, Date, Timestamp)`
	)
	for name, tt := range map[string]struct {
		main string
		want []string
	}{
		"an unknown element, on an edge": {"type X = List<Mystery>\n" + onEdge, []string{
			`E_UNKNOWN_TYPE@2:15 unknown type "Mystery" in datatype reference; a property type must be a built-in or a declared datatype`,
			"E_INVALID_EDGE_PROPERTY_TYPE@6:3" + edge,
		}},
		"a cycle, on an edge": {"type X = List<X>\n" + onEdge, []string{
			`E_INVALID_CONSTRAINT@2:1 datatype "X" forms a cycle: X -> X; X names X@2:15`,
			"E_INVALID_EDGE_PROPERTY_TYPE@6:3" + edge,
		}},
		"a cycle, at a key": {"type X = List<X>\n" + atKey, []string{
			`E_INVALID_CONSTRAINT@2:1 datatype "X" forms a cycle: X -> X; X names X@2:15`,
			"E_INVALID_PRIMARY_KEY_TYPE@4:2" + pk,
		}},
		"a resolved List, at a key": {"type X = List<String>\n" + atKey, []string{"E_INVALID_PRIMARY_KEY_TYPE@4:2" + pk}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, issueLines(issuesOf(t, tt.main)))
		})
	}
	_, res := loadWithLib(t, "import \"./missing\" as bad\ntype X = List<bad.Y>\n"+onEdge, "")
	wantCounts(t, res, map[diagnostic.Code]int{schema.E_IMPORT_RESOLVE: 1, schema.E_INVALID_EDGE_PROPERTY_TYPE: 1})
}

func TestLoad_ListNestingCountsThroughDatatypes(t *testing.T) {
	t.Parallel()
	// Each source is loaded on one goroutine, and the detector multiplies each load.
	raceskip.Skip(t)
	const limit = parse.MaxNesting
	chain := func(n int) string {
		var b strings.Builder
		b.WriteString("type L1 = List<String>\n")
		for i := 2; i <= n; i++ {
			fmt.Fprintf(&b, "type L%d = List<L%d>\n", i, i-1)
		}
		return b.String()
	}
	holder := func(types ...string) string {
		var b strings.Builder
		b.WriteString("type T {\n\tid String primary\n")
		for i, typ := range types {
			fmt.Fprintf(&b, "\tp%d %s\n", i, typ)
		}
		return b.String() + "}\n"
	}
	level := func(n int) string { return fmt.Sprintf("L%d", n) }
	deep := []string{level(3 * limit), level(limit + limit/2), "List<" + level(2*limit+limit/2) + ">"}
	tooDeep := func(line, column int) []string {
		return []string{fmt.Sprintf("E_INVALID_CONSTRAINT@%d:%d List nests deeper than %d levels", line, column, limit)}
	}
	for name, tt := range map[string]struct {
		body string
		want []string
	}{
		"a datatype at the bound":                          {chain(limit) + holder(level(limit)), nil},
		"a datatype past the bound":                        {chain(limit+1) + holder(level(limit+1)), tooDeep(limit+2, 1)},
		"a property past the bound":                        {chain(limit) + holder("List<"+level(limit)+">"), tooDeep(limit+4, 2)},
		"a chain three times the bound":                    {chain(3*limit) + holder(deep...), tooDeep(limit+2, 1)},
		"a chain three times the bound, declared after it": {holder(deep...) + chain(3*limit), tooDeep(limit+8, 1)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, issueLines(issuesOf(t, tt.body)))
		})
	}
}

// The chain loads under a stack that a nested call per datatype would pass.
func TestLoad_ADatatypeChainDeclaredLongestFirstTakesNoStackPerDatatype(t *testing.T) {
	// The detector's instrumentation grows each frame the stack bound measures.
	raceskip.Skip(t)
	// The stack limit is the process's, so the test runs alone.
	defer debug.SetMaxStack(debug.SetMaxStack(8 << 20))
	const links = 12_000
	var b strings.Builder
	for i := links; i > 1; i-- {
		fmt.Fprintf(&b, "type L%d = List<L%d>\n", i, i-1)
	}
	fmt.Fprintf(&b, "type L1 = List<String>\ntype T {\n\tid String primary\n\tdeep L%d\n}\n", links)
	want := fmt.Sprintf("E_INVALID_CONSTRAINT@%d:1 List nests deeper than %d levels", links-parse.MaxNesting+1, parse.MaxNesting)
	assert.Equal(t, []string{want}, issueLines(issuesOf(t, b.String())))
}

type referenceAnswer string

const (
	refResolves     referenceAnswer = "the name is a datatype's"
	refNamesNothing referenceAnswer = "the name is no datatype's"
	refNotAName     referenceAnswer = "no source states the name"
)

func TestLoad_ADatatypeReferenceAnswersAlikeInEveryPosition(t *testing.T) {
	t.Parallel()
	answers := map[string]referenceAnswer{
		"T1": refResolves, "lib.Zip": refResolves,
		"Nope": refNamesNothing, "T_1": refNamesNothing, "lib.Nope": refNamesNothing, "lib.T1": refNamesNothing,
		"other.Zip": refNamesNothing, "Lib.Zip": refNamesNothing, "T1.T1": refNamesNothing,
		".T1": refNotAName, "T1.": refNotAName, "lib.": refNotAName, ".": refNotAName, "": refNotAName,
		"a..b": refNotAName, "a.b.c": refNotAName, ".lib.Zip": refNotAName, "lib..Zip": refNotAName,
		" T1": refNotAName, "T1 ": refNotAName, "T1\x00": refNotAName, "t1": refNotAName, "1T": refNotAName,
		"T-1": refNotAName, "Ünit": refNotAName, "lib.zip": refNotAName, "lib.String": refNotAName,
		"String.Zip": refNotAName, "type.Zip": refNotAName, "1lib.Zip": refNotAName,
	}
	ofX := func(t *testing.T, s schema.Schema) schema.Constraint {
		t.Helper()
		return typeProperty(t, schemaType(t, s, "Car"), "x").Constraint()
	}
	for _, pos := range []struct {
		name, body string
		read       func(*testing.T, schema.Schema) schema.Constraint
	}{
		{"a property", "type Car {\n\tvin String primary\n\tx REF\n}\n", ofX},
		{"a List element", "type Car {\n\tvin String primary\n\tx List<REF>\n}\n", ofX},
		{"a List element at depth two", "type Car {\n\tvin String primary\n\tx List<List<REF>>[1, 3]\n}\n", ofX},
		{"a datatype", "type X = List<REF>\ntype Car {\n\tvin String primary\n}\n", func(t *testing.T, s schema.Schema) schema.Constraint {
			t.Helper()
			x, ok := s.DataType("X")
			require.True(t, ok)
			return x.Constraint()
		}},
		{"an edge property", "type Car {\n\tvin String primary\n\t--> NEAR (many) Car {\n\t\tx REF\n\t}\n}\n", func(t *testing.T, s schema.Schema) schema.Constraint {
			t.Helper()
			return mustEdgeProperty(t, s, "Car", "NEAR", "x").Constraint()
		}},
	} {
		for ref, want := range answers {
			t.Run(fmt.Sprintf("%q as %s", ref, pos.name), func(t *testing.T) {
				t.Parallel()
				s, res := loadWithLib(t,
					"import \"./lib\" as lib\ntype T1 = Integer[1, 5]\n"+strings.ReplaceAll(pos.body, "REF", ref),
					"type Zip = Pattern[\"^[0-9]{5}$\"]\n")
				got := refNotAName
				if s.IsZero() {
					for issue := range res.Issues() {
						if strings.HasPrefix(issue.Message(), fmt.Sprintf("unknown type %q in datatype reference", ref)) {
							assert.Equal(t, schema.E_UNKNOWN_TYPE, issue.Code())
							got = refNamesNothing
						}
					}
				} else {
					c := pos.read(t, s)
					for list, ok := c.(schema.ListConstraint); ok; list, ok = c.(schema.ListConstraint) {
						c = list.Element()
					}
					if c.String() == ref { // a name written with a space beside it states another
						got = refResolves
					}
				}
				assert.Equal(t, want, got)
			})
		}
	}
}

func TestLoad_AnEdgePropertyIsJudgedByTheTypeItsDatatypeNames(t *testing.T) {
	t.Parallel()
	const lib = "type Code = String[2, 2]\ntype Emb = Vector[3]\ntype Tags = List<String>\n"
	for _, tt := range []struct{ datatype, resolved, refused string }{
		{"Code", "String[2, 2]", ""},
		{"Emb", "", "cannot use Vector type"},
		{"Tags", "", "cannot use List type"},
	} {
		for _, qualifier := range []string{"", "lib."} {
			t.Run(qualifier+tt.datatype, func(t *testing.T) {
				t.Parallel()
				s, res := loadWithLib(t, "import \"./lib\" as lib\n"+
					"type T {\n\tid String primary\n\t--> R (one) T {\n\t\tp "+qualifier+tt.datatype+"\n\t}\n}\n"+lib, lib)
				if tt.refused != "" {
					assert.Equal(t, []string{`E_INVALID_EDGE_PROPERTY_TYPE@6:3 relationship property "p" ` + tt.refused}, issueLines(res))
					return
				}
				wantCounts(t, res, nil)
				c := mustEdgeProperty(t, s, "T", "R", "p").Constraint()
				assert.Equal(t, qualifier+tt.datatype, c.String())
				require.NoError(t, schema.CheckConstraint(c))
				assert.Equal(t, tt.resolved, schema.ResolveAlias(c).String())
			})
		}
	}
}

func TestLoad_OnlyAConcreteTypeNeedsAPrimaryKey(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		main string
		want []string
	}{
		"a concrete type": {"type Tag {\n\tlabel String required\n}\n", []string{
			`E_NO_PRIMARY_KEY@2:1 concrete type "Tag" has no primary key; declare a 'primary' property or inherit one from a parent type`,
		}},
		"an abstract type":               {"abstract type Base {\n\tname String required\n}\n", nil},
		"a part type":                    {"part type Note {\n\tbody String required\n}\n", nil},
		"a key inherited":                {"abstract type Base {\n\tid String primary\n}\ntype Doc extends Base {\n}\n", nil},
		"a key inherited from an import": {"import \"./lib\" as lib\ntype Doc extends lib.Entity {\n}\n", nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, res := loadWithLib(t, tt.main, "abstract type Entity {\n\tid String primary\n}\n")
			assert.Equal(t, tt.want, issueLines(res))
		})
	}
}

// The unresolved reference lies one level above Leaf, so a guard that read only direct supertypes would
// blame Leaf.
func TestLoad_AKeyThatAFailedImportMayHoldIsNotMissed(t *testing.T) {
	t.Parallel()
	_, res := loadWithLib(t, "import \"./missing\" as base\ntype Mid extends base.Entity {\n}\ntype Leaf extends Mid {\n}\n", "")
	wantCounts(t, res, map[diagnostic.Code]int{schema.E_IMPORT_RESOLVE: 1})
}

// typesWithNoKey loads a body that holds a syntax error and returns the types refused for a missing key.
func typesWithNoKey(t *testing.T, body string) []string {
	t.Helper()
	res := issuesOf(t, body)
	require.True(t, res.HasCode(schema.E_SYNTAX), "%v", res)
	var names []string
	for issue := range res.Issues() {
		if issue.Code() == schema.E_NO_PRIMARY_KEY {
			name := ""
			_, err := fmt.Sscanf(issue.Message(), "concrete type %q", &name)
			require.NoError(t, err)
			names = append(names, name)
		}
	}
	return names
}

// The text that does not parse may hold the key its author wrote.
func TestLoad_ATypeThatLostAMemberIsNotBlamedForItsKey(t *testing.T) {
	t.Parallel()
	for _, member := range []string{
		"id String required primary", "id String Primary", "id String primary\n\tx", "id String[1, primary",
		"id String primary @index(1,\n\t\tb c)", "id String @index primary", "name String\n\t--> R (one) T\n\t@-->",
	} {
		assert.Equal(t, []string{"Keyless"}, typesWithNoKey(t, "type T {\n\t"+member+"\n}\ntype Keyless {\n\tname String\n}\n"), member)
	}
	for _, member := range []string{`id Pattern["a", "b"] primary`, "id Integer[1, 2, 3] primary", "id String Primary"} {
		assert.Empty(t, typesWithNoKey(t, "abstract type B {\n\t"+member+"\n}\ntype C extends B {\n}\n"), member)
	}
	for _, body := range []string{
		// A parenthesis left open may have swallowed the key.
		"name String @index(1 id String primary\n}\n", "name String @index(1 id Strin\n\tage Integer\n}\n",
		"name String @index( ( name2 ) id String primary\n}\n", "name String @index( id String primary ( name2 )\n}\n",
		"name String\n", // the input ends in the body
	} {
		assert.Empty(t, typesWithNoKey(t, "type T {\n\t"+body), body)
	}
}

// Skipped text that holds no token able to begin a member loses none. The grammar reads an annotation's name
// past spaces and comments.
func TestLoad_ASkipThatHoldsNoMemberLeavesTheKeyJudged(t *testing.T) {
	t.Parallel()
	for _, rest := range []string{
		" @index()", "\n\t@@index()", " @index // c\n\t()", "\n\t)", " @index(foo bar)", " @index(1 /* c */ 2)", " @index(1 @@ 2)",
		" @index(1 ! 2)", " @index(1 --> 2)", " @index /* c */ (1 2)", " @index(1 2) /* c */", "\n\t/* c */", " @index(1 2) @index(3 4)",
		" @index(1 id Strin\n\tage Integer\n\t)", " @index( ( name2 )",
	} {
		assert.Equal(t, []string{"T"}, typesWithNoKey(t, "type T {\n\tname String"+rest+"\n}\n"), rest)
	}
	for _, stray := range []string{
		"@ unique", "@\n\tunique", "@ // c\n\tunique", "@ unique(1 2)", "@\tunique(1)", "@ Primary", "@ unique ( name String )",
		"@unique", "@/* d */unique",
	} {
		assert.Equal(t, []string{"T"}, typesWithNoKey(t, "type T {\n\tname String\n\t--> R (one) T\n\t"+stray+"\n}\n"), stray)
	}
}

// Every verdict that a missing member would decide defers to the reported cause, and every other finding is
// reported. A type that extends only itself lacks nothing, so it is judged as any type is.
func TestLoad_AnIncompleteChainDefersOnlyWhatItMayLack(t *testing.T) {
	t.Parallel()
	const abCycle = "type A extends B {\n    x String\n}\ntype B extends A {\n    id String primary\n}\n"
	tests := map[string]struct {
		body string
		want map[diagnostic.Code]int
	}{
		"a cycle leaves every other type judged": {
			body: "type A extends B {\n    id String primary\n}\ntype B extends A {\n    k String primary\n}\n" +
				"type U extends Missing {\n    id String primary\n}\n" +
				"type K {\n    id Float primary\n}\n" +
				"type N {\n    name String\n}\n" +
				"type I {\n    id String primary\n    ! \"x\" nope > 0\n}\n",
			want: map[diagnostic.Code]int{
				schema.E_INHERIT_CYCLE: 1, schema.E_UNKNOWN_TYPE: 1, schema.E_INVALID_PRIMARY_KEY_TYPE: 1,
				schema.E_NO_PRIMARY_KEY: 1, schema.E_UNKNOWN_PROPERTY: 1,
			},
		},
		"a cycle member's own declarations are checked": {
			body: "type A extends B {\n    id String primary\n    self String\n}\ntype B extends A {\n    k Float primary\n}\n",
			want: map[diagnostic.Code]int{schema.E_INHERIT_CYCLE: 1, schema.E_INVALID_NAME: 1, schema.E_INVALID_PRIMARY_KEY_TYPE: 1},
		},
		"a self-cycle's own supertype outside it is followed": {
			body: "abstract type O {\n    o String\n}\ntype A extends A, O {\n    id String primary\n    ! \"o\" o != \"\"\n    ! \"p\" p != \"\"\n}\n",
			want: map[diagnostic.Code]int{schema.E_INHERIT_CYCLE: 1, schema.E_UNKNOWN_PROPERTY: 1},
		},
		"a self-cycle inherits from its supertype outside it": {
			body: "abstract type O {\n    o String\n}\ntype A extends A, O {\n    id String primary\n    o Integer\n}\n",
			want: map[diagnostic.Code]int{schema.E_INHERIT_CYCLE: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"a self-cycle is judged as any type is": {
			body: "type A extends A {\n    x String\n    ! \"v\" nope > 0\n    ! \"w\" $nope != \"\"\n}\n",
			want: map[diagnostic.Code]int{
				schema.E_INHERIT_CYCLE: 1, schema.E_NO_PRIMARY_KEY: 1, schema.E_UNKNOWN_PROPERTY: 1, schema.E_INVALID_INVARIANT: 1,
			},
		},
		"cycle members do not inherit through the cycle": {
			body: "type A extends B {\n    id String primary\n    x String\n}\ntype B extends A {\n    k String primary\n    x Integer\n}\n",
			want: map[diagnostic.Code]int{schema.E_INHERIT_CYCLE: 1},
		},
		"a cycle member's invariants do not meet through the cycle": {
			body: "type A extends B {\n    id String primary\n    ! \"v\" id != \"\"\n}\ntype B extends A, C {\n    k String primary\n}\n" +
				"abstract type C {\n    c String\n    ! \"v\" c != \"\"\n}\n",
			want: map[diagnostic.Code]int{schema.E_INHERIT_CYCLE: 1},
		},
		"a cycle member inherits from a self-cycle": {
			body: "type A extends A {\n    id String primary\n    x String\n}\ntype R extends D {\n    k String primary\n}\n" +
				"type D extends A, R {\n    j String primary\n    x Integer\n}\n",
			want: map[diagnostic.Code]int{schema.E_INHERIT_CYCLE: 2, schema.E_PROPERTY_CONFLICT: 1},
		},
		"an undefined variable in or below a cycle or an unresolved supertype": {
			body: "type A extends Missing {\n    id String primary\n    ! \"v\" $nope != \"\"\n}\n" +
				"type B extends C {\n    id String primary\n    ! \"v\" $nope != \"\"\n}\ntype C extends B {\n    k String primary\n}\n" +
				"type D extends B {\n    ! \"v\" $nope != \"\"\n}\n",
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1, schema.E_INHERIT_CYCLE: 1},
		},
		"a type below a cycle is not judged for what it may inherit": {
			body: abCycle +
				"type D extends A {\n    ! \"k\" k != \"\"\n    ! \"x\" x != \"\"\n    @@index(k)\n}\n",
			want: map[diagnostic.Code]int{schema.E_INHERIT_CYCLE: 1},
		},
		"a type below a cycle is judged for what it declares": {
			body: abCycle +
				"type D extends A {\n    ! \"f\" x -> Frobnicate\n}\n",
			want: map[diagnostic.Code]int{schema.E_INHERIT_CYCLE: 1, schema.E_INVALID_INVARIANT: 1},
		},
		"an @@index or @@fulltext naming a member lost to a syntax error": {
			body: "type T {\n    id String primary\n    y Integer[1 2]\n    @@index(y)\n    @@fulltext(y)\n}\n" +
				"type S extends T {\n    @@index(y)\n}\n",
			want: map[diagnostic.Code]int{schema.E_SYNTAX: 1},
		},
		"a type below an unresolved supertype keeps its invariants judged": {
			body: "type T extends Missing {\n    id String primary\n    ! \"a\" inherited > 0\n    ! \"b\" id -> Frobnicate\n}\n",
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1, schema.E_INVALID_INVARIANT: 1},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			wantCounts(t, issuesOf(t, tt.body), tt.want)
		})
	}
}

// A diamond lattice holds two paths to each type below it, so a walk that is not memoized takes 2^60 steps on
// a lattice 60 deep.
func TestLoad_AnIncompleteChainIsWalkedOncePerType(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	b.WriteString("schema \"s\"\nabstract type T0 {\n    id String primary\n}\n")
	const depth = 60
	for i := 1; i <= depth; i++ {
		fmt.Fprintf(&b, "abstract type L%d extends T%d {\n    l%d String\n}\n", i, i-1, i)
		fmt.Fprintf(&b, "abstract type R%d extends T%d {\n    r%d String\n}\n", i, i-1, i)
		fmt.Fprintf(&b, "abstract type T%d extends L%d, R%d { }\n", i, i, i)
	}
	fmt.Fprintf(&b, "type Z extends T%d {\n    ! \"x\" nope != \"\"\n}\n", depth)
	done := make(chan error, 1)
	go func() {
		_, err := schema.LoadString(t.Context(), b.String(), "s.yammm")
		done <- err
	}()
	select {
	case err := <-done:
		require.ErrorIs(t, err, schema.E_UNKNOWN_PROPERTY)
	case <-time.After(20 * time.Second):
		require.FailNow(t, "the load took more than 20 s")
	}
}

// A type of another schema must read as the source writes it, never by its bare name. The package is
// type-checked from source, and a helper call that takes a schema.Type's Name() is refused.
func TestCompleterMessages_NameATypeByTypeRef(t *testing.T) {
	t.Parallel()
	// The detector multiplies the type check, which runs none of the module's code.
	raceskip.Skip(t)
	helpers := map[string]bool{
		"errorf": true, "errorfRelated": true, "invariantErrorf": true,
		"annotationErrorf": true, "annotationErrorWithRelated": true,
	}

	entries, err := os.ReadDir(".")
	require.NoError(t, err)
	fset := token.NewFileSet()
	var files []*ast.File
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		require.NoError(t, err)
		files = append(files, f)
	}
	info := &types.Info{Types: make(map[ast.Expr]types.TypeAndValue)}
	conf := types.Config{Importer: importer.ForCompiler(fset, "source", nil)}
	pkg, err := conf.Check("github.com/simon-lentz/yammm/schema", fset, files, info)
	require.NoError(t, err)
	typeT := pkg.Scope().Lookup("Type").Type()
	completer := types.NewPointer(pkg.Scope().Lookup("completer").Type())

	calls := 0
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || !helpers[sel.Sel.Name] || !types.Identical(info.TypeOf(sel.X), completer) {
				return true
			}
			calls++
			for _, arg := range call.Args {
				named, ok := arg.(*ast.CallExpr)
				if !ok || len(named.Args) != 0 {
					continue
				}
				if s, ok := named.Fun.(*ast.SelectorExpr); ok && s.Sel.Name == "Name" && types.Identical(info.TypeOf(s.X), typeT) {
					assert.Fail(t, "a message names a type by its bare Name(); pass c.typeRef", fset.Position(named.Pos()).String())
				}
			}
			return true
		})
	}
	assert.Greater(t, calls, 100, "the scan must read the package that holds the message helpers")
}

// A later own relation of the field is not a member, whether it repeats the name or respells it in another
// case. The merge judges the first against what the type inherits.
func TestLoad_ATypeDeclaresOneRelationPerField(t *testing.T) {
	t.Parallel()
	const targets = "type B {\n    id String primary\n}\ntype U {\n    id String primary\n}\n" +
		"abstract type S {\n    --> WORKS_AT B\n}\n"
	const respelled = `relation "Works_At" is defined multiple times in type "C" (first as "WORKS_AT")`
	tests := map[string]struct {
		own     string
		want    map[diagnostic.Code]int
		message string
	}{
		"one name twice": {
			own:     "    --> WORKS_AT B\n    --> WORKS_AT U\n",
			want:    map[diagnostic.Code]int{schema.E_DUPLICATE_RELATION: 1},
			message: `relation "WORKS_AT" is defined multiple times in type "C"`,
		},
		"the first equals the inherited definition": {
			own:     "    --> WORKS_AT B\n    --> Works_At U\n",
			want:    map[diagnostic.Code]int{schema.E_INVALID_NAME: 1, schema.E_DUPLICATE_RELATION: 1},
			message: respelled,
		},
		"the first differs from the inherited definition": {
			own:     "    --> Works_At U\n    --> WORKS_AT B\n",
			want:    map[diagnostic.Code]int{schema.E_INVALID_NAME: 1, schema.E_DUPLICATE_RELATION: 1, schema.E_RELATION_COLLISION: 1},
			message: `relation "WORKS_AT" is defined multiple times in type "C" (first as "Works_At")`,
		},
		"the first has a target that did not resolve": {
			own:     "    --> WORKS_AT Nope\n    --> Works_At U\n",
			want:    map[diagnostic.Code]int{schema.E_INVALID_NAME: 1, schema.E_DUPLICATE_RELATION: 1, schema.E_UNKNOWN_TYPE: 1},
			message: respelled,
		},
		"a composition of one field as an association": {
			own:     "    --> WORKS_AT B\n    *-> Works_At P\n",
			want:    map[diagnostic.Code]int{schema.E_INVALID_NAME: 1, schema.E_DUPLICATE_RELATION: 1},
			message: respelled,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			body := "schema \"main\"\n" + targets + "part type P {\n    id String primary\n}\n" +
				"type C extends S {\n    id String primary\n" + tt.own + "}\n"
			res := loadSourcesErr(t, map[string][]byte{"main.yammm": []byte(body)})
			wantCounts(t, res, tt.want)
			dup, _ := firstIssue(res, schema.E_DUPLICATE_RELATION)
			assert.Equal(t, tt.message, dup.Message())
		})
	}
}

// Both local types carry their own primary keys, so the import error is the only legitimate issue.
func TestLoad_FailedImport_ReferenceCascadeSuppressed(t *testing.T) {
	t.Parallel()
	res := loadSourcesErr(t, map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./ghost" as other
type Local extends other.X { id String primary }
type Holder {
	id String primary
	--> REL (one) other.Y
}`),
	})

	wantCounts(t, res, map[diagnostic.Code]int{
		schema.E_IMPORT_RESOLVE: 1,
		schema.E_UNKNOWN_TYPE:   0,
	})
}

// The third import's alias collides with a local datatype name.
func TestLoad_DuplicateAliasAndDatatypeCollision_BothReported(t *testing.T) {
	t.Parallel()
	res := loadSourcesErr(t, map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./a" as x
import "./b" as x
import "./c" as Money
type Money = String[3,3]
type Thing { id String primary }`),
		"a.yammm": []byte(`schema "a"`),
		"b.yammm": []byte(`schema "b"`),
		"c.yammm": []byte(`schema "c"`),
	})

	wantCounts(t, res, map[diagnostic.Code]int{
		schema.E_DUPLICATE_IMPORT:       1,
		schema.E_IMPORT_ALIAS_COLLISION: 1,
	})
}

func TestLoad_CollisionRejectedAlias_ReferencesDeferred(t *testing.T) {
	t.Parallel()
	res := loadSourcesErr(t, map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./other" as Money
type Money = String[3,3]
type Holder {
	id String primary
	pay Money.Code
	--> REL (one) Money.Item
}`),
		"other.yammm": []byte(otherCodeItemSchema),
	})

	wantCounts(t, res, map[diagnostic.Code]int{
		schema.E_IMPORT_ALIAS_COLLISION: 1,
		schema.E_UNKNOWN_TYPE:           0,
	})
}

// The loader resolves the import before the completer rejects its alias. The referenced datatype is absent
// from the imported schema, so a reference resolved against that import would surface as E_UNKNOWN_TYPE.
func TestLoad_CollisionRejectedAlias_NotResolvedAgainstLoaderImport(t *testing.T) {
	t.Parallel()
	res := loadSourcesErr(t, map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./other" as Money
type Money = String[3,3]
type Holder {
	id String primary
	pay Money.NoSuchDatatype
}`),
		"other.yammm": []byte(otherCodeItemSchema),
	})

	wantCounts(t, res, map[diagnostic.Code]int{
		schema.E_IMPORT_ALIAS_COLLISION: 1,
		schema.E_UNKNOWN_TYPE:           0,
	})
}

// The key, and an inherited property the invariant reads, may live in the unreachable parent.
func TestLoad_FailedImport_InvariantAndPrimaryKeySkipsCompose(t *testing.T) {
	t.Parallel()
	res := loadSourcesErr(t, map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./ghost" as other
type Child extends other.Parent {
	extra String
	! "inherited must be set" inherited_prop != ""
}`),
	})

	wantCounts(t, res, map[diagnostic.Code]int{
		schema.E_IMPORT_RESOLVE:   1,
		schema.E_UNKNOWN_PROPERTY: 0,
		schema.E_NO_PRIMARY_KEY:   0,
		schema.E_UNKNOWN_TYPE:     0,
	})
}

// A last-write-wins resolution map would wire the kept import to the second file and report references valid
// only against the first.
func TestLoad_DuplicateAlias_KeepFirstBinding_NoFalseUnknown(t *testing.T) {
	t.Parallel()
	res := loadSourcesErr(t, map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./a" as x
import "./b" as x
type Holder {
	id String primary
	--> REL (one) x.TypeA
}`),
		"a.yammm": []byte(`schema "a"
type TypeA { id String primary }`),
		"b.yammm": []byte(bSchema),
	})

	wantCounts(t, res, map[diagnostic.Code]int{
		schema.E_DUPLICATE_IMPORT: 1,
		schema.E_UNKNOWN_TYPE:     0,
	})
}

// References through the alias defer to the failed first binding and never resolve against the skipped second
// one.
func TestLoad_DuplicateAlias_FirstBindingFails_BothReportedDeferred(t *testing.T) {
	t.Parallel()
	res := loadSourcesErr(t, map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./ghost" as x
import "./b" as x
type Holder {
	id String primary
	--> REL (one) x.Anything
}`),
		"b.yammm": []byte(bSchema),
	})

	wantCounts(t, res, map[diagnostic.Code]int{
		schema.E_IMPORT_RESOLVE:   1,
		schema.E_DUPLICATE_IMPORT: 1,
		schema.E_UNKNOWN_TYPE:     0,
	})
}

func TestLoad_AliasCycleAndMissingPrimaryKey_BothReported(t *testing.T) {
	t.Parallel()
	res := loadErr(t, `schema "main"

type A = List<B>

type B = List<A>

type NoKey {
	name String required
}
`)
	wantCounts(t, res, map[diagnostic.Code]int{
		schema.E_INVALID_CONSTRAINT: 1,
		schema.E_NO_PRIMARY_KEY:     1,
	})
}

// The declared import that failed stays silent here, since its import failure is the root cause.
func TestLoad_UnknownPropertyDatatype_FailsAtLoad(t *testing.T) {
	t.Parallel()

	t.Run("undeclared local name", func(t *testing.T) {
		t.Parallel()
		res := loadErr(t, `schema "main"
type Thing {
	id String primary
	a Mystery
}`)
		wantCounts(t, res, map[diagnostic.Code]int{
			schema.E_UNKNOWN_TYPE: 1,
		})
	})

	t.Run("resolved import lacking the datatype", func(t *testing.T) {
		t.Parallel()
		res := loadSourcesErr(t, map[string][]byte{
			"main.yammm": []byte(`schema "main"
import "./other" as other
type Thing {
	id String primary
	a other.NoSuchType
}`),
			"other.yammm": []byte(otherCodeSchema),
		})
		wantCounts(t, res, map[diagnostic.Code]int{
			schema.E_UNKNOWN_TYPE:   1,
			schema.E_IMPORT_RESOLVE: 0,
		})
	})

	t.Run("qualifier naming no declared import", func(t *testing.T) {
		t.Parallel()
		res := loadErr(t, `schema "main"
type Thing {
	id String primary
	a nope.SomeType
}`)
		wantCounts(t, res, map[diagnostic.Code]int{
			schema.E_UNKNOWN_TYPE: 1,
		})
	})

	t.Run("declared but failed import stays deferred", func(t *testing.T) {
		t.Parallel()
		res := loadSourcesErr(t, map[string][]byte{
			"main.yammm": []byte(`schema "main"
import "./ghost" as other
type Thing {
	id String primary
	a other.Code
}`),
		})
		wantCounts(t, res, map[diagnostic.Code]int{
			schema.E_IMPORT_RESOLVE: 1,
			schema.E_UNKNOWN_TYPE:   0,
		})
	})
}

func TestLoad_ImportedDatatype_Resolves(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./other" as other
type Thing {
	id String primary
	code other.Code
}`),
		"other.yammm": []byte(otherCodeSchema),
	}, "main.yammm", schema.WithModuleRoot(t.TempDir()))
	require.NoError(t, err, "a resolvable imported datatype loads cleanly")
	require.False(t, s.IsZero(), "expected a non-zero schema")
}

// A rejected declaration still claims the alias, so a repeat is a duplicate and not a second collision.
func TestLoad_RepeatedCollidingAlias_ReportedAsDuplicate(t *testing.T) {
	t.Parallel()
	res := loadSourcesErr(t, map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./a" as Money
import "./b" as Money
type Money = String[3,3]
type Thing { id String primary }`),
		"a.yammm": []byte(`schema "a"`),
		"b.yammm": []byte(`schema "b"`),
	})

	wantCounts(t, res, map[diagnostic.Code]int{
		schema.E_IMPORT_ALIAS_COLLISION: 1,
		schema.E_DUPLICATE_IMPORT:       1,
	})
}

func TestLoad_QualifiedRelationNamingNoImport_Errors(t *testing.T) {
	t.Parallel()
	res := loadErr(t, `schema "d"

type Person {
	name String primary
	--> EMPLOYER (_:one) bogus.Organization
}
`)
	wantCounts(t, res, map[diagnostic.Code]int{
		schema.E_UNKNOWN_TYPE: 1,
	})
}

func TestLoad_QualifiedPropertyDatatypeNamingNoImport_Errors(t *testing.T) {
	t.Parallel()
	res := loadErr(t, `schema "d"

type Thing {
	id String primary
	code bogus.Code required
}
`)
	wantCounts(t, res, map[diagnostic.Code]int{
		schema.E_UNKNOWN_TYPE: 1,
	})
}

// The datatype resolves once, however many properties reference it.
func TestLoad_DatatypeAliasChainToUnknown_ReportedOnce(t *testing.T) {
	t.Parallel()
	res := loadErr(t, `schema "main"

type X = List<Mystery>

type Thing {
	id String primary
	a X required
	b X required
}
`)
	wantCounts(t, res, map[diagnostic.Code]int{
		schema.E_UNKNOWN_TYPE: 1,
	})
}

// Only a datatype's own resolution is reported once, so each property typed by an undeclared name reports.
func TestLoad_DistinctPropertiesSameUnknownDatatype_EachReported(t *testing.T) {
	t.Parallel()
	res := loadErr(t, `schema "main"
type Thing {
	id String primary
	a Mystery
	b Mystery
}`)

	wantCounts(t, res, map[diagnostic.Code]int{
		schema.E_UNKNOWN_TYPE: 2,
	})
}

// The import resolved and lacks the member, so a reference that did not defer would be reported.
func TestLoad_TypeCollidingAlias_ReferencesDefer(t *testing.T) {
	t.Parallel()
	rows := map[string]string{
		"extends":  "type T extends T.Nope { id String primary }",
		"property": "type T { id String primary\n x T.Nope\n}",
		"relation": "type T { id String primary\n --> R (one) T.Nope\n}",
	}
	for name, body := range rows {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			res := loadSourcesErr(t, map[string][]byte{
				"main.yammm": []byte("schema \"m\"\nimport \"./a\" as T\n" + body + "\n"),
				"a.yammm":    []byte(aSchema),
			})
			wantCounts(t, res, map[diagnostic.Code]int{schema.E_IMPORT_ALIAS_COLLISION: 1})
		})
	}
}

// The refused import binds the empty alias, and an unqualified reference must not defer to it.
func TestLoad_UnnamedRefusedImport_LeavesLocalReferencesJudged(t *testing.T) {
	t.Parallel()
	res := loadSourcesErr(t, map[string][]byte{
		"main.yammm": []byte("schema \"m\"\nimport \"\xff\"\ntype T extends Nope { id String primary\n --> R (one) Nope2\n}\n"),
	})
	wantCounts(t, res, map[diagnostic.Code]int{schema.E_SYNTAX: 1, schema.E_UNKNOWN_TYPE: 2})
}

// duplicateAliasMessage is the diagnostic for a second import under the alias d, with each path as the
// message is to show it.
func duplicateAliasMessage(existing, repeated string) string {
	return "E_DUPLICATE_IMPORT alias \"d\" already used for import " + existing +
		"; use explicit 'as' to disambiguate\n    existing: import " + existing +
		"\n    new:      import " + repeated
}

// A path literal with no value shows as the source wrote it, quotes included, and a byte or a character a
// message cannot carry shows as its escape. The first declaration of the alias is the existing one, whatever
// the later ones hold.
func TestLoad_ADuplicateAliasShowsEachImportsPath(t *testing.T) {
	t.Parallel()
	siblings := map[string]string{
		"dep.yammm":  "schema \"dep\"\ntype K {\n\tid String primary\n}\n",
		"dep2.yammm": "schema \"dep2\"\ntype K2 {\n\tid String primary\n}\n",
	}
	rows := map[string]struct {
		imports []string
		want    []string
	}{
		"two paths with a value": {
			[]string{`"./dep"`, `'./dep2'`},
			[]string{duplicateAliasMessage(`"./dep"`, `"./dep2"`)},
		},
		"two malformed escapes": {
			[]string{`"./d\xZZ"`, `"./e\xZZ"`},
			[]string{duplicateAliasMessage(`"./d\xZZ"`, `"./e\xZZ"`)},
		},
		"a single-quoted malformed escape, then a path with a value": {
			[]string{`'./d\xZZ'`, `"./dep"`},
			[]string{duplicateAliasMessage(`'./d\xZZ'`, `"./dep"`)},
		},
		"a path with a value, then a malformed escape": {
			[]string{`'./dep'`, `"./e\uD800"`},
			[]string{duplicateAliasMessage(`"./dep"`, `"./e\uD800"`)},
		},
		"two escapes whose value is not UTF-8": {
			[]string{`"./d\xff"`, `"./e\xfe"`},
			[]string{duplicateAliasMessage(`"./d\xff"`, `"./e\xfe"`)},
		},
		"two raw bytes that are not UTF-8": {
			[]string{"\"./\xff\"", "\"./\xfe\""},
			[]string{duplicateAliasMessage(`"./\xff"`, `"./\xfe"`)},
		},
		"two NULs": {
			[]string{"\"./a\x00\"", "\"./b\x00\""},
			[]string{duplicateAliasMessage(`"./a\x00"`, `"./b\x00"`)},
		},
		"two byte order marks": {
			[]string{"\"./a\uFEFF\"", "\"./b\uFEFF\""},
			[]string{duplicateAliasMessage(`"./a\ufeff"`, `"./b\ufeff"`)},
		},
		"a literal holding a character that is not ASCII beside a refused byte": {
			[]string{"\"./é\xff\"", `"./dep"`},
			[]string{duplicateAliasMessage(`"./é\xff"`, `"./dep"`)},
		},
		"a literal holding the replacement character it wrote": {
			[]string{"\"./" + string(rune(0xFFFD)) + "\\xZZ\"", `"./dep"`},
			[]string{duplicateAliasMessage(`"./`+string(rune(0xFFFD))+`\xZZ"`, `"./dep"`)},
		},
		"three imports name the first as the existing one": {
			[]string{`"./d\xZZ"`, `"./dep"`, `"./e\xZZ"`},
			[]string{
				duplicateAliasMessage(`"./d\xZZ"`, `"./dep"`),
				duplicateAliasMessage(`"./d\xZZ"`, `"./e\xZZ"`),
			},
		},
	}
	for name, row := range rows {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var source strings.Builder
			source.WriteString("schema \"s\"\n")
			for _, path := range row.imports {
				source.WriteString("import " + path + " as d\n")
			}
			source.WriteString(typeT)
			var got []string
			for _, issue := range loadIssues(t, source.String(), siblings) {
				if !strings.HasPrefix(issue, "E_DUPLICATE_IMPORT ") {
					continue
				}
				got = append(got, issue)
				assert.True(t, utf8.ValidString(issue), "the message carries a byte no message can show: %q", issue)
				assert.False(t, strings.ContainsAny(issue, "\x00\uFEFF"), "the message carries a byte no message can show: %q", issue)
				assert.NotContains(t, issue, `import ""`)
			}
			assert.Equal(t, strings.Join(row.want, "\n--\n"), strings.Join(got, "\n--\n"))
		})
	}
}

// No import is allowed here, and the alias rules still hold each declaration.
func TestLoadString_ADuplicateAliasShowsEachImportsPath(t *testing.T) {
	t.Parallel()
	source := "schema \"s\"\nimport \"./d\\xZZ\" as d\nimport \"./e\\xZZ\" as d\ntype T {\n\tid String primary\n}\n"
	_, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadString(context.Background(), source, "s.yammm", schema.WithWarnings(warn))
	})
	var got []string
	for iss := range result.Issues() {
		if iss.Code() == schema.E_DUPLICATE_IMPORT {
			got = append(got, iss.Code().String()+" "+iss.Message())
		}
	}
	if assert.Len(t, got, 1, strings.Join(got, "\n--\n")) {
		assert.Equal(t, duplicateAliasMessage(`"./d\xZZ"`, `"./e\xZZ"`), got[0], strings.Join(got, "\n--\n"))
	}
}

func TestLoad_AnUnknownTypeIsReportedAtItsName(t *testing.T) {
	t.Parallel()
	source := "schema \"main\"\n" +
		"type C extends NoSuper {\n    id String primary\n}\n" +
		"type D {\n    id String primary\n    p NoData\n    q List<NoElement>\n    --> R (one) NoTarget\n    --> E (one) C {\n        w NoEdge\n    }\n}\n" +
		"type Alias = List<NoAliased>\n"
	lines := strings.Split(source, "\n")
	res := loadErr(t, source)
	want := map[string]bool{"NoSuper": true, "NoData": true, "NoElement": true, "NoTarget": true, "NoEdge": true, "NoAliased": true}
	for issue := range res.Issues() {
		if !assert.Equal(t, schema.E_UNKNOWN_TYPE, issue.Code(), issue.Message()) {
			continue
		}
		sp := issue.Span()
		if !assert.Equal(t, sp.Start.Line, sp.End.Line, "%q spans more than its name's line", issue.Message()) {
			continue
		}
		runes := []rune(lines[sp.Start.Line-1])
		got := string(runes[sp.Start.Column-1 : sp.End.Column-1])
		assert.True(t, want[got], "%q spans %q, want the unknown name", issue.Message(), got)
		delete(want, got)
	}
	assert.Empty(t, want, "names with no E_UNKNOWN_TYPE")
}
