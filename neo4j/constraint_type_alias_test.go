package neo4j

import (
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/schema/cypher"
)

// uniquenessSpellings is what servers report for a node uniqueness constraint, CYPHER 5 first and then CYPHER
// 25. They are literals, since a list read from remoteConstraintTypeAliases could not show a spelling missing
// from it.
var uniquenessSpellings = []string{"UNIQUENESS", "NODE_PROPERTY_UNIQUENESS"}

func TestCanonicalRemoteConstraintType(t *testing.T) {
	t.Parallel()
	canonical := cypher.ConstraintUnique.String()

	for _, spelling := range uniquenessSpellings {
		if got := canonicalRemoteConstraintType(spelling); got != canonical {
			t.Errorf("canonicalRemoteConstraintType(%q) = %q; want %q — a spelling a real server reports must fold onto the one the desired side embeds",
				spelling, got, canonical)
		}
		lower := strings.ToLower(spelling)
		if got := canonicalRemoteConstraintType(lower); got != canonical {
			t.Errorf("canonicalRemoteConstraintType(%q) = %q; want %q", lower, got, canonical)
		}
	}

	for _, kind := range []cypher.ConstraintKind{cypher.ConstraintNotNull, cypher.ConstraintType, cypher.ConstraintNodeKey} {
		remote := kind.String()
		if got := canonicalRemoteConstraintType(remote); got != remote {
			t.Errorf("canonicalRemoteConstraintType(%q) = %q; want it unchanged", remote, got)
		}
	}

	for _, relType := range []string{"RELATIONSHIP_UNIQUENESS", "RELATIONSHIP_PROPERTY_UNIQUENESS"} {
		if got := canonicalRemoteConstraintType(relType); got == canonical {
			t.Errorf("canonicalRemoteConstraintType(%q) = %q; a relationship constraint must not fold onto a node kind", relType, got)
		}
	}
}

func TestConstraintDiff_UniquenessSpellingsAllMatch(t *testing.T) {
	t.Parallel()

	for _, spelling := range uniquenessSpellings {
		t.Run(spelling, func(t *testing.T) {
			t.Parallel()
			a := cypher.Config{}

			desired := []cypher.Constraint{{
				Kind: cypher.ConstraintUnique, LabelOrType: "test__Entity", Properties: []string{"id"},
			}}
			actual := []RemoteConstraint{{
				Name: "test__Entity_id_unique", Type: spelling, EntityType: "NODE",
				LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"id"},
			}}

			result := diff(a, desired, nil, actual, nil, testOwned()).Constraints

			// An unrecognised spelling would make the row Excluded and plan a create of a constraint the
			// database holds.
			if len(result.Match) != 1 {
				t.Errorf("Match = %d; want 1 — remote %q should realise the declaration", len(result.Match), spelling)
			}
			for _, unwanted := range []struct {
				name string
				n    int
			}{
				{"Drift", len(result.Drift)},
				{"Create", len(result.Create)},
				{"Drop", len(result.Drop)},
				{"Excluded", result.Excluded},
			} {
				if unwanted.n != 0 {
					t.Errorf("%s = %d; want 0 for remote %q", unwanted.name, unwanted.n, spelling)
				}
			}
			for _, d := range result.Drift {
				t.Logf("  drift: %s", d.Reason)
			}
		})
	}
}
