package neo4j_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/internal/snapparts"
	"github.com/simon-lentz/yammm/internal/snappartstest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/neo4j"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

func unresolvedEdgeQueries(t *testing.T, c cypher.Config, snap graph.Snapshot, opts ...neo4j.Option) []neo4j.EdgeQuery {
	t.Helper()
	queries, err := neo4j.UnresolvedEdgeQueries(t.Context(), c, snap, opts...)
	require.NoError(t, err)
	return queries
}

const parcels = `schema "post"

type Parcel {
	id String primary
	--> SENT_TO (one:many) Address
	--> LAST_AT (_:one) Depot {
		seen Timestamp
	}
	--> HELD_BY (one) Clerk
	--> SEEN_BY (_:many) Clerk
}

type Address {
	street String primary
	since  Date primary
}

type Depot {
	code UUID primary
	open Timestamp primary
}

type Clerk {
	name String primary
}
`

// The statement of a (one) association locks the source, reads its targets and merges in one subquery.
func TestEdgeQueries_RefuseASecondTargetOfAOneAssociation(t *testing.T) {
	t.Parallel()
	const uuid, open = "6f1c5d1e-8a5b-4c1d-9a2e-0b6c1f3d2e4a", "2024-01-02T03:04:05Z"
	s := loadString(t, parcels)
	snap := snapshotOf(
		t, s,
		node{"Clerk", object{"name": "ann"}},
		node{"Depot", object{"code": uuid, "open": open}},
		node{"Address", object{"street": "a", "since": "2024-01-02"}},
		node{"Parcel", object{
			"id":      "p1",
			"sent_to": []any{object{"_target_street": "a", "_target_since": "2024-01-02"}},
			"last_at": object{"_target_code": uuid, "_target_open": open, "seen": open},
			"held_by": object{"_target_name": "ann"},
			"seen_by": []any{object{"_target_name": "ann"}},
		}},
	)
	parcel := typeID(t, s, "Parcel")
	yammmtest.Diff(t, []neo4j.EdgeQuery{
		{
			SourceType: parcel, RelationType: "HELD_BY",
			Statement: "UNWIND range(0, size($rows) - 1) AS at\n" +
				"WITH at, $rows[at] AS row\n" +
				"MATCH (from:`post__Parcel` {`id`: row.`from_id`})\n" +
				"MATCH (to:`post__Clerk` {`name`: row.`to_name`})\n" +
				"CALL (row, from, to) {\n" +
				"  SET from += {}\n" +
				"  WITH row, from, to WHERE from:`post__Parcel` AND to:`post__Clerk`\n" +
				"  OPTIONAL MATCH (from)-[:`HELD_BY`]->(other)\n" +
				"  WITH row, from, to, collect(other) AS others\n" +
				"  WITH row, from, to, CASE WHEN to IN others THEN null ELSE head(others) END AS held\n" +
				"  FOREACH (_ IN CASE WHEN held IS NULL THEN [1] ELSE [] END |\n" +
				"    MERGE (from)-[r:`HELD_BY`]->(to))\n" +
				"  RETURN held\n" +
				"}\n" +
				"RETURN count(*) AS matched_rows, count(DISTINCT at) AS found_rows,\n" +
				"  collect(CASE WHEN held IS NOT NULL THEN {source: [from.`id`], target: [to.`name`], held: [held.`name`]} END) AS refused",
			Params: rows(object{"from_id": "p1", "to_name": "ann"}),
		},
		{
			SourceType: parcel, RelationType: "LAST_AT",
			Statement: "UNWIND range(0, size($rows) - 1) AS at\n" +
				"WITH at, $rows[at] AS row\n" +
				"MATCH (from:`post__Parcel` {`id`: row.`from_id`})\n" +
				"MATCH (to:`post__Depot` {`code`: row.`to_code`, `open`: row.`to_open`})\n" +
				"CALL (row, from, to) {\n" +
				"  SET from += {}\n" +
				"  WITH row, from, to WHERE from:`post__Parcel` AND to:`post__Depot`\n" +
				"  OPTIONAL MATCH (from)-[:`LAST_AT`]->(other)\n" +
				"  WITH row, from, to, collect(other) AS others\n" +
				"  WITH row, from, to, CASE WHEN to IN others THEN null ELSE head(others) END AS held\n" +
				"  FOREACH (_ IN CASE WHEN held IS NULL THEN [1] ELSE [] END |\n" +
				"    MERGE (from)-[r:`LAST_AT`]->(to)\n" +
				"    SET r += row.rel_props)\n" +
				"  RETURN held\n" +
				"}\n" +
				"RETURN count(*) AS matched_rows, count(DISTINCT at) AS found_rows,\n" +
				"  collect(CASE WHEN held IS NOT NULL THEN {source: [from.`id`], target: [to.`code`, to.`open`], held: [held.`code`, held.`open`]} END) AS refused",
			Params: rows(object{"from_id": "p1", "to_code": uuid, "to_open": instant(open), "rel_props": object{"seen": instant(open)}}),
		},
		{
			SourceType: parcel, RelationType: "SEEN_BY",
			Statement: "UNWIND range(0, size($rows) - 1) AS at\n" +
				"WITH at, $rows[at] AS row\n" +
				"MATCH (from:`post__Parcel` {`id`: row.`from_id`})\n" +
				"MATCH (to:`post__Clerk` {`name`: row.`to_name`})\n" +
				"FOREACH (_ IN [1] |\n" +
				"  MERGE (from)-[r:`SEEN_BY`]->(to))\n" +
				"RETURN count(*) AS matched_rows, count(DISTINCT at) AS found_rows,\n" +
				"  collect(null) AS refused",
			Params: rows(object{"from_id": "p1", "to_name": "ann"}),
		},
		{
			SourceType: parcel, RelationType: "SENT_TO",
			Statement: "UNWIND range(0, size($rows) - 1) AS at\n" +
				"WITH at, $rows[at] AS row\n" +
				"MATCH (from:`post__Parcel` {`id`: row.`from_id`})\n" +
				"MATCH (to:`post__Address` {`street`: row.`to_street`, `since`: row.`to_since`})\n" +
				"FOREACH (_ IN [1] |\n" +
				"  MERGE (from)-[r:`SENT_TO`]->(to))\n" +
				"RETURN count(*) AS matched_rows, count(DISTINCT at) AS found_rows,\n" +
				"  collect(null) AS refused",
			Params: rows(object{"from_id": "p1", "to_street": "a", "to_since": date("2024-01-02")}),
		},
	}, edgeQueries(t, cypher.Config{}, snap), sent)
}

