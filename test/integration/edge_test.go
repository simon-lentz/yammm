//go:build neo4j_integration

package integration

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	neo4jdriver "github.com/neo4j/neo4j-go-driver/v6/neo4j"
	"github.com/neo4j/neo4j-go-driver/v6/neo4j/dbtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/instance"
	n4j "github.com/simon-lentz/yammm/neo4j"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

func countRels(t *testing.T, ctx context.Context, relType string) int64 {
	t.Helper()
	rec := single(t, ctx, "MATCH ()-[r:"+relType+"]->() RETURN count(r) AS n")
	n, ok := rec["n"].(int64)
	require.True(t, ok, "count(r) is %T, want int64", rec["n"])
	return n
}

const parcelSchema = `schema "eg"

type Parcel {
	id String primary
	--> HELD_BY (_:one) Clerk {
		note String
	}
	--> SEEN_BY (_:many) Clerk
	--> SENT_TO (_:one) Depot
}

// A key of two kinds, one of which the driver sends as its own type.
type Clerk {
	name String primary
	hired Date primary
}

type Depot {
	code String primary
}
`

const hired = "2024-01-02"

func clerkKey(name string) []any {
	day, err := time.Parse(time.DateOnly, hired)
	if err != nil {
		panic(err)
	}
	return []any{name, dbtype.Date(day)}
}

// parcelStore is a database that holds the parcels p1 to p4 and the clerks ann, bob and cyd, and no edge.
type parcelStore struct {
	s schema.Schema
	c cypher.Config
}

func newParcelStore(t *testing.T, ctx context.Context) parcelStore {
	t.Helper()
	clean := func() {
		run(t, ctx, "MATCH (n) WHERE any(l IN labels(n) WHERE l STARTS WITH 'eg__') DETACH DELETE n")
		dropAll(t, ctx)
	}
	clean()
	t.Cleanup(clean)
	s, err := schema.LoadString(ctx, parcelSchema, "eg.yammm")
	require.NoError(t, err)
	st := parcelStore{s: s, c: newConfig(t, ctx, cypher.Config{})}
	applySchemaDDL(t, ctx, st.c, s)
	g := graph.New(s)
	for _, id := range []string{"p1", "p2", "p3", "p4"} {
		st.add(t, ctx, g, "Parcel", map[string]any{"id": id})
	}
	for _, name := range []string{"ann", "bob", "cyd"} {
		st.add(t, ctx, g, "Clerk", map[string]any{"name": name, "hired": hired})
	}
	st.storeNodes(t, ctx, g.Snapshot())
	return st
}

func (st parcelStore) add(t *testing.T, ctx context.Context, g *graph.Graph, typeName string, props map[string]any) {
	t.Helper()
	valid, err := instance.NewValidator(st.s).ValidateOne(ctx, typeName, instance.RawInstance{Properties: props})
	require.NoError(t, err)
	require.NoError(t, g.Add(ctx, valid))
}

func (st parcelStore) storeNodes(t *testing.T, ctx context.Context, snap graph.Snapshot) {
	t.Helper()
	nodes, err := n4j.NodeQueries(ctx, st.c, snap)
	require.NoError(t, err)
	for _, q := range nodes {
		execWithParams(t, ctx, q.Statement, q.Params)
	}
}

// held returns the one query that writes parcel's edge to clerk, whose snapshot holds the clerk or not.
func (st parcelStore) held(t *testing.T, ctx context.Context, parcel, clerk, note string, withClerk bool) n4j.EdgeQuery {
	t.Helper()
	g, build := graph.New(st.s), n4j.UnresolvedEdgeQueries
	if withClerk {
		st.add(t, ctx, g, "Clerk", map[string]any{"name": clerk, "hired": hired})
		build = n4j.EdgeQueries
	}
	st.add(t, ctx, g, "Parcel", map[string]any{
		"id": parcel, "held_by": map[string]any{"_target_name": clerk, "_target_hired": hired, "note": note},
	})
	queries, err := build(ctx, st.c, g.Snapshot())
	require.NoError(t, err)
	require.Len(t, queries, 1)
	return queries[0]
}

