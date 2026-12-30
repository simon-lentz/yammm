package neo4j_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/internal/snapparts"
	"github.com/simon-lentz/yammm/internal/snappartstest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/neo4j"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

func nodeQueries(t *testing.T, c cypher.Config, snap graph.Snapshot, opts ...neo4j.Option) []neo4j.NodeQuery {
	t.Helper()
	queries, err := neo4j.NodeQueries(t.Context(), c, snap, opts...)
	require.NoError(t, err)
	return queries
}

func edgeQueries(t *testing.T, c cypher.Config, snap graph.Snapshot, opts ...neo4j.Option) []neo4j.EdgeQuery {
	t.Helper()
	queries, err := neo4j.EdgeQueries(t.Context(), c, snap, opts...)
	require.NoError(t, err)
	return queries
}

// A row's key entries are the stored values of the key properties, so a later MERGE finds the node. Only a
// type with a @writeOnce property, own or inherited, splits ON CREATE from ON MATCH.
func TestNodeQueries_MergesEachTypesRoots(t *testing.T) {
	t.Parallel()
	const seen = "2024-01-02T03:04:05Z"
	snap := snapshotOf(
		t, loadFixture(t, "store"),
		node{"Entry", object{"region": "eu", "update_props": "b", "first_seen": seen, "origin": "feed", "note": "n"}},
		node{"Entry", object{"region": "eu", "update_props": "a", "first_seen": seen}},
		node{"Reading", object{"at": "2024-01-02T03:04:05+02:00", "first_seen": seen, "value": 5}},
	)
	yammmtest.Diff(t, []neo4j.NodeQuery{
		{
			Kind: neo4j.NodeMerge,
			Statement: "UNWIND $rows AS row\n" +
				"MERGE (n:`store__Entry` {`region`: row.`key_region`, `update_props`: row.`key_update_props`})\n" +
				"ON CREATE SET n += row.props\n" +
				"ON MATCH SET n += row.update_props",
			Params: rows(
				object{
					"key_region": "eu", "key_update_props": "a",
					"props":        object{"region": "eu", "update_props": "a", "first_seen": instant(seen)},
					"update_props": object{"region": "eu", "update_props": "a"},
				},
				object{
					"key_region": "eu", "key_update_props": "b",
					"props":        object{"region": "eu", "update_props": "b", "first_seen": instant(seen), "origin": "feed", "note": "n"},
					"update_props": object{"region": "eu", "update_props": "b", "note": "n"},
				},
			),
		},
		{
			Kind: neo4j.NodeMerge,
			Statement: "UNWIND $rows AS row\n" +
				"MERGE (n:`store__Reading` {`at`: row.`key_at`})\n" +
				"SET n += row.props",
			Params: rows(object{
				"key_at": instant("2024-01-02T03:04:05+02:00"),
				"props":  object{"at": instant("2024-01-02T03:04:05+02:00"), "first_seen": instant(seen), "value": 5.0},
			}),
		},
	}, nodeQueries(t, cypher.Config{}, snap), sent)
}

