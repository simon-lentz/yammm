package hover_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/lsp/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/docstate"
	"github.com/simon-lentz/yammm/internal/lsp/hover"
	"github.com/simon-lentz/yammm/internal/lsp/lsputil"
	"github.com/simon-lentz/yammm/internal/lsp/markdown"
	"github.com/simon-lentz/yammm/internal/lsp/protocol"
	"github.com/simon-lentz/yammm/internal/lsp/testutil"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

// hoverAt asks for the hover at the ‸ of cursor, a part of doc's text with that mark in it.
func hoverAt(t *testing.T, snapshot *analysis.Snapshot, doc *docstate.Snapshot, cursor string) *protocol.Hover {
	t.Helper()
	before, after, marked := strings.Cut(cursor, "‸")
	require.True(t, marked, cursor)
	start := strings.Index(doc.Text, before+after)
	require.GreaterOrEqual(t, start, 0, cursor)
	head := doc.Text[:start+len(before)]
	char := len(utf16.Encode([]rune(head[strings.LastIndexByte(head, '\n')+1:])))
	return hover.AtPosition(snapshot, doc, strings.Count(head, "\n"), char)
}

// shown returns a hover's Markdown, and "" for no hover.
func shown(h *protocol.Hover) string {
	if h == nil {
		return ""
	}
	return h.Contents.Value
}

// hoverIn is the Markdown shown at the ‸ of cursor in text, which is analysed as a document of its own.
func hoverIn(t *testing.T, text, cursor string) string {
	t.Helper()
	snapshot, doc := testutil.AnalyzeText(t, text)
	return shown(hoverAt(t, snapshot, doc, cursor))
}

// The golden holds the range and the Markdown at a name of every kind, declared and referred to.
func TestAtPosition(t *testing.T) {
	t.Parallel()
	snapshot, doc := testutil.AnalyzeFile(t, filepath.Join("testdata", "catalog.yammm"))
	require.False(t, snapshot.Schema.IsZero())
	var out strings.Builder
	for _, cursor := range []string{
		"schema \"cata‸log\"", "as pa‸rts", "type La‸bel", "type Gra‸de", "type It‸em", "type Ca‸r", "type Dri‸ver",
		"sk‸u", "la‸bel Label", "gra‸de Grade", "no‸te", "DRI‸VER", "sin‸ce", "OWN‸ERS", "WHE‸ELS", "NE‸XT", "HELP‸ERS", "\"has‸ a label",
		"label Lab‸el", "extends It‸em", "parts.Ass‸et", "parts.Wh‸eel", "(one) Dri‸ver",
	} {
		h := hoverAt(t, snapshot, doc, cursor)
		if !assert.NotNil(t, h, cursor) {
			continue
		}
		assert.Equal(t, protocol.MarkupKindMarkdown, h.Contents.Kind, cursor)
		r := h.Range
		fmt.Fprintf(&out, "=== %s === %d:%d-%d:%d\n%s\n", cursor, r.Start.Line, r.Start.Character, r.End.Line, r.End.Character, h.Contents.Value)
	}
	// Only the exact path of the fixtures is rewritten, so an import that resolves elsewhere fails.
	entry, err := lsputil.URIToPath(snapshot.EntryURI)
	require.NoError(t, err)
	yammmtest.Golden(t, "hovers", []byte(strings.ReplaceAll(out.String(), filepath.ToSlash(filepath.Dir(entry))+"/", "/")))

	assert.Nil(t, hoverAt(t, snapshot, doc, "parts\n‸\n/* A short"), "a blank line")
	assert.Nil(t, hover.AtPosition(snapshot, doc, 999, 0), "a line past the end")
}

