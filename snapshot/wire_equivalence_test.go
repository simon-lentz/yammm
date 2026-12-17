package snapshot_test

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/simon-lentz/yammm/internal/yammmtest"

	"github.com/simon-lentz/yammm/snapshot"
)

// created_at is kept from the document, and metadata comes from the call and replaces what the document held.
func TestWireContract_UpdateMetadataMatchesReMarshal(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := testSchema(t)
	snap := buildSnapshot(t, s,
		mustValidInstance(t, s, "Person", []any{"p1"}, map[string]any{"name": "Alice"}))

	t.Run("holds with neither created_at nor metadata", func(t *testing.T) {
		t.Parallel()
		data, readErr := snapshot.Marshal(ctx, snap)
		if err := readErr; err != nil {
			t.Fatalf("marshal: %v", err)
		}

		updated, readErr := snapshot.UpdateMetadata(ctx, data, yammmtest.ReplaceMetadata(nil))
		if err := readErr; err != nil {
			t.Fatalf("UpdateMetadata: %v", err)
		}

		loaded, readErr := snapshot.Unmarshal(ctx, data, s)
		if err := readErr; err != nil {
			t.Fatalf("load: %v", err)
		}
		remarshalled, readErr := snapshot.Marshal(ctx, loaded)
		if err := readErr; err != nil {
			t.Fatalf("re-marshal: %v", err)
		}

		if !bytes.Equal(updated, remarshalled) {
			t.Errorf("UpdateMetadata and Marshal(Load(x)) differ:\n update: %s\n re-marshal: %s",
				updated, remarshalled)
		}
	})

	t.Run("diverges once the document carries created_at", func(t *testing.T) {
		t.Parallel()
		stamped, readErr := snapshot.Marshal(ctx, snap,
			snapshot.WithCreatedAt(time.Date(2026, 4, 17, 12, 0, 0, 0, time.UTC)))
		if err := readErr; err != nil {
			t.Fatalf("marshal: %v", err)
		}

		updated, readErr := snapshot.UpdateMetadata(ctx, stamped, yammmtest.ReplaceMetadata(nil))
		if err := readErr; err != nil {
			t.Fatalf("UpdateMetadata: %v", err)
		}

		loaded, readErr := snapshot.Unmarshal(ctx, stamped, s)
		if err := readErr; err != nil {
			t.Fatalf("load: %v", err)
		}
		remarshalled, readErr := snapshot.Marshal(ctx, loaded)
		if err := readErr; err != nil {
			t.Fatalf("re-marshal: %v", err)
		}

		if bytes.Equal(updated, remarshalled) {
			t.Error("the two agreed on a document carrying created_at — the " +
				"contract's stated condition is stricter than it needs to be")
		}
		if !bytes.Contains(updated, []byte("created_at")) {
			t.Error("UpdateMetadata dropped created_at; it preserves it from the input header")
		}
		if bytes.Contains(remarshalled, []byte("created_at")) {
			t.Error("Marshal reproduced created_at without WithCreatedAt")
		}
	})

	// The document's own metadata is not the condition: UpdateMetadata replaces it with newMeta either way.
	t.Run("holds on a document carrying metadata when newMeta is empty", func(t *testing.T) {
		t.Parallel()
		withMeta, readErr := snapshot.Marshal(ctx, snap,
			snapshot.WithMetadata(map[string]string{"pipeline": "done"}))
		if err := readErr; err != nil {
			t.Fatalf("marshal: %v", err)
		}

		updated, readErr := snapshot.UpdateMetadata(ctx, withMeta, yammmtest.ReplaceMetadata(nil))
		if err := readErr; err != nil {
			t.Fatalf("UpdateMetadata: %v", err)
		}
		if bytes.Contains(updated, []byte("metadata")) {
			t.Error("UpdateMetadata kept the input's metadata; it replaces the map wholesale")
		}

		loaded, readErr := snapshot.Unmarshal(ctx, withMeta, s)
		if err := readErr; err != nil {
			t.Fatalf("load: %v", err)
		}
		remarshalled, readErr := snapshot.Marshal(ctx, loaded)
		if err := readErr; err != nil {
			t.Fatalf("re-marshal: %v", err)
		}

		if !bytes.Equal(updated, remarshalled) {
			t.Errorf("the two differed on a document carrying metadata, where the "+
				"call passed none:\n update: %s\n re-marshal: %s", updated, remarshalled)
		}
	})

	// The subtests above hold the compact shape alone, and a separate mechanism reuses the indent.
	t.Run("holds at every supported indent", func(t *testing.T) {
		t.Parallel()
		for _, indent := range []string{"  ", "\t", "    "} {
			data, readErr := snapshot.Marshal(ctx, snap, snapshot.WithIndent(indent))
			if err := readErr; err != nil {
				t.Fatalf("marshal at indent %q: %v", indent, err)
			}
			updated, readErr := snapshot.UpdateMetadata(ctx, data, yammmtest.ReplaceMetadata(nil))
			if err := readErr; err != nil {
				t.Fatalf("UpdateMetadata at indent %q: %v", indent, err)
			}
			loaded, readErr := snapshot.Unmarshal(ctx, data, s)
			if err := readErr; err != nil {
				t.Fatalf("load at indent %q: %v", indent, err)
			}
			remarshalled, readErr := snapshot.Marshal(ctx, loaded, snapshot.WithIndent(indent))
			if err := readErr; err != nil {
				t.Fatalf("re-marshal at indent %q: %v", indent, err)
			}
			if !bytes.Equal(updated, remarshalled) {
				t.Errorf("indent %q: UpdateMetadata and Marshal(Load(x)) differ:\n update: %s\n re-marshal: %s",
					indent, updated, remarshalled)
			}
		}
	})

	// The call is the condition: a document carrying no metadata diverges too.
	t.Run("diverges once newMeta is non-empty", func(t *testing.T) {
		t.Parallel()
		data, readErr := snapshot.Marshal(ctx, snap)
		if err := readErr; err != nil {
			t.Fatalf("marshal: %v", err)
		}

		updated, readErr := snapshot.UpdateMetadata(ctx, data, yammmtest.ReplaceMetadata(map[string]string{"pipeline": "done"}))
		if err := readErr; err != nil {
			t.Fatalf("UpdateMetadata: %v", err)
		}
		if !bytes.Contains(updated, []byte("metadata")) {
			t.Error("UpdateMetadata did not write newMeta")
		}

		loaded, readErr := snapshot.Unmarshal(ctx, data, s)
		if err := readErr; err != nil {
			t.Fatalf("load: %v", err)
		}
		remarshalled, readErr := snapshot.Marshal(ctx, loaded)
		if err := readErr; err != nil {
			t.Fatalf("re-marshal: %v", err)
		}

		if bytes.Equal(updated, remarshalled) {
			t.Error("the two agreed although the call wrote metadata a re-marshal cannot reproduce")
		}
	})
}
