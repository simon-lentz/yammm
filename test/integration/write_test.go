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

// writeOne sends the node statements of a graph that holds one validated instance of typeName.
func writeOne(t *testing.T, ctx context.Context, c cypher.Config, s schema.Schema, typeName string, props map[string]any) {
	t.Helper()
	valid, err := instance.NewValidator(s).ValidateOne(ctx, typeName, instance.RawInstance{Properties: props})
	require.NoError(t, err)
	g := graph.New(s)
	require.NoError(t, g.Add(ctx, valid))
	queries, err := n4j.NodeQueries(ctx, c, g.Snapshot())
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

// A second write finds the node by its key and keeps its write-once property. The key update_props has the name
// of a row entry, whose map the server refuses in a MERGE.
func TestNodeQueries_ASecondWriteUpdatesTheNode(t *testing.T) {
	ctx := context.Background()
	driver(t)
	cleanup := func() {
		run(t, ctx, "MATCH (n) WHERE any(l IN labels(n) WHERE l STARTS WITH 'wr__') DETACH DELETE n")
		dropAll(t, ctx)
	}
	t.Cleanup(cleanup)
	cleanup()

	s, err := schema.LoadString(ctx, `schema "wr"

type Thing {
	thing_id String primary
	title String
}

type Audited {
	aid String primary
	first_seen String @writeOnce
	title String
}

type Collide {
	update_props String primary
	first_seen String @writeOnce
	title String
}
`, "wr.yammm")
	require.NoError(t, err)
	c := newConfig(t, ctx, cypher.Config{})

	for _, tc := range []struct {
		typeName            string
		first, second, want map[string]any
	}{
		{
			typeName: "Thing",
			first:    map[string]any{"thing_id": "t1", "title": "first"},
			second:   map[string]any{"thing_id": "t1", "title": "second"},
			want:     map[string]any{"thing_id": "t1", "title": "second"},
		},
		{
			typeName: "Audited",
			first:    map[string]any{"aid": "a1", "first_seen": "2024-01-01", "title": "first"},
			second:   map[string]any{"aid": "a1", "first_seen": "2025-06-30", "title": "second"},
			want:     map[string]any{"aid": "a1", "first_seen": "2024-01-01", "title": "second"},
		},
		{
			typeName: "Collide",
			first:    map[string]any{"update_props": "u1", "first_seen": "2024-01-01", "title": "first"},
			second:   map[string]any{"update_props": "u1", "first_seen": "2025-06-30", "title": "second"},
			want:     map[string]any{"update_props": "u1", "first_seen": "2024-01-01", "title": "second"},
		},
	} {
		label := "wr__" + tc.typeName
		writeOne(t, ctx, c, s, tc.typeName, tc.first)
		assert.Equal(t, int64(1), countNodes(t, ctx, label), label)
		writeOne(t, ctx, c, s, tc.typeName, tc.second)
		assert.Equal(t, int64(1), countNodes(t, ctx, label), label)
		rec := single(t, ctx, "MATCH (n:"+label+") RETURN properties(n) AS props LIMIT 1")
		assert.Equal(t, tc.want, rec["props"], label)
	}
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

	writeOrder := func(sections []any) {
		t.Helper()
		writeOne(t, ctx, a, s, "Order", map[string]any{"order_id": "o1", "sections": sections})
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
