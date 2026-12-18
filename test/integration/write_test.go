//go:build neo4j_integration

package integration

import (
	"context"
	"testing"

	neo4jdriver "github.com/neo4j/neo4j-go-driver/v6/neo4j"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/instance"
	n4j "github.com/simon-lentz/yammm/neo4j"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

func execWithParams(t *testing.T, ctx context.Context, cypher string, params map[string]any) {
	t.Helper()
	_, err := neo4jdriver.ExecuteQuery(ctx, driver(t), cypher, params,
		neo4jdriver.EagerResultTransformer)
	require.NoError(t, err, cypher)
}

func countNodes(t *testing.T, ctx context.Context, label string) int64 {
	t.Helper()
	rec := single(t, ctx, "MATCH (n:"+label+") RETURN count(n) AS n")
	n, ok := rec["n"].(int64)
	require.True(t, ok, "count(n) is %T, want int64", rec["n"])
	return n
}

// If the template and the row's key entries disagreed, every re-ingestion would insert a duplicate.
func TestBatchMerge_KeyNamespaceMatchesTemplate(t *testing.T) {
	ctx := context.Background()
	driver(t)
	dropAll(t, ctx)
	t.Cleanup(func() {
		run(t, ctx, "MATCH (n:wr__Thing) DETACH DELETE n")
		dropAll(t, ctx)
	})
	run(t, ctx, "MATCH (n:wr__Thing) DETACH DELETE n")

	const label = "wr__Thing"
	stmt := n4j.BuildBatchNodeMergeQuery(label, []string{"thing_id"}, n4j.MutableKeys)

	row := func(title string) map[string]any {
		return map[string]any{
			"key_thing_id": "t1",
			"props":        map[string]any{"thing_id": "t1", "title": title},
		}
	}

	execWithParams(t, ctx, stmt, map[string]any{"rows": []map[string]any{row("first")}})
	require.Equal(t, int64(1), countNodes(t, ctx, label))

	execWithParams(t, ctx, stmt, map[string]any{"rows": []map[string]any{row("second")}})
	assert.Equal(t, int64(1), countNodes(t, ctx, label), "the second MERGE did not match")
	rec := single(t, ctx, "MATCH (n:"+label+") RETURN n.title AS title")
	assert.Equal(t, "second", rec["title"])
}

func TestBatchMerge_WriteOncePreservedOnMatch(t *testing.T) {
	ctx := context.Background()
	driver(t)
	dropAll(t, ctx)
	t.Cleanup(func() {
		run(t, ctx, "MATCH (n:wr__Audited) DETACH DELETE n")
		dropAll(t, ctx)
	})
	run(t, ctx, "MATCH (n:wr__Audited) DETACH DELETE n")

	const label = "wr__Audited"
	stmt := n4j.BuildBatchNodeMergeQuery(label, []string{"aid"}, n4j.ImmutableKeys)

	// first_seen is write-once: in props, for ON CREATE, and absent from update_props, for ON MATCH.
	row := func(firstSeen, title string) map[string]any {
		return map[string]any{
			"key_aid":      "a1",
			"props":        map[string]any{"aid": "a1", "first_seen": firstSeen, "title": title},
			"update_props": map[string]any{"aid": "a1", "title": title},
		}
	}

	execWithParams(t, ctx, stmt, map[string]any{"rows": []map[string]any{row("2024-01-01", "first")}})
	execWithParams(t, ctx, stmt, map[string]any{"rows": []map[string]any{row("2025-06-30", "second")}})

	require.Equal(t, int64(1), countNodes(t, ctx, label))
	rec := single(t, ctx, "MATCH (n:"+label+") RETURN n.first_seen AS first_seen, n.title AS title")
	assert.Equal(t, map[string]any{"first_seen": "2024-01-01", "title": "second"}, rec)
}

// update_props is a legal property name. Without the key_ prefix the row's property map would take the key's
// place, and the server rejects a MERGE on a map.
func TestBatchMerge_KeyNamedUpdateProps(t *testing.T) {
	ctx := context.Background()
	driver(t)
	dropAll(t, ctx)
	t.Cleanup(func() {
		run(t, ctx, "MATCH (n:wr__Collide) DETACH DELETE n")
		dropAll(t, ctx)
	})
	run(t, ctx, "MATCH (n:wr__Collide) DETACH DELETE n")

	const label = "wr__Collide"
	stmt := n4j.BuildBatchNodeMergeQuery(label, []string{"update_props"}, n4j.ImmutableKeys)

	row := func(title string) map[string]any {
		return map[string]any{
			"key_update_props": "u1",
			"props":            map[string]any{"update_props": "u1", "title": title},
			"update_props":     map[string]any{"update_props": "u1", "title": title},
		}
	}

	execWithParams(t, ctx, stmt, map[string]any{"rows": []map[string]any{row("first")}})
	execWithParams(t, ctx, stmt, map[string]any{"rows": []map[string]any{row("second")}})

	assert.Equal(t, int64(1), countNodes(t, ctx, label), "the key collided with the row's property map")
}

// Two levels deep, so both the root-keyed and the composed-key parent matches execute. The replace counts its
// one matched root, whether the root holds no part yet or five.
func TestNodeQueries_ComposedSubtreeReplace(t *testing.T) {
	ctx := context.Background()
	driver(t)
	cleanup := func() {
		run(t, ctx, "MATCH (n) WHERE any(l IN labels(n) WHERE l STARTS WITH 'cw__') DETACH DELETE n")
	}
	t.Cleanup(cleanup)
	cleanup()

	const src = `schema "cw"

type Order {
	order_id String primary

	*-> SECTIONS (_:many) Section
}

part type Section {
	section_id String primary

	*-> NOTES (_:many) Note
}

part type Note {
	body String required
}
`
	s, res := schema.LoadSourcesWithEntry(ctx, map[string][]byte{
		"cw.yammm": []byte(src),
	}, "cw.yammm", schema.WithModuleRoot("."), schema.WithSourcesOnly(true))
	require.NoError(t, res)
	a := newConfig(t, ctx, cypher.Config{})
	v := instance.NewValidator(s)

	writeOrder := func(sections []any) {
		t.Helper()
		valid, vres := v.ValidateOne(ctx, "Order", instance.RawInstance{Properties: map[string]any{
			"order_id": "o1",
			"sections": sections,
		}})
		require.NoError(t, vres)
		g := graph.New(s)
		require.NoError(t, g.Add(ctx, valid))
		queries, err := n4j.NodeQueries(ctx, a, g.Snapshot())
		require.NoError(t, err)
		for _, q := range queries {
			if q.Kind != n4j.CompositionReplace {
				execWithParams(t, ctx, q.Statement, q.Params)
				continue
			}
			result, err := neo4jdriver.ExecuteQuery(ctx, driver(t), q.Statement, q.Params, neo4jdriver.EagerResultTransformer)
			require.NoError(t, err, q.Statement)
			m, _ := result.Records[0].AsMap()[n4j.MatchedRowsColumn].(int64)
			assert.Equal(t, int64(1), m)
		}
	}
	counts := func() map[string]any {
		t.Helper()
		return map[string]any{
			"orders":   countNodes(t, ctx, "cw__Order"),
			"sections": countNodes(t, ctx, "cw__Section"),
			"notes":    countNodes(t, ctx, "cw__Note"),
			"SECTIONS": single(t, ctx, "MATCH (:cw__Order)-[r:SECTIONS]->(:cw__Section) RETURN count(r) AS n")["n"],
			"NOTES":    single(t, ctx, "MATCH (:cw__Section)-[r:NOTES]->(:cw__Note) RETURN count(r) AS n")["n"],
		}
	}

	writeOrder([]any{
		map[string]any{
			"section_id": "s1",
			"notes": []any{
				map[string]any{"body": "n1"},
				map[string]any{"body": "n2"},
			},
		},
		map[string]any{
			"section_id": "s2",
			"notes": []any{
				map[string]any{"body": "n3"},
			},
		},
	})
	require.Equal(t, map[string]any{
		"orders": int64(1), "sections": int64(2), "notes": int64(3), "SECTIONS": int64(2), "NOTES": int64(3),
	}, counts())

	// One child and one grandchild fewer, which must be gone and not stale.
	writeOrder([]any{
		map[string]any{
			"section_id": "s1",
			"notes": []any{
				map[string]any{"body": "n1"},
			},
		},
	})
	assert.Equal(t, map[string]any{
		"orders": int64(1), "sections": int64(1), "notes": int64(1), "SECTIONS": int64(1), "NOTES": int64(1),
	}, counts())
}
