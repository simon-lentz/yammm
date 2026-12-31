package workspace_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/lsp/lsputil"
	"github.com/simon-lentz/yammm/internal/lsp/protocol"
	"github.com/simon-lentz/yammm/internal/lsp/symbols"
	"github.com/simon-lentz/yammm/internal/lsp/workspace"
)

// openDocument opens testdata/document.md, whose second and third blocks have no schema line, and returns its
// URI and lines.
func openDocument(t *testing.T, s *session) (string, []string) {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("testdata", "document.md"))
	require.NoError(t, err)
	text, err := os.ReadFile(path)
	require.NoError(t, err)
	uri := lsputil.PathToURI(path)
	s.OpenMarkdownDocument(uri, 4, string(text))
	require.Empty(t, s.DiagnosticsFor(uri))
	return uri, strings.Split(string(text), "\n")
}

func at(line, char int) protocol.Range {
	p := protocol.Position{Line: lsputil.ToUInteger(line), Character: lsputil.ToUInteger(char)}
	return protocol.Range{Start: p, End: p}
}

// The rest of a line in a block's unit is the rest of the document's line, at every position.
func TestResolveUnit_InAMarkdownDocument(t *testing.T) {
	t.Parallel()
	// Only a request analyses the changed text.
	s := newSession(t, workspace.Config{DebounceDelay: time.Hour})
	uri, lines := openDocument(t, s)
	// The first column of a block's text, by line.
	columns := map[int]int{5: 0, 6: 0, 7: 0, 8: 0, 9: 0, 13: 2, 14: 2, 15: 2, 21: 3, 22: 3, 23: 3}
	for line, text := range lines {
		column, inBlock := columns[line]
		for char := range len(text) + 1 {
			unit := s.ResolveUnit(t.Context(), uri, line, char)
			if !inBlock || char < column {
				assert.Nil(t, unit, "%d:%d", line, char)
				continue
			}
			require.NotNil(t, unit, "%d:%d", line, char)
			local := strings.Split(unit.Doc.Text, "\n")[unit.LocalLine]
			assert.Equal(t, text[char:], local[unit.LocalChar:], "%d:%d", line, char)
			assert.Equal(t, at(line, char), unit.Remap.RemapRange(at(unit.LocalLine, unit.LocalChar)), "%d:%d", line, char)
			assert.Equal(t, uri, unit.Remap.DocumentURI())
			assert.Equal(t, uri, unit.Doc.URI)
			assert.Equal(t, 4, unit.Doc.Version)
		}
	}

	// The line the server adds before a block that has no schema is the block's start.
	part := s.ResolveUnit(t.Context(), uri, 13, 2)
	assert.Equal(t, "schema \"snippet\"\ntype Part {\n\tid String primary\n}", part.Doc.Text)
	assert.Equal(t, at(13, 2), part.Remap.RemapRange(at(0, 7)))
	assert.Equal(t, at(14, 3), part.Remap.RemapRange(at(2, 1)))

	s.ChangeDocument(uri, 5, strings.Join(lines, "\n"))
	s.Shutdown()
	assert.Nil(t, s.ResolveUnit(t.Context(), uri, 13, 2), "a request after the shutdown")
}

func TestResolveUnit_InASchema(t *testing.T) {
	t.Parallel()
	s := newSession(t, workspace.Config{})
	uri := s.open(t, filepath.Join(project(t), "lib.yammm"))
	snapshot, doc := s.Current(t.Context(), uri)
	want := workspace.Unit{Snapshot: snapshot, Doc: doc, LocalLine: 2, LocalChar: 5}
	assert.Equal(t, &want, s.ResolveUnit(t.Context(), uri, 2, 5))
	want.LocalLine, want.LocalChar = 0, 0
	assert.Equal(t, []workspace.Unit{want}, s.ResolveAllUnits(t.Context(), uri))

	s.CloseDocument(uri)
	assert.Nil(t, s.ResolveUnit(t.Context(), uri, 2, 5), "a closed document")
	assert.Nil(t, s.ResolveAllUnits(t.Context(), uri), "a closed document")
}

// A symbol's ranges select its text in the document. The schema line the server adds has no symbol, and gives
// its place to the type it holds.
func TestRemapDocumentSymbolRanges(t *testing.T) {
	t.Parallel()
	s := newSession(t, workspace.Config{})
	uri, lines := openDocument(t, s)
	selected := func(r protocol.Range) string {
		part := append([]string(nil), lines[r.Start.Line:r.End.Line+1]...)
		part[len(part)-1] = part[len(part)-1][:r.End.Character]
		part[0] = part[0][r.Start.Character:]
		return strings.Join(part, "\n")
	}
	var names, texts []string
	var walk func(depth string, syms []protocol.DocumentSymbol)
	walk = func(depth string, syms []protocol.DocumentSymbol) {
		for _, sym := range syms {
			names = append(names, depth+selected(sym.SelectionRange))
			texts = append(texts, selected(sym.Range))
			walk(depth+" ", sym.Children)
		}
	}
	for _, unit := range s.ResolveAllUnits(t.Context(), uri) {
		index := unit.Snapshot.SymbolIndexAt(unit.Snapshot.EntrySourceID)
		walk("", workspace.RemapDocumentSymbolRanges(symbols.BuildDocumentSymbols(index, unit.Snapshot.Sources), unit.Remap))
	}
	assert.Equal(t, []string{"\"cars\"", " Car", "  id", "Part", " id", "Bolt", " id"}, names)
	assert.Equal(t, []string{"type Car {\n\tid String primary\n}", "type Part {\n> \tid String primary\n> }", "type Bolt {\n   \tid String primary\n   }"},
		[]string{texts[1], texts[3], texts[5]})
}
