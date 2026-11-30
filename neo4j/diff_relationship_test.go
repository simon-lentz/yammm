package neo4j

import (
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/schema/cypher"
)

// memberSchema declares HAS_MEMBER's funding as funding, with the
// relationship's run_id required beside it.
func memberSchema(t *testing.T, funding string) string {
	t.Helper()
	return `schema "m"

type Issue { id String primary }

type Program {
	id String primary
	--> HAS_MEMBER (_:many) Issue {
		run_id UUID required` + funding + `
	}
}
`
}

// remoteRows renders constraints as the rows SHOW CONSTRAINTS reports for them.
func remoteRows(constraints []cypher.Constraint) []RemoteConstraint {
	rows := make([]RemoteConstraint, 0, len(constraints))
	for _, c := range constraints {
		entity := "NODE"
		if c.Kind == cypher.ConstraintRelationshipNotNull || c.Kind == cypher.ConstraintRelationshipType {
			entity = "RELATIONSHIP"
		}
		rows = append(rows, RemoteConstraint{
			Name: c.Name, Type: c.Kind.String(), EntityType: entity,
			LabelsOrTypes: []string{c.LabelOrType}, Properties: c.Properties, PropertyType: c.TypeExpr,
		})
	}
	return rows
}

// planFor plans the schema src under c against rows, failing on a refusal.
func planFor(t *testing.T, c cypher.Config, src string, rows []RemoteConstraint) ConstraintDiff {
	t.Helper()
	plan, err := Diff(c, loadInline(t, src), rows, nil)
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	return plan.Constraints
}

func names(rows []RemoteConstraint) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Name
	}
	slices.Sort(out)
	return out
}

// A database the schema's own DDL built matches it, the relationship kinds
// included; making a required edge property optional leaves its NOT NULL as a
// Drop, and removing the property leaves its type constraint as one too, so
// either order of a schema's moves converges.
func TestDiff_ARelationshipConstraintFollowsItsProperty(t *testing.T) {
	t.Parallel()
	c := cypher.Config{}
	v1 := memberSchema(t, "\n\t\tfunding Enum[\"a\", \"b\"] required")
	desired, err := c.Constraints(loadInline(t, v1))
	if err != nil {
		t.Fatal(err)
	}
	rows := remoteRows(desired)

	in := planFor(t, c, v1, rows)
	if len(in.Match) != len(desired) || len(in.Create)+len(in.Drift)+len(in.Drop) != 0 {
		t.Fatalf("the schema's own DDL does not match it: %+v", in)
	}
	var rel []string
	for _, m := range in.Match {
		if m.Actual.EntityType == "RELATIONSHIP" {
			rel = append(rel, m.Desired.Name)
		}
	}
	want := []string{"HAS_MEMBER_funding_rel_not_null", "HAS_MEMBER_funding_rel_type", "HAS_MEMBER_run_id_rel_not_null", "HAS_MEMBER_run_id_rel_type"}
	slices.Sort(rel)
	if !slices.Equal(rel, want) {
		t.Errorf("matched relationship constraints %v, want %v", rel, want)
	}

	optional := planFor(t, c, memberSchema(t, "\n\t\tfunding Enum[\"a\", \"b\"]"), rows)
	if got := names(optional.Drop); !slices.Equal(got, []string{"HAS_MEMBER_funding_rel_not_null"}) {
		t.Errorf("funding made optional: Drop %v, want its NOT NULL alone", got)
	}
	removed := planFor(t, c, memberSchema(t, ""), rows)
	if got := names(removed.Drop); !slices.Equal(got, []string{"HAS_MEMBER_funding_rel_not_null", "HAS_MEMBER_funding_rel_type"}) {
		t.Errorf("funding removed: Drop %v, want both funding constraints", got)
	}
}

