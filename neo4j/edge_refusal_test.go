package neo4j

import (
	"testing"

	"github.com/simon-lentz/yammm/internal/schematest"

	"github.com/simon-lentz/yammm/schema/cypher"
)

func TestEdgeQueries_ARefusalNamesTheRelationOnce(t *testing.T) {
	t.Parallel()
	a, snap := cypher.Config{}, holderSnapshot(t, holderValues{when: "not a time"})
	_, err := EdgeQueries(t.Context(), a, snap)
	const want = `relation "LINK": property "when": coerce Timestamp: cannot parse "not a time" as an RFC3339 timestamp`
	if err == nil || err.Error() != want {
		t.Errorf("error = %v; want %s", err, want)
	}
}

func TestCoerceValue_ATimestampRefusalNamesRFC3339(t *testing.T) {
	t.Parallel()
	for _, text := range []string{"nope", "2026-08-19", "2026-08-19 12:00:00"} {
		_, err := coerceValue(schematest.Constraint(t, "Timestamp"), text)
		want := `coerce Timestamp: cannot parse "` + text + `" as an RFC3339 timestamp`
		if err == nil || err.Error() != want {
			t.Errorf("error = %v; want %s", err, want)
		}
	}
}