// An annotation needs no loaded schema.
func TestAtPosition_AnAnnotationShowsTheEntryAtItsPlacement(t *testing.T) {
	t.Parallel()
	for member, want := range map[string]string{
		"x String @in‸dex":             "**@index**\n\nSingle-property range index on a scalar property.",
		"x String @index‸":             "**@index**\n\nSingle-property range index on a scalar property.",
		"x String ‸@index":             "**@index**\n\nSingle-property range index on a scalar property.",
		"x String @full‸text":          "**@fulltext**\n\nSingle-property fulltext index on a text property (String, Pattern, or Enum).",
		"@@ind‸ex(id)":                 "**@@index**\n\nComposite range index over ordered scalar properties.\n\n*Arguments:* property, …",
		"@@full‸text(id)":              "**@@fulltext**\n\nFulltext index over one or more text properties, scored across fields.\n\n*Arguments:* property, …",
		"x Vector[4] @vec‸tor(cosine)": "**@vector**\n\nApproximate-nearest-neighbour vector index on a Vector property.\n\n*Arguments:* cosine | euclidean",
		// A name the catalogue does not hold at that placement.
		"@@vec‸tor(cosine)": "",
		"@@write‸Once":      "",
		"x String @no‸pe":   "",
		"x String @ in‸dex": "",
		// An @ in a literal or a comment is no annotation.
		"x Pattern[\"a@in‸dex\"]":     "",
		"/* see @vec‸tor */":          "",
		"! \"bad\" id =~ /^@in‸dex$/": "",
	} {
		assert.Equal(t, want, hoverIn(t, "schema \"main\"\ntype A {\n\tid Missing primary\n\t"+strings.ReplaceAll(member, "‸", "")+"\n}\n", member), member)
	}
}

// 😀 is two UTF-16 units and four bytes.
func TestAtPosition_ARangeCountsUTF16Units(t *testing.T) {
	t.Parallel()
	snapshot, doc := testutil.AnalyzeText(t, "schema \"main\"\ntype A { /* 😀 */ id String primary\n/* 😀 */ name String @index\n}\n")
	for cursor, want := range map[string][3]uint32{"i‸d String": {1, 18, 20}, "na‸me": {2, 9, 13}, "@in‸dex": {2, 21, 27}} {
		h := hoverAt(t, snapshot, doc, cursor)
		require.NotNil(t, h, cursor)
		assert.Equal(t, &protocol.Range{
			Start: protocol.Position{Line: want[0], Character: want[1]},
			End:   protocol.Position{Line: want[0], Character: want[2]},
		}, h.Range, cursor)
	}
}

// A message holds any text, so its hover shows each way a code span is fenced.
func TestAtPosition_ANameIsOneCodeSpanOnOneLine(t *testing.T) {
	t.Parallel()
	for message, want := range map[string]string{
		"a`b":        "``a`b``",
		"a``b`c":     "```a``b`c```",
		"`a":         "`` `a ``",
		"a`":         "`` a` ``",
		" a ":        "`  a  `",
		" a":         "` a`",
		"  ":         "`  `",
		"n\\na\\rme": "`n\\na\\rme`",
	} {
		got := hoverIn(t, "schema \"main\"\ntype A {\n\tid String primary\n\t! \""+message+"\" id != \"\"\n}\n", "! \"‸")
		name, _, _ := strings.Cut(strings.TrimPrefix(got, "**invariant** "), "\n")
		assert.Equal(t, want, name, message)
	}
}

// The declaration is shown as one can write it, in a fence its backticks cannot close.
func TestAtPosition_AnInvariantShowsItsDeclaration(t *testing.T) {
	t.Parallel()
	for declaration, want := range map[string]string{
		"! \"m\" id != \"\" // set":       "```yammm\n! \"m\" id != \"\"\n```\n",
		"! \"m\" id != \"a```b\"":         "````yammm\n! \"m\" id != \"a```b\"\n````\n",
		"! \"m\" id != \"`a`b`\"":         "```yammm\n! \"m\" id != \"`a`b`\"\n```\n",
		"! \"m\" id != \"a````b`c\"":      "`````yammm\n! \"m\" id != \"a````b`c\"\n`````\n",
		"! \"say \\\"hi\\\"\" id != \"\"": "```yammm\n! \"say \\\"hi\\\"\" id != \"\"\n```\n",
		"! \"a\\\\b\\nc\" id != \"\"":     "```yammm\n! \"a\\\\b\\nc\" id != \"\"\n```\n",
		"! 'it\\'s' id != \"\"":           "```yammm\n! \"it's\" id != \"\"\n```\n",
	} {
		got := hoverIn(t, "schema \"main\"\ntype A {\n\tid String primary\n\t"+declaration+"\n}\n", "\t! ‸")
		_, fenced, _ := strings.Cut(got, "\n\n")
		assert.Equal(t, want, fenced, declaration)
	}
}

