package neo4j

import (
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/schema/cypher"
)

// lowerCased is rc as a server that reports its columns in another case would give it.
func lowerCased(rc RemoteConstraint) RemoteConstraint {
	rc.Type = strings.ToLower(rc.Type)
	rc.EntityType = strings.ToLower(rc.EntityType)
	rc.PropertyType = strings.ToLower(rc.PropertyType)
	return rc
}

func TestConstraintDiff_FoldsServerColumnCase(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}

	desired := []cypher.Constraint{
		{Kind: cypher.ConstraintUnique, LabelOrType: "test__Entity", Properties: []string{"id"}},
		{
			Kind: cypher.ConstraintType, LabelOrType: "test__Entity", Properties: []string{"tags"},
			TypeExpr: "LIST<STRING NOT NULL>",
		},
	}
	actual := []RemoteConstraint{
		lowerCased(RemoteConstraint{
			Name: "u", Type: "UNIQUENESS", EntityType: "NODE",
			LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"id"},
		}),
		lowerCased(RemoteConstraint{
			Name: "t", Type: "NODE_PROPERTY_TYPE", EntityType: "NODE",
			LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"tags"},
			PropertyType: "LIST<STRING NOT NULL>",
		}),
	}

	result := diff(a, desired, nil, actual, nil, testOwned()).Constraints

	if len(result.Match) != 2 {
		t.Errorf("Match = %d; want 2 — a case difference in a server column is not drift", len(result.Match))
	}
	for _, d := range result.Drift {
		t.Errorf("drift on a lower-cased but otherwise identical constraint: %s", d.Reason)
	}
	if result.Excluded != 0 {
		t.Errorf("Excluded = %d; want 0 — lower-cased entityType/type must not make a constraint undeclarable", result.Excluded)
	}
	if n := len(result.Create) + len(result.Drop); n != 0 {
		t.Errorf("Create+Drop = %d; want 0", n)
	}
}

func TestConstraintDiff_TypeExprFoldDoesNotHideRealDrift(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}

	desired := []cypher.Constraint{{
		Kind: cypher.ConstraintType, LabelOrType: "test__Entity", Properties: []string{"n"}, TypeExpr: "INTEGER",
	}}
	actual := []RemoteConstraint{{
		Name: "t", Type: "NODE_PROPERTY_TYPE", EntityType: "NODE",
		LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"n"},
		PropertyType: "string",
	}}

	result := diff(a, desired, nil, actual, nil, testOwned()).Constraints

	if len(result.Drift) != 1 {
		t.Fatalf("Drift = %d; want 1 — INTEGER vs STRING is a real type mismatch whatever the case", len(result.Drift))
	}
	if len(result.Match) != 0 {
		t.Errorf("Match = %d; want 0", len(result.Match))
	}
}