// A relationship type constraint enforcing another type drifts, as a node one
// does.
func TestDiff_ARelationshipTypeConstraintOfAnotherTypeDrifts(t *testing.T) {
	t.Parallel()
	c := cypher.Config{}
	src := memberSchema(t, "")
	desired, err := c.Constraints(loadInline(t, src))
	if err != nil {
		t.Fatal(err)
	}
	rows := remoteRows(desired)
	for i := range rows {
		if rows[i].Name == "HAS_MEMBER_run_id_rel_type" {
			rows[i].PropertyType = "INTEGER"
		}
	}
	got := planFor(t, c, src, rows)
	if len(got.Drift) != 1 || got.Drift[0].Desired.Name != "HAS_MEMBER_run_id_rel_type" {
		t.Fatalf("Drift = %+v, want HAS_MEMBER_run_id_rel_type", got.Drift)
	}
}

// A relationship row is owned in the relationship namespace alone, and only
// when its kind is one the configuration declares on a relationship: every
// other row is left out of the plan and counted.
func TestDiff_ARelationshipRowIsOwnedByItsTypeAndKind(t *testing.T) {
	t.Parallel()
	src := memberSchema(t, "")
	stale := func(name, typ, entity, on string) RemoteConstraint {
		return RemoteConstraint{Name: name, Type: typ, EntityType: entity, LabelsOrTypes: []string{on}, Properties: []string{"old"}, PropertyType: "STRING"}
	}
	for _, tc := range []struct {
		name     string
		c        cypher.Config
		row      RemoteConstraint
		wantDrop bool
	}{
		{"an owned relationship type's undeclared NOT NULL", cypher.Config{}, stale("s", "RELATIONSHIP_PROPERTY_EXISTENCE", "RELATIONSHIP", "HAS_MEMBER"), true},
		{"an owned relationship type's undeclared type constraint", cypher.Config{}, stale("s", "RELATIONSHIP_PROPERTY_TYPE", "relationship", "HAS_MEMBER"), true},
		{"a relationship type no relation writes", cypher.Config{}, stale("s", "RELATIONSHIP_PROPERTY_EXISTENCE", "RELATIONSHIP", "OTHER"), false},
		{"a relationship kind the DSL cannot declare", cypher.Config{}, stale("s", "RELATIONSHIP_UNIQUENESS", "RELATIONSHIP", "HAS_MEMBER"), false},
		{"a relationship kind on a node row", cypher.Config{}, stale("s", "RELATIONSHIP_PROPERTY_EXISTENCE", "NODE", "m__Program"), false},
		{"a node kind on a relationship row", cypher.Config{}, stale("s", "NODE_PROPERTY_EXISTENCE", "RELATIONSHIP", "HAS_MEMBER"), false},
		{"a relationship type spelled as an owned label", cypher.Config{}, stale("s", "RELATIONSHIP_PROPERTY_EXISTENCE", "RELATIONSHIP", "m__Program"), false},
		{"a relationship kind under Community", cypher.Config{Edition: cypher.Community}, stale("s", "RELATIONSHIP_PROPERTY_EXISTENCE", "RELATIONSHIP", "HAS_MEMBER"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			desired, err := tc.c.Constraints(loadInline(t, src))
			if err != nil {
				t.Fatal(err)
			}
			got := planFor(t, tc.c, src, append(remoteRows(desired), tc.row))
			if dropped := slices.Contains(names(got.Drop), "s"); dropped != tc.wantDrop {
				t.Errorf("Drop holds the row: %v, want %v (%+v)", dropped, tc.wantDrop, got)
			}
			if want := map[bool]int{true: 0, false: 1}[tc.wantDrop]; got.Excluded != want {
				t.Errorf("Excluded = %d, want %d", got.Excluded, want)
			}
		})
	}
}

