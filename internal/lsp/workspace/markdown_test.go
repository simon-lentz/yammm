package workspace_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/lsp/lsputil"
	"github.com/simon-lentz/yammm/internal/lsp/markdown"
	"github.com/simon-lentz/yammm/internal/lsp/workspace"
	"github.com/simon-lentz/yammm/location"
)

// brokenBlock is a document with one error, the unknown type on line 4.
const brokenBlock = "# Broken\n\n```yammm\ntype A {\n\tid Missing primary\n}\n```\n"

// shown returns the diagnostics last published for uri, each with its range and its related locations.
func (s *session) shown(uri string) []string {
	var out []string
	for _, d := range s.DiagnosticsFor(uri) {
		r := d.Range
		text := fmt.Appendf(nil, "%d:%d-%d:%d %s: %s", r.Start.Line, r.Start.Character, r.End.Line, r.End.Character, d.Code, d.Message)
		for _, rel := range d.RelatedInformation {
			at := rel.Location.Range.Start
			text = fmt.Appendf(text, " [%s:%d:%d %s]", strings.TrimPrefix(rel.Location.URI, uri), at.Line, at.Character, rel.Message)
		}
		out = append(out, string(text))
	}
	return out
}

func TestOpenMarkdownDocument(t *testing.T) {
	t.Parallel()
	for text, want := range map[string][]string{
		"# Prose\n": nil,
		"```yammm\nschema \"a\"\n\ntype A {\n\tid String primary\n}\n```\n": nil,
		"```yammm\ntype A {\n\tid String primary\n}\n```\n":                 nil,
		brokenBlock: {
			"4:4-4:11 E_UNKNOWN_TYPE: unknown type \"Missing\" in datatype reference; a property type must be a built-in or a declared datatype",
		},
		// Each block is a schema of its own.
		"> ```yammm\n> schema \"a\"\n> type A {\n> \tid Missing primary\n> }\n> ```\n\n```yammm\ntype A {\n\tid Gone primary\n}\n```\n": {
			"3:6-3:13 E_UNKNOWN_TYPE: unknown type \"Missing\" in datatype reference; a property type must be a built-in or a declared datatype",
			"9:4-9:8 E_UNKNOWN_TYPE: unknown type \"Gone\" in datatype reference; a property type must be a built-in or a declared datatype",
		},
		// A block names no file, so it has no directory to import from.
		"```yammm\nschema \"a\"\nimport \"./b\" as b\n```\n": {
			"2:0-2:17 E_IMPORT_NOT_ALLOWED: import declarations are not allowed in this context",
		},
		// A related location stands at the document's line too.
		"prose\n\n```yammm\ntype Money = Float\n\ntype Money {\n\tid String primary\n}\n```\n": {
			"5:0-7:1 E_DUPLICATE_TYPE: type \"Money\" is defined multiple times; the name is first defined as a datatype [:3:0 first defined here]",
		},
		"prose\n\n```yammm\nschema \"a\"\ntype Money = Float\ntype Money = Integer\n```\n": {
			"5:0-5:20 E_DUPLICATE_TYPE: datatype \"Money\" is defined multiple times [:4:0 first defined here]",
		},
	} {
		s := newSession(t, workspace.Config{})
		const uri = "file:///docs/doc.md"
		s.OpenMarkdownDocument(uri, 1, text)
		assert.Equal(t, want, s.shown(uri), text)
	}
}

// The name leaves no room for a longer one beside it, so a block written as a file would fail.
func TestOpenMarkdownDocument_ABlockIsNoFile(t *testing.T) {
	t.Parallel()
	s := newSession(t, workspace.Config{})
	uri := lsputil.PathToURI(filepath.Join(t.TempDir(), strings.Repeat("d", 250)+".md"))
	s.OpenMarkdownDocument(uri, 1, brokenBlock+brokenBlock)
	assert.Len(t, s.DiagnosticsFor(uri), 2)
	units := s.ResolveAllUnits(t.Context(), uri)
	require.Len(t, units, 2)
	for i, unit := range units {
		id, _ := markdown.VirtualSourceID(i)
		assert.Equal(t, id, unit.Snapshot.EntrySourceID)
	}
}

