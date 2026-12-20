package instance_test

import (
	"testing"

	"github.com/simon-lentz/yammm/instance"
)

// BenchmarkSchemaBuilder_Property times the capture of one call site and one map write.
func BenchmarkSchemaBuilder_Property(b *testing.B) {
	builder := builderFor(b, loadSchema(b, "people"), "Person")
	for b.Loop() {
		builder.Property("name", "Alice")
	}
}

func BenchmarkSchemaBuilder_Build(b *testing.B) {
	s := loadSchema(b, "people")
	for b.Loop() {
		builder, err := instance.BuilderFor(s, "Person")
		if err != nil {
			b.Fatal(err)
		}
		if _, err := builder.Property("id", "p").Property("name", "Alice").EdgeTo("backup", "c").Build(); err != nil {
			b.Fatal(err)
		}
	}
}
