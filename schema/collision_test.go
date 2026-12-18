package schema_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCollision_PropertiesThatDifferInCaseAloneCollideOnce(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		body string
		want []string
	}{
		"two own properties": {
			"type T {\n    id String primary\n    firstName String\n    firstname String\n}\n",
			[]string{
				`E_CASE_COLLISION@5:5 property "firstname" in type "T" collides with "firstName" (case-insensitive); collides with this declaration@4:5`,
			},
		},
		"an own property and an inherited one": {
			"abstract type Base {\n    firstName String\n}\ntype Child extends Base {\n    id String primary\n    firstname String\n}\n" +
				"type Grand extends Child {\n    extra Integer\n}\n",
			[]string{
				`E_CASE_COLLISION@7:5 property "firstname" in type "Child" collides with "firstName" (case-insensitive); collides with this declaration@3:5`,
			},
		},
		"an own redeclaration and an inherited property": {
			"abstract type A {\n    firstName String\n}\nabstract type B {\n    firstname String\n}\n" +
				"type T extends A, B {\n    id String primary\n    firstName String\n}\n",
			[]string{
				`E_CASE_COLLISION@10:5 property "firstName" in type "T" collides with "firstname" (case-insensitive); collides with this declaration@6:5`,
			},
		},
		"two inherited properties": {
			"abstract type A {\n    firstName String\n}\nabstract type B {\n    firstname String\n}\ntype T extends A, B {\n    id String primary\n}\n",
			[]string{
				`E_CASE_COLLISION@8:1 type "T" inherits properties "firstName" and "firstname" that collide (case-insensitive); declared here@3:5; and here@6:5`,
			},
		},
		"two inherited properties a supertype combined": {
			"abstract type A {\n    firstName String\n}\nabstract type B {\n    firstname String\n}\nabstract type S extends A, B {\n}\n" +
				"type T extends S {\n    id String primary\n}\n",
			[]string{
				`E_CASE_COLLISION@8:1 type "S" inherits properties "firstName" and "firstname" that collide (case-insensitive); declared here@3:5; and here@6:5`,
			},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, issueLines(issuesOf(t, tt.body)))
		})
	}
}

func TestCollision_TwoEdgePropertiesThatDifferInCaseAloneCollide(t *testing.T) {
	t.Parallel()
	load := func(second string) []string {
		return issueLines(issuesOf(t, "type T {\n\tid String primary\n\t--> R (one) T {\n\t\tstartDate Timestamp\n\t\t"+second+" String\n\t}\n}\n"))
	}
	assert.Empty(t, load("title"))
	assert.Equal(t, []string{`E_CASE_COLLISION@6:3 edge property "startdate" on relation "R" in type "T" collides with "startDate" (case-insensitive); collides with this declaration@5:3`}, load("startdate"))
}

