package snapshot_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/simon-lentz/yammm/internal/yammmtest"

	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/internal/instancetest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
)

// It must never panic, and on success its output must parse as a valid .ys header.
func FuzzUpdateMetadata(f *testing.F) {
	shapes := []struct {
		name string
		opts []snapshot.Option
	}{
		{"compact-empty", nil},
		{"compact-populated", []snapshot.Option{snapshot.WithMetadata(map[string]string{"k": "v"})}},
		{"indent2sp-empty", []snapshot.Option{snapshot.WithIndent("  ")}},
		{"indent2sp-populated", []snapshot.Option{
			snapshot.WithIndent("  "),
			snapshot.WithMetadata(map[string]string{"k": "v", "phase": "link"}),
		}},
	}
	for _, sh := range shapes {
		data := buildFuzzSeed(f, sh.opts...)
		f.Add(data, "phase", "link")
	}

	f.Fuzz(func(t *testing.T, data []byte, metaKey, metaVal string) {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("UpdateMetadata panicked on fuzz input (len=%d): %v", len(data), r)
			}
		}()

		newMeta := map[string]string{metaKey: metaVal}
		out, err := snapshot.UpdateMetadata(context.Background(), data, yammmtest.ReplaceMetadata(newMeta))
		if err != nil {
			return
		}
		header, readErr := snapshot.ReadHeader(context.Background(), bytes.NewReader(out))
		if readErr != nil {
			t.Errorf("UpdateMetadata returned OK but output does not parse: %v", readErr)
			return
		}
		if header == nil {
			t.Error("UpdateMetadata returned OK but output header is nil")
		}
	})
}

func buildFuzzSeed(tb testing.TB, opts ...snapshot.Option) []byte {
	tb.Helper()
	s, err := schema.LoadString(tb.Context(), `schema "test"

type Person {
	id String primary
	name String required
}
`, "test.yammm")
	if err != nil {
		tb.Fatalf("fuzz seed schema: %v", err)
	}
	inst := instancetest.Valid(tb, s, "Person", map[string]any{"id": "p1", "name": "Alice"})
	g := graph.New(s)
	if err := g.Add(context.Background(), inst); err != nil {
		tb.Fatalf("fuzz seed add: %v", err)
	}
	snap := g.Snapshot()
	data, readErr := snapshot.Marshal(context.Background(), snap, opts...)
	if readErr != nil {
		tb.Fatalf("fuzz seed marshal: %v", readErr)
	}
	return data
}