// A reason that names a relationship row says its names are relationship
// types, never writing one as a label, whatever the case of its entity type;
// a row with no type says so.
func TestDiff_ARelationshipBlockerIsNamedAsARelationshipType(t *testing.T) {
	t.Parallel()
	c := cypher.Config{}
	src := memberSchema(t, "")
	desired, err := c.Constraints(loadInline(t, src))
	if err != nil {
		t.Fatal(err)
	}
	var rows []RemoteConstraint
	for _, r := range remoteRows(desired) {
		if r.Name == "HAS_MEMBER_run_id_rel_type" {
			r.LabelsOrTypes, r.EntityType = []string{"OTHER"}, "Relationship"
		}
		rows = append(rows, r)
	}
	got := planFor(t, c, src, rows)
	if len(got.Drift) != 1 {
		t.Fatalf("Drift = %+v, want the type constraint whose name OTHER's row holds", got.Drift)
	}
	if reason := got.Drift[0].Reason; !strings.Contains(reason, "constraint on relationship type OTHER") {
		t.Errorf("reason %q does not name OTHER as a relationship type", reason)
	}

	lookup := RemoteIndex{Name: "HAS_MEMBER_run_id_rel_type", Type: "LOOKUP", EntityType: "RELATIONSHIP"}
	unrealised := slices.DeleteFunc(remoteRows(desired), func(r RemoteConstraint) bool { return r.Name == lookup.Name })
	plan, err := Diff(c, loadInline(t, src), unrealised, []RemoteIndex{lookup})
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if len(plan.Constraints.Drift) != 1 || !strings.Contains(plan.Constraints.Drift[0].Reason, "LOOKUP index on no relationship type") {
		t.Errorf("Drift %+v: want the LOOKUP index on no relationship type named", plan.Constraints.Drift)
	}
}

// A union type constraint matches the server's row whatever order and case the
// row writes its members in, and drifts when the row admits other types.
func TestDiff_AUnionTypeConstraintComparesItsMembers(t *testing.T) {
	t.Parallel()
	c := cypher.Config{}
	src := `schema "f"

type P { id String primary }

type Org {
	id String primary
	--> FUNDS (_:many) P { amount Integer required }
}

type Bank {
	id String primary
	--> FUNDS (_:many) P { amount String required }
}
`
	desired, err := c.Constraints(loadInline(t, src))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		propertyType string
		drift        bool
	}{
		{"STRING | INTEGER", false},
		{"integer|string", false},
		{"STRING", true},
		{"INTEGER", true},
		{"STRING | INTEGER | FLOAT", true},
		{"STRING | INTEGER | STRING", false},
		{"LIST<STRING | INTEGER>", true},
	} {
		var rows []RemoteConstraint
		for _, r := range remoteRows(desired) {
			if r.Name == "FUNDS_amount_rel_type" {
				r.PropertyType = tc.propertyType
			}
			rows = append(rows, r)
		}
		got := planFor(t, c, src, rows)
		if drifted := len(got.Drift) == 1; drifted != tc.drift || len(got.Drift) > 1 {
			t.Errorf("row %q: Drift %+v, want drift %v", tc.propertyType, got.Drift, tc.drift)
		}
		if !tc.drift && len(got.Match) != len(desired) {
			t.Errorf("row %q: Match %d, want %d", tc.propertyType, len(got.Match), len(desired))
		}
	}
}

// An index whose name a relationship constraint or a relationship index holds
// drifts, and its reason names the holder's relationship type.
func TestDiff_AnIndexNameHeldOnARelationshipTypeIsNamedSo(t *testing.T) {
	t.Parallel()
	c := cypher.Config{}
	s := loadInline(t, "schema \"p\"\n\ntype T {\n\tid String primary\n\tx String @index\n}\n")
	indexes, err := c.Indexes(s)
	if err != nil {
		t.Fatal(err)
	}
	name := indexes[0].Name
	for _, tc := range []struct {
		holder      string
		constraints []RemoteConstraint
		indexes     []RemoteIndex
	}{
		{"constraint", []RemoteConstraint{{Name: name, Type: "RELATIONSHIP_PROPERTY_EXISTENCE", EntityType: "RELATIONSHIP", LabelsOrTypes: []string{"OTHER"}, Properties: []string{"x"}}}, nil},
		{"index", nil, []RemoteIndex{{Name: name, Type: "RANGE", EntityType: "RELATIONSHIP", LabelsOrTypes: []string{"OTHER"}, Properties: []string{"x"}}}},
	} {
		plan, err := Diff(c, s, tc.constraints, tc.indexes)
		if err != nil {
			t.Fatalf("%s: Diff: %v", tc.holder, err)
		}
		if len(plan.Indexes.Drift) != 1 || !strings.Contains(plan.Indexes.Drift[0].Reason, "on relationship type OTHER") {
			t.Errorf("%s: index Drift %+v, want its reason to name relationship type OTHER", tc.holder, plan.Indexes.Drift)
		}
	}
}