func TestCollision_APropertyCollidesWithTheFieldOfARelation(t *testing.T) {
	t.Parallel()
	const targets = "type W {\n    id String primary\n}\npart type K {\n    k String\n}\n"
	tests := map[string]struct {
		body string
		want []string
	}{
		"an own association": {
			"type T {\n    id String primary\n    items String\n    --> ITEMS (many) W\n}\n",
			[]string{
				`E_PROPERTY_RELATION_COLLISION@11:5 relation "ITEMS" (field: "items") in type "T" collides with property "items"; property declared here@10:5`,
			},
		},
		"an own composition": {
			"type T {\n    id String primary\n    items String\n    *-> ITEMS (many) K\n}\n",
			[]string{
				`E_PROPERTY_RELATION_COLLISION@11:5 relation "ITEMS" (field: "items") in type "T" collides with property "items"; property declared here@10:5`,
			},
		},
		"an own property and an inherited relation": {
			"abstract type Employed {\n    --> EMPLOYER (one) W\n}\ntype Person extends Employed {\n    id String primary\n    employer String\n}\n",
			[]string{
				`E_PROPERTY_RELATION_COLLISION@13:5 relation "EMPLOYER" (field: "employer") in type "Person" collides with property "employer"; relation declared here@9:5`,
			},
		},
		"an own redeclaration of an inherited property and an inherited relation": {
			"abstract type A {\n    employer String\n}\nabstract type B {\n    --> EMPLOYER (one) W\n}\n" +
				"type T extends A, B {\n    id String primary\n    employer String\n}\n",
			[]string{
				`E_PROPERTY_RELATION_COLLISION@16:5 relation "EMPLOYER" (field: "employer") in type "T" collides with property "employer"; relation declared here@12:5`,
			},
		},
		"an own relation and an inherited property": {
			"abstract type P {\n    foo String\n}\ntype T extends P {\n    id String primary\n    --> FOO (one) W\n}\n",
			[]string{
				`E_PROPERTY_RELATION_COLLISION@13:5 relation "FOO" (field: "foo") in type "T" collides with property "foo"; property declared here@9:5`,
			},
		},
		"an inherited property and an inherited relation": {
			"abstract type A {\n    foo String\n}\nabstract type B {\n    --> FOO (one) W\n}\ntype T extends A, B {\n    id String primary\n}\n",
			[]string{
				`E_PROPERTY_RELATION_COLLISION@14:1 relation "FOO" (field: "foo") in type "T" collides with property "foo"; relation declared here@12:5; property declared here@9:5`,
			},
		},
		"two own properties that differ in case alone": {
			"type T {\n    id String primary\n    firstName String\n    firstname String\n    --> FIRSTNAME (one) W\n}\n",
			[]string{
				`E_CASE_COLLISION@11:5 property "firstname" in type "T" collides with "firstName" (case-insensitive); collides with this declaration@10:5`,
				`E_PROPERTY_RELATION_COLLISION@12:5 relation "FIRSTNAME" (field: "firstname") in type "T" collides with property "firstName"; property declared here@10:5`,
				`E_PROPERTY_RELATION_COLLISION@12:5 relation "FIRSTNAME" (field: "firstname") in type "T" collides with property "firstname"; property declared here@11:5`,
			},
		},
		"an inherited exact spelling beside an own case variant": {
			"abstract type R {\n    --> FIRSTNAME (one) W\n}\nabstract type P {\n    firstname String\n}\ntype T extends P, R {\n    id String primary\n    firstName String\n}\n",
			[]string{
				`E_PROPERTY_RELATION_COLLISION@14:1 relation "FIRSTNAME" (field: "firstname") in type "T" collides with property "firstname"; relation declared here@9:5; property declared here@12:5`,
				`E_CASE_COLLISION@16:5 property "firstName" in type "T" collides with "firstname" (case-insensitive); collides with this declaration@12:5`,
				`E_PROPERTY_RELATION_COLLISION@16:5 relation "FIRSTNAME" (field: "firstname") in type "T" collides with property "firstName"; relation declared here@9:5`,
			},
		},
		"an own case variant beside a supertype's exact spelling and relation": {
			"abstract type S {\n    firstname String\n    --> FIRSTNAME (one) W\n}\ntype T extends S {\n    id String primary\n    firstName String\n}\n",
			[]string{
				`E_PROPERTY_RELATION_COLLISION@10:5 relation "FIRSTNAME" (field: "firstname") in type "S" collides with property "firstname"; property declared here@9:5`,
				`E_CASE_COLLISION@14:5 property "firstName" in type "T" collides with "firstname" (case-insensitive); collides with this declaration@9:5`,
				`E_PROPERTY_RELATION_COLLISION@14:5 relation "FIRSTNAME" (field: "firstname") in type "T" collides with property "firstName"; relation declared here@10:5`,
			},
		},
		"an own case variant beside a pair a supertype combined": {
			"abstract type R {\n    --> FIRSTNAME (one) W\n}\nabstract type P {\n    firstname String\n}\nabstract type S extends P, R {\n}\n" +
				"type T extends S {\n    id String primary\n    firstName String\n}\n",
			[]string{
				`E_PROPERTY_RELATION_COLLISION@14:1 relation "FIRSTNAME" (field: "firstname") in type "S" collides with property "firstname"; relation declared here@9:5; property declared here@12:5`,
				`E_CASE_COLLISION@18:5 property "firstName" in type "T" collides with "firstname" (case-insensitive); collides with this declaration@12:5`,
				`E_PROPERTY_RELATION_COLLISION@18:5 relation "FIRSTNAME" (field: "firstname") in type "T" collides with property "firstName"; relation declared here@9:5`,
			},
		},
		"a pair a supertype combined": {
			"abstract type A {\n    foo String\n}\nabstract type B {\n    --> FOO (one) W\n}\nabstract type S extends A, B {\n}\n" +
				"type T extends S {\n    id String primary\n}\n",
			[]string{
				`E_PROPERTY_RELATION_COLLISION@14:1 relation "FOO" (field: "foo") in type "S" collides with property "foo"; relation declared here@12:5; property declared here@9:5`,
			},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, issueLines(issuesOf(t, targets+tt.body)))
		})
	}
}