// holders returns each clerk that parcel has an edge to, with the edge's note, sorted.
func (st parcelStore) holders(t *testing.T, ctx context.Context, parcel string) []string {
	t.Helper()
	got := stringList(t, single(t, ctx, "MATCH (:eg__Parcel {id: '"+parcel+"'})-[r:HELD_BY]->(c) "+
		"RETURN collect(c.name + ' ' + coalesce(r.note, '-')) AS held")["held"])
	slices.Sort(got)
	return got
}

func writeEdges(t *testing.T, ctx context.Context, q n4j.EdgeQuery) n4j.EdgeResult {
	t.Helper()
	result, err := neo4jdriver.ExecuteQuery(ctx, driver(t), q.Statement, q.Params, neo4jdriver.EagerResultTransformer)
	require.NoError(t, err, q.Statement)
	return parseEdges(t, q, result.Records)
}

func parseEdges(t *testing.T, q n4j.EdgeQuery, records []*neo4jdriver.Record) n4j.EdgeResult {
	t.Helper()
	maps := make([]map[string]any, len(records))
	for i, rec := range records {
		maps[i] = rec.AsMap()
	}
	got, err := q.ParseResult(maps)
	require.NoError(t, err)
	return got
}

// awaitBlocked returns once a transaction waits for the lock of another. An answer on done before that fails t.
func awaitBlocked(t *testing.T, ctx context.Context, done <-chan error) {
	t.Helper()
	for {
		for _, rec := range query(t, ctx, "SHOW TRANSACTIONS YIELD status") {
			if status, _ := rec["status"].(string); strings.HasPrefix(status, "Blocked") {
				return
			}
		}
		require.Empty(t, done, "the second transaction did not wait for the first")
		time.Sleep(20 * time.Millisecond)
	}
}

func refusal(parcel, clerk, held string) n4j.EdgeResult {
	return n4j.EdgeResult{Refused: []n4j.RefusedEdge{{Source: []any{parcel}, Target: clerkKey(clerk), Held: clerkKey(held)}}}
}

// Each snapshot is valid alone, and each names another target for one source of a (one) association.
func TestEdgeQueries_TwoSnapshotsGiveASourceOneTarget(t *testing.T) {
	ctx := context.Background()
	st := newParcelStore(t, ctx)
	written := n4j.EdgeResult{Written: 1}
	for i, first := range []bool{true, false} {
		for j, second := range []bool{true, false} {
			parcel := []string{"p1", "p2", "p3", "p4"}[2*i+j]
			assert.Equal(t, written, writeEdges(t, ctx, st.held(t, ctx, parcel, "ann", "first", first)))
			assert.Equal(t, refusal(parcel, "bob", "ann"), writeEdges(t, ctx, st.held(t, ctx, parcel, "bob", "second", second)))
			assert.Equal(t, []string{"ann first"}, st.holders(t, ctx, parcel))
			// The same target again updates the edge.
			assert.Equal(t, written, writeEdges(t, ctx, st.held(t, ctx, parcel, "ann", "third", second)))
			assert.Equal(t, []string{"ann third"}, st.holders(t, ctx, parcel))
		}
	}
}

// The rows of one statement read each other's edges, and two equal rows are two.
func TestEdgeQueries_OneStatementGivesASourceOneTarget(t *testing.T) {
	ctx := context.Background()
	st := newParcelStore(t, ctx)
	q := st.held(t, ctx, "p1", "ann", "first", true)
	var rows []map[string]any
	for _, more := range []n4j.EdgeQuery{q, st.held(t, ctx, "p1", "bob", "second", false), st.held(t, ctx, "p1", "ann", "third", false)} {
		require.Equal(t, q.Statement, more.Statement)
		chunk, _ := more.Params["rows"].([]map[string]any)
		rows = append(rows, chunk...)
	}
	q.Params = map[string]any{"rows": append(rows, rows[len(rows)-1])}
	want := refusal("p1", "bob", "ann")
	want.Written = 3
	assert.Equal(t, want, writeEdges(t, ctx, q))
	assert.Equal(t, []string{"ann third"}, st.holders(t, ctx, "p1"))
}

