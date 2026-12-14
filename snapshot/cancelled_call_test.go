package snapshot_test

import (
	"bytes"
	"cmp"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/instancetest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/snapshot"
)

// Each snapshot call that takes a context, cancelled at any check it makes,
// returns an error that reads as the context's: a capped revalidation whose
// store is full of Fatal findings, too.
func TestSnapshot_ACancelledCallReadsAsTheContextsError(t *testing.T) {
	t.Parallel()
	s := revalLoadSchema(t)
	data := revalCleanDocument(t, s)
	snap, err := snapshot.Unmarshal(t.Context(), data, s)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.ys"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	failing := func(id string) instance.ValidInstance {
		props := revalThing()
		props["id"] = id
		return instancetest.Valid(t, s, "Thing", props)
	}
	fatal := revalDocumentOf(t, s, []instance.ValidInstance{failing("t1"), failing("t2"), failing("t3")},
		revalEdit{`"count":5`, `"count":99`})
	for name, call := range map[string]func(ctx context.Context) error{
		"Unmarshal past a store its Fatal findings fill": func(ctx context.Context) error {
			_, err := snapshot.Unmarshal(ctx, fatal, s, snapshot.WithRevalidation(diag.Fatal), snapshot.WithIssueLimit(1))
			return err
		},
		"Marshal": func(ctx context.Context) error {
			_, err := snapshot.Marshal(ctx, snap)
			return err
		},
		"Unmarshal": func(ctx context.Context) error {
			_, err := snapshot.Unmarshal(ctx, data, s, snapshot.WithRevalidation(diag.Warning))
			return err
		},
		"Verify": func(ctx context.Context) error {
			return snapshot.Verify(ctx, data, s, snapshot.WithRevalidation(diag.Error))
		},
		"Stat": func(ctx context.Context) error {
			_, err := snapshot.Stat(ctx, data)
			return err
		},
		"ReadHeader": func(ctx context.Context) error {
			_, err := snapshot.ReadHeader(ctx, bytes.NewReader(data))
			return err
		},
		"UpdateMetadata": func(ctx context.Context) error {
			_, err := snapshot.UpdateMetadata(ctx, data, map[string]string{"k": "v"})
			return err
		},
		"ScanDir": func(ctx context.Context) error {
			for entry, err := range snapshot.ScanDir(ctx, dir) {
				if err := cmp.Or(err, entry.Err); err != nil {
					return err
				}
			}
			return nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			yammmtest.AssertCancelledCallsUnwrap(t, call)
		})
	}
}