// The path runs through a regular file. The refusal stands alone, whatever the blocks hold.
func TestOpenMarkdownDocument_ARefusedPathShowsItsRefusal(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "docs")
		path := filepath.Join(dir, "doc.md")
		uri := lsputil.PathToURI(path)
		s := newSession(t, workspace.Config{})
		s.OpenMarkdownDocument(uri, 1, brokenBlock)
		require.Len(t, s.DiagnosticsFor(uri), 1)
		require.Len(t, s.ResolveAllUnits(t.Context(), uri), 1)

		writeFile(t, dir, "")
		_, _, want := location.ResolveSourcePath(path)
		require.Error(t, want)
		s.ChangeDocument(uri, 2, brokenBlock)
		settle()
		assert.Equal(t, []string{want.Error()}, s.messages(uri))
		assert.Empty(t, s.ResolveAllUnits(t.Context(), uri))

		require.NoError(t, os.Remove(dir))
		s.ChangeDocument(uri, 3, brokenBlock+"\n")
		settle()
		assert.Len(t, s.ResolveAllUnits(t.Context(), uri), 1)
	})
}

func TestChangeDocument_InAMarkdownDocument(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s := newSession(t, workspace.Config{})
		const uri = "file:///docs/doc.md"
		s.OpenMarkdownDocument(uri, 3, "# Prose\r\n")
		require.Empty(t, s.DiagnosticsFor(uri))
		for _, stale := range []int{2, 3} {
			s.ChangeDocument(uri, stale, brokenBlock)
			settle()
			assert.Empty(t, s.DiagnosticsFor(uri), "a stale change")
		}
		s.ChangeDocument(uri, 4, strings.ReplaceAll(brokenBlock, "\n", "\r\n"))
		settle()
		assert.Len(t, s.DiagnosticsFor(uri), 1)
		assert.NotContains(t, s.ResolveAllUnits(t.Context(), uri)[0].Doc.Text, "\r")
		s.ChangeDocument(uri, 0, "# From a client that counts no versions\n")
		settle()
		assert.Empty(t, s.DiagnosticsFor(uri))

		s.OpenMarkdownDocument(uri, 1, brokenBlock)
		require.Len(t, s.DiagnosticsFor(uri), 1)
		s.ChangeDocument(uri, 2, brokenBlock+brokenBlock)
		s.CloseDocument(uri)
		settle()
		assert.NotNil(t, s.DiagnosticsFor(uri))
		assert.Empty(t, s.DiagnosticsFor(uri), "a closed document")
		assert.Nil(t, s.ResolveUnit(t.Context(), uri, 4, 0), "a closed document")
	})
}

// The change also schedules a debounced analysis; the bubble's clock keeps it from starting while the open
// analyses, however long that takes.
func TestOpenMarkdownDocument_AChangeWhileTheAnalysisRuns(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		const uri = "file:///docs/doc.md"
		s := newSession(t, workspace.Config{})
		s.once(func() { s.ChangeDocument(uri, 2, "```yammm\nschema \"a\"\n```\n") })
		s.OpenMarkdownDocument(uri, 1, brokenBlock)
		assert.EqualValues(t, 2, s.started.Load())
		assert.Empty(t, s.DiagnosticsFor(uri))
		assert.Len(t, s.Entries(), 1, "the outdated analysis was published")

		s.once(func() { s.CloseDocument(uri) })
		s.OpenMarkdownDocument(uri, 3, brokenBlock)
		assert.EqualValues(t, 3, s.started.Load())
		assert.Empty(t, s.DiagnosticsFor(uri))
	})
}
