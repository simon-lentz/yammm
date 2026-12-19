package cli

import (
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/graph"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/schema"
)

// The verdict's duplicate and the graph's both cut a long key to its head.
func TestBuildGraph_ReportsALongDuplicateKeyAsTheGraphDoes(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), teamSchema, "t.yammm")
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("t", 100)
	validated, _ := validateInstances(t.Context(), s, teamRaws([]map[string]any{{"id": long}, {"id": long, "name": "A"}, {"id": long, "name": "B"}}, nil))
	_, result := buildGraph(t.Context(), s, nil, validated, diag.Result{})
	want := `duplicate primary key ["` + long[:30] + `… (104 bytes) for type "Team"`
	n := 0
	for issue := range result.Issues() {
		if issue.Code() != graph.E_DUPLICATE_PK {
			continue
		}
		n++
		if issue.Message() != want {
			t.Errorf("message = %q, want %q", issue.Message(), want)
		}
	}
	if n != 2 {
		t.Fatalf("%d E_DUPLICATE_PK, want 2: the verdict's and the graph's\n%s", n, result)
	}
}
