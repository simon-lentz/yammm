package neo4j

import (
	"strings"
	"testing"
)

func parseOneIndex(t *testing.T, rec map[string]any) RemoteIndex {
	t.Helper()
	indexes, err := ParseIndexes([]map[string]any{rec})
	if err != nil {
		t.Fatalf("ParseIndexes: %v", err)
	}
	if len(indexes) != 1 {
		t.Fatalf("parsed %d indexes, want 1", len(indexes))
	}
	return indexes[0]
}

func TestParseIndexes_VectorOptions(t *testing.T) {
	t.Parallel()
	idx := parseOneIndex(t, map[string]any{
		"name":          "index_test__Document_embedding_vector_idx",
		"type":          "VECTOR",
		"entityType":    "NODE",
		"labelsOrTypes": []any{"index_test__Document"},
		"properties":    []any{"embedding"},
		"options": map[string]any{
			"indexProvider": "vector-2.0",
			"indexConfig": map[string]any{
				"vector.dimensions":          int64(768),
				"vector.similarity_function": "cosine",
			},
		},
	})

	dim, ok := idx.VectorDimensions()
	if !ok || dim != 768 {
		t.Errorf("VectorDimensions() = %d, %v; want 768, true", dim, ok)
	}
	sim, ok := idx.VectorSimilarity()
	if !ok || sim != "cosine" {
		t.Errorf("VectorSimilarity() = %q, %v; want \"cosine\", true", sim, ok)
	}
}

func TestRemoteIndex_VectorOptions_Absent(t *testing.T) {
	t.Parallel()
	idx := parseOneIndex(t, map[string]any{
		"name":          "idx_range",
		"type":          "RANGE",
		"entityType":    "NODE",
		"labelsOrTypes": []any{"A"},
		"properties":    []any{"x"},
	})

	if _, ok := idx.VectorDimensions(); ok {
		t.Error("VectorDimensions() should report unreadable for an index with no options")
	}
	if _, ok := idx.VectorSimilarity(); ok {
		t.Error("VectorSimilarity() should report unreadable for an index with no options")
	}
}

func TestRemoteIndex_VectorOptions_Malformed(t *testing.T) {
	t.Parallel()
	idx := parseOneIndex(t, map[string]any{
		"name":          "idx_weird",
		"type":          "VECTOR",
		"entityType":    "NODE",
		"labelsOrTypes": []any{"A"},
		"properties":    []any{"v"},
		"options":       map[string]any{"indexConfig": "not-a-map"},
	})

	if _, ok := idx.VectorDimensions(); ok {
		t.Error("VectorDimensions() should report unreadable for a malformed indexConfig")
	}
	if _, ok := idx.VectorSimilarity(); ok {
		t.Error("VectorSimilarity() should report unreadable for a malformed indexConfig")
	}
}

// A truncated dimension could compare equal to one the database does not have.
func TestRemoteIndex_VectorDimensions_NonIntegralFloat(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		val  any
		want bool
	}{
		{"driver int64", int64(768), true},
		{"plain int", 768, true},
		{"integral float64", float64(768), true},
		{"fractional float64", 768.9, false},
		{"string", "768", false},
		{"nil", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			idx := parseOneIndex(t, map[string]any{
				"name":          "v",
				"type":          "VECTOR",
				"entityType":    "NODE",
				"labelsOrTypes": []any{"A"},
				"properties":    []any{"v"},
				"options": map[string]any{
					"indexConfig": map[string]any{"vector.dimensions": tc.val},
				},
			})
			if _, ok := idx.VectorDimensions(); ok != tc.want {
				t.Errorf("VectorDimensions() readable = %v; want %v for %T(%v)", ok, tc.want, tc.val, tc.val)
			}
		})
	}
}

// A caller may reuse its records between polls, so the nested indexConfig must not stay aliased to them.
func TestParseIndexes_OptionsAreDeepCopied(t *testing.T) {
	t.Parallel()
	inner := map[string]any{
		"vector.dimensions":          int64(768),
		"vector.similarity_function": "cosine",
	}
	outer := map[string]any{"indexConfig": inner}
	idx := parseOneIndex(t, map[string]any{
		"name": "v", "type": "VECTOR", "entityType": "NODE",
		"labelsOrTypes": []any{"A"}, "properties": []any{"v"}, "options": outer,
	})

	// A shallow copy shares the nested map.
	inner["vector.dimensions"] = int64(1)
	inner["vector.similarity_function"] = "euclidean"
	delete(outer, "indexConfig")

	dim, ok := idx.VectorDimensions()
	if !ok || dim != 768 {
		t.Errorf("VectorDimensions() = %d, %v after mutating the caller's nested map; want 768, true", dim, ok)
	}
	sim, ok := idx.VectorSimilarity()
	if !ok || sim != "cosine" {
		t.Errorf("VectorSimilarity() = %q, %v after mutating the caller's nested map; want \"cosine\", true", sim, ok)
	}
}

// float64(math.MaxInt) rounds up to 2^63, so a guard written as `n > math.MaxInt` passes exactly 2^63.
func TestRemoteIndex_VectorDimensions_OutOfRangeFloat(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		val  float64
	}{
		{"2^63", float64(1 << 63)},
		{"beyond 2^63", float64(1<<63) * 2},
		{"below -2^63", -float64(1<<63) * 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			idx := parseOneIndex(t, map[string]any{
				"name": "v", "type": "VECTOR", "entityType": "NODE",
				"labelsOrTypes": []any{"A"}, "properties": []any{"v"},
				"options": map[string]any{
					"indexConfig": map[string]any{"vector.dimensions": tc.val},
				},
			})
			if got, ok := idx.VectorDimensions(); ok {
				t.Errorf("VectorDimensions() = %d, true for %v; a value outside the int range must read as unreadable", got, tc.val)
			}
		})
	}
}

func TestShowIndexes_YieldsOptionsAndState(t *testing.T) {
	t.Parallel()
	q := ShowIndexes
	for _, want := range []string{
		"options",
		"state",            // a FAILED index must not read as in sync
		"owningConstraint", // a backing index must be visible as a blocker
	} {
		if !strings.Contains(q, want) {
			t.Errorf("ShowIndexes is missing %q:\n%s", want, q)
		}
	}
	// Backing indexes block a create by name and by definition.
	if strings.Contains(q, "owningConstraint IS NULL") {
		t.Errorf("ShowIndexes still filters out constraint-backing indexes:\n%s", q)
	}
	// A LOOKUP index can hold any name, and that name blocks a create.
	if strings.Contains(q, "LOOKUP") {
		t.Errorf("ShowIndexes filters out LOOKUP indexes:\n%s", q)
	}
}

// A POINT index reports its spatial bounds as lists of doubles.
func TestParseIndexes_ListOptionsAreCopied(t *testing.T) {
	t.Parallel()
	bounds := []any{-100.0, -100.0}
	cfg := map[string]any{"spatial.cartesian.min": bounds}
	idx := parseOneIndex(t, map[string]any{
		"name": "p", "type": "POINT", "entityType": "NODE",
		"labelsOrTypes": []any{"A"}, "properties": []any{"loc"},
		"options": map[string]any{"indexConfig": cfg},
	})

	bounds[0] = 999.0
	got, _ := idx.Options["indexConfig"].(map[string]any)
	list, _ := got["spatial.cartesian.min"].([]any)
	if len(list) == 0 || list[0] != -100.0 {
		t.Errorf("mutating the caller's list changed the parsed options: %v", list)
	}
}