// The second transaction reads the source's edges after the first commits. The server stores the edges of a
// node with many of them in another form, whose writes lock the node less.
func TestEdgeQueries_TwoTransactionsGiveASourceOneTarget(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	st := newParcelStore(t, context.Background())
	run(t, ctx, "MATCH (p:eg__Parcel {id: 'p2'}) UNWIND range(1, 500) AS i CREATE (p)-[:EG_OTHER]->(:eg__other)")
	session1, session2 := driver(t).NewSession(ctx, neo4jdriver.SessionConfig{}), driver(t).NewSession(ctx, neo4jdriver.SessionConfig{})
	defer session1.Close(ctx)
	defer session2.Close(ctx)

	for _, parcel := range []string{"p1", "p2"} {
		send := func(tx neo4jdriver.ExplicitTransaction, q n4j.EdgeQuery) ([]*neo4jdriver.Record, error) {
			result, err := tx.Run(ctx, q.Statement, q.Params)
			if err != nil {
				return nil, err
			}
			return result.Collect(ctx)
		}
		q1, q2 := st.held(t, ctx, parcel, "ann", "first", true), st.held(t, ctx, parcel, "bob", "second", true)
		tx1, err := session1.BeginTransaction(ctx)
		require.NoError(t, err)
		tx2, err := session2.BeginTransaction(ctx)
		require.NoError(t, err)
		records, err := send(tx1, q1)
		require.NoError(t, err)
		assert.Equal(t, n4j.EdgeResult{Written: 1}, parseEdges(t, q1, records))

		done := make(chan error, 1)
		go func() {
			var err error
			records, err = send(tx2, q2)
			done <- err
		}()
		awaitBlocked(t, ctx, done)
		require.NoError(t, tx1.Commit(ctx))
		require.NoError(t, <-done)
		require.NoError(t, tx2.Commit(ctx))
		assert.Equal(t, refusal(parcel, "bob", "ann"), parseEdges(t, q2, records))
		assert.Equal(t, []string{"ann first"}, st.holders(t, ctx, parcel))
	}
}

// The query waits for a transaction that changes or deletes an end, and puts back nothing that it changed.
func TestEdgeQueries_AWaitingQueryKeepsTheOtherChange(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	st := newParcelStore(t, context.Background())
	runBeside := func(change string, q n4j.EdgeQuery) ([]*neo4jdriver.Record, error) {
		session1, session2 := driver(t).NewSession(ctx, neo4jdriver.SessionConfig{}), driver(t).NewSession(ctx, neo4jdriver.SessionConfig{})
		defer session1.Close(ctx)
		defer session2.Close(ctx)
		tx, err := session1.BeginTransaction(ctx)
		require.NoError(t, err)
		result, err := tx.Run(ctx, change, nil)
		require.NoError(t, err)
		_, err = result.Consume(ctx)
		require.NoError(t, err)

		var records []*neo4jdriver.Record
		done := make(chan error, 1)
		go func() {
			result, err := session2.Run(ctx, q.Statement, q.Params)
			if err == nil {
				records, err = result.Collect(ctx)
			}
			done <- err
		}()
		awaitBlocked(t, ctx, done)
		require.NoError(t, tx.Commit(ctx))
		err = <-done
		return records, err
	}

	for _, tc := range []struct {
		parcel, change string
		want           n4j.EdgeResult
		left           []map[string]any
	}{
		{"p1", "SET p.id = 'p1b'", n4j.EdgeResult{Written: 1}, []map[string]any{{"id": "p1b", "labels": []any{"eg__Parcel"}}}},
		{"p2", "REMOVE p:eg__Parcel SET p:eg__Moved", n4j.EdgeResult{Missing: 1}, []map[string]any{{"id": "p2", "labels": []any{"eg__Moved"}}}},
		{"p3", "DETACH DELETE p", n4j.EdgeResult{Missing: 1}, nil},
	} {
		q := st.held(t, ctx, tc.parcel, "ann", "first", false)
		records, err := runBeside("MATCH (p:eg__Parcel {id: '"+tc.parcel+"'}) "+tc.change, q)
		require.NoError(t, err, tc.change)
		assert.Equal(t, tc.want, parseEdges(t, q, records), tc.change)
		assert.ElementsMatch(t, tc.left, query(t, ctx, "MATCH (p) WHERE p.id STARTS WITH '"+tc.parcel+"' RETURN p.id AS id, labels(p) AS labels"), tc.change)
	}

	q := st.held(t, ctx, "p4", "cyd", "first", false)
	records, err := runBeside("MATCH (p:eg__Parcel {id: 'p4'}), (c:eg__Clerk {name: 'cyd'}) SET p.id = p.id REMOVE c:eg__Clerk SET c:eg__Moved", q)
	require.NoError(t, err)
	assert.Equal(t, n4j.EdgeResult{Missing: 1}, parseEdges(t, q, records))

	q = st.held(t, ctx, "p4", "bob", "first", false)
	_, err = runBeside("MATCH (c:eg__Clerk {name: 'bob'}) DETACH DELETE c", q)
	require.Error(t, err)
	assert.Equal(t, n4j.EdgeResult{Missing: 1}, writeEdges(t, ctx, q))
}