func TestCollision_APropertyBesideAnotherFieldIsNoCollision(t *testing.T) {
	t.Parallel()
	loadOK(t, "schema \"s\"\npart type K {\n    k String\n}\ntype T {\n    id String primary\n    item String\n    *-> ITEMS (many) K\n}\n")
}

func TestCollision_AnAssociationAndACompositionOfOneNameCollide(t *testing.T) {
	t.Parallel()
	const targets = "type W {\n    id String primary\n}\npart type L {\n    n String\n}\n"
	tests := map[string]struct {
		body string
		want []string
	}{
		"an own composition": {
			"abstract type HasAssoc {\n    --> ITEMS (one:many) W\n}\ntype Box extends HasAssoc {\n    id String primary\n    *-> ITEMS (one:many) L\n}\n",
			[]string{
				`E_RELATION_COLLISION@13:5 type "Box" carries an association and a composition both named "ITEMS"; association declared here@9:5; composition declared here@13:5`,
			},
		},
		"an own association": {
			"abstract type HasComp {\n    *-> ITEMS (one:many) L\n}\ntype Box extends HasComp {\n    id String primary\n    --> ITEMS (one:many) W\n}\n",
			[]string{
				`E_RELATION_COLLISION@13:5 type "Box" carries an association and a composition both named "ITEMS"; association declared here@13:5; composition declared here@9:5`,
			},
		},
		"an association first": {
			"abstract type P1 {\n    --> FOO (one) W\n}\nabstract type P2 {\n    --> OTHER (one) W\n    *-> FOO (one) L\n}\n" +
				"type K extends P1, P2 {\n    id String primary\n}\n",
			[]string{
				`E_RELATION_COLLISION@15:1 type "K" carries an association and a composition both named "FOO"; association declared here@9:5; composition declared here@13:5`,
			},
		},
		"a composition second": {
			"abstract type P1 {\n    --> FOO (one) W\n    *-> OTHER (one) L\n}\nabstract type P2 {\n    *-> FOO (one) L\n}\n" +
				"type K extends P1, P2 {\n    id String primary\n}\n",
			[]string{
				`E_RELATION_COLLISION@15:1 type "K" carries an association and a composition both named "FOO"; association declared here@9:5; composition declared here@13:5`,
			},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, issueLines(issuesOf(t, targets+tt.body)))
		})
	}
}

