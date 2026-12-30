package neo4j_test

import (
	"math"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/neo4j"
)

// The blockers of a create can be a LOOKUP index, a backing index or an object of any other kind, so neither
// query filters its rows.
func TestShowQueries(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "CYPHER 25 SHOW CONSTRAINTS YIELD name, type, entityType, labelsOrTypes, properties, propertyType, enforcedLabel, classification, createStatement", neo4j.ShowConstraints)
	assert.Equal(t, "CYPHER 25 SHOW INDEXES YIELD name, type, entityType, labelsOrTypes, properties, options, state, owningConstraint", neo4j.ShowIndexes)
}

func TestParseConstraints(t *testing.T) {
	t.Parallel()
	got, err := neo4j.ParseConstraints([]object{
		{
			"name": "c1", "type": "NODE_PROPERTY_TYPE", "entityType": "NODE", "labelsOrTypes": []any{"app__T"},
			"properties": []any{"a", "b"}, "propertyType": "STRING", "classification": "independent", "createStatement": "CREATE CONSTRAINT c1",
		},
		{"name": "c2", "type": "NODE_LATER_KIND", "entityType": "NODE", "labelsOrTypes": []any{"A", 3}, "properties": "a", "propertyType": nil, "classification": "undesignated"},
		{"name": "c3", "type": "RELATIONSHIP_SOURCE_LABEL", "entityType": "RELATIONSHIP", "labelsOrTypes": []any{"R"}, "enforcedLabel": "A", "classification": "dependent", "createStatement": nil},
	})
	require.NoError(t, err)
	yammmtest.Diff(t, []neo4j.RemoteConstraint{
		{
			Name: "c1", Type: "NODE_PROPERTY_TYPE", EntityType: "NODE", LabelsOrTypes: []string{"app__T"},
			Properties: []string{"a", "b"}, PropertyType: "STRING", Classification: "independent", CreateStatement: "CREATE CONSTRAINT c1",
		},
		{Name: "c2", Type: "NODE_LATER_KIND", EntityType: "NODE", LabelsOrTypes: []string{"A"}, Classification: "undesignated"},
		{Name: "c3", Type: "RELATIONSHIP_SOURCE_LABEL", EntityType: "RELATIONSHIP", LabelsOrTypes: []string{"R"}, EnforcedLabel: "A", Classification: "dependent"},
	}, got)

	none, err := neo4j.ParseConstraints(nil)
	require.NoError(t, err)
	assert.Empty(t, none)
}

func TestParseConstraints_RefusesARecordItCannotRead(t *testing.T) {
	t.Parallel()
	record := func(typ, column string, held any) object {
		rec := object{
			"name": "c", "type": typ, "entityType": "NODE", "labelsOrTypes": []any{"A"},
			"propertyType": "STRING", "enforcedLabel": "B", "classification": "dependent",
		}
		rec[column] = held
		return rec
	}
	_, err := neo4j.ParseConstraints([]object{record("NODE_KEY", "name", "c"), record("NODE_KEY", "name", nil)})
	require.EqualError(t, err, "record 1: missing constraint name")
	for column, types := range map[string][]string{
		"type":           {"NODE_KEY"},
		"entityType":     {"NODE_KEY"},
		"labelsOrTypes":  {"NODE_KEY"},
		"classification": {"NODE_KEY"},
		"propertyType":   {"NODE_PROPERTY_TYPE", "RELATIONSHIP_PROPERTY_TYPE", "node_property_type"},
		"enforcedLabel":  {"NODE_LABEL_EXISTENCE", "RELATIONSHIP_SOURCE_LABEL", "relationship_target_label"},
	} {
		for _, typ := range types {
			for _, held := range []any{nil, "", 5} {
				_, err := neo4j.ParseConstraints([]object{record(typ, column, held)})
				require.EqualError(t, err, `record 0: constraint "c" reports no `+column)
			}
		}
	}
	_, err = neo4j.ParseConstraints([]object{{"name": "c"}})
	require.EqualError(t, err, `record 0: constraint "c" reports no type, entityType, labelsOrTypes, classification`)
}

func TestRemoteElements(t *testing.T) {
	t.Parallel()
	held := []neo4j.RemoteElement{
		element("A", "b! ANY", "c STRING | INTEGER", "d! DATE", "&X", "&Y"),
		element("B", "&Z"),
		element(":A", "<-B"),
		element(":R", "<-A", "->A", "x! STRING"),
	}
	rows := []neo4j.RemoteConstraint{
		constraint("k", "NODE_KEY", "A", "e"),
		constraint("n", "NODE_PROPERTY_EXISTENCE", "C", "a"),
	}
	for _, e := range held {
		rows = append(rows, rules(e)...)
	}
	slices.Reverse(rows)
	later := constraint("l", "NODE_LATER_KIND", "A", "b")
	later.Classification = "dependent"
	yammmtest.Diff(t, held, neo4j.RemoteElements(append([]neo4j.RemoteConstraint{later}, rows...)))
	assert.Empty(t, neo4j.RemoteElements(rows[len(rows)-2:]))
}