// A null rel_props would fail the server's SET, so one edge with properties gives every row of its statement
// the entry.
func TestEdgeQueries_MergesEachSignaturesEdges(t *testing.T) {
	t.Parallel()
	const first, second = "2024-01-02T00:00:00Z", "2024-01-03T00:00:00Z"
	reading := func(at string) node {
		return node{"Reading", object{"at": at, "first_seen": first}}
	}
	order := func(number string, edges object) node {
		props := object{"placed": first, "number": number}
		maps.Copy(props, edges)
		return node{"Order", props}
	}
	s := loadFixture(t, "store")
	snap := snapshotOf(
		t, s,
		reading(first), reading(second),
		order("o2", object{
			"after": []any{object{"_target_placed": first, "_target_number": "o1"}},
			"cites": []any{object{"_target_at": first, "seen": "2024-05-06T07:08:09-07:00", "weight": 1}},
		}),
		order("o1", object{"cites": []any{object{"_target_at": second}, object{"_target_at": first}}}),
	)
	yammmtest.Diff(t, []neo4j.EdgeQuery{
		{
			SourceType:   typeID(t, s, "Order"),
			RelationType: "AFTER",
			Statement: "UNWIND range(0, size($rows) - 1) AS at\n" +
				"WITH at, $rows[at] AS row\n" +
				"MATCH (from:`store__Order` {`placed`: row.`from_placed`, `number`: row.`from_number`})\n" +
				"MATCH (to:`store__Order` {`placed`: row.`to_placed`, `number`: row.`to_number`})\n" +
				"FOREACH (_ IN [1] |\n" +
				"  MERGE (from)-[r:`AFTER`]->(to))\n" +
				"RETURN count(*) AS matched_rows, count(DISTINCT at) AS found_rows,\n" +
				"  collect(null) AS refused",
			Params: rows(object{"from_placed": instant(first), "from_number": "o2", "to_placed": instant(first), "to_number": "o1"}),
		},
		{
			SourceType:   typeID(t, s, "Order"),
			RelationType: "CITES",
			Statement: "UNWIND range(0, size($rows) - 1) AS at\n" +
				"WITH at, $rows[at] AS row\n" +
				"MATCH (from:`store__Order` {`placed`: row.`from_placed`, `number`: row.`from_number`})\n" +
				"MATCH (to:`store__Reading` {`at`: row.`to_at`})\n" +
				"FOREACH (_ IN [1] |\n" +
				"  MERGE (from)-[r:`CITES`]->(to)\n" +
				"  SET r += row.rel_props)\n" +
				"RETURN count(*) AS matched_rows, count(DISTINCT at) AS found_rows,\n" +
				"  collect(null) AS refused",
			Params: rows(
				object{"from_placed": instant(first), "from_number": "o1", "to_at": instant(first), "rel_props": object{}},
				object{"from_placed": instant(first), "from_number": "o1", "to_at": instant(second), "rel_props": object{}},
				object{
					"from_placed": instant(first), "from_number": "o2", "to_at": instant(first),
					"rel_props": object{"seen": instant("2024-05-06T07:08:09-07:00"), "weight": 1.0},
				},
			),
		},
	}, edgeQueries(t, cypher.Config{}, snap), sent)
}

// A caller may append to one chunk's rows, which must leave the next chunk as it is.
func TestQueries_SplitTheirRowsIntoChunks(t *testing.T) {
	t.Parallel()
	nodes := make([]node, 0, 5)
	for i := range 5 {
		nodes = append(nodes, node{"Order", object{
			"placed": "2024-01-02T00:00:00Z", "number": fmt.Sprintf("o%d", i),
			"after": []any{object{"_target_placed": "2024-01-02T00:00:00Z", "_target_number": "o0"}},
		}})
	}
	snap := snapshotOf(t, loadFixture(t, "store"), nodes...)
	want := [][]string{{"o0", "o1"}, {"o2", "o3"}, {"o4"}}
	numbers := func(params object, key string) []string {
		var out []string
		chunk, _ := params["rows"].([]map[string]any)
		for _, row := range chunk {
			out = append(out, fmt.Sprint(row[key]))
		}
		_ = append(chunk, nil)
		return out
	}

	got := map[neo4j.NodeQueryKind][][]string{}
	for _, q := range nodeQueries(t, cypher.Config{}, snap, neo4j.WithNodeChunkSize(2)) {
		got[q.Kind] = append(got[q.Kind], numbers(q.Params, "key_number"))
	}
	assert.Equal(t, map[neo4j.NodeQueryKind][][]string{neo4j.NodeMerge: want, neo4j.CompositionReplace: want}, got)

	var edges [][]string
	for _, q := range edgeQueries(t, cypher.Config{}, snap, neo4j.WithEdgeChunkSize(2)) {
		edges = append(edges, numbers(q.Params, "from_number"))
	}
	assert.Equal(t, want, edges)
}

