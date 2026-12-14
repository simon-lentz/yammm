package format

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/location"
)

// minBenchCorpus keeps an emptied fixture directory from benchmarking nothing.
const minBenchCorpus = 20

// benchFixture is a slice element, since a map's random order would enter the measured region.
type benchFixture struct {
	name string
	src  string
}

func benchCorpus(b *testing.B) []benchFixture {
	b.Helper()
	paths, err := filepath.Glob(filepath.Join("testdata", "*.yammm"))
	if err != nil {
		b.Fatalf("glob corpus: %v", err)
	}
	if len(paths) < minBenchCorpus {
		b.Fatalf("bench corpus holds %d fixtures, floor is %d", len(paths), minBenchCorpus)
	}
	corpus := make([]benchFixture, 0, len(paths))
	for _, p := range paths {
		src, err := os.ReadFile(p)
		if err != nil {
			b.Fatalf("read %s: %v", p, err)
		}
		if _, err := formatText(string(src)); err != nil {
			b.Fatalf("fixture %s does not format: %v", p, err)
		}
		corpus = append(corpus, benchFixture{name: filepath.Base(p), src: string(src)})
	}
	return corpus
}

// benchSynthetic returns a schema large enough that per-call overhead stops dominating. Each of its n types
// carries invariant expressions.
func benchSynthetic(n int) string {
	var sb strings.Builder
	sb.WriteString("schema \"bench\"\n\n")
	for i := range n {
		fmt.Fprintf(&sb, "type T%03d {\n", i)
		sb.WriteString("\tid String primary\n")
		sb.WriteString("\tname String\n")
		sb.WriteString("\tcount Integer[0, _]\n")
		fmt.Fprintf(&sb, "\t! \"t%03d name\" name -> Len > 0 && name -> Len <= 100\n", i)
		fmt.Fprintf(&sb, "\t! \"t%03d count\" count >= 0 ? { count < 1000 : false }\n", i)
		sb.WriteString("}\n\n")
	}
	return sb.String()
}

func benchWrappedEnums(n int) string {
	var sb strings.Builder
	sb.WriteString("schema \"bench\"\n\n")
	for i := range n {
		fmt.Fprintf(&sb, "type T%05d {\n\tid String primary\n\tstatus Enum[\n", i)
		for v := range 12 {
			fmt.Fprintf(&sb, "\t\t\"a_rather_long_status_value_%02d\",\n", v)
		}
		sb.WriteString("\t] required // the status\n}\n\n")
	}
	return strings.TrimSuffix(sb.String(), "\n")
}

// The time grows with the file, never with its square, and a formatted file costs one parse.
func BenchmarkSourceWrappedEnums(b *testing.B) {
	src := benchWrappedEnums(16_000)
	if out, err := formatText(src); err != nil || out != src {
		b.Fatalf("the benchmark's file is not formatted (err %v)", err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := formatText(src); err != nil {
			b.Fatal(err)
		}
	}
}

// Phase 3 changes every type, so phase 4 reads records built by parsing phase 3's text.
func BenchmarkSourceWrapsLongEnums(b *testing.B) {
	var sb strings.Builder
	sb.WriteString("schema \"bench\"\n\n")
	for i := range 4_000 {
		fmt.Fprintf(&sb, "type T%05d {\n\tid String primary\n\tstatus Enum[", i)
		sep := ""
		for v := range 12 {
			fmt.Fprintf(&sb, "%s\"a_rather_long_status_value_%02d\"", sep, v)
			sep = ", "
		}
		sb.WriteString("] required // the status\n}\n\n")
	}
	src := sb.String()
	if out, err := formatText(src); err != nil || out == src {
		b.Fatalf("phase 3 leaves the benchmark's file unchanged (err %v)", err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := formatText(src); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSourceCorpus(b *testing.B) {
	corpus := benchCorpus(b)
	b.ReportAllocs()
	for b.Loop() {
		for _, f := range corpus {
			if _, err := formatText(f.src); err != nil {
				b.Fatalf("%s: %v", f.name, err)
			}
		}
	}
}

func BenchmarkSourceSynthetic(b *testing.B) {
	src := benchSynthetic(200)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := formatText(src); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkLexOnlyCorpus(b *testing.B) {
	corpus := benchCorpus(b)
	b.ReportAllocs()
	for b.Loop() {
		for _, f := range corpus {
			parse.Lex(f.src)
		}
	}
}

func BenchmarkLexOnlySynthetic(b *testing.B) {
	src := benchSynthetic(200)
	b.ReportAllocs()
	for b.Loop() {
		parse.Lex(src)
	}
}

func BenchmarkParseOnlySynthetic(b *testing.B) {
	src := benchSynthetic(200)
	b.ReportAllocs()
	for b.Loop() {
		parse.Parse([]byte(src), location.SourceID{})
	}
}
