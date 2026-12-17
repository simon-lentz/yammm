package neo4j

import (
	"testing"

	"github.com/simon-lentz/yammm/schema/cypher"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConstraintDiff_AllMatch(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}

	desired := []cypher.Constraint{
		{Kind: cypher.ConstraintUnique, LabelOrType: "test__Entity", Properties: []string{"id"}, TypeExpr: ""},
		{Kind: cypher.ConstraintNotNull, LabelOrType: "test__Entity", Properties: []string{"name"}, TypeExpr: ""},
	}

	actual := []RemoteConstraint{
		{Name: "c1", Type: "UNIQUENESS", EntityType: "NODE", LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"id"}},
		{Name: "c2", Type: "NODE_PROPERTY_EXISTENCE", EntityType: "NODE", LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"name"}},
	}

	result := diff(a, desired, nil, actual, nil, testOwned()).Constraints
	assert.Len(t, result.Match, 2)
	assert.Empty(t, result.Drift)
	assert.Empty(t, result.Create)
	assert.Empty(t, result.Drop)
}

func TestConstraintDiff_CreateNew(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}

	desired := []cypher.Constraint{
		{Kind: cypher.ConstraintUnique, LabelOrType: "test__Entity", Properties: []string{"id"}},
		{Kind: cypher.ConstraintType, LabelOrType: "test__Entity", Properties: []string{"name"}, TypeExpr: "STRING"},
	}

	actual := []RemoteConstraint{
		{Name: "c1", Type: "UNIQUENESS", EntityType: "NODE", LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"id"}},
	}

	result := diff(a, desired, nil, actual, nil, testOwned()).Constraints
	assert.Len(t, result.Match, 1)
	assert.Len(t, result.Create, 1)
	assert.Equal(t, "STRING", result.Create[0].TypeExpr)
}

func TestConstraintDiff_DropOrphaned(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}

	desired := []cypher.Constraint{
		{Kind: cypher.ConstraintUnique, LabelOrType: "test__Entity", Properties: []string{"id"}},
	}

	actual := []RemoteConstraint{
		{Name: "c1", Type: "UNIQUENESS", EntityType: "NODE", LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"id"}},
		{Name: "c2", Type: "NODE_PROPERTY_EXISTENCE", EntityType: "NODE", LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"old_field"}},
	}

	result := diff(a, desired, nil, actual, nil, testOwned()).Constraints
	assert.Len(t, result.Match, 1)
	assert.Len(t, result.Drop, 1)
	assert.Equal(t, "old_field", result.Drop[0].Properties[0])
}

func TestConstraintDiff_TypeDrift(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}

	desired := []cypher.Constraint{
		{Kind: cypher.ConstraintType, LabelOrType: "test__Entity", Properties: []string{"name"}, TypeExpr: "STRING"},
	}

	actual := []RemoteConstraint{
		{Name: "c1", Type: "NODE_PROPERTY_TYPE", EntityType: "NODE", LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"name"}, PropertyType: "INTEGER"},
	}

	result := diff(a, desired, nil, actual, nil, testOwned()).Constraints
	assert.Empty(t, result.Match)
	assert.Len(t, result.Drift, 1)
	assert.Contains(t, result.Drift[0].Reason, "property type mismatch")
	assert.Contains(t, result.Drift[0].Reason, "schema STRING")
	assert.Contains(t, result.Drift[0].Reason, "database INTEGER")
}

func TestConstraintDiff_FiltersNonOwnedConstraints(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}

	desired := []cypher.Constraint{
		{Kind: cypher.ConstraintUnique, LabelOrType: "test__Entity", Properties: []string{"id"}},
	}

	actual := []RemoteConstraint{
		{Name: "c1", Type: "UNIQUENESS", EntityType: "NODE", LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"id"}},
		{Name: "other", Type: "UNIQUENESS", EntityType: "NODE", LabelsOrTypes: []string{"other_schema__Foo"}, Properties: []string{"id"}},
	}

	result := diff(a, desired, nil, actual, nil, testOwned()).Constraints
	assert.Len(t, result.Match, 1)
	assert.Empty(t, result.Drop)
}

