package markdown_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/markdown"
)

// typesSource writes n types of ten properties and one relation, each property under doc and each type under
// typeDoc. An empty doc writes no comment.
func typesSource(n int, typeDoc, doc string) string {
	comment := func(indent, doc string) string {
		if doc == "" {
			return ""
		}
		return indent + "/* " + doc + " */\n"
	}
	var b strings.Builder
	b.WriteString("schema \"bench\"\n\n")
	for i := range n {
		fmt.Fprintf(&b, "%stype T%d {\n%s\tid String primary\n", comment("", typeDoc), i, comment("\t", doc))
		for p := 1; p < 10; p++ {
			fmt.Fprintf(&b, "%s\tp%d String\n", comment("\t", doc), p)
		}
		fmt.Fprintf(&b, "\t--> NEXT (one) T%d\n}\n\n", (i+1)%n)
	}
	return b.String()
}

// closureSources returns an entry schema and the schemas it imports, 750 types in all.
func closureSources() map[string][]byte {
	names := []string{"entry", "s1", "s2", "s3", "s4"}
	sources := make(map[string][]byte, len(names))
	for k, name := range names {
		var b strings.Builder
		fmt.Fprintf(&b, "schema \"%s\"\n\n", name)
		if k == 0 {
			for _, other := range names[1:] {
				fmt.Fprintf(&b, "import \"%s.yammm\" as %s\n", other, other)
			}
			b.WriteString("\n")
		}
		for i := range 150 {
			if i%10 == 0 {
				fmt.Fprintf(&b, "type K%dT%d {\n\tid String primary\n", k, i)
			} else {
				fmt.Fprintf(&b, "type K%dT%d extends K%dT%d {\n", k, i, k, i-1)
			}
			for p := range 8 + i%2 {
				fmt.Fprintf(&b, "\tp%d_%d Integer\n", i, p)
			}
			fmt.Fprintf(&b, "\t--> A%d (many) K%dT%d\n", i, k, (i+1)%150)
			fmt.Fprintf(&b, "\t--> B%d (one) K%dT%d\n", i, k, (i+7)%150)
			fmt.Fprintf(&b, "\t! \"p%d_0 is not negative\" p%d_0 == nil || p%d_0 >= 0\n}\n\n", i, i, i)
		}
		sources[name+".yammm"] = []byte(b.String())
	}
	return sources
}

func BenchmarkMarshal(b *testing.B) {
	closure := func(b *testing.B) schema.Schema {
		b.Helper()
		s, err := schema.LoadSourcesWithEntry(b.Context(), closureSources(), "entry.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("."))
		require.NoError(b, err)
		return s
	}
	source := func(src string) func(b *testing.B) schema.Schema {
		return func(b *testing.B) schema.Schema {
			b.Helper()
			s, err := schema.LoadString(b.Context(), src, "bench.yammm")
			require.NoError(b, err)
			return s
		}
	}
	cell := func(lines int) string {
		return "schema \"bench\"\n\ntype T {\n\tid String primary\n\t/* " + strings.Repeat("a line of `the` text\n", lines) + "end */\n\tp String\n}\n"
	}
	for _, bm := range []struct {
		name string
		load func(b *testing.B) schema.Schema
		opts []markdown.Option
	}{
		{"a closure of 750 types", closure, nil},
		{"100 types of ten properties", source(typesSource(100, "", "")), nil},
		{"800 types of ten properties", source(typesSource(800, "", "")), nil},
		{"800 types of ten properties without class members", source(typesSource(800, "", "")), []markdown.Option{markdown.WithClassMembers(false)}},
		{"800 types of ten documented properties", source(typesSource(800, "What the type holds.", "What the property holds, in one line.")), nil},
		{"one cell of 1000 lines", source(cell(1000)), nil},
		{"one cell of 16000 lines", source(cell(16000)), nil},
	} {
		b.Run(bm.name, func(b *testing.B) {
			s := bm.load(b)
			b.ReportAllocs()
			for b.Loop() {
				_, err := markdown.Marshal(s, bm.opts...)
				require.NoError(b, err)
			}
		})
	}
}
