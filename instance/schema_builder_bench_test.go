package instance_test

import (
	"testing"

	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/schema"
)

// BenchmarkSchemaBuilder_CallerCapture times one Property call: the capture of its call site and the map
// write.
func BenchmarkSchemaBuilder_CallerCapture(b *testing.B) {
	s := benchSchema(b)
	builder, err := instance.BuilderFor(s, "Person")
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for b.Loop() {
		builder.Property("name", "Alice")
	}
}

// BenchmarkSchemaBuilder_FullCycle times one record: construction, property calls, an edge and Build.
func BenchmarkSchemaBuilder_FullCycle(b *testing.B) {
	s := benchSchema(b)
	b.ResetTimer()
	for b.Loop() {
		builder, err := instance.BuilderFor(s, "Person")
		if err != nil {
			b.Fatal(err)
		}
		_, err = builder.
			Property("id", "p1").
			Property("name", "Alice").
			Property("nickname", "Al").
			EdgeTo("works_at", "c1").
			Build()
		if err != nil {
			b.Fatal(err)
		}
	}
}

func benchSchema(b *testing.B) schema.Schema {
	b.Helper()
	s, err := schema.LoadString(b.Context(), `schema "bench"

type Company {
	id String primary
}

type Person {
	id String primary
	name String required
	nickname String
	--> WORKS_AT (_:one) Company
}
`, "bench.yammm")
	if err != nil {
		b.Fatalf("benchmark schema build: %s", err)
	}
	return s
}