func TestConstraintDiff_Empty(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}
	result := diff(a, nil, nil, nil, nil, testOwned()).Constraints
	assert.Empty(t, result.Match)
	assert.Empty(t, result.Drift)
	assert.Empty(t, result.Create)
	assert.Empty(t, result.Drop)
}

func TestConstraintDiff_CompositeKeys(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}

	desired := []cypher.Constraint{
		{Kind: cypher.ConstraintUnique, LabelOrType: "test__Record", Properties: []string{"schema_id", "record_id"}},
	}

	actual := []RemoteConstraint{
		{Name: "c1", Type: "UNIQUENESS", EntityType: "NODE", LabelsOrTypes: []string{"test__Record"}, Properties: []string{"record_id", "schema_id"}},
	}

	result := diff(a, desired, nil, actual, nil, testOwned()).Constraints
	require.Len(t, result.Match, 1)
}

// A RANGE declaration over a declared key constraint's label and properties, in order, is Served, never a
// Create: its create beside the constraint is a no-op, and before it makes the server refuse the constraint.
func TestDiff_AnIndexAKeyConstraintRealisesIsServed(t *testing.T) {
	t.Parallel()
	for _, kind := range []cypher.ConstraintKind{cypher.ConstraintUnique, cypher.ConstraintNodeKey} {
		key := crossDeclaredConstraint("px__Doc_key", kind, "a", "b")
		served := crossDeclaredIndex("px__Doc_a_b_idx", "a", "b")
		other := []cypher.Index{
			crossDeclaredIndex("px__Doc_b_a_idx", "b", "a"),
			crossDeclaredIndex("px__Doc_a_idx", "a"),
			{Name: "px__Doc_a_b_fulltext_idx", Kind: cypher.IndexFulltext, Label: crossLabel, Properties: []string{"a", "b"}},
		}
		plan := diff(cypher.Config{Edition: cypher.Enterprise}, []cypher.Constraint{key}, append([]cypher.Index{served}, other...), nil, nil, ownedSet(crossLabel))
		require.Len(t, plan.Indexes.Served, 1, "%s", kind)
		assert.Equal(t, IndexServed{Desired: served, Constraint: key}, plan.Indexes.Served[0], "%s", kind)
		assert.ElementsMatch(t, other, plan.Indexes.Create, "%s: every other declaration is created", kind)
		assert.Equal(t, []cypher.Constraint{key}, plan.Constraints.Create, "%s", kind)
	}
}

// A matched key constraint serves a declaration only in the declared order and with its backing index online.
// In another order the index is created, and while the backing index populates the declaration is Unverified.
func TestDiff_AMatchedKeyConstraintServesOnlyInOrderAndOnline(t *testing.T) {
	t.Parallel()
	key := crossDeclaredConstraint("px__Doc_key", cypher.ConstraintUnique, "a", "b")
	declared := crossDeclaredIndex("px__Doc_a_b_idx", "a", "b")
	run := func(state string, props ...string) IndexDiff {
		return diff(cypher.Config{}, []cypher.Constraint{key}, []cypher.Index{declared},
			[]RemoteConstraint{crossConstraint("px__Doc_key", "UNIQUENESS", props...)},
			[]RemoteIndex{crossIndex("px__Doc_key", "px__Doc_key", state, props...)}, ownedSet(crossLabel)).Indexes
	}

	online := run("ONLINE", "a", "b")
	assert.Equal(t, []IndexServed{{Desired: declared, Constraint: key}}, online.Served)
	assert.Empty(t, online.Create)

	reordered := run("ONLINE", "b", "a")
	assert.Empty(t, reordered.Served)
	assert.Equal(t, []cypher.Index{declared}, reordered.Create)

	populating := run("POPULATING", "a", "b")
	assert.Empty(t, populating.Served)
	require.Len(t, populating.Unverified, 1)
	assert.Equal(t, declared, populating.Unverified[0].Desired)
	assert.Equal(t, "px__Doc_key", populating.Unverified[0].Actual.Name)
	assert.Zero(t, populating.Excluded, "the backing index is accounted once, as the Unverified row's Actual")
}
