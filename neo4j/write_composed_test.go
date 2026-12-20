package neo4j_test

import (
	"testing"

	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/neo4j"
	"github.com/simon-lentz/yammm/schema/cypher"
)

// compositionsOf drops the node merges.
func compositionsOf(queries []neo4j.NodeQuery) []neo4j.NodeQuery {
	var out []neo4j.NodeQuery
	for _, q := range queries {
		if q.Kind != neo4j.NodeMerge {
			out = append(out, q)
		}
	}
	return out
}

// Every root holds a replace row, the childless one too, and the creates go parent first. An address holds the
// stored root key and one flat segment for each hop: a key, a position, or neither below a (one) composition.
func TestNodeQueries_ReplacesEachRootsParts(t *testing.T) {
	t.Parallel()
	const given, day = "2020-01-02T03:04:05+00:00", "2020-01-02T03:04:05Z"
	snap := snapshotOf(
		t, loadFixture(t, "store"),
		node{"Order", object{"placed": given, "number": "o3"}},
		node{"Order", object{
			"placed": given, "number": "o\"[1],\\",
			"bill_to": []any{object{"line": "1 Main St"}},
			"sections": []any{
				object{
					"title": "s1", "on": "2024-06-15",
					"summary": []any{object{"text": "t", "marks": []any{object{"mark": 7}, object{"mark": 8}}}},
				},
				object{"title": "s2", "on": "2024-06-16"},
			},
		}},
	)
	const order = `["store__Order",["2020-01-02T03:04:05Z","o\"[1],\\"]`
	const section = order + `,["SECTIONS",["s1","2024-06-15"]]`
	root := func(extra object) object {
		row := object{"key_placed": instant(day), "key_number": "o\"[1],\\"}
		if extra != nil {
			row["props"] = extra
		}
		return row
	}
	yammmtest.Diff(t, []neo4j.NodeQuery{
		{
			Kind: neo4j.CompositionReplace,
			Statement: "UNWIND $rows AS row\n" +
				"MATCH (p:`store__Order` {`placed`: row.`key_placed`, `number`: row.`key_number`})\n" +
				"CALL (p) {\n" +
				"  MATCH (p) (()-[:`BILL_TO`|`MARKS`|`SECTIONS`|`SHIP_TO`|`SUMMARY`]->(:`store__Address`|`store__Mark`|`store__Section`|`store__Summary`)){1,} (c)\n" +
				"  DETACH DELETE c\n" +
				"}\n" +
				"RETURN count(*) AS matched_rows",
			Params: rows(object{"key_placed": instant(day), "key_number": "o3"}, root(nil)),
		},
		{
			Kind: neo4j.CompositionCreate,
			Statement: "UNWIND $rows AS row\n" +
				"MATCH (p:`store__Order` {`placed`: row.`key_placed`, `number`: row.`key_number`})\n" +
				"CREATE (p)-[:`BILL_TO`]->(c:`store__Address`)\n" +
				"SET c = row.props\n" +
				"RETURN count(*) AS matched_rows",
			Params: rows(root(object{"line": "1 Main St", "_composed_key": order + `,["BILL_TO"]]`})),
		},
		{
			Kind: neo4j.CompositionCreate,
			Statement: "UNWIND $rows AS row\n" +
				"MATCH (p:`store__Order` {`placed`: row.`key_placed`, `number`: row.`key_number`})\n" +
				"CREATE (p)-[:`SECTIONS`]->(c:`store__Section`)\n" +
				"SET c = row.props\n" +
				"RETURN count(*) AS matched_rows",
			Params: rows(
				root(object{"title": "s1", "on": date("2024-06-15"), "_composed_key": section + "]"}),
				root(object{"title": "s2", "on": date("2024-06-16"), "_composed_key": order + `,["SECTIONS",["s2","2024-06-16"]]]`}),
			),
		},
		{
			Kind: neo4j.CompositionCreate,
			Statement: "UNWIND $rows AS row\n" +
				"MATCH (p:`store__Section` {`_composed_key`: row.parent_ck})\n" +
				"CREATE (p)-[:`SUMMARY`]->(c:`store__Summary`)\n" +
				"SET c = row.props\n" +
				"RETURN count(*) AS matched_rows",
			Params: rows(object{"parent_ck": section + "]", "props": object{"text": "t", "_composed_key": section + `,["SUMMARY"]]`}}),
		},
		{
			Kind: neo4j.CompositionCreate,
			Statement: "UNWIND $rows AS row\n" +
				"MATCH (p:`store__Summary` {`_composed_key`: row.parent_ck})\n" +
				"CREATE (p)-[:`MARKS`]->(c:`store__Mark`)\n" +
				"SET c = row.props\n" +
				"RETURN count(*) AS matched_rows",
			Params: rows(
				object{"parent_ck": section + `,["SUMMARY"]]`, "props": object{"mark": int64(7), "_composed_key": section + `,["SUMMARY"],["MARKS",0]]`}},
				object{"parent_ck": section + `,["SUMMARY"]]`, "props": object{"mark": int64(8), "_composed_key": section + `,["SUMMARY"],["MARKS",1]]`}},
			),
		},
	}, compositionsOf(nodeQueries(t, cypher.Config{}, snap)), sent)
}

// Each statement's rows are split alone, and every chunk of a parent's statement comes before its children's.
func TestNodeQueries_SplitsCompositionRowsByStatement(t *testing.T) {
	t.Parallel()
	section := func(title string) object {
		return object{"title": title, "on": "2024-06-15", "summary": []any{object{"text": title}}}
	}
	snap := snapshotOf(t, loadFixture(t, "store"), node{"Order", object{
		"placed": "2020-01-02T03:04:05Z", "number": "o1", "sections": []any{section("s1"), section("s2")},
	}})
	var got []object
	for _, q := range compositionsOf(nodeQueries(t, cypher.Config{}, snap, neo4j.WithNodeChunkSize(1)))[1:] {
		chunk, _ := q.Params["rows"].([]object)
		for _, row := range chunk {
			got = append(got, object{"rows": len(chunk), "props": row["props"]})
		}
	}
	address := func(title, rest string) string {
		return `["store__Order",["2020-01-02T03:04:05Z","o1"],["SECTIONS",["` + title + `","2024-06-15"]]` + rest
	}
	yammmtest.Diff(t, []object{
		{"rows": 1, "props": object{"title": "s1", "on": date("2024-06-15"), "_composed_key": address("s1", "]")}},
		{"rows": 1, "props": object{"title": "s2", "on": date("2024-06-15"), "_composed_key": address("s2", "]")}},
		{"rows": 1, "props": object{"text": "s1", "_composed_key": address("s1", `,["SUMMARY"]]`)}},
		{"rows": 1, "props": object{"text": "s2", "_composed_key": address("s2", `,["SUMMARY"]]`)}},
	}, got, sent)
}
