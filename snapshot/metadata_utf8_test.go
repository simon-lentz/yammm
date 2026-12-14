package snapshot_test

import (
	"bytes"
	"context"
	"maps"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/snapshot"
)

// encoding/json writes an invalid byte as U+FFFD, so metadata holding one would
// read back as other text, and two such keys as one.
func TestMetadata_RefusesTextThatIsNotValidUTF8(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := loadReaderSchema(t)
	g := graph.New(s)
	doc := readerDoc(t, s, map[string]any{"$type": "Company", "id": "c1"})
	for name, c := range map[string]struct {
		meta map[string]string
		want string
	}{
		"a key":                  {map[string]string{"run\xff": "a"}, `metadata key "run\xff" is not valid UTF-8`},
		"a value":                {map[string]string{"run": "a\xff"}, `metadata value of "run" is not valid UTF-8`},
		"two keys of one decode": {map[string]string{"\xff": "a", "\xfe": "b"}, `metadata key "\xfe" is not valid UTF-8`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			data, err := snapshot.Marshal(ctx, g.Snapshot(), snapshot.WithMetadata(c.meta))
			if want := "snapshot.Marshal: WithMetadata: " + c.want; data != nil || err == nil || err.Error() != want {
				t.Errorf("Marshal returned %d bytes and %v, want none and %q", len(data), err, want)
			}
			out, res := diagtest.Issues(t, func() ([]byte, error) {
				return snapshot.UpdateMetadata(ctx, []byte(doc), c.meta)
			})
			if out != nil || res.Len() != 1 || !res.HasCode(diag.E_SNAPSHOT_MALFORMED) || !strings.Contains(res.String(), c.want) {
				t.Errorf("UpdateMetadata returned %d bytes and %s, want none and one E_SNAPSHOT_MALFORMED naming %s", len(out), res, c.want)
			}
		})
	}
}

// Valid text, U+FFFD and characters past ASCII among it, is written and read
// back as it was given, by Marshal and by UpdateMetadata.
func TestMetadata_ValidTextReadsBackAsWritten(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := loadReaderSchema(t)
	meta := map[string]string{"run": "a�b", "étape": "日本", "": "empty key"}
	data, err := snapshot.Marshal(ctx, graph.New(s).Snapshot(), snapshot.WithMetadata(meta))
	if err != nil {
		t.Fatalf("Marshal: %s", err)
	}
	updated, err := snapshot.UpdateMetadata(ctx, []byte(readerDoc(t, s, map[string]any{"$type": "Company", "id": "c1"})), meta)
	if err != nil {
		t.Fatalf("UpdateMetadata: %s", err)
	}
	for surface, doc := range map[string][]byte{"Marshal": data, "UpdateMetadata": updated} {
		if _, err := snapshot.Unmarshal(ctx, doc, s); err != nil {
			t.Errorf("%s: Load refuses the document: %s", surface, err)
		}
		info, err := snapshot.ReadHeader(ctx, bytes.NewReader(doc))
		if err != nil {
			t.Fatalf("%s: ReadHeader: %s", surface, err)
		}
		if !maps.Equal(info.Metadata, meta) {
			t.Errorf("%s: metadata reads back %q, want %q", surface, info.Metadata, meta)
		}
	}
}