// An edge is written the same whether its target is in the snapshot or in another one, and exactly one of the
// two functions writes it.
func TestUnresolvedEdgeQueries_WriteWhatEdgeQueriesLeavesOut(t *testing.T) {
	t.Parallel()
	s := loadString(t, parcels)
	targets := []node{
		{"Clerk", object{"name": "an\"n\\é\n"}},
		{"Depot", object{"code": "6F1C5D1E-8a5b-4c1d-9a2e-0b6c1f3d2e4a", "open": "2024-01-02T03:04:05.123456789+02:00"}},
		{"Address", object{"street": "a", "since": "2024-01-02"}},
		{"Address", object{"street": "b", "since": "2024-01-02"}},
	}
	sources := []node{
		{"Parcel", object{
			"id": "p2",
			"sent_to": []any{
				object{"_target_street": "b", "_target_since": "2024-01-02"},
				object{"_target_street": "a", "_target_since": "2024-01-02"},
			},
			"last_at": object{"_target_code": "6f1c5d1e-8a5b-4c1d-9a2e-0b6c1f3d2e4a", "_target_open": "2024-01-02T03:04:05.123456789+02:00", "seen": "2024-01-02T03:04:05Z"},
			"held_by": object{"_target_name": "an\"n\\é\n"},
		}},
		{"Parcel", object{"id": "p1", "sent_to": []any{object{"_target_street": "a", "_target_since": "2024-01-02"}}, "held_by": object{"_target_name": "an\"n\\é\n"}}},
	}
	whole, alone := snapshotOf(t, s, append(targets, sources...)...), snapshotOf(t, s, sources...)
	assert.Empty(t, unresolvedEdgeQueries(t, cypher.Config{}, whole))
	assert.Empty(t, edgeQueries(t, cypher.Config{}, alone))
	want := edgeQueries(t, cypher.Config{}, whole)
	require.Len(t, want, 3)
	yammmtest.Diff(t, want, unresolvedEdgeQueries(t, cypher.Config{}, alone), sent)
	yammmtest.Diff(
		t, edgeQueries(t, cypher.Config{LabelPrefix: "x_"}, whole, neo4j.WithEdgeChunkSize(1)),
		unresolvedEdgeQueries(t, cypher.Config{LabelPrefix: "x_"}, alone, neo4j.WithEdgeChunkSize(1)), sent,
	)
}

// A required association that names no target is a record with no edge to write.
func TestUnresolvedEdgeQueries_WriteNoRowForAnAssociationWithNoTarget(t *testing.T) {
	t.Parallel()
	snap := snapshotOf(
		t, loadString(t, parcels),
		node{"Parcel", object{"id": "absent"}},
		node{"Parcel", object{"id": "empty", "sent_to": []any{}}},
	)
	var reasons []string
	for u := range snap.Unresolved() {
		reasons = append(reasons, u.Relation()+" "+u.Reason().String())
	}
	require.Equal(t, []string{"HELD_BY absent", "SENT_TO absent", "HELD_BY absent", "SENT_TO empty"}, reasons)
	assert.Empty(t, unresolvedEdgeQueries(t, cypher.Config{}, snap))
}

