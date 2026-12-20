package format_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/format"
)

// enumTypes returns a schema of n types, each with an Enum past the width, written between open and end with sep
// between its values.
func enumTypes(n int, open, sep, end string) string {
	values := make([]string, 12)
	for i := range values {
		values[i] = fmt.Sprintf("\"a_rather_long_status_value_%02d\"", i)
	}
	types := make([]string, n)
	for i := range types {
		types[i] = fmt.Sprintf("type T%05d {\n\tid String primary\n\tstatus Enum[%s%s%s] required // the status\n}\n", i, open, strings.Join(values, sep), end)
	}
	return fileHead + strings.Join(types, "\n")
}

func benchmarkSource(b *testing.B, src, want string) {
	b.Helper()
	got, err := format.Source([]byte(src))
	require.NoError(b, err)
	require.Equal(b, want, string(got))
	b.ReportAllocs()
	for b.Loop() {
		_, _ = format.Source([]byte(src))
	}
}

// A formatted file costs one parse.
func BenchmarkSource_Formatted(b *testing.B) {
	src := enumTypes(16_000, "\n\t\t", ",\n\t\t", ",\n\t")
	benchmarkSource(b, src, src)
}

// A file whose lists change costs a second parse.
func BenchmarkSource_Wraps(b *testing.B) {
	benchmarkSource(b, enumTypes(4_000, "", ", ", ""), enumTypes(4_000, "\n\t\t", ",\n\t\t", ",\n\t"))
}

func BenchmarkSource_Invariants(b *testing.B) {
	var types strings.Builder
	for i := range 200 {
		fmt.Fprintf(&types, "\ntype T%03d {\n\tid    String primary\n\tname  String\n\tcount Integer[0, _]\n\t! \"name\" name -> Len > 0 && name -> Len <= 100\n\t! \"count\" count >= 0 ? { count < 1000 : false }\n}\n", i)
	}
	src := "schema \"s\"\n" + types.String()
	benchmarkSource(b, src, src)
}
