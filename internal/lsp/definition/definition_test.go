package definition_test

import (
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/lsp/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/definition"
	"github.com/simon-lentz/yammm/internal/lsp/docstate"
	"github.com/simon-lentz/yammm/internal/lsp/protocol"
	"github.com/simon-lentz/yammm/internal/lsp/testutil"
)

// definitionAt asks for the definition at the ¦ of cursor, a part of doc's text with that mark in it. The text
// before it on its line must be ASCII.
func definitionAt(t *testing.T, snapshot *analysis.Snapshot, doc *docstate.Snapshot, cursor string) *protocol.Location {
	t.Helper()
	before, after, marked := strings.Cut(cursor, "¦")
	require.True(t, marked, cursor)
	start := strings.Index(doc.Text, before+after)
	require.GreaterOrEqual(t, start, 0, cursor)
	head := doc.Text[:start+len(before)]
	return definition.AtPosition(snapshot, doc, strings.Count(head, "\n"), len(head)-strings.LastIndexByte(head, '\n')-1, slog.New(slog.DiscardHandler))
}

// written returns the last element of a location's URI and its range.
func written(loc *protocol.Location) string {
	if loc == nil {
		return ""
	}
	r := loc.Range
	return fmt.Sprintf("%s %d:%d-%d:%d", loc.URI[strings.LastIndexByte(loc.URI, '/')+1:], r.Start.Line, r.Start.Character, r.End.Line, r.End.Character)
}

// parts.yammm holds a rune of two UTF-16 units before each name the fixture reaches in it.
func TestAtPosition(t *testing.T) {
	t.Parallel()
	snapshot, doc := testutil.AnalyzeFile(t, filepath.Join("testdata", "main.yammm"))
	require.False(t, snapshot.Schema.IsZero())
	const wheel = "parts.yammm 6:14-6:19"
	for cursor, want := range map[string]string{
		// A declaration is its own definition.
		"schema \"m¦ain\"": "main.yammm 0:7-0:13",
		"type La¦bel":      "main.yammm 4:5-4:10",
		"type Ax¦le":       "main.yammm 6:5-6:9",
		"\tla¦bel Label":   "main.yammm 7:1-7:6",
		"PA¦IR":            "main.yammm 9:5-9:9",
		"si¦nce":           "main.yammm 10:2-10:7",
		"\"na¦med\"":       "main.yammm 13:3-13:10",
		// A reference goes to the declaration it names.
		"label La¦bel":          "main.yammm 4:5-4:10",
		"List<La¦bel":           "main.yammm 4:5-4:10",
		"PAIR Ax¦le":            "main.yammm 6:5-6:9",
		"(many) parts.Wh¦eel":   wheel,
		"(many) pa¦rts.Wheel":   wheel,
		"extends parts.Wh¦eel,": wheel,
		", parts.Wh¦eel {":      wheel,
		// An import alias goes to the imported schema.
		"as pa¦rts":            "parts.yammm 0:24-0:38",
		"import \"./pa¦rts":    "parts.yammm 0:24-0:38",
		"schema \"main\"\n¦\n": "",
		"sch¦ema":              "",
	} {
		assert.Equal(t, want, written(definitionAt(t, snapshot, doc, cursor)), cursor)
	}
}

func TestAtPosition_OfWhatDoesNotResolve(t *testing.T) {
	t.Parallel()
	snapshot, doc := testutil.AnalyzeText(t, "schema \"main\"\nimport \"./gone\" as gone\ntype A extends gone.B {\n\tid Missing primary\n}\n")
	for _, cursor := range []string{"as go¦ne", "gone.¦B", "Mis¦sing"} {
		assert.Nil(t, definitionAt(t, snapshot, doc, cursor), cursor)
	}
	assert.NotNil(t, definitionAt(t, snapshot, doc, "type ¦A"))
	assert.Nil(t, definition.AtPosition(snapshot, doc, 99, 0, slog.New(slog.DiscardHandler)), "a line past the end")
}

// A location in an open document carries the URI the client sent for it.
func TestAtPosition_AnOpenImportIsNamedByItsDocument(t *testing.T) {
	t.Parallel()
	path := filepath.Join("testdata", "main.yammm")
	_, doc := testutil.AnalyzeFile(t, path)
	main := testutil.DocumentAt(path, []byte(doc.Text))
	parts := testutil.DocumentAt(filepath.Join("testdata", "parts.yammm"), []byte("schema \"parts\" type Wheel { id String primary }"))
	parts.URI = "file:///client/parts.yammm"
	snapshot, err := analysis.NewAnalyzer(slog.New(slog.DiscardHandler)).
		Analyze(t.Context(), main, []analysis.Document{main, parts}, analysis.Load{ModuleRoot: filepath.Dir(main.Key)})
	require.NoError(t, err)
	for cursor, characters := range map[string][2]uint32{"(many) parts.Wh¦eel": {20, 25}, "as pa¦rts": {0, 14}} {
		assert.Equal(t, &protocol.Location{URI: parts.URI, Range: protocol.Range{
			Start: protocol.Position{Character: characters[0]},
			End:   protocol.Position{Character: characters[1]},
		}}, definitionAt(t, snapshot, doc, cursor), cursor)
	}
}

func TestAtPosition_ADocumentNoLoadReadHasNoDefinition(t *testing.T) {
	t.Parallel()
	refused := analysis.Document{URI: "file:///%FF.yammm"}
	snapshot, err := analysis.NewAnalyzer(slog.New(slog.DiscardHandler)).SnapshotForResult(refused, nil, diagnostic.Result{})
	require.NoError(t, err)
	assert.Nil(t, definition.AtPosition(snapshot, &docstate.Snapshot{URI: refused.URI}, 0, 0, slog.New(slog.DiscardHandler)))
}