// closure declares Item and Line in two schemas, and Item in a third that the entry cannot name. The type
// names, the relation names and the source paths all order against the schema names.
func closure(entry string) map[string][]byte {
	return map[string][]byte{
		entry: []byte(`schema "app"

import "lib/item" as x

type Item {
	id String primary
	--> ALSO (_:many) x.Item
	--> ZED (_:many) Item
	*-> MORE (_:many) x.Line
	*-> LINES (_:many) Line
}

part type Line {
	code String primary
}
`),
		"lib/item.yammm": []byte(`schema "lib"

import "lib/deep" as deep

type Item {
	code String primary
	--> AAA (_:many) Item
	--> OVER (_:many) deep.Item
}

part type Line {
	code String primary
}
`),
		"lib/deep.yammm": []byte(`schema "deep"

type Item {
	key String primary
}
`),
	}
}

// Each type is written under its declaring schema's name and its own keys. The entry's path sorts before the
// library's in one layout and after it in the other.
func TestQueries_FollowTheSchemaNamesAndNotTheSourcePaths(t *testing.T) {
	t.Parallel()
	for _, entry := range []string{"main.yammm", "a/main.yammm"} {
		s, err := schema.LoadSourcesWithEntry(t.Context(), closure(entry), entry, schema.WithSourcesOnly(true), schema.WithModuleRoot("/project"))
		require.NoError(t, err)
		types := map[string]schema.TypeID{}
		for member := range s.Closure() {
			for ty := range member.Types() {
				types[member.Name()+"."+ty.Name()] = ty.ID()
			}
		}
		keyed := func(typ, name, key string, composed map[string][]snapparts.Instance) snapparts.Instance {
			return snapparts.Instance{
				TypeID: types[typ], PrimaryKey: immutable.WrapKey([]any{key}),
				Properties: immutable.WrapProperties(object{name: key}), Composed: composed,
			}
		}
		edge := func(source, relation string) snapparts.Edge {
			key := immutable.WrapKey([]any{"k"})
			return snapparts.Edge{Relation: relation, SourceType: types[source], SourceKey: key, TargetKey: key}
		}
		snap := snappartstest.Loaded(t, s, snapparts.Parts{
			Types: []schema.TypeID{types["app.Item"], types["lib.Item"], types["deep.Item"]},
			Instances: []snapparts.Instance{
				keyed("app.Item", "id", "k", map[string][]snapparts.Instance{
					"MORE": {keyed("lib.Line", "code", "m", nil)}, "LINES": {keyed("app.Line", "code", "l", nil)},
				}),
				keyed("lib.Item", "code", "k", nil),
				keyed("deep.Item", "key", "k", nil),
			},
			Edges: []snapparts.Edge{edge("app.Item", "ALSO"), edge("app.Item", "ZED"), edge("lib.Item", "AAA"), edge("lib.Item", "OVER")},
		})

		var got []string
		for _, q := range nodeQueries(t, cypher.Config{}, snap) {
			got = append(got, q.Statement)
		}
		for _, q := range edgeQueries(t, cypher.Config{}, snap) {
			got = append(got, q.Statement)
		}
		// Only the lines that name a label or a relation.
		got = slices.DeleteFunc(strings.Split(strings.Join(got, "\n"), "\n"), func(line string) bool { return !strings.Contains(line, ":`") })
		yammmtest.Diff(t, []string{
			"MERGE (n:`app__Item` {`id`: row.`key_id`})",
			"MERGE (n:`deep__Item` {`key`: row.`key_key`})",
			"MERGE (n:`lib__Item` {`code`: row.`key_code`})",
			"MATCH (p:`app__Item` {`id`: row.`key_id`})",
			"  MATCH (p) (()-[:`LINES`|`MORE`]->(:`app__Line`|`lib__Line`)){1,} (c)",
			"MATCH (p:`app__Item` {`id`: row.`key_id`})",
			"CREATE (p)-[:`LINES`]->(c:`app__Line`)",
			"MATCH (p:`app__Item` {`id`: row.`key_id`})",
			"CREATE (p)-[:`MORE`]->(c:`lib__Line`)",
			"MATCH (from:`app__Item` {`id`: row.`from_id`})",
			"MATCH (to:`lib__Item` {`code`: row.`to_code`})",
			"  MERGE (from)-[r:`ALSO`]->(to))",
			"MATCH (from:`app__Item` {`id`: row.`from_id`})",
			"MATCH (to:`app__Item` {`id`: row.`to_id`})",
			"  MERGE (from)-[r:`ZED`]->(to))",
			"MATCH (from:`lib__Item` {`code`: row.`from_code`})",
			"MATCH (to:`lib__Item` {`code`: row.`to_code`})",
			"  MERGE (from)-[r:`AAA`]->(to))",
			"MATCH (from:`lib__Item` {`code`: row.`from_code`})",
			"MATCH (to:`deep__Item` {`key`: row.`to_key`})",
			"  MERGE (from)-[r:`OVER`]->(to))",
		}, got)
	}
}