// A document can hold a key text that its type does not admit.
func TestUnresolvedEdgeQueries_NameTheKeyTheyRefuse(t *testing.T) {
	t.Parallel()
	s := loadString(t, parcels)
	parcel := typeID(t, s, "Parcel")
	id := immutable.WrapKey([]any{"p1"})
	snap := snappartstest.Loaded(t, s, snapparts.Parts{
		Types:     []schema.TypeID{parcel, typeID(t, s, "Address")},
		Instances: []snapparts.Instance{{TypeID: parcel, PrimaryKey: id, Properties: immutable.WrapProperties(object{"id": "p1"})}},
		Unresolved: []snapparts.Unresolved{
			{SourceType: parcel, SourceKey: id, Relation: "HELD_BY", Reason: "absent"},
			{SourceType: parcel, SourceKey: id, Relation: "SENT_TO", Reason: "target_missing", TargetKey: immutable.WrapKey([]any{"a", "soon"})},
		},
	})
	_, err := neo4j.UnresolvedEdgeQueries(t.Context(), cypher.Config{}, snap)
	require.EqualError(t, err, `target type "Address": primary key "since": coerce Date: cannot parse "soon" as a YYYY-MM-DD date`)
	require.ErrorIs(t, err, neo4j.ErrUnrepresentable)
}

func TestEdgeQuery_ParseResult(t *testing.T) {
	t.Parallel()
	refusal := object{"source": []any{"s"}, "target": []any{"t", int64(1)}, "held": []any{"h", nil}}
	refused := []neo4j.RefusedEdge{{Source: []any{"s"}, Target: []any{"t", int64(1)}, Held: []any{"h", nil}}}
	three := neo4j.EdgeQuery{Params: rows(object{}, object{}, object{})}
	for _, tc := range []struct {
		records []object
		want    neo4j.EdgeResult
		err     string
	}{
		{records: []object{{"matched_rows": int64(2), "found_rows": int64(2), "refused": []any{}}}, want: neo4j.EdgeResult{Written: 2, Missing: 1}},
		{records: []object{{"matched_rows": int64(3), "found_rows": int64(3), "refused": []any{}}}, want: neo4j.EdgeResult{Written: 3}},
		{records: []object{{"matched_rows": int64(2), "found_rows": int64(2), "refused": []any{refusal}}}, want: neo4j.EdgeResult{Written: 1, Missing: 1, Refused: refused}},
		{err: "the result has 0 records, want 1"},
		{records: []object{{"matched_rows": int64(1)}, {"matched_rows": int64(1)}}, err: "the result has 2 records, want 1"},
		{records: []object{{}}, err: "record 0: matched_rows is <nil>, want int64"},
		{records: []object{{"matched_rows": "3"}}, err: "record 0: matched_rows is string, want int64"},
		{records: []object{{"matched_rows": int64(1)}}, err: "record 0: found_rows is <nil>, want int64"},
		{records: []object{{"matched_rows": int64(4), "found_rows": int64(3), "refused": []any{}}}, err: "record 0: 4 matches for 3 rows, so two nodes hold one key"},
		// The second node of one row's key does not stand for a row whose end is missing.
		{records: []object{{"matched_rows": int64(3), "found_rows": int64(2), "refused": []any{}}}, err: "record 0: 3 matches for 2 rows, so two nodes hold one key"},
		{records: []object{{"matched_rows": int64(4), "found_rows": int64(4), "refused": []any{}}}, err: "record 0: found_rows is 4, and the query has 3 rows"},
		{records: []object{{"matched_rows": int64(1), "found_rows": int64(1)}}, err: "record 0: refused is <nil>, want a list"},
		{records: []object{{"matched_rows": int64(0), "found_rows": int64(0), "refused": []any{refusal}}}, err: "record 0: 1 refused rows of 0 matches"},
		{records: []object{{"matched_rows": int64(1), "found_rows": int64(1), "refused": []any{refusal, "s"}}}, err: "record 0: refused row 1 holds no source, target and held key"},
		{records: []object{{"matched_rows": int64(1), "found_rows": int64(1), "refused": []any{object{"source": []any{}, "target": []any{}}}}}, err: "record 0: refused row 0 holds no source, target and held key"},
	} {
		got, err := three.ParseResult(tc.records)
		if tc.err != "" {
			require.EqualError(t, err, tc.err)
		} else {
			require.NoError(t, err)
		}
		assert.Equal(t, tc.want, got)
	}
	_, err := neo4j.EdgeQuery{}.ParseResult([]object{{}})
	require.EqualError(t, err, "the query's rows are <nil>, want []map[string]any")
}
