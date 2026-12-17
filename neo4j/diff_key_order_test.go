package neo4j

import (
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/schema/cypher"
)

func TestIndexDiff_ACompositeMatchesInItsDeclaredOrder(t *testing.T) {
	t.Parallel()

	desired := []cypher.Index{{Kind: cypher.IndexRange, Label: "test__Entity", Properties: []string{"b", "a"}}}
	actual := []RemoteIndex{{Name: "i1", Type: "RANGE", EntityType: "NODE", State: "ONLINE", LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"b", "a"}}}
	wantCounts(t, diff(cypher.Config{}, nil, desired, nil, actual, testOwned()).Indexes, 1, 0, 0, 0, 0)
}

func TestConstraintDiff_TheExactPhasePairsTheDeclaredOrder(t *testing.T) {
	t.Parallel()

	desired := []cypher.Constraint{{Name: "want", Kind: cypher.ConstraintUnique, LabelOrType: "test__Entity", Properties: []string{"b", "a"}}}
	actual := []RemoteConstraint{rc("r1", "test__Entity", "a", "b"), rc("r2", "test__Entity", "b", "a")}
	got := diff(cypher.Config{}, desired, nil, actual, nil, testOwned()).Constraints
	if len(got.Match) != 1 || got.Match[0].Actual.Name != "r2" {
		t.Errorf("match = %+v; want the declared-order row r2", got.Match)
	}
}

func TestConstraintDiff_ANameDriftNamesBothKinds(t *testing.T) {
	t.Parallel()

	desired := []cypher.Constraint{{Name: "x", Kind: cypher.ConstraintUnique, LabelOrType: "test__Entity", Properties: []string{"id"}}}
	actual := []RemoteConstraint{{Name: "x", Type: "NODE_PROPERTY_EXISTENCE", EntityType: "NODE", LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"id"}}}
	got := diff(cypher.Config{}, desired, nil, actual, nil, testOwned()).Constraints
	if len(got.Drift) != 1 || !strings.Contains(got.Drift[0].Reason, "schema UNIQUENESS(id), database NODE_PROPERTY_EXISTENCE(id)") {
		t.Errorf("drift = %+v", got.Drift)
	}
}

func TestDiff_ANameDriftRendersBothShapesAlike(t *testing.T) {
	t.Parallel()

	desiredC := []cypher.Constraint{{Name: "x", Kind: cypher.ConstraintUnique, LabelOrType: "test__Entity", Properties: []string{"a", "b"}}}
	actualC := []RemoteConstraint{rc("x", "test__Entity", "c", "a")}
	desiredI := []cypher.Index{{Name: "i", Kind: cypher.IndexRange, Label: "test__Entity", Properties: []string{"b", "a"}}}
	actualI := []RemoteIndex{{Name: "i", Type: "RANGE", EntityType: "NODE", State: "ONLINE", LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"c", "a"}}}
	plan := diff(cypher.Config{}, desiredC, desiredI, actualC, actualI, testOwned())
	for _, tc := range []struct {
		kind    string
		reasons []string
		want    string
	}{
		{"constraint", driftReasons(plan.Constraints.Drift), `constraint "x" exists with a different definition: schema UNIQUENESS(a, b), database UNIQUENESS(c, a)`},
		{"index", indexDriftReasons(plan.Indexes.Drift), `index "i" exists with a different definition: schema RANGE(b, a), database RANGE(c, a)`},
	} {
		if len(tc.reasons) != 1 || !strings.HasPrefix(tc.reasons[0], tc.want) {
			t.Errorf("%s drift reasons = %q; want one starting %q", tc.kind, tc.reasons, tc.want)
		}
	}
}

func driftReasons(drift []ConstraintDrift) []string {
	out := make([]string, len(drift))
	for i, d := range drift {
		out[i] = d.Reason
	}
	return out
}

func indexDriftReasons(drift []IndexDrift) []string {
	out := make([]string, len(drift))
	for i, d := range drift {
		out[i] = d.Reason
	}
	return out
}

// A Community plan keeps a NODE KEY it cannot declare, so the key's backing index serves the declaration.
func TestIndexDiff_ALowerCaseBackingIndexServes(t *testing.T) {
	t.Parallel()

	desired := []cypher.Index{{Name: "want_idx", Kind: cypher.IndexRange, Label: "test__Entity", Properties: []string{"a", "b"}}}
	constraints := []RemoteConstraint{{Name: "k", Type: "NODE_KEY", EntityType: "NODE", LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"a", "b"}}}
	indexes := []RemoteIndex{{Name: "k", Type: "range", EntityType: "NODE", State: "ONLINE", LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"a", "b"}, OwningConstraint: "k"}}
	wantCounts(t, diff(cypher.Config{Edition: cypher.Community}, nil, desired, constraints, indexes, testOwned()).Indexes, 1, 0, 0, 0, 0)
}