// Only the labels change, in a part's address too, and an edition changes nothing.
func TestQueries_TakeTheConfigsLabels(t *testing.T) {
	t.Parallel()
	const day = "2024-01-02T00:00:00Z"
	snap := snapshotOf(t, loadFixture(t, "store"), node{"Order", object{
		"placed": day, "number": "o1",
		"after":    []any{object{"_target_placed": day, "_target_number": "o1"}},
		"sections": []any{object{"title": "s", "on": "2024-01-02", "summary": []any{object{"text": "t"}}}},
	}})
	written := func(c cypher.Config) string {
		return string(yammmtest.Must(json.Marshal([]any{nodeQueries(t, c, snap), edgeQueries(t, c, snap)})))
	}
	plain := written(cypher.Config{})
	for label, c := range map[string]cypher.Config{
		"app_store__": {LabelPrefix: "app_"},
		"store_x_":    {LabelSeparator: "_x_"},
		"store__":     {Edition: cypher.Community},
	} {
		assert.Equal(t, strings.ReplaceAll(plain, "store__", label), written(c))
	}
}

// The refusal is the one CheckIdentifiers returns, of the whole closure, and it marks no value.
func TestQueries_RefuseALabelTheConfigCannotCompose(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		"main.yammm": []byte("schema \"geo\"\n\nimport \"lib\" as lib\n\ntype A {\n\tid String primary\n\t--> IN (_) lib.Region\n}\n"),
		"lib.yammm":  []byte("schema \"geo__Regions\"\n\ntype Region {\n\tid String primary\n}\n"),
	}, "main.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("."))
	require.NoError(t, err)
	snap := snapshotOf(t, s, node{"A", object{"id": "a"}})
	for _, c := range []cypher.Config{{}, {LabelSeparator: "-"}} {
		want := c.CheckIdentifiers(s)
		require.ErrorIs(t, want, cypher.E_NEO4J_INVALID_IDENTIFIER)
		nodes, nodeErr := neo4j.NodeQueries(t.Context(), c, snap)
		edges, edgeErr := neo4j.EdgeQueries(t.Context(), c, snap)
		unresolved, unresolvedErr := neo4j.UnresolvedEdgeQueries(t.Context(), c, snap)
		_, countErr := neo4j.CardinalityQuery(c, s)
		assert.Nil(t, nodes)
		assert.Nil(t, edges)
		assert.Nil(t, unresolved)
		for _, err := range []error{nodeErr, edgeErr, unresolvedErr, countErr} {
			require.EqualError(t, err, "label the schema's types: "+want.Error())
			require.ErrorIs(t, err, cypher.E_NEO4J_INVALID_IDENTIFIER)
			require.NotErrorIs(t, err, neo4j.ErrUnrepresentable)
		}
	}
}

