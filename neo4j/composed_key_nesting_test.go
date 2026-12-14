package neo4j

import (
	"context"
	"testing"

	"github.com/simon-lentz/yammm/internal/mapping"
	"github.com/simon-lentz/yammm/schema/cypher"
)

// The tree nests a (one) segment under a keyed (_:many) segment, and a keyless (_:many) segment under that.
// The root's key is written in a non-canonical spelling, and every address carries the canonical one.
func TestNodeQueries_NestedComposedKeysUnderACanonicalRoot(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}
	s, v := loadSchemaAndValidator(t, "composed_nested.yammm")
	snap := buildGraphResult(t, s, v, map[string][]map[string]any{
		"Run": {{
			"at": "2020-01-02T03:04:05+00:00",
			"steps": []any{map[string]any{
				"step_id": "s1",
				"summary": []any{map[string]any{
					"label": "L",
					"marks": []any{map[string]any{"mark": "m1"}, map[string]any{"mark": "m2"}},
				}},
			}},
		}},
	})

	queries, err := NodeQueries(context.Background(), a, snap)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, q := range queries {
		if q.Kind != CompositionCreate {
			continue
		}
		for _, row := range q.Params["rows"].([]map[string]any) {
			got = append(got, row["props"].(map[string]any)[mapping.ComposedKeyProp].(string))
		}
	}

	// Literals, so the renderer under test does not judge itself.
	want := []string{
		`["nested_test__Run",["2020-01-02T03:04:05Z"],["STEPS",["s1"]]]`,
		`["nested_test__Run",["2020-01-02T03:04:05Z"],["STEPS",["s1"]],["SUMMARY"]]`,
		`["nested_test__Run",["2020-01-02T03:04:05Z"],["STEPS",["s1"]],["SUMMARY"],["MARKS",0]]`,
		`["nested_test__Run",["2020-01-02T03:04:05Z"],["STEPS",["s1"]],["SUMMARY"],["MARKS",1]]`,
	}
	if len(got) != len(want) {
		t.Fatalf("got %d composed keys, want %d: %v", len(got), len(want), got)
	}
	for i, w := range want {
		if got[i] != w {
			t.Errorf("composed key %d = %s\n              want %s", i, got[i], w)
		}
	}
}
