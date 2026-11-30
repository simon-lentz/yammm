package analysis

import (
	"testing"

	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
)

// The load is handed each open source under its host path, the key the loader
// reads as a path, and once: two documents that hold one identity — NFC and
// NFD spellings of one name, or one host path open under two URIs — give the
// first opened document's text, and a refused document gives none.
func TestAnalyze_TheFirstOpenedDocumentOfAnIdentityIsItsText(t *testing.T) {
	t.Parallel()

	nfcHost := yammmtest.HostAbs("/work/café.yammm")
	nfdHost := yammmtest.HostAbs("/work/café.yammm")
	id := mustSourceID(t, nfcHost)
	if other := mustSourceID(t, nfdHost); other != id {
		t.Fatalf("the two spellings give two identities %q and %q, so they do not name one source", id, other)
	}
	plain := yammmtest.HostAbs("/work/plain.yammm")
	plainID := mustSourceID(t, plain)
	schemaText := func(name string) []byte { return []byte("schema \"" + name + "\"\n") }

	rows := []struct {
		name string
		open []Document
		want string
	}{
		{"an NFC name opened before its NFD twin", []Document{
			{URI: yammmtest.FileURI("/work/caf%C3%A9.yammm"), ID: id, Key: nfcHost, Text: schemaText("nfc")},
			{URI: yammmtest.FileURI("/work/cafe%CC%81.yammm"), ID: id, Key: nfdHost, Text: schemaText("nfd")},
		}, "nfc"},
		{"an NFD name opened before its NFC twin", []Document{
			{URI: yammmtest.FileURI("/work/cafe%CC%81.yammm"), ID: id, Key: nfdHost, Text: schemaText("nfd")},
			{URI: yammmtest.FileURI("/work/caf%C3%A9.yammm"), ID: id, Key: nfcHost, Text: schemaText("nfc")},
		}, "nfd"},
		{"one host path open under two URIs", []Document{
			{URI: yammmtest.FileURI("/work/plain.yammm"), ID: plainID, Key: plain, Text: schemaText("first")},
			{URI: yammmtest.FileURI("/link/plain.yammm"), ID: plainID, Key: plain, Text: schemaText("second")},
		}, "first"},
		{"a refused document is no source", []Document{
			{URI: yammmtest.FileURI("/work/plain.yammm"), ID: plainID, Key: plain, Text: schemaText("kept")},
			{URI: yammmtest.FileURI("/refused/%FF.yammm"), Text: schemaText("refused")},
		}, "kept"},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			for _, entry := range row.open {
				if entry.ID.IsZero() {
					continue
				}
				snap, err := NewAnalyzer(nil).Analyze(t.Context(), entry, row.open, Load{})
				if err != nil {
					t.Fatalf("Analyze(%s): %v", entry.URI, err)
				}
				if got := snap.Schema.Name(); got != row.want {
					t.Errorf("Analyze(%s) loaded schema %q, want %q", entry.URI, got, row.want)
				}
				if uri, _ := snap.DocumentURI(entry.ID); uri != row.open[0].URI {
					t.Errorf("Analyze(%s) files the source under %s, want the first opened %s", entry.URI, uri, row.open[0].URI)
				}
			}
		})
	}
}

func mustSourceID(t *testing.T, host string) location.SourceID {
	t.Helper()
	id, err := location.SourceIDFromPath(host)
	if err != nil {
		t.Fatal(err)
	}
	return id
}