// The rules compare a member's field, never the record the merge kept, which depends on the order of an
// extends clause.
func TestCollision_AnIssueReportedAboveIsNotRepeatedInAnyExtendsOrder(t *testing.T) {
	t.Parallel()
	tests := []struct {
		clauses [2]string
		body    func(clause string) string
		want    [2][]string
	}{
		{
			[2]string{"S2, S1", "S1, S2"},
			func(clause string) string {
				return "type Z {\n    id String primary\n}\npart type P {\n    k String\n}\n" +
					"abstract type A {\n    --> R (one) Z\n}\nabstract type C {\n    *-> R (one) P\n}\n" +
					"abstract type S1 extends A, C {\n}\nabstract type S2 {\n    --> R (one) Z\n}\n" +
					"type T extends " + clause + " {\n    id String primary\n}\n"
			},
			[2][]string{{
				`E_RELATION_COLLISION@14:1 type "S1" carries an association and a composition both named "R"; association declared here@9:5; composition declared here@12:5`,
			}, {
				`E_RELATION_COLLISION@14:1 type "S1" carries an association and a composition both named "R"; association declared here@9:5; composition declared here@12:5`,
			}},
		},
		{
			[2]string{"A2, P1", "P1, A2"},
			func(clause string) string {
				return "type Z {\n    id String primary\n}\n" +
					"abstract type A1 {\n    --> R (one) Z\n}\npart type P1 extends A1 {\n    k String\n}\n" +
					"abstract type A2 {\n    --> R (one) Z\n}\npart type P2 extends " + clause + " {\n}\n"
			},
			[2][]string{{
				`E_INVALID_ASSOCIATION_TARGET@8:1 part type "P1" inherits association "R" from A1; a part type cannot carry an association; association declared here@6:5`,
			}, {
				`E_INVALID_ASSOCIATION_TARGET@8:1 part type "P1" inherits association "R" from A1; a part type cannot carry an association; association declared here@6:5`,
			}},
		},
		{
			[2]string{"S, P", "P, S"},
			func(clause string) string {
				return "type W {\n    id String primary\n}\nabstract type S {\n    firstName String\n    --> FIRSTNAME (one) W\n}\n" +
					"abstract type P {\n    firstname String\n}\ntype T extends " + clause + " {\n    id String primary\n}\n"
			},
			[2][]string{{
				`E_PROPERTY_RELATION_COLLISION@7:5 relation "FIRSTNAME" (field: "firstname") in type "S" collides with property "firstName"; property declared here@6:5`,
				`E_CASE_COLLISION@12:1 type "T" inherits properties "firstName" and "firstname" that collide (case-insensitive); declared here@6:5; and here@10:5`,
				`E_PROPERTY_RELATION_COLLISION@12:1 relation "FIRSTNAME" (field: "firstname") in type "T" collides with property "firstname"; relation declared here@7:5; property declared here@10:5`,
			}, {
				`E_PROPERTY_RELATION_COLLISION@7:5 relation "FIRSTNAME" (field: "firstname") in type "S" collides with property "firstName"; property declared here@6:5`,
				`E_CASE_COLLISION@12:1 type "T" inherits properties "firstname" and "firstName" that collide (case-insensitive); declared here@10:5; and here@6:5`,
				`E_PROPERTY_RELATION_COLLISION@12:1 relation "FIRSTNAME" (field: "firstname") in type "T" collides with property "firstname"; relation declared here@7:5; property declared here@10:5`,
			}},
		},
		{
			[2]string{"S, P", "P, S"},
			func(clause string) string {
				return "type W {\n    id String primary\n}\nabstract type S {\n    firstname String\n    --> FIRSTNAME (one) W\n}\n" +
					"abstract type P {\n    firstName String\n}\ntype T extends " + clause + " {\n    id String primary\n}\n"
			},
			[2][]string{{
				`E_PROPERTY_RELATION_COLLISION@7:5 relation "FIRSTNAME" (field: "firstname") in type "S" collides with property "firstname"; property declared here@6:5`,
				`E_CASE_COLLISION@12:1 type "T" inherits properties "firstname" and "firstName" that collide (case-insensitive); declared here@6:5; and here@10:5`,
				`E_PROPERTY_RELATION_COLLISION@12:1 relation "FIRSTNAME" (field: "firstname") in type "T" collides with property "firstName"; relation declared here@7:5; property declared here@10:5`,
			}, {
				`E_PROPERTY_RELATION_COLLISION@7:5 relation "FIRSTNAME" (field: "firstname") in type "S" collides with property "firstname"; property declared here@6:5`,
				`E_CASE_COLLISION@12:1 type "T" inherits properties "firstName" and "firstname" that collide (case-insensitive); declared here@10:5; and here@6:5`,
				`E_PROPERTY_RELATION_COLLISION@12:1 relation "FIRSTNAME" (field: "firstname") in type "T" collides with property "firstName"; relation declared here@7:5; property declared here@10:5`,
			}},
		},
		{
			[2]string{"S, P", "P, S"},
			func(clause string) string {
				return "type W {\n    id String primary\n}\nabstract type S {\n    firstName String\n    --> FIRSTNAME (one) W\n}\n" +
					"abstract type P {\n    firstNAME String\n}\ntype T extends " + clause + " {\n    id String primary\n}\n"
			},
			[2][]string{{
				`E_PROPERTY_RELATION_COLLISION@7:5 relation "FIRSTNAME" (field: "firstname") in type "S" collides with property "firstName"; property declared here@6:5`,
				`E_CASE_COLLISION@12:1 type "T" inherits properties "firstName" and "firstNAME" that collide (case-insensitive); declared here@6:5; and here@10:5`,
				`E_PROPERTY_RELATION_COLLISION@12:1 relation "FIRSTNAME" (field: "firstname") in type "T" collides with property "firstNAME"; relation declared here@7:5; property declared here@10:5`,
			}, {
				`E_PROPERTY_RELATION_COLLISION@7:5 relation "FIRSTNAME" (field: "firstname") in type "S" collides with property "firstName"; property declared here@6:5`,
				`E_CASE_COLLISION@12:1 type "T" inherits properties "firstNAME" and "firstName" that collide (case-insensitive); declared here@10:5; and here@6:5`,
				`E_PROPERTY_RELATION_COLLISION@12:1 relation "FIRSTNAME" (field: "firstname") in type "T" collides with property "firstNAME"; relation declared here@7:5; property declared here@10:5`,
			}},
		},
		{
			[2]string{"S, C", "C, S"},
			func(clause string) string {
				return "type W {\n    id String primary\n}\npart type K {\n    k String\n}\n" +
					"abstract type S {\n    foo String\n    --> FOO (one) W\n}\nabstract type C {\n    *-> FOO (one) K\n}\n" +
					"type T extends " + clause + " {\n    id String primary\n}\n"
			},
			[2][]string{{
				`E_PROPERTY_RELATION_COLLISION@10:5 relation "FOO" (field: "foo") in type "S" collides with property "foo"; property declared here@9:5`,
				`E_PROPERTY_RELATION_COLLISION@15:1 relation "FOO" (field: "foo") in type "T" collides with property "foo"; relation declared here@13:5; property declared here@9:5`,
				`E_RELATION_COLLISION@15:1 type "T" carries an association and a composition both named "FOO"; association declared here@10:5; composition declared here@13:5`,
			}, {
				`E_PROPERTY_RELATION_COLLISION@10:5 relation "FOO" (field: "foo") in type "S" collides with property "foo"; property declared here@9:5`,
				`E_PROPERTY_RELATION_COLLISION@15:1 relation "FOO" (field: "foo") in type "T" collides with property "foo"; relation declared here@13:5; property declared here@9:5`,
				`E_RELATION_COLLISION@15:1 type "T" carries an association and a composition both named "FOO"; association declared here@10:5; composition declared here@13:5`,
			}},
		},
		{
			[2]string{"S, Q", "Q, S"},
			func(clause string) string {
				return "type W {\n    id String primary\n}\npart type K {\n    k String\n}\n" +
					"abstract type S {\n    foo String\n    --> FOO (one) W\n}\nabstract type Q {\n    --> Foo (one) W\n}\n" +
					"type T extends " + clause + " {\n    id String primary\n}\n"
			},
			[2][]string{{
				`E_PROPERTY_RELATION_COLLISION@10:5 relation "FOO" (field: "foo") in type "S" collides with property "foo"; property declared here@9:5`,
				`E_INVALID_NAME@13:9 relation name "Foo" is not UPPER_SNAKE: an uppercase letter, then uppercase letters, digits or underscores`,
				`E_RELATION_COLLISION@15:1 type "T" inherits conflicting definitions of relation "FOO" from S and Q; surviving definition declared here@10:5; conflicting definition declared here@13:5`,
			}, {
				`E_PROPERTY_RELATION_COLLISION@10:5 relation "FOO" (field: "foo") in type "S" collides with property "foo"; property declared here@9:5`,
				`E_INVALID_NAME@13:9 relation name "Foo" is not UPPER_SNAKE: an uppercase letter, then uppercase letters, digits or underscores`,
				`E_RELATION_COLLISION@15:1 type "T" inherits conflicting definitions of relation "Foo" from Q and S; surviving definition declared here@13:5; conflicting definition declared here@10:5`,
			}},
		},
	}
	for _, tt := range tests {
		var places [2][]string
		for j, clause := range tt.clauses {
			got := issueLines(issuesOf(t, tt.body(clause)))
			assert.Equal(t, tt.want[j], got, "extends %s", clause)
			for _, line := range got {
				place, _, _ := strings.Cut(line, " ")
				places[j] = append(places[j], place)
			}
		}
		assert.Equal(t, places[0], places[1], "the issues of extends %s and of extends %s", tt.clauses[0], tt.clauses[1])
	}
}

