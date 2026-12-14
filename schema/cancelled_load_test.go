package schema_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

// Every load entry point, cancelled at any check it makes, returns an error
// that reads as the context's.
func TestLoad_ACancelledLoadReadsAsTheContextsError(t *testing.T) {
	t.Parallel()
	sources := map[string][]byte{
		"main.yammm": []byte("schema \"main\"\nimport \"./a\" as a\ntype T { id String primary --> L (one) a.A }\n"),
		"a.yammm":    []byte("schema \"a\"\ntype A { id String primary }\n"),
	}
	dir := t.TempDir()
	for name, source := range sources {
		if err := os.WriteFile(filepath.Join(dir, name), source, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, load := range map[string]func(ctx context.Context) (schema.Schema, error){
		"Load": func(ctx context.Context) (schema.Schema, error) {
			return schema.Load(ctx, filepath.Join(dir, "main.yammm"))
		},
		"LoadString": func(ctx context.Context) (schema.Schema, error) {
			return schema.LoadString(ctx, string(sources["a.yammm"]), "a.yammm")
		},
		"LoadSourcesWithEntry": func(ctx context.Context) (schema.Schema, error) {
			return schema.LoadSourcesWithEntry(ctx, sources, "main.yammm")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			yammmtest.AssertCancelledCallsUnwrap(t, func(ctx context.Context) error {
				_, err := load(ctx)
				return err
			})
		})
	}
}
