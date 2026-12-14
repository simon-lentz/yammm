package graph_test

import (
	"strconv"
	"testing"

	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/instancetest"
	"github.com/simon-lentz/yammm/schema"
)

// Read the figure against another tree shape's. Every instance has a new key, so the graph grows across b.N.
func BenchmarkAdd_WithComposedChildren(b *testing.B) {
	s := benchFixture(b)
	ctx := b.Context()

	kids := make([]any, 8)
	for i := range kids {
		kids[i] = map[string]any{"id": string(rune('a' + i)), "name": "child"}
	}

	insts := make([]instance.ValidInstance, b.N)
	for i := range insts {
		insts[i] = instancetest.Valid(b, s, "Parent", map[string]any{"id": strconv.Itoa(i), "name": "parent", "children": kids})
	}

	g := graph.New(s)
	b.ResetTimer()
	b.ReportAllocs()
	for i := range b.N {
		if err := g.Add(ctx, insts[i]); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkAdd_PlainInstance(b *testing.B) {
	s := benchFixture(b)
	ctx := b.Context()

	insts := make([]instance.ValidInstance, b.N)
	for i := range insts {
		insts[i] = instancetest.Valid(b, s, "Parent", map[string]any{"id": strconv.Itoa(i), "name": "parent"})
	}

	g := graph.New(s)
	b.ResetTimer()
	b.ReportAllocs()
	for i := range b.N {
		if err := g.Add(ctx, insts[i]); err != nil {
			b.Fatal(err)
		}
	}
}

func benchFixture(b *testing.B) schema.Schema {
	b.Helper()
	s, err := schema.LoadString(b.Context(), `schema "composition"

part type Child {
	id String primary
	name String required
}

type Parent {
	id String primary
	name String required
	*-> CHILDREN (many) Child
}
`, "bench_composition.yammm")
	if err != nil {
		b.Fatalf("build bench schema: %s", err)
	}
	return s
}