// toAnnAndDee returns the query of relation for a snapshot whose edges go to ann and to dee, who is not stored.
func (st parcelStore) toAnnAndDee(t *testing.T, ctx context.Context, relation string) n4j.EdgeQuery {
	t.Helper()
	g := graph.New(st.s)
	key := func(name string) map[string]any { return map[string]any{"_target_name": name, "_target_hired": hired} }
	st.add(t, ctx, g, "Parcel", map[string]any{"id": "p1", "held_by": key("ann"), "seen_by": []any{key("ann"), key("dee")}})
	st.add(t, ctx, g, "Parcel", map[string]any{"id": "p2", "held_by": key("dee")})
	queries, err := n4j.UnresolvedEdgeQueries(ctx, st.c, g.Snapshot())
	require.NoError(t, err)
	i := slices.IndexFunc(queries, func(q n4j.EdgeQuery) bool { return q.RelationType == relation })
	require.GreaterOrEqual(t, i, 0)
	return queries[i]
}

// Another program can store two edges of one type between two nodes.
func TestEdgeQueries_CountARowOnceBesideParallelEdges(t *testing.T) {
	ctx := context.Background()
	st := newParcelStore(t, ctx)
	for _, relation := range []string{"HELD_BY", "SEEN_BY"} {
		run(t, ctx, "MATCH (p:eg__Parcel {id: 'p1'}), (c:eg__Clerk {name: 'ann'}) CREATE (p)-[:"+relation+"]->(c), (p)-[:"+relation+"]->(c)")
		assert.Equal(t, n4j.EdgeResult{Written: 1, Missing: 1}, writeEdges(t, ctx, st.toAnnAndDee(t, ctx, relation)), relation)
		assert.Equal(t, int64(2), countRels(t, ctx, relation))
	}
}

// A database without the key's constraint can hold ann twice, and dee's row is missing beside it.
func TestEdgeQueries_TwoNodesOfOneKeyAreAnError(t *testing.T) {
	ctx := context.Background()
	st := newParcelStore(t, ctx)
	dropAll(t, ctx)
	run(t, ctx, "MATCH (c:eg__Clerk {name: 'ann'}) CREATE (d:eg__Clerk) SET d = properties(c)")
	for _, relation := range []string{"HELD_BY", "SEEN_BY"} {
		q := st.toAnnAndDee(t, ctx, relation)
		result, err := neo4jdriver.ExecuteQuery(ctx, driver(t), q.Statement, q.Params, neo4jdriver.EagerResultTransformer)
		require.NoError(t, err)
		_, err = q.ParseResult([]map[string]any{result.Records[0].AsMap()})
		require.EqualError(t, err, "record 0: 2 matches for 1 rows, so two nodes hold one key", relation)
	}
}

