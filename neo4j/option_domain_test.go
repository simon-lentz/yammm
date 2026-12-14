package neo4j

import (
	"errors"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/schema/cypher"
)

// A value outside its domain is a plain error, after any option the call does not
// take, and the last value of a repeated option is the one judged.
func TestCalls_RefuseAValueOutsideItsDomain(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	snap := holderSnapshot(t, holderValues{})
	s := loadInline(t, "schema \"p\"\n\ntype T {\n\tid String primary\n}\n")
	nodes := func(c cypher.Config, opts ...Option) error {
		_, err := NodeQueries(ctx, c, snap, opts...)
		return err
	}
	edges := func(c cypher.Config, opts ...Option) error {
		_, err := EdgeQueries(ctx, c, snap, opts...)
		return err
	}
	plan := func(c cypher.Config, opts ...Option) error {
		_, err := Diff(c, s, nil, nil, opts...)
		return err
	}
	// A call that judged its snapshot first would return ErrZeroSnapshot.
	zeroNodes := func(c cypher.Config, opts ...Option) error {
		_, err := NodeQueries(ctx, c, graph.Snapshot{}, opts...)
		return err
	}
	zeroEdges := func(c cypher.Config, opts ...Option) error {
		_, err := EdgeQueries(ctx, c, graph.Snapshot{}, opts...)
		return err
	}
	badEdition := cypher.Config{Edition: 9, TypeConstraints: 9}
	badConstraints := cypher.Config{TypeConstraints: 3}

	for _, row := range []struct {
		name string
		call func(c cypher.Config, opts ...Option) error
		c    cypher.Config
		opts []Option
		want string
	}{
		{"a zero node chunk", nodes, cypher.Config{}, []Option{WithNodeChunkSize(0)}, "neo4j.NodeQueries: WithNodeChunkSize(0): want 1 or more"},
		{"a negative node chunk", nodes, cypher.Config{}, []Option{WithNodeChunkSize(-5)}, "neo4j.NodeQueries: WithNodeChunkSize(-5): want 1 or more"},
		{"a zero edge chunk", edges, cypher.Config{}, []Option{WithEdgeChunkSize(0)}, "neo4j.EdgeQueries: WithEdgeChunkSize(0): want 1 or more"},
		{"the last chunk is judged", nodes, cypher.Config{}, []Option{WithNodeChunkSize(1), WithNodeChunkSize(-1)}, "neo4j.NodeQueries: WithNodeChunkSize(-1): want 1 or more"},
		{"a later valid chunk stands", nodes, cypher.Config{}, []Option{WithNodeChunkSize(-1), WithNodeChunkSize(1)}, ""},
		{"an untaken option comes first", nodes, badEdition, []Option{WithNodeChunkSize(0), WithEdgeChunkSize(0)}, "neo4j.NodeQueries does not take the WithEdgeChunkSize option"},
		{"an untaken option of EdgeQueries", edges, badEdition, []Option{WithNodeChunkSize(1)}, "neo4j.EdgeQueries does not take the WithNodeChunkSize option"},
		{"an untaken option of Diff", plan, badEdition, []Option{WithNodeChunkSize(1)}, "neo4j.Diff does not take the WithNodeChunkSize option"},
		{"a node chunk before the snapshot", zeroNodes, cypher.Config{}, []Option{WithNodeChunkSize(0)}, "neo4j.NodeQueries: WithNodeChunkSize(0): want 1 or more"},
		{"an edge chunk before the snapshot", zeroEdges, cypher.Config{}, []Option{WithEdgeChunkSize(0)}, "neo4j.EdgeQueries: WithEdgeChunkSize(0): want 1 or more"},
		{"NodeQueries and an edition before the snapshot", zeroNodes, badEdition, nil, "neo4j.NodeQueries: Config.Edition is Edition(9): want Enterprise or Community"},
		{"EdgeQueries and an edition before the snapshot", zeroEdges, badEdition, nil, "neo4j.EdgeQueries: Config.Edition is Edition(9): want Enterprise or Community"},
		{"NodeQueries and an edition", nodes, badEdition, nil, "neo4j.NodeQueries: Config.Edition is Edition(9): want Enterprise or Community"},
		{"EdgeQueries and an edition", edges, badEdition, nil, "neo4j.EdgeQueries: Config.Edition is Edition(9): want Enterprise or Community"},
		{"Diff and an edition", plan, badEdition, nil, "neo4j.Diff: Config.Edition is Edition(9): want Enterprise or Community"},
		{"NodeQueries and type constraints", nodes, badConstraints, nil, "neo4j.NodeQueries: Config.TypeConstraints is TypeConstraints(3): want AllProperties, RequiredProperties or NoProperties"},
		{"EdgeQueries and type constraints", edges, badConstraints, nil, "neo4j.EdgeQueries: Config.TypeConstraints is TypeConstraints(3): want AllProperties, RequiredProperties or NoProperties"},
		{"Diff and type constraints", plan, badConstraints, nil, "neo4j.Diff: Config.TypeConstraints is TypeConstraints(3): want AllProperties, RequiredProperties or NoProperties"},
		{"every constant is taken", plan, cypher.Config{Edition: cypher.Community, TypeConstraints: cypher.NoProperties}, nil, ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			err := row.call(row.c, row.opts...)
			if row.want == "" {
				if err != nil {
					t.Fatalf("err = %v; want nil", err)
				}
				return
			}
			if err == nil || err.Error() != row.want {
				t.Fatalf("err = %v; want %q", err, row.want)
			}
			if _, ok := errors.AsType[*diag.ResultError](err); ok {
				t.Errorf("err = %#v; want an error with no diagnostics", err)
			}
		})
	}
}