func TestCollision_APartTypeCarriesNoAssociation(t *testing.T) {
	t.Parallel()
	const owner = "type Customer {\n    id String primary\n}\n"
	tests := map[string]struct {
		body string
		want []string
	}{
		"its own": {
			"part type L {\n    n String\n    --> FOO (one) Customer\n}\n",
			[]string{
				`E_INVALID_ASSOCIATION_TARGET@7:5 part type "L" cannot declare association "FOO"`,
			},
		},
		"an inherited one": {
			"abstract type HasOwner {\n    --> OWNER (one) Customer\n}\npart type Line extends HasOwner {\n    qty Integer\n}\n",
			[]string{
				`E_INVALID_ASSOCIATION_TARGET@8:1 part type "Line" inherits association "OWNER" from HasOwner; a part type cannot carry an association; association declared here@6:5`,
			},
		},
		"an inherited one a part ancestor carries": {
			"abstract type HasOwner {\n    --> OWNER (one) Customer\n}\npart type Line extends HasOwner {\n    qty Integer\n}\n" +
				"part type SpecialLine extends Line {\n    note String\n}\n",
			[]string{
				`E_INVALID_ASSOCIATION_TARGET@8:1 part type "Line" inherits association "OWNER" from HasOwner; a part type cannot carry an association; association declared here@6:5`,
			},
		},
		"an inherited one a part carries above an abstract type": {
			"abstract type HasOwner {\n    --> OWNED_BY (one) Customer\n}\npart type P0 extends HasOwner {\n    id String primary\n}\n" +
				"abstract type Mid extends P0 {\n    m String\n}\npart type P1 extends Mid {\n    pid String primary\n}\n",
			[]string{
				`E_INVALID_ASSOCIATION_TARGET@8:1 part type "P0" inherits association "OWNED_BY" from HasOwner; a part type cannot carry an association; association declared here@6:5`,
				`E_INVALID_SUPERTYPE@11:27 abstract type "Mid" extends part type "P0": a supertype is abstract or of the subtype's own kind`,
			},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, issueLines(issuesOf(t, owner+tt.body)))
		})
	}
}

