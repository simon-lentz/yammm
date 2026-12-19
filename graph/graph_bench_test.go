package graph_test

import (
	"maps"
	"strconv"
	"testing"

	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/schematest"
)

// benchAdd times Add of a Person at a new key each time, so the graph grows across b.N.
func benchAdd(b *testing.B, children object) {
	b.Helper()
	s := loadSchema(b, "people")
	insts := make([]instance.ValidInstance, b.N)
	for i := range insts {
		props := object{"id": strconv.Itoa(i), "name": "person"}
		maps.Copy(props, children)
		insts[i] = schematest.Valid(b, s, "Person", props)
	}
	g := graph.New(s)
	b.ReportAllocs()
	b.ResetTimer()
	for _, inst := range insts {
		if err := g.Add(b.Context(), inst); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkAdd_PlainInstance(b *testing.B) { benchAdd(b, nil) }

func BenchmarkAdd_WithComposedChildren(b *testing.B) {
	notes := make([]any, 8)
	for i := range notes {
		notes[i] = object{"id": strconv.Itoa(i), "body": "note"}
	}
	benchAdd(b, object{"notes": notes})
}

func BenchmarkAdd_Concurrent(b *testing.B) {
	s := loadSchema(b, "people")
	insts := make([]instance.ValidInstance, 100)
	for i := range insts {
		insts[i] = schematest.Valid(b, s, "Company", object{"id": strconv.Itoa(i)})
	}
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			g := graph.New(s)
			for _, inst := range insts {
				if err := g.Add(b.Context(), inst); err != nil {
					b.Error(err)
				}
			}
		}
	})
}