// The module root can be another spelling of the directory that holds the file.
func TestAtPosition_ATypeNamesItsFileUnderTheModuleRoot(t *testing.T) {
	t.Parallel()
	const text = "schema \"main\"\ntype A {\n\tid String primary\n}\n"
	dir := t.TempDir()
	decomposed := filepath.Join(dir, "e\xcc\x81") // an e and its combining accent
	require.NoError(t, os.Mkdir(decomposed, 0o750))
	outside := filepath.Join(dir, "main.yammm")
	for want, at := range map[string]struct{ root, path string }{
		"`./sub/main.yammm`": {dir, filepath.Join(dir, "sub", "main.yammm")},
		"`./..main.yammm`":   {dir, filepath.Join(dir, "..main.yammm")},
		"``./ma`in.yammm``":  {dir, filepath.Join(dir, "ma`in.yammm")},
		"`./main.yammm`":     {decomposed, filepath.Join(decomposed, "main.yammm")},
		"`" + testutil.DocumentAt(outside, nil).ID.String() + "`": {decomposed, outside},
	} {
		doc := testutil.DocumentAt(at.path, []byte(text))
		snapshot, err := analysis.NewAnalyzer(nil).Analyze(t.Context(), doc, []analysis.Document{doc}, analysis.Load{ModuleRoot: at.root})
		require.NoError(t, err)
		assert.Contains(t, shown(hoverAt(t, snapshot, &docstate.Snapshot{Text: text}, "type ‸A")), "- Source: "+want+"\n")
	}
}

// A path the resolver refuses gives its document no identity, and the analysis nothing but the refusal.
func TestAtPosition_ARefusedDocumentHasNoHover(t *testing.T) {
	t.Parallel()
	doc := analysis.Document{URI: "file:///refused.yammm", Text: []byte("schema \"main\"\n")}
	snapshot, err := analysis.NewAnalyzer(nil).SnapshotForResult(doc, []analysis.Document{doc}, diagnostic.NewCollector(diagnostic.NoLimit).Result())
	require.NoError(t, err)
	assert.Empty(t, shown(hoverAt(t, snapshot, &docstate.Snapshot{URI: doc.URI, Text: string(doc.Text)}, "‸main")))
}

// The key of a block under the synthetic root names no file.
func TestAtPosition_ATypeInABlockNamesItsDocument(t *testing.T) {
	t.Parallel()
	const text = "schema \"main\"\ntype A {\n\tid String primary\n}\n"
	path := yammmtest.HostAbs("/p/doc.md")
	id, key := markdown.VirtualSourceID(0)
	doc := analysis.Document{URI: lsputil.PathToURI(path), ID: id, Key: key, Text: []byte(text)}
	snapshot, err := analysis.NewAnalyzer(nil).Analyze(t.Context(), doc, []analysis.Document{doc},
		analysis.Load{SyntheticRoot: markdown.SyntheticRoot, NoImports: true})
	require.NoError(t, err)
	assert.Contains(t, shown(hoverAt(t, snapshot, &docstate.Snapshot{Text: text}, "type ‸A")), "- Source: `"+filepath.ToSlash(path)+"`\n")
}

// A document whose module root was refused is parsed and not loaded.
func TestAtPosition_WithNoModuleRoot(t *testing.T) {
	t.Parallel()
	const text = "schema \"main\"\ntype A {\n\tid String primary\n}\n"
	doc := testutil.DocumentAt(yammmtest.HostAbs("/p/main.yammm"), []byte(text))
	snapshot, err := analysis.NewAnalyzer(nil).SnapshotForResult(doc, []analysis.Document{doc}, diagnostic.NewCollector(diagnostic.NoLimit).Result())
	require.NoError(t, err)
	assert.Equal(t, "**schema** `main`\n", shown(hoverAt(t, snapshot, &docstate.Snapshot{Text: text}, "schema \"‸main")))
	assert.Empty(t, shown(hoverAt(t, snapshot, &docstate.Snapshot{Text: text}, "type ‸A")), "a declaration with no loaded record")
}