// The part's chain runs through a schema the entry never imports.
func TestCollision_APartInheritsAnAssociationThroughASchemaItNeverImports(t *testing.T) {
	t.Parallel()
	res := loadSourcesErr(t, map[string][]byte{
		"c.yammm":    []byte("schema \"c\"\n\nabstract type C {\n\textra String\n}\n"),
		"b.yammm":    []byte("schema \"b\"\n\nimport \"./c\" as c\n\ntype W {\n\tid String primary\n}\n\nabstract type B extends c.C {\n\t--> TO_W (one) W\n}\n"),
		"main.yammm": []byte("schema \"x\"\n\nimport \"./b\" as b\n\npart type X extends b.B {\n\tmine String\n}\n"),
	})
	assert.Equal(t, []string{
		`E_INVALID_ASSOCIATION_TARGET@5:1 part type "X" inherits association "TO_W" from b.B; a part type cannot carry an association; association declared here@10:2`,
	}, issueLines(res))
}

func TestCollision_ARelationTargetRefusalNamesAnImportedTypeByItsAlias(t *testing.T) {
	t.Parallel()
	dep := "schema \"dep\"\ntype C {\n    id String primary\n}\npart type P {\n    k String\n}\nabstract type Ab {\n    x String\n}\n"
	main := "schema \"main\"\nimport \"./dep\" as d\ntype T {\n    id String primary\n" +
		"    --> TO_PART (one) d.P\n    --> TO_ABSTRACT (one) d.Ab\n    *-> HOLDS (one) d.C\n}\n"
	res := loadSourcesErr(t, map[string][]byte{"main.yammm": []byte(main), "dep.yammm": []byte(dep)})
	assert.Equal(t, []string{
		`E_INVALID_ASSOCIATION_TARGET@5:5 association "TO_PART" in type "T" cannot target part type "d.P"`,
		`E_INVALID_ASSOCIATION_TARGET@6:5 association "TO_ABSTRACT" in type "T" cannot target abstract type "d.Ab" (associations must reference a concrete type)`,
		`E_INVALID_COMPOSITION_TARGET@7:5 composition "HOLDS" in type "T" must reference a part type, but "d.C" is not a part`,
	}, issueLines(res))
}

