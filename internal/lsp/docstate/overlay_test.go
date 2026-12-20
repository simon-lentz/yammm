package docstate_test

import (
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/lsp/docstate"
)

const uri = "file:///a.yammm"

func TestOverlay_AnOpenDocumentIsReadByItsURI(t *testing.T) {
	t.Parallel()
	var d docstate.Overlay
	assert.Nil(t, d.GetSnapshot(uri))

	d.OpenDocument(uri, 3, "a\r\nb")
	assert.Equal(t, &docstate.Snapshot{URI: uri, Version: 3, Text: "a\nb"}, d.GetSnapshot(uri))
	assert.Equal(t, map[string]int{uri: 3}, d.Versions())
	assert.Equal(t, []string{uri}, d.AllOpenURIs())

	d.OpenDocument(uri, 1, "again")
	assert.Equal(t, &docstate.Snapshot{URI: uri, Version: 1, Text: "again"}, d.GetSnapshot(uri))

	d.RemoveDocument(uri)
	assert.Nil(t, d.GetSnapshot(uri))
	assert.Empty(t, d.Versions())
	assert.Empty(t, d.AllOpenURIs())
}

func TestOverlay_ChangeDocument(t *testing.T) {
	t.Parallel()
	const before, after = "before", "after\n"
	for _, tt := range []struct {
		name          string
		open, version int
		want          docstate.Snapshot
	}{
		{"a later version", 2, 3, docstate.Snapshot{URI: uri, Version: 3, Text: after}},
		{"the same version", 2, 2, docstate.Snapshot{URI: uri, Version: 2, Text: before}},
		{"an earlier version", 2, 1, docstate.Snapshot{URI: uri, Version: 2, Text: before}},
		{"an unknown version", 2, 0, docstate.Snapshot{URI: uri, Version: 0, Text: after}},
		{"a version after an unknown one", 0, 1, docstate.Snapshot{URI: uri, Version: 1, Text: after}},
		{"a negative version after an unknown one", 0, -1, docstate.Snapshot{URI: uri, Version: -1, Text: after}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var d docstate.Overlay
			d.OpenDocument(uri, tt.open, before)
			held := d.GetSnapshot(uri)
			d.ChangeDocument(uri, tt.version, "after\r\n", slog.New(slog.DiscardHandler))
			assert.Equal(t, &tt.want, d.GetSnapshot(uri))
			assert.Equal(t, before, held.Text, "a snapshot taken before the change")
		})
	}
}

func TestOverlay_AChangeOpensNoDocument(t *testing.T) {
	t.Parallel()
	var d docstate.Overlay
	d.ChangeDocument(uri, 1, "a", slog.New(slog.DiscardHandler))
	assert.Nil(t, d.GetSnapshot(uri))
}

// Twenty reads make a pass by the map's own order unlikely.
func TestOverlay_InOpenOrder(t *testing.T) {
	t.Parallel()
	var d docstate.Overlay
	for _, name := range []string{"z", "a", "m", "b"} {
		d.OpenDocument("file:///"+name+".yammm", 1, name)
	}
	d.ChangeDocument("file:///z.yammm", 2, "z2", slog.New(slog.DiscardHandler))
	d.OpenDocument("file:///a.yammm", 1, "a2")

	want := []docstate.Opened{
		{URI: "file:///z.yammm", Text: "z2"},
		{URI: "file:///m.yammm", Text: "m"},
		{URI: "file:///b.yammm", Text: "b"},
		{URI: "file:///a.yammm", Text: "a2"},
	}
	for range 20 {
		assert.Equal(t, want, d.InOpenOrder())
	}
}
