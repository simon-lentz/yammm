package schema_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/simon-lentz/yammm/schema"
)

// benchCorpusDir holds the fixtures. They live beside the benchmarks, so the figures depend on no other
// package's testdata.
const benchCorpusDir = "testdata/bench"

// minBenchCorpus makes an emptied or renamed directory fail instead of benchmarking nothing.
const minBenchCorpus = 5

type benchInput struct {
	name string
	src  string
}

// benchCorpus loads each fixture once and fails if any reports a diagnostic, or the number would describe
// error handling instead of loading.
func benchCorpus(b *testing.B) []benchInput {
	b.Helper()

	entries, err := os.ReadDir(benchCorpusDir)
	if err != nil {
		b.Fatalf("read %s: %v", benchCorpusDir, err)
	}

	var out []benchInput
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".yammm" {
			continue
		}
		src, err := os.ReadFile(filepath.Join(benchCorpusDir, e.Name()))
		if err != nil {
			b.Fatalf("read %s: %v", e.Name(), err)
		}
		out = append(out, benchInput{name: e.Name(), src: string(src)})
	}

	if len(out) < minBenchCorpus {
		b.Fatalf("corpus of %d fixtures under %s is smaller than the floor of %d",
			len(out), benchCorpusDir, minBenchCorpus)
	}

	ctx := b.Context()
	for _, in := range out {
		if _, err := schema.LoadString(ctx, in.src, in.name); err != nil {
			b.Fatalf("fixture %s does not load cleanly: %v", in.name, err)
		}
	}
	return out
}

// benchLargest names the fixture it picks, so the recorded figure says which file it describes.
func benchLargest(b *testing.B, ins []benchInput) benchInput {
	b.Helper()
	best := ins[0]
	for _, in := range ins[1:] {
		if len(in.src) > len(best.src) {
			best = in
		}
	}
	b.Logf("largest fixture: %s (%d bytes)", best.name, len(best.src))
	return best
}

// Batch loading is what a pipeline consumer does.
func BenchmarkLoadStringCorpus(b *testing.B) {
	ins := benchCorpus(b)
	ctx := b.Context()
	b.ReportAllocs()
	for b.Loop() {
		for _, in := range ins {
			_, _ = schema.LoadString(ctx, in.src, in.name)
		}
	}
}

// An editor saving a schema loads one file.
func BenchmarkLoadStringLargest(b *testing.B) {
	in := benchLargest(b, benchCorpus(b))
	ctx := b.Context()
	b.ReportAllocs()
	for b.Loop() {
		_, _ = schema.LoadString(ctx, in.src, in.name)
	}
}