func TestCollision_AnUnknownRelationTargetNamesTheRelationsKind(t *testing.T) {
	t.Parallel()
	res := issuesOf(t, "type T {\n    id String primary\n    *-> PARTS (many) Nope\n    --> LINK (one) Gone\n}\n")
	assert.Equal(t, []string{
		`E_UNKNOWN_TYPE@4:22 type "Nope" referenced in composition "PARTS" does not exist`,
		`E_UNKNOWN_TYPE@5:20 type "Gone" referenced in association "LINK" does not exist`,
	}, issueLines(res))
}

// A composition whose target is not a part type holds no child, so it makes no instance infinite.
func TestCollision_ARefusedCompositionTargetFormsNoCycle(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		body string
		want []string
	}{
		"a concrete type composing itself": {
			"type A {\n    id String primary\n    *-> SELF (one) A\n}\n",
			[]string{
				`E_INVALID_COMPOSITION_TARGET@4:5 composition "SELF" in type "A" must reference a part type, but "A" is not a part`,
			},
		},
		"an abstract type composing itself": {
			"abstract type B {\n    *-> SELF (one) B\n}\n",
			[]string{
				`E_INVALID_COMPOSITION_TARGET@3:5 composition "SELF" in type "B" must reference a part type, but "B" is not a part`,
			},
		},
		"two concrete types composing each other": {
			"type A {\n    id String primary\n    *-> B_SLOT (one) B\n}\ntype B {\n    id String primary\n    *-> A_SLOT (one) A\n}\n",
			[]string{
				`E_INVALID_COMPOSITION_TARGET@4:5 composition "B_SLOT" in type "A" must reference a part type, but "B" is not a part`,
				`E_INVALID_COMPOSITION_TARGET@8:5 composition "A_SLOT" in type "B" must reference a part type, but "A" is not a part`,
			},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, issueLines(issuesOf(t, tt.body)))
		})
	}
}

