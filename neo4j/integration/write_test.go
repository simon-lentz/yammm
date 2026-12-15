//go:build neo4j_integration

package integration

import (
	"context"
	"testing"

	neo4jdriver "github.com/neo4j/neo4j-go-driver/v6/neo4j"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/instance"
	n4j "github.com/simon-lentz/yammm/neo4j"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

func execWithParams(t *testing.T, ctx context.Context, cypher string, params map[string]any) {
	t.Helper()
	if _, err := neo4jdriver.ExecuteQuery(ctx, driver(t), cypher, params,
		neo4jdriver.EagerResultTransformer); err != nil {
		t.Fatalf("executing %q: %v", cypher, err)
	}
}

func countNodes(t *testing.T, ctx context.Context, label string) int64 {
	t.Helper()
	rec := single(t, ctx, "MATCH (n:"+label+") RETURN count(n) AS n")
	n, ok := rec["n"].(int64)
	if !ok {
		t.Fatalf("count(n) is %T, want int64", rec["n"])
	}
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
	if n := countNodes(t, ctx, label); n != 1 {
		t.Fatalf("after the first batch there are %d nodes, want 1", n)
	}

	execWithParams(t, ctx, stmt, map[string]any{"rows": []map[string]any{row("second")}})
	if n := countNodes(t, ctx, label); n != 1 {
		t.Errorf("after re-merging the same key there are %d nodes, want 1 — the MERGE did not match", n)
	}
	rec := single(t, ctx, "MATCH (n:"+label+") RETURN n.title AS title")
	if title, _ := rec["title"].(string); title != "second" {
		t.Errorf("title = %q after re-merge, want \"second\"", title)
	}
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

	if n := countNodes(t, ctx, label); n != 1 {
		t.Fatalf("there are %d nodes, want 1", n)
	}
	rec := single(t, ctx, "MATCH (n:"+label+") RETURN n.first_seen AS first_seen, n.title AS title")
	if got, _ := rec["first_seen"].(string); got != "2024-01-01" {
		t.Errorf("first_seen = %q after re-merge; the write-once value was overwritten", got)
	}
	if got, _ := rec["title"].(string); got != "second" {
		t.Errorf("title = %q after re-merge, want \"second\" — the mutable property should update", got)
	}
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

	if n := countNodes(t, ctx, label); n != 1 {
		t.Errorf("there are %d nodes, want 1 — a key named update_props collided with the row's property map", n)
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
	if res != nil {
		t.Fatalf("load schema: %s", res)
	}
	a := newConfig(t, ctx, cypher.Config{})
	v := instance.NewValidator(s)

	writeOrder := func(sections []any) {
		t.Helper()
		valid, vres := v.ValidateOne(ctx, "Order", instance.RawInstance{Properties: map[string]any{
			"order_id": "o1",
			"sections": sections,
		}})
		if vres != nil {
			t.Fatalf("validate: %s", vres)
		}
		g := graph.New(s)
		if ares := g.Add(ctx, valid); ares != nil {
			t.Fatalf("graph.Add: %v", ares)
		}
		queries, err := n4j.NodeQueries(ctx, a, g.Snapshot())
		if err != nil {
			t.Fatalf("NodeQueries: %v", err)
		}
		for _, q := range queries {
			if q.Kind != n4j.CompositionReplace {
				execWithParams(t, ctx, q.Statement, q.Params)
				continue
			}
			result, err := neo4jdriver.ExecuteQuery(ctx, driver(t), q.Statement, q.Params, neo4jdriver.EagerResultTransformer)
			if err != nil {
				t.Fatalf("executing %q: %v", q.Statement, err)
			}
			if m, _ := result.Records[0].AsMap()[n4j.MatchedRowsColumn].(int64); m != 1 {
				t.Errorf("the replace's %s = %d, want 1", n4j.MatchedRowsColumn, m)
			}
		}
	}
	counts := func() (orders, sections, notes, secRels, noteRels int64) {
		t.Helper()
		orders = countNodes(t, ctx, "cw__Order")
		sections = countNodes(t, ctx, "cw__Section")
		notes = countNodes(t, ctx, "cw__Note")
		rec := single(t, ctx, "MATCH (:cw__Order)-[r:SECTIONS]->(:cw__Section) RETURN count(r) AS n")
		secRels, _ = rec["n"].(int64)
		rec = single(t, ctx, "MATCH (:cw__Section)-[r:NOTES]->(:cw__Note) RETURN count(r) AS n")
		noteRels, _ = rec["n"].(int64)
		return orders, sections, notes, secRels, noteRels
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
	if o, sc, n, sr, nr := counts(); o != 1 || sc != 2 || n != 3 || sr != 2 || nr != 3 {
		t.Fatalf("after the first write: orders=%d sections=%d notes=%d SECTIONS=%d NOTES=%d; want 1/2/3/2/3", o, sc, n, sr, nr)
	}

	// One child and one grandchild fewer, which must be gone and not stale.
	writeOrder([]any{
		map[string]any{
			"section_id": "s1",
			"notes": []any{
				map[string]any{"body": "n1"},
			},
		},
	})
	if o, sc, n, sr, nr := counts(); o != 1 || sc != 1 || n != 1 || sr != 1 || nr != 1 {
		t.Errorf("after the reduced re-write: orders=%d sections=%d notes=%d SECTIONS=%d NOTES=%d; want 1/1/1/1/1", o, sc, n, sr, nr)
	}
}
