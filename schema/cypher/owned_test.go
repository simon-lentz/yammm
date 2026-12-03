package cypher

import (
	"slices"
	"strings"
	"testing"
)

// A separator the schema name keeps the rule under is used as configured.
// "_" would be refused for schema "index_test", which holds it.
func TestIndexes_AConfiguredSeparatorIsUsed(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "indexes.yammm")
	got, err := Config{LabelSeparator: "Z"}.Indexes(s)
	if err != nil {
		t.Fatalf("separator Z keeps the label rule for schema index_test: %v", err)
	}
	if len(got) == 0 {
		t.Fatal("expected indexes to be emitted")
	}
	for _, idx := range got {
		if !strings.HasPrefix(idx.Label, "index_testZ") {
			t.Errorf("label %q does not use the configured separator", idx.Label)
		}
	}
}

// Property-level @index and @vector iterate the MERGED property set, so an
// annotation declared on an abstract ancestor emits for each concrete subtype's
// own label. This is the only fixture in the package that annotates an inherited
// property; every other one annotates a property the annotated type owns, and so
// says nothing about whether a consumer annotating a mixin gets DDL at all.
func TestIndexes_InheritedPropertyAnnotations(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "indexes_inherited.yammm")
	indexes, err := Config{}.Indexes(s)
	if err != nil {
		t.Fatalf("Indexes: %v", err)
	}

	var names []string
	for _, idx := range indexes {
		names = append(names, idx.Name)
	}
	slices.Sort(names)

	want := []string{
		"inherit_test__Alpha_audited_at_idx",
		"inherit_test__Alpha_vec_vector_idx",
		"inherit_test__Beta_audited_at_idx",
		"inherit_test__Beta_vec_vector_idx",
	}
	if !slices.Equal(names, want) {
		t.Errorf("inherited property annotations emitted %v; want %v", names, want)
	}

	// The abstract declarer itself emits nothing — it has no label.
	for _, idx := range indexes {
		if strings.Contains(idx.Label, "Auditable") {
			t.Errorf("abstract declarer emitted an index: %s", idx.Statement)
		}
	}
}

// ownsLabel reports whether o owns label as a node label.
func ownsLabel(o *Ownership, label string) bool {
	_, ok := o.Lookup("NODE", []string{label})
	return ok
}

// entityOf is the SHOW CONSTRAINTS entity type of k.
func entityOf(k ConstraintKind) string {
	if k == ConstraintRelationshipNotNull || k == ConstraintRelationshipType {
		return "RELATIONSHIP"
	}
	return "NODE"
}

// Config.Ownership is what every diff scopes itself by, and the neo4j diff
// tests hand-build their sets. If it stopped agreeing with the labels and types
// the emitters produce, every diff would own nothing, report every declared
// object as a Create and every remote object as neither matched nor dropped,
// and the suite would stay green.
func TestOwnership_MatchesEmittedLabelsAndTypes(t *testing.T) {
	t.Parallel()
	for _, fixture := range []string{"indexes.yammm", "relationships.yammm"} {
		s := loadSchema(t, fixture)
		a := Config{}
		owned := a.Ownership(s)

		indexes, err := a.Indexes(s)
		if err != nil {
			t.Fatalf("%s: Indexes: %v", fixture, err)
		}
		for _, idx := range indexes {
			if !ownsLabel(owned, idx.Label) {
				t.Errorf("%s: emitted an index on %q, which Ownership does not hold", fixture, idx.Label)
			}
		}

		constraints, genErr := a.Constraints(s)
		if genErr != nil {
			t.Fatalf("%s: Constraints: %v", fixture, genErr)
		}
		if len(constraints) == 0 {
			t.Fatalf("%s emitted no constraints; the assertion would be vacuous", fixture)
		}
		for _, c := range constraints {
			if got, ok := owned.Lookup(entityOf(c.Kind), []string{c.LabelOrType}); !ok || got != c.LabelOrType {
				t.Errorf("%s: emitted %s on %q, which Ownership does not hold", fixture, c.Kind, c.LabelOrType)
			}
		}
	}

	owned := Config{}.Ownership(loadSchema(t, "indexes.yammm"))
	if ownsLabel(owned, "index_test__Tracked") {
		t.Error("an abstract type's label is owned; it can hold no objects")
	}
	if ownsLabel(owned, "other__Thing") {
		t.Error("a foreign label is owned")
	}
}