// A cycle whose every composition is required has no finite instance.
func TestCollision_ARequiredCompositionCycleIsRefused(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		body string
		want []string
	}{
		"two parts, (one) and (one:many)": {
			"part type PA {\n\tn String\n\t*-> B (one:many) PB\n}\npart type PB {\n\tn String\n\t*-> BACK (one) PA\n}\n",
			[]string{
				`E_COMPOSITION_CYCLE@2:1 composition cycle detected: PA -> PB -> PA; every composition on it is required, so no instance of "PA" is finite; PA requires PB through B@4:2; PB requires PA through BACK@8:2`,
			},
		},
		"a part that requires itself": {
			"part type PA {\n\tn String\n\t*-> NEXT (one) PA\n}\n",
			[]string{
				`E_COMPOSITION_CYCLE@2:1 composition cycle detected: PA -> PA; every composition on it is required, so no instance of "PA" is finite; PA requires PA through NEXT@4:2`,
			},
		},
		"a required link out of the cycle": {
			"part type PA {\n\tn String\n\t*-> B (one) PB\n\t*-> C (one) PC\n}\npart type PB {\n\tn String\n\t*-> A (one) PA\n}\n" +
				"part type PC {\n\tn String\n}\n",
			[]string{
				`E_COMPOSITION_CYCLE@2:1 composition cycle detected: PA -> PB -> PA; every composition on it is required, so no instance of "PA" is finite; PA requires PB through B@4:2; PB requires PA through A@9:2`,
			},
		},
		"a link a part inherits": {
			"abstract type Base {\n\t*-> NEXT (one) PA\n}\npart type PA extends Base {\n\tn String\n}\n",
			[]string{
				`E_COMPOSITION_CYCLE@5:1 composition cycle detected: PA -> PA; every composition on it is required, so no instance of "PA" is finite; PA requires PA through NEXT@3:2`,
			},
		},
		"two groups": {
			"part type PA {\n\tn String\n\t*-> B (one) PB\n\t*-> C (_) PC\n}\npart type PB {\n\tn String\n\t*-> A (one) PA\n}\n" +
				"part type PC {\n\tn String\n\t*-> C (one:many) PC\n}\n",
			[]string{
				`E_COMPOSITION_CYCLE@2:1 composition cycle detected: PA -> PB -> PA; every composition on it is required, so no instance of "PA" is finite; PA requires PB through B@4:2; PB requires PA through A@9:2`,
				`E_COMPOSITION_CYCLE@11:1 composition cycle detected: PC -> PC; every composition on it is required, so no instance of "PC" is finite; PC requires PC through C@13:2`,
			},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, issueLines(issuesOf(t, tt.body)))
		})
	}
}

func TestCollision_ACompositionCycleWithAnOptionalLinkLoads(t *testing.T) {
	t.Parallel()
	for _, multiplicity := range []string{"(_:one)", "(many)", "(_:many)"} {
		loadOK(t, "schema \"c\"\npart type PA {\n\tn String\n\t*-> B (one) PB\n}\npart type PB {\n\tn String\n\t*-> BACK "+multiplicity+" PA\n}\n")
	}
}

// The one issue stands at the type declared first, names the shortest cycle through it and relates every
// required link.
func TestCollision_TypesThatRequireOneAnotherDrawOneIssueInAnyOrder(t *testing.T) {
	t.Parallel()
	decls := map[string]string{
		"PA": "part type PA {\n\tn String\n\t*-> B (one) PB\n\t*-> C (one) PC\n}",
		"PB": "part type PB {\n\tn String\n\t*-> D (one) PD\n}",
		"PC": "part type PC {\n\tn String\n\t*-> D (one) PD\n}",
		"PD": "part type PD {\n\tn String\n\t*-> A (one) PA\n}",
	}
	tests := []struct {
		order []string
		want  []string
	}{
		{[]string{"PA", "PB", "PC", "PD"}, []string{
			`E_COMPOSITION_CYCLE@2:1 composition cycle detected: PA -> PB -> PD -> PA; every composition on it is required, so no instance of "PA" is finite; PA requires PB through B@4:2; PA requires PC through C@5:2; PB requires PD through D@9:2; PC requires PD through D@13:2; PD requires PA through A@17:2`,
		}},
		{[]string{"PD", "PC", "PB", "PA"}, []string{
			`E_COMPOSITION_CYCLE@2:1 composition cycle detected: PD -> PA -> PB -> PD; every composition on it is required, so no instance of "PD" is finite; PD requires PA through A@4:2; PC requires PD through D@8:2; PB requires PD through D@12:2; PA requires PB through B@16:2; PA requires PC through C@17:2`,
		}},
		{[]string{"PC", "PD", "PA", "PB"}, []string{
			`E_COMPOSITION_CYCLE@2:1 composition cycle detected: PC -> PD -> PA -> PC; every composition on it is required, so no instance of "PC" is finite; PC requires PD through D@4:2; PD requires PA through A@8:2; PA requires PB through B@12:2; PA requires PC through C@13:2; PB requires PD through D@17:2`,
		}},
	}
	for _, tt := range tests {
		t.Run(tt.order[0]+" first", func(t *testing.T) {
			t.Parallel()
			var body strings.Builder
			for _, name := range tt.order {
				body.WriteString(decls[name] + "\n")
			}
			assert.Equal(t, tt.want, issueLines(issuesOf(t, body.String())))
		})
	}
}