// An option the call does not take is judged first, then an option's value, then the config, then the
// snapshot. The last call of an option is the one judged.
func TestCalls_RefuseASettingOutsideItsDomain(t *testing.T) {
	t.Parallel()
	s := loadFixture(t, "store")
	snap := graph.New(s).Snapshot()
	type call = func(cypher.Config, ...neo4j.Option) error
	nodes := func(snap graph.Snapshot) call {
		return func(c cypher.Config, opts ...neo4j.Option) error {
			_, err := neo4j.NodeQueries(t.Context(), c, snap, opts...)
			return err
		}
	}
	edges := func(snap graph.Snapshot) call {
		return func(c cypher.Config, opts ...neo4j.Option) error {
			_, err := neo4j.EdgeQueries(t.Context(), c, snap, opts...)
			return err
		}
	}
	unresolved := func(snap graph.Snapshot) call {
		return func(c cypher.Config, opts ...neo4j.Option) error {
			_, err := neo4j.UnresolvedEdgeQueries(t.Context(), c, snap, opts...)
			return err
		}
	}
	diff := func(c cypher.Config, opts ...neo4j.Option) error {
		_, err := neo4j.Diff(c, s, nil, nil, opts...)
		return err
	}
	none := graph.Snapshot{}
	node, edge, warnings := neo4j.WithNodeChunkSize, neo4j.WithEdgeChunkSize, neo4j.WithWarnings(func(diagnostic.Issue) {})
	badEdition := cypher.Config{Edition: 9}
	for _, tc := range []struct {
		call   call
		config cypher.Config
		opts   []neo4j.Option
		want   string
	}{
		{nodes(none), badEdition, []neo4j.Option{node(0), edge(0)}, "neo4j.NodeQueries does not take the WithEdgeChunkSize option"},
		{nodes(none), badEdition, []neo4j.Option{warnings}, "neo4j.NodeQueries does not take the WithWarnings option"},
		{edges(none), badEdition, []neo4j.Option{node(1)}, "neo4j.EdgeQueries does not take the WithNodeChunkSize option"},
		{edges(none), badEdition, []neo4j.Option{warnings}, "neo4j.EdgeQueries does not take the WithWarnings option"},
		{unresolved(none), badEdition, []neo4j.Option{node(1)}, "neo4j.UnresolvedEdgeQueries does not take the WithNodeChunkSize option"},
		{diff, badEdition, []neo4j.Option{node(1)}, "neo4j.Diff does not take the WithNodeChunkSize option"},
		{diff, badEdition, []neo4j.Option{warnings, edge(1), node(1)}, "neo4j.Diff does not take the WithEdgeChunkSize option"},
		{nodes(none), badEdition, []neo4j.Option{node(0)}, "neo4j.NodeQueries: WithNodeChunkSize(0): want 1 or more"},
		{nodes(snap), cypher.Config{}, []neo4j.Option{node(1), node(-5)}, "neo4j.NodeQueries: WithNodeChunkSize(-5): want 1 or more"},
		{edges(none), badEdition, []neo4j.Option{edge(0)}, "neo4j.EdgeQueries: WithEdgeChunkSize(0): want 1 or more"},
		{unresolved(none), badEdition, []neo4j.Option{edge(0)}, "neo4j.UnresolvedEdgeQueries: WithEdgeChunkSize(0): want 1 or more"},
		{nodes(none), badEdition, nil, "neo4j.NodeQueries: Config.Edition is Edition(9): want Enterprise or Community"},
		{edges(none), badEdition, nil, "neo4j.EdgeQueries: Config.Edition is Edition(9): want Enterprise or Community"},
		{unresolved(none), badEdition, nil, "neo4j.UnresolvedEdgeQueries: Config.Edition is Edition(9): want Enterprise or Community"},
		{diff, badEdition, nil, "neo4j.Diff: Config.Edition is Edition(9): want Enterprise or Community"},
		{nodes(none), cypher.Config{}, []neo4j.Option{node(1)}, "neo4j: zero snapshot"},
		{edges(none), cypher.Config{}, []neo4j.Option{edge(1)}, "neo4j: zero snapshot"},
		{nodes(snap), cypher.Config{}, []neo4j.Option{node(-1), node(1)}, ""},
		{edges(snap), cypher.Config{}, []neo4j.Option{edge(-1), edge(1)}, ""},
		{diff, cypher.Config{}, []neo4j.Option{warnings, neo4j.WithWarnings(nil)}, ""},
	} {
		err := tc.call(tc.config, tc.opts...)
		if tc.want == "" {
			require.NoError(t, err)
			continue
		}
		require.EqualError(t, err, tc.want)
		require.NotErrorIs(t, err, neo4j.ErrUnrepresentable)
		var re *diagnostic.ResultError
		require.NotErrorAs(t, err, &re, "a refused setting holds no diagnostics")
	}
	_, nodeErr := neo4j.NodeQueries(t.Context(), cypher.Config{}, none)
	require.ErrorIs(t, nodeErr, neo4j.ErrZeroSnapshot)
	_, edgeErr := neo4j.EdgeQueries(t.Context(), cypher.Config{}, none)
	require.ErrorIs(t, edgeErr, neo4j.ErrZeroSnapshot)
	_, unresolvedErr := neo4j.UnresolvedEdgeQueries(t.Context(), cypher.Config{}, none)
	require.ErrorIs(t, unresolvedErr, neo4j.ErrZeroSnapshot)
}