// The result shares nothing with the records. A POINT index reports its bounds as lists.
func TestParseIndexes(t *testing.T) {
	t.Parallel()
	records := func() []object {
		return []object{
			{
				"name": "i1", "type": "VECTOR", "entityType": "NODE", "labelsOrTypes": []any{"app__T"}, "properties": []any{"v"},
				"options": object{"indexConfig": object{"vector.dimensions": int64(768), "bounds": []any{-100.0, object{"x": 1}}}},
				"state":   "ONLINE", "owningConstraint": "c",
			},
			{"name": "i2", "type": "LOOKUP", "entityType": "NODE"},
			{"name": "i3", "type": "RANGE", "entityType": "NODE", "labelsOrTypes": "A", "options": "none", "state": 1},
		}
	}
	given := records()
	got, err := neo4j.ParseIndexes(given)
	require.NoError(t, err)
	config := given[0]["options"].(object)["indexConfig"].(object)
	bounds := config["bounds"].([]any)
	bounds[0], bounds[1].(object)["x"], config["vector.dimensions"] = 5.0, 2, int64(1)
	yammmtest.Diff(t, []neo4j.RemoteIndex{
		{
			Name: "i1", Type: "VECTOR", EntityType: "NODE", LabelsOrTypes: []string{"app__T"}, Properties: []string{"v"},
			Options: records()[0]["options"].(object), State: "ONLINE", OwningConstraint: "c",
		},
		{Name: "i2", Type: "LOOKUP", EntityType: "NODE"},
		{Name: "i3", Type: "RANGE", EntityType: "NODE"},
	}, got)
}

func TestParseIndexes_RefusesARecordItCannotRead(t *testing.T) {
	t.Parallel()
	read := object{"name": "i", "type": "RANGE", "entityType": "NODE"}
	for _, tc := range []struct {
		record object
		err    string
	}{
		{object{"type": "RANGE", "entityType": "NODE"}, "record 1: missing index name"},
		{object{"name": "j", "type": 7, "entityType": "NODE"}, `record 1: index "j" reports no type`},
		{object{"name": "j", "type": "RANGE", "entityType": nil}, `record 1: index "j" reports no entityType`},
		{object{"name": "j"}, `record 1: index "j" reports no type, entityType`},
	} {
		_, err := neo4j.ParseIndexes([]object{read, tc.record})
		require.EqualError(t, err, tc.err)
	}
}

func TestRemoteIndex_VectorSettings(t *testing.T) {
	t.Parallel()
	set := neo4j.RemoteIndex{Options: vectorOptions(768, "COSINE")}
	dimensions, ok := set.VectorDimensions()
	assert.True(t, ok)
	assert.Equal(t, 768, dimensions)
	similarity, ok := set.VectorSimilarity()
	assert.True(t, ok)
	assert.Equal(t, "COSINE", similarity)

	for _, options := range []object{nil, {}, {"indexConfig": "not a map"}, {"indexConfig": object{"vector.dimensions": nil}}} {
		index := neo4j.RemoteIndex{Options: options}
		_, ok := index.VectorDimensions()
		assert.False(t, ok, "%v", options)
		_, ok = index.VectorSimilarity()
		assert.False(t, ok, "%v", options)
	}
}

// A truncated or wrapped dimension could compare equal to the declared one.
func TestRemoteIndex_VectorDimensions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		held any
		want int
		ok   bool
	}{
		{768, 768, true},
		{float64(768), 768, true},
		{-math.Exp2(63), math.MinInt64, true},
		{768.9, 0, false},
		{math.Exp2(63), 0, false},
		{math.Exp2(64), 0, false},
		{-math.Exp2(64), 0, false},
		{math.NaN(), 0, false},
		{"768", 0, false},
	} {
		got, ok := neo4j.RemoteIndex{Options: object{"indexConfig": object{"vector.dimensions": tc.held}}}.VectorDimensions()
		assert.Equal(t, tc.ok, ok, "%v", tc.held)
		assert.Equal(t, tc.want, got, "%v", tc.held)
	}
}

func TestRemoteIndex_IsOnline(t *testing.T) {
	t.Parallel()
	for state, want := range map[string]bool{"": true, "ONLINE": true, "online": true, "POPULATING": false, "FAILED": false} {
		assert.Equal(t, want, neo4j.RemoteIndex{State: state}.IsOnline(), state)
	}
}