// A row whose target comes later is counted, and the same query writes it then.
func TestUnresolvedEdgeQueries_WriteTheEdgeOnceTheTargetIsStored(t *testing.T) {
	ctx := context.Background()
	st := newParcelStore(t, ctx)
	g := graph.New(st.s)
	key := func(name string) map[string]any { return map[string]any{"_target_name": name, "_target_hired": hired} }
	st.add(t, ctx, g, "Parcel", map[string]any{
		"id": "p1", "held_by": key("dee"), "seen_by": []any{key("ann"), key("dee")},
	})
	queries, err := n4j.UnresolvedEdgeQueries(ctx, st.c, g.Snapshot())
	require.NoError(t, err)
	write := func() map[string]n4j.EdgeResult {
		got := map[string]n4j.EdgeResult{}
		for _, q := range queries {
			got[q.RelationType] = writeEdges(t, ctx, q)
		}
		return got
	}
	assert.Equal(t, map[string]n4j.EdgeResult{"HELD_BY": {Missing: 1}, "SEEN_BY": {Written: 1, Missing: 1}}, write())

	later := graph.New(st.s)
	st.add(t, ctx, later, "Clerk", map[string]any{"name": "dee", "hired": hired})
	st.storeNodes(t, ctx, later.Snapshot())
	assert.Equal(t, map[string]n4j.EdgeResult{"HELD_BY": {Written: 1}, "SEEN_BY": {Written: 2}}, write())
	assert.Equal(t, []string{"dee -"}, st.holders(t, ctx, "p1"))
	assert.Equal(t, int64(2), countRels(t, ctx, "SEEN_BY"))
}

// The server counts a source with two targets, and a query updates either edge and refuses a third target.
// The package doc's statement then moves the source.
func TestCardinalityQuery_CountsASourceWithTwoTargets(t *testing.T) {
	ctx := context.Background()
	st := newParcelStore(t, ctx)
	statement, err := n4j.CardinalityQuery(st.c, st.s)
	require.NoError(t, err)
	counts := func(heldBy int64) []map[string]any {
		return []map[string]any{
			{"label": "eg__Parcel", "type": "HELD_BY", "sources": heldBy},
			{"label": "eg__Parcel", "type": "SENT_TO", "sources": int64(0)}, // A type the database never held
		}
	}
	assert.Equal(t, counts(0), query(t, ctx, statement))
	unheld, err := n4j.CardinalityQuery(cypher.Config{LabelPrefix: "never_held_"}, st.s)
	require.NoError(t, err)
	assert.Equal(t, []map[string]any{
		{"label": "never_held_eg__Parcel", "type": "HELD_BY", "sources": int64(0)},
		{"label": "never_held_eg__Parcel", "type": "SENT_TO", "sources": int64(0)},
	}, query(t, ctx, unheld))
	run(t, ctx, "MATCH (p:eg__Parcel), (c:eg__Clerk) WHERE p.id IN ['p1', 'p2'] AND c.name IN ['ann', 'bob'] CREATE (p)-[:HELD_BY]->(c)")
	run(t, ctx, "MATCH (p:eg__Parcel {id: 'p3'}), (c:eg__Clerk {name: 'ann'}) CREATE (p)-[:HELD_BY]->(c), (p)-[:SEEN_BY]->(c)")
	assert.Equal(t, counts(2), query(t, ctx, statement))

	assert.Equal(t, n4j.EdgeResult{Written: 1}, writeEdges(t, ctx, st.held(t, ctx, "p1", "bob", "named", true)))
	assert.Equal(t, []string{"ann -", "bob named"}, st.holders(t, ctx, "p1"))

	q := st.held(t, ctx, "p1", "cyd", "moved", true)
	refused := writeEdges(t, ctx, q).Refused
	require.Len(t, refused, 1)
	assert.Equal(t, clerkKey("cyd"), refused[0].Target)
	session := driver(t).NewSession(ctx, neo4jdriver.SessionConfig{})
	defer session.Close(ctx)
	records, err := session.ExecuteWrite(ctx, func(tx neo4jdriver.ManagedTransaction) (any, error) {
		if _, err := tx.Run(ctx, "UNWIND $sources AS key\n"+
			"MATCH (:`eg__Parcel` {`id`: key[0]})-[held:`HELD_BY`]->()\n"+
			"DELETE held", map[string]any{"sources": []any{refused[0].Source}}); err != nil {
			return nil, err
		}
		result, err := tx.Run(ctx, q.Statement, q.Params)
		if err != nil {
			return nil, err
		}
		return result.Collect(ctx)
	})
	require.NoError(t, err)
	assert.Equal(t, n4j.EdgeResult{Written: 1}, parseEdges(t, q, records.([]*neo4jdriver.Record)))
	assert.Equal(t, []string{"cyd moved"}, st.holders(t, ctx, "p1"))
	assert.Equal(t, counts(1), query(t, ctx, statement))
}