func TestCalls_ShareTheirArgumentsAcrossGoroutines(t *testing.T) {
	t.Parallel()
	s := loadFixture(t, "store")
	const day = "2024-01-02T00:00:00Z"
	snap := snapshotOf(t, s, node{"Order", object{
		"placed": day, "number": "o1", "after": []any{object{"_target_placed": day, "_target_number": "o1"}},
	}})
	pending := snapshotOf(t, s, node{"Order", object{
		"placed": day, "number": "o1", "after": []any{object{"_target_placed": day, "_target_number": "o2"}},
	}})
	db := inSync(t, cypher.Config{}, s)
	var (
		wg   sync.WaitGroup
		errs [8]error
	)
	for i := range errs {
		wg.Go(func() {
			_, nodeErr := neo4j.NodeQueries(t.Context(), cypher.Config{}, snap)
			_, edgeErr := neo4j.EdgeQueries(t.Context(), cypher.Config{}, snap)
			_, unresolvedErr := neo4j.UnresolvedEdgeQueries(t.Context(), cypher.Config{}, pending)
			_, countErr := neo4j.CardinalityQuery(cypher.Config{}, s)
			_, diffErr := neo4j.Diff(cypher.Config{}, s, db.constraints, db.indexes)
			errs[i] = errors.Join(nodeErr, edgeErr, unresolvedErr, countErr, diffErr)
		})
	}
	wg.Wait()
	require.NoError(t, errors.Join(errs[:]...))
}

// The panic comes before any other refusal.
func TestQueries_PanicOnANilContext(t *testing.T) {
	t.Parallel()
	var nilCtx context.Context
	assert.PanicsWithValue(t, "neo4j.NodeQueries: nil context", func() {
		_, _ = neo4j.NodeQueries(nilCtx, cypher.Config{}, graph.Snapshot{}, neo4j.WithWarnings(nil))
	})
	assert.PanicsWithValue(t, "neo4j.EdgeQueries: nil context", func() {
		_, _ = neo4j.EdgeQueries(nilCtx, cypher.Config{}, graph.Snapshot{}, neo4j.WithWarnings(nil))
	})
	assert.PanicsWithValue(t, "neo4j.UnresolvedEdgeQueries: nil context", func() {
		_, _ = neo4j.UnresolvedEdgeQueries(nilCtx, cypher.Config{}, graph.Snapshot{}, neo4j.WithWarnings(nil))
	})
}

func TestQueries_ReturnTheContextsError(t *testing.T) {
	t.Parallel()
	const day = "2024-01-02T00:00:00Z"
	snap := snapshotOf(t, loadFixture(t, "store"), node{"Order", object{
		"placed": day, "number": "o1", "after": []any{object{"_target_placed": day, "_target_number": "o1"}},
	}})
	yammmtest.AssertCancelledCallsUnwrap(t, func(ctx context.Context) error {
		_, err := neo4j.NodeQueries(ctx, cypher.Config{}, snap)
		return err
	})
	yammmtest.AssertCancelledCallsUnwrap(t, func(ctx context.Context) error {
		_, err := neo4j.EdgeQueries(ctx, cypher.Config{}, snap)
		return err
	})
}

func TestNodeQueryKind_String(t *testing.T) {
	t.Parallel()
	var got []string
	for _, k := range []neo4j.NodeQueryKind{0, neo4j.NodeMerge, neo4j.CompositionReplace, neo4j.CompositionCreate} {
		got = append(got, k.String())
	}
	assert.Equal(t, []string{"NodeQueryKind(0)", "node-merge", "composition-replace", "composition-create"}, got)
}