// A relationship type is owned when a non-abstract type of the closure writes
// it, an inherited relation and a composition with no property included, and a
// label and a relationship type of one spelling are never mixed.
func TestOwnership_HoldsRelationshipTypesApartFromLabels(t *testing.T) {
	t.Parallel()
	s := loadSource(t, `schema "R"

abstract type Base {
	id String primary
	--> T (_:one) EL
}

type EL {
	id String primary
	--> R__EL (_:one) EL
}

type Whole extends Base {
	*-> PARTS (_:many) Piece
}

part type Piece { name String primary }
`)
	owned := Config{}.Ownership(s)
	for _, rel := range []string{"T", "PARTS", "R__EL"} {
		if got, ok := owned.Lookup("RELATIONSHIP", []string{rel}); !ok || got != rel {
			t.Errorf("Lookup(RELATIONSHIP, %q) = %q, %v; want it owned", rel, got, ok)
		}
		if _, ok := owned.Lookup("NODE", []string{rel}); ok && rel != "R__EL" {
			t.Errorf("relationship type %q is owned as a node label", rel)
		}
	}
	for _, entity := range []string{"relationship", "Relationship"} {
		if _, ok := owned.Lookup(entity, []string{"T"}); !ok {
			t.Errorf("Lookup(%q, T): the entity type is not read case-insensitively", entity)
		}
	}
	for _, entity := range []string{"node", "Node"} {
		if _, ok := owned.Lookup(entity, []string{"R__Whole"}); !ok {
			t.Errorf("Lookup(%q, R__Whole): the entity type is not read case-insensitively", entity)
		}
	}
	if _, ok := owned.Lookup("RELATIONSHIP", []string{"R__Whole"}); ok {
		t.Error("a node label is owned as a relationship type")
	}
	if !ownsLabel(owned, "R__EL") {
		t.Error("the type EL's label, which spells the relationship type R__EL, is not owned")
	}
	for _, entity := range []string{"", "EDGE"} {
		if _, ok := owned.Lookup(entity, []string{"T", "R__EL"}); ok {
			t.Errorf("Lookup(%q, ...) owned a name; an entity type that names no namespace owns nothing", entity)
		}
	}
}

// The set deliberately includes labels the emitters refuse under a separator
// that breaks the label rule: a database may still hold objects on that label
// from an earlier configuration, and they are the schema's to report.
func TestOwnership_IncludesLabelsTheEmittersSkip(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "indexes.yammm")
	a := Config{LabelSeparator: "-"}

	if !ownsLabel(a.Ownership(s), "index_test-Document") {
		t.Error("a label the emitters refuse is not owned")
	}
	if idx, err := a.Indexes(s); err == nil || idx != nil {
		t.Error("precondition: the emitters should reject this configuration entirely")
	}
}

// A nil *Ownership owns nothing: a documented zero value, pinned so it cannot
// become incidental.
func TestOwnership_NilOwnsNothing(t *testing.T) {
	t.Parallel()
	var owned *Ownership
	if _, ok := owned.Lookup("NODE", []string{"a", "b"}); ok {
		t.Error("a nil Ownership resolved an owned label")
	}
	if _, ok := (&Ownership{}).Lookup("RELATIONSHIP", []string{"a"}); ok {
		t.Error("a zero Ownership resolved an owned type")
	}
}

// Lookup answers with the first name it owns, in the object's own order.
func TestOwnership_LookupAnswersTheFirstOwnedLabel(t *testing.T) {
	t.Parallel()

	owned := Config{}.Ownership(loadSchema(t, "multiple_types.yammm"))
	for _, labels := range [][]string{
		{"multi_test__Gadget", "multi_test__Widget"},
		{"unowned", "multi_test__Gadget", "multi_test__Widget"},
	} {
		if got, ok := owned.Lookup("NODE", labels); !ok || got != "multi_test__Gadget" {
			t.Errorf("Lookup(NODE, %q) = %q, %v; want multi_test__Gadget, true", labels, got, ok)
		}
	}
}
