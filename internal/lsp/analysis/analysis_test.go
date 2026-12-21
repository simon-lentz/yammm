package analysis_test

import (
	"bytes"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/lsp/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/lsputil"
	"github.com/simon-lentz/yammm/internal/lsp/protocol"
	"github.com/simon-lentz/yammm/internal/lsp/symbols"
	"github.com/simon-lentz/yammm/internal/lsp/testutil"
	"github.com/simon-lentz/yammm/internal/moduleroot"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

var analyzer = analysis.NewAnalyzer(slog.New(slog.DiscardHandler))

// writeFile writes a file of dir and returns its path.
func writeFile(t *testing.T, dir, name, text string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
	return path
}

// linkTo returns the path of a new link to target, and skips the test on a host that makes none.
func linkTo(t *testing.T, target string) string {
	t.Helper()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks not supported: %v", err)
	}
	return link
}

// openFile returns the document open at a file of testdata, with the file's own text.
func openFile(t *testing.T, name string) analysis.Document {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("testdata", name))
	require.NoError(t, err)
	text, err := os.ReadFile(path)
	require.NoError(t, err)
	return testutil.DocumentAt(path, text)
}

// diagnosticsOf returns the snapshot's diagnostics of one code.
func diagnosticsOf(s *analysis.Snapshot, code diagnostic.Code) []analysis.URIDiagnostic {
	var found []analysis.URIDiagnostic
	for _, d := range s.LSPDiagnostics {
		if d.Diagnostic.Code == code.String() {
			found = append(found, d)
		}
	}
	return found
}

func TestAnalyze_TheOpenTextIsReadOverTheFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeFile(t, dir, "main.yammm", `schema "disk"`)
	for name, at := range map[string]func() string{
		"its path":      func() string { return dir },
		"a linked path": func() string { return linkTo(t, dir) },
	} {
		root := at()
		doc := testutil.DocumentAt(filepath.Join(root, "main.yammm"), []byte(`schema "open"`))
		snapshot, err := analyzer.Analyze(t.Context(), doc, []analysis.Document{doc}, root)
		require.NoError(t, err, name)
		assert.Equal(t, "open", snapshot.Schema.Name(), name)
		assert.Equal(t, doc.URI, snapshot.EntryURI, name)
		assert.Equal(t, doc.ID, snapshot.EntrySourceID, name)
	}
}

func TestAnalyze_ReadsAClosedImportFromDiskAndAnOpenOneFromItsDocument(t *testing.T) {
	t.Parallel()
	main, parts := openFile(t, "main.yammm"), openFile(t, "parts.yammm")
	dir := filepath.Dir(main.Key)
	other := testutil.DocumentAt(filepath.Join(dir, "other.yammm"), []byte(`schema "other"`))
	for _, tt := range []struct {
		name      string
		open      []analysis.Document
		partsOpen bool
	}{
		{"a closed import", []analysis.Document{other, main}, false},
		{"an open import", []analysis.Document{other, parts, main}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			snapshot, err := analyzer.Analyze(t.Context(), main, tt.open, dir)
			require.NoError(t, err)
			require.Empty(t, snapshot.LSPDiagnostics)
			assert.Equal(t, "main", snapshot.Schema.Name())

			assert.True(t, snapshot.Reads(main.ID))
			assert.True(t, snapshot.Reads(parts.ID))
			assert.False(t, snapshot.Reads(other.ID), "an open document nothing imports")
			assert.True(t, snapshot.ReadsDocument(main.URI))
			assert.Equal(t, tt.partsOpen, snapshot.ReadsDocument(parts.URI))
			assert.False(t, snapshot.ReadsDocument(other.URI))
			assert.Equal(t, !tt.partsOpen, snapshot.ReadsDisk())

			_, held := snapshot.DocumentURI(parts.ID)
			assert.Equal(t, tt.partsOpen, held)
			uri, ok := snapshot.SourceURI(parts.ID)
			assert.True(t, ok)
			assert.Equal(t, parts.URI, uri)

			content, ok := snapshot.Sources.ContentBySource(parts.ID)
			assert.True(t, ok)
			assert.Equal(t, string(parts.Text), string(content))
			assert.NotNil(t, snapshot.FindSymbolByName(parts.ID, "Wheel", symbols.SymbolType))
			assert.Nil(t, snapshot.SymbolIndexAt(other.ID))
		})
	}
}

// A URI is written from the file's path as the disk spells it: percent-encoded, and not in the NFC of the
// source's identity.
func TestAnalyze_AClosedImportIsNamedByItsFilesURI(t *testing.T) {
	t.Parallel()
	for name, file := range map[string]string{"a space": "my dep", "an NFD name": "cafe\u0301"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			dep, err := yammmtest.DiskSpelling(writeFile(t, dir, file+".yammm", "schema \"dep\"\n\ntype T {\n\tid Missing primary\n}\n"))
			require.NoError(t, err)
			if filepath.Base(dep) != file+".yammm" {
				t.Skipf("the filesystem stores the name as %q", filepath.Base(dep))
			}
			main := testutil.DocumentAt(filepath.Join(dir, "main.yammm"), []byte("schema \"main\"\nimport \"./"+file+"\" as d\n"))
			snapshot, err := analyzer.Analyze(t.Context(), main, []analysis.Document{main}, dir)
			require.NoError(t, err)

			found := diagnosticsOf(snapshot, schema.E_UNKNOWN_TYPE)
			require.Len(t, found, 1)
			assert.Equal(t, lsputil.PathToURI(dep), found[0].URI)
			uri, ok := snapshot.FileURI(found[0].Source)
			assert.True(t, ok)
			assert.Equal(t, found[0].URI, uri)
		})
	}
}

// The documents are NFC and NFD spellings of one name, or one host path open under two URIs. A document the
// resolver refused gives no text.
func TestAnalyze_TheFirstOpenedDocumentOfAnIdentityIsItsText(t *testing.T) {
	t.Parallel()
	document := func(uriPath, path, name string) analysis.Document {
		doc := testutil.DocumentAt(yammmtest.HostAbs(path), []byte("schema \""+name+"\"\n"))
		doc.URI = yammmtest.FileURI(uriPath)
		return doc
	}
	nfc := document("/work/caf%C3%A9.yammm", "/work/caf\u00e9.yammm", "nfc")
	nfd := document("/work/cafe%CC%81.yammm", "/work/cafe\u0301.yammm", "nfd")
	require.Equal(t, nfc.ID, nfd.ID)
	plain := document("/work/plain.yammm", "/work/plain.yammm", "plain")
	again := document("/link/plain.yammm", "/work/plain.yammm", "again")
	refused := analysis.Document{URI: yammmtest.FileURI("/work/%FF.yammm"), Text: []byte(`schema "refused"`)}

	for name, open := range map[string][]analysis.Document{
		"an NFC name opened before its NFD twin": {nfc, nfd},
		"an NFD name opened before its NFC twin": {nfd, nfc},
		"one host path under two URIs":           {plain, again},
		"a refused document":                     {plain, refused},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for _, entry := range open {
				if entry.ID.IsZero() {
					continue
				}
				snapshot, err := analyzer.Analyze(t.Context(), entry, open, "")
				require.NoError(t, err)
				assert.Equal(t, `schema "`+snapshot.Schema.Name()+"\"\n", string(open[0].Text))
				uri, ok := snapshot.DocumentURI(entry.ID)
				assert.True(t, ok)
				assert.Equal(t, open[0].URI, uri)
			}
		})
	}
}

// Each load stops before it reads the entry. The snapshot converts positions against the first twin's text, so
// the second twin's index is of that text too.
func TestAnalyze_ARefusedRootIndexesTheTextTheSnapshotHolds(t *testing.T) {
	t.Parallel()
	marked := t.TempDir()
	writeFile(t, marked, moduleroot.Marker, "no comment\n")
	plain := t.TempDir()
	for name, at := range map[string]struct{ dir, moduleRoot string }{
		"a malformed marker":              {dir: marked},
		"a module root that is not there": {dir: plain, moduleRoot: filepath.Join(plain, "gone")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(at.dir, "main.yammm")
			first := testutil.DocumentAt(path, []byte("schema \"first\"\n\ntype A {\n\tid String primary\n}\n"))
			second := testutil.DocumentAt(path, []byte("schema \"second\" type B {\n\tid String primary\n}\n"))
			second.URI = yammmtest.FileURI("/link/main.yammm")

			snapshot, err := analyzer.Analyze(t.Context(), second, []analysis.Document{first, second}, at.moduleRoot)
			assert.Equal(t, snapshot.Result.HasFatal(), err != nil)
			require.True(t, snapshot.Schema.IsZero())
			content, ok := snapshot.Sources.ContentBySource(second.ID)
			require.True(t, ok)
			assert.Equal(t, string(first.Text), string(content))
			assert.NotNil(t, snapshot.FindSymbolByName(second.ID, "A", symbols.SymbolType))
			assert.Nil(t, snapshot.FindSymbolByName(second.ID, "B", symbols.SymbolType))
		})
	}
}

// The workspace resolves a document before the loader resolves its key again, and a directory can become a
// link in between.
func TestAnalyze_AnEntryMovedSinceItWasResolvedIsFiledUnderItsNewIdentity(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	work, moved := filepath.Join(dir, "work"), filepath.Join(dir, "moved")
	require.NoError(t, os.Mkdir(work, 0o750))
	path := writeFile(t, work, "main.yammm", `schema "disk"`)
	entry := testutil.DocumentAt(path, []byte("schema \"open\"\n\ntype A {\n\tid String primary\n}\n"))
	require.NoError(t, os.Rename(work, moved))
	if err := os.Symlink(moved, work); err != nil {
		t.Skipf("symlinks not supported: %v", err)
	}

	snapshot, err := analyzer.Analyze(t.Context(), entry, []analysis.Document{entry}, "")
	require.NoError(t, err)
	assert.Equal(t, testutil.DocumentAt(filepath.Join(moved, "main.yammm"), nil).ID, snapshot.EntrySourceID)
	uri, ok := snapshot.DocumentURI(snapshot.EntrySourceID)
	assert.True(t, ok)
	assert.Equal(t, entry.URI, uri)
	assert.NotNil(t, snapshot.FindSymbolByName(snapshot.EntrySourceID, "A", symbols.SymbolType))
}

// Each line's byte, rune and UTF-16 counts differ before the fault. The regex literal does not compile, and
// its diagnostic covers it.
func TestAnalyze_ARangeCountsUTF16Units(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	const src = "schema \"ranges\"\n\ntype Doc {\n\tid String primary\n\ttitle String\n" +
		"\t! \"🎉日🎉日🎉日\" title =~ /(/\n}\n"
	writeFile(t, dir, "main.yammm", src)
	for name, at := range map[string]func() string{
		"its path":      func() string { return dir },
		"a linked path": func() string { return linkTo(t, dir) },
	} {
		root := at()
		doc := testutil.DocumentAt(filepath.Join(root, "main.yammm"), []byte(src))
		snapshot, err := analyzer.Analyze(t.Context(), doc, []analysis.Document{doc}, root)
		require.NoError(t, err, name)
		require.Len(t, snapshot.LSPDiagnostics, 1, name)
		assert.Equal(t, doc.URI, snapshot.LSPDiagnostics[0].URI, name)
		assert.Equal(t, protocol.Range{
			Start: protocol.Position{Line: 5, Character: 24},
			End:   protocol.Position{Line: 5, Character: 27},
		}, snapshot.LSPDiagnostics[0].Diagnostic.Range, name)
	}
}

// The import holds 😀 before its fault, so its range needs the text a load without a schema read.
func TestAnalyze_AFailedLoadKeepsEverySourceItRead(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	parts := writeFile(t, dir, "parts.yammm", "schema \"parts\" /* 😀 */ type Wheel { diameter Integer }")
	main := testutil.DocumentAt(filepath.Join(dir, "main.yammm"), []byte("schema \"main\"\nimport \"./parts\"\n"))
	snapshot, err := analyzer.Analyze(t.Context(), main, []analysis.Document{main}, dir)
	require.NoError(t, err)
	assert.True(t, snapshot.Schema.IsZero())

	partsID := testutil.DocumentAt(parts, nil).ID
	for _, id := range []location.SourceID{main.ID, partsID} {
		_, ok := snapshot.Sources.ContentBySource(id)
		assert.True(t, ok, id)
		assert.NotNil(t, snapshot.SymbolIndexAt(id), id)
	}
	found := diagnosticsOf(snapshot, schema.E_NO_PRIMARY_KEY)
	require.Len(t, found, 1)
	assert.Equal(t, partsID, found[0].Source)
	assert.Equal(t, protocol.Range{
		Start: protocol.Position{Line: 0, Character: 24},
		End:   protocol.Position{Line: 0, Character: 55},
	}, found[0].Diagnostic.Range)
}

// The entry is refused at its own schema name, and the import it collides with is in no open document.
func TestAnalyze_ARelatedLocationIsInItsOwnSource(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	dep, err := yammmtest.DiskSpelling(writeFile(t, dir, "dep.yammm", "\nschema \"one\"\n"))
	require.NoError(t, err)
	main := testutil.DocumentAt(filepath.Join(dir, "main.yammm"), []byte("schema \"one\"\nimport \"./dep\" as d\n"))
	snapshot, err := analyzer.Analyze(t.Context(), main, []analysis.Document{main}, dir)
	require.NoError(t, err)

	found := diagnosticsOf(snapshot, schema.E_DUPLICATE_SCHEMA)
	require.Len(t, found, 1)
	assert.Equal(t, main.URI, found[0].URI)
	assert.Equal(t, uint32(0), found[0].Diagnostic.Range.Start.Line)
	related := found[0].Diagnostic.RelatedInformation
	require.Len(t, related, 1)
	assert.Equal(t, lsputil.PathToURI(dep), related[0].Location.URI)
	assert.Equal(t, uint32(1), related[0].Location.Range.Start.Line)
	assert.NotEmpty(t, related[0].Message)
}

// The limit is one for the load's warnings and failures together, and the editor cannot see that it was
// reached, so the log says so.
func TestAnalyze_PublishesAtMostAHundredIssues(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		issues, published int
		log               string
	}{
		{1, 1, ""},
		{100, 100, ""},
		{120, 100, "dropped=20"},
	} {
		var src strings.Builder
		src.WriteString("schema \"main\"\ntype T {\n\tid String primary\n")
		for i := range tt.issues {
			fmt.Fprintf(&src, "\tn%d Integer[-_, 5]\n", i)
		}
		src.WriteString("}\n")
		var log bytes.Buffer
		doc := testutil.DocumentAt(yammmtest.HostAbs("/probe/main.yammm"), []byte(src.String()))
		snapshot, err := analysis.NewAnalyzer(slog.New(slog.NewTextHandler(&log, nil))).
			Analyze(t.Context(), doc, []analysis.Document{doc}, "")
		require.NoError(t, err, tt.issues)
		assert.False(t, snapshot.Schema.IsZero(), tt.issues)
		assert.Len(t, snapshot.LSPDiagnostics, tt.published, tt.issues)
		for _, d := range snapshot.LSPDiagnostics {
			assert.Equal(t, protocol.DiagnosticSeverityWarning, *d.Diagnostic.Severity, tt.issues)
			assert.Equal(t, "yammm", *d.Diagnostic.Source, tt.issues)
		}
		assert.Contains(t, log.String(), tt.log, tt.issues)
		assert.Equal(t, tt.log != "", log.Len() > 0, tt.issues)
	}
}

// The readers of an import's schema rely on a load that fails to give none. Such a load keeps the outline.
func TestAnalyze_AFailedImportLeavesNoSchema(t *testing.T) {
	t.Parallel()
	const dep = "schema \"dep\"\ntype Wheel {\n\tid String primary\n}\n"
	for name, sources := range map[string]map[string]string{
		"a missing file":                  {"main": `import "./gone" as gone`},
		"a path that leaves the root":     {"main": `import "../../outside" as out`},
		"a path literal with no value":    {"main": `import "./\q" as q`},
		"a schema importing itself":       {"main": `import "./main" as self`},
		"an import cycle":                 {"main": `import "./back" as back`, "back": "schema \"back\"\nimport \"./main\" as main\n"},
		"an import that does not compile": {"main": `import "./bad" as bad`, "bad": "schema \"bad\"\ntype Wheel {\n\tid Nope primary\n}\n"},
		"an import of an import that fails": {
			"main": `import "./mid" as mid`, "mid": "schema \"mid\"\nimport \"./gone\" as gone\n",
		},
		"one alias declared twice":   {"main": "import \"./dep\" as d\nimport \"./two\" as d", "dep": dep, "two": "schema \"two\"\n"},
		"one file under two aliases": {"main": "import \"./dep\" as a\nimport \"./dep\" as b", "dep": dep},
		"an alias that names a type": {"main": `import "./dep" as Local`, "dep": dep},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			var open []analysis.Document
			for file, text := range sources {
				if file == "main" {
					text = "schema \"main\"\n" + text + "\ntype Local {\n\tid String primary\n}\n"
				}
				open = append(open, testutil.DocumentAt(filepath.Join(dir, file+".yammm"), []byte(text)))
			}
			entry := testutil.DocumentAt(filepath.Join(dir, "main.yammm"), nil)
			snapshot, err := analyzer.Analyze(t.Context(), entry, open, dir)
			require.NoError(t, err)
			assert.True(t, snapshot.Schema.IsZero())
			assert.NotEmpty(t, snapshot.LSPDiagnostics)
			assert.NotNil(t, snapshot.FindSymbolByName(entry.ID, "Local", symbols.SymbolType))
			for id, idx := range snapshot.SymbolsBySource {
				for _, sym := range idx.Symbols {
					assert.Nil(t, sym.Data, "%s: %s", id, sym.Name)
				}
			}
		})
	}
}

// The operator's spelling can hold a link or a ".." element, and the hover's relative paths need the spelling
// the identities share.
func TestAnalyze_TheSnapshotsRootIsTheLoadersSpelling(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, "lib"), 0o750))
	writeFile(t, dir, moduleroot.Marker, "")
	want, found, err := moduleroot.Find(filepath.Join(dir, "lib"))
	require.NoError(t, err)
	require.True(t, found)

	entry := testutil.DocumentAt(filepath.Join(dir, "main.yammm"), []byte(`schema "main"`))
	typed := filepath.Join(linkTo(t, dir), "lib") + string(filepath.Separator) + ".."
	snapshot, err := analyzer.Analyze(t.Context(), entry, []analysis.Document{entry}, typed)
	require.NoError(t, err)
	assert.Equal(t, want, snapshot.Root)
}

// The issue has no place, so it is at the start of the entry, under the URI of the document whose text was read.
func TestAnalyze_AConfiguredRootThatIsNotOnDiskFailsTheLoad(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	first := testutil.DocumentAt(filepath.Join(dir, "main.yammm"), []byte("schema \"main\"\n\ntype A {\n\tid String primary\n}\n"))
	second := first
	second.URI = yammmtest.FileURI("/link/main.yammm")
	open := []analysis.Document{first, second}
	for _, entry := range open {
		snapshot, err := analyzer.Analyze(t.Context(), entry, open, filepath.Join(dir, "absent"))
		require.Error(t, err)
		assert.True(t, snapshot.Schema.IsZero())
		assert.Equal(t, filepath.Join(filepath.Dir(first.Key), "absent"), snapshot.Root)
		require.Len(t, snapshot.LSPDiagnostics, 1)
		got := snapshot.LSPDiagnostics[0]
		assert.Equal(t, schema.E_LOAD_IO_FAILURE.String(), got.Diagnostic.Code)
		assert.Equal(t, protocol.DiagnosticSeverityError, *got.Diagnostic.Severity)
		assert.Equal(t, first.URI, got.URI)
		assert.Equal(t, first.ID, got.Source)
		assert.Zero(t, got.Diagnostic.Range)
		assert.NotNil(t, snapshot.FindSymbolByName(entry.ID, "A", symbols.SymbolType), "the entry's outline")
	}
}

// A marker the load refuses fails it before a root is known, and the entry keeps its outline.
func TestAnalyze_AMalformedMarkerIsTheLoadsRefusal(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeFile(t, dir, moduleroot.Marker, "module x\n")
	doc := testutil.DocumentAt(filepath.Join(dir, "main.yammm"), []byte("schema \"main\"\n\ntype A {\n\tid String primary\n}\n"))
	snapshot, err := analyzer.Analyze(t.Context(), doc, []analysis.Document{doc}, "")
	require.NoError(t, err, "a malformed marker is an Error, not a Fatal")
	assert.True(t, snapshot.Schema.IsZero())
	assert.Empty(t, snapshot.Root)
	require.Len(t, snapshot.LSPDiagnostics, 1)
	assert.Equal(t, schema.E_LOAD_MODULE_ROOT_MALFORMED.String(), snapshot.LSPDiagnostics[0].Diagnostic.Code)
	assert.Equal(t, doc.URI, snapshot.LSPDiagnostics[0].URI)
	assert.NotNil(t, snapshot.FindSymbolByName(doc.ID, "A", symbols.SymbolType), "the entry's outline")
}

// A failed load has a root too, which hover's relative paths need.
func TestAnalyze_AFailedLoadKeepsItsRoot(t *testing.T) {
	t.Parallel()
	doc := testutil.DocumentAt(filepath.Join(t.TempDir(), "main.yammm"), []byte("schema \"main\"\n\ntype A {\n\tid Missing primary\n}\n"))
	snapshot, err := analyzer.Analyze(t.Context(), doc, []analysis.Document{doc}, "")
	require.NoError(t, err)
	assert.True(t, snapshot.Schema.IsZero())
	assert.Equal(t, filepath.Dir(doc.Key), snapshot.Root)
}

func TestAnalyzeBlock_ReadsNoFile(t *testing.T) {
	t.Parallel()
	entry := analysis.Document{
		URI:  "file:///notes.md",
		ID:   yammmtest.Must(location.NewSourceID("string://block-0.yammm")),
		Key:  "block-0.yammm",
		Text: []byte("schema \"block\"\nimport \"./dep\"\n"),
	}
	snapshot, err := analyzer.AnalyzeBlock(t.Context(), entry)
	require.NoError(t, err)
	assert.True(t, snapshot.ReadsDocument(entry.URI), "the load gives the block the identity its caller filed it under")
	require.Len(t, snapshot.LSPDiagnostics, 1)
	got := snapshot.LSPDiagnostics[0]
	assert.Equal(t, schema.E_IMPORT_NOT_ALLOWED.String(), got.Diagnostic.Code)
	assert.Equal(t, entry.URI, got.URI)
	assert.Equal(t, uint32(1), got.Diagnostic.Range.Start.Line)
	assert.False(t, snapshot.ReadsDisk())
	_, ok := snapshot.FileURI(entry.ID)
	assert.False(t, ok, "a block is in no file")
}

func TestRefused_ShowsTheRefusalAlone(t *testing.T) {
	t.Parallel()
	uri := yammmtest.FileURI("/%FF.yammm")
	snapshot := analysis.Refused(uri, location.ErrInvalidUTF8Path)
	assert.True(t, snapshot.Schema.IsZero())
	assert.Empty(t, snapshot.SymbolsBySource)
	require.Len(t, snapshot.LSPDiagnostics, 1)
	got := snapshot.LSPDiagnostics[0]
	assert.Equal(t, uri, got.URI)
	assert.Equal(t, schema.E_LOAD_IO_FAILURE.String(), got.Diagnostic.Code)
	assert.Equal(t, location.ErrInvalidUTF8Path.Error(), got.Diagnostic.Message)
}

// Each reference of the fixture's Car names the symbol that declares it.
func TestResolveTypeReference(t *testing.T) {
	t.Parallel()
	main, parts := openFile(t, "main.yammm"), openFile(t, "parts.yammm")
	snapshot, err := analyzer.Analyze(t.Context(), main, []analysis.Document{main}, filepath.Dir(main.Key))
	require.NoError(t, err)
	type target struct {
		source location.SourceID
		kind   symbols.SymbolKind
		name   string
	}
	var got []target
	idx := snapshot.SymbolIndexAt(main.ID)
	for i := range idx.References {
		sym := snapshot.ResolveTypeReference(&idx.References[i], main.ID)
		require.NotNil(t, sym, idx.References[i])
		got = append(got, target{sym.SourceID, sym.Kind, sym.Name})
	}
	assert.Equal(t, []target{
		{parts.ID, symbols.SymbolType, "Vehicle"},
		{main.ID, symbols.SymbolDataType, "Label"},
		{parts.ID, symbols.SymbolDataType, "Name"},
		{main.ID, symbols.SymbolType, "Garage"},
		{parts.ID, symbols.SymbolType, "Wheel"},
	}, got)
}

// A property names a datatype and a supertype names a type, so neither reaches a declaration of the other kind.
func TestResolveTypeReference_OfWhatTheSourceDoesNotDeclare(t *testing.T) {
	t.Parallel()
	for name, src := range map[string]string{
		"a missing type":                 "type A extends Gone {\n\tid String primary\n}\n",
		"a missing import":               "type A extends gone.B {\n\tid String primary\n}\n",
		"an import that fails to load":   "import \"./gone\" as gone\ntype A extends gone.B {\n\tid String primary\n}\n",
		"a property that names a type":   "type B {\n\tid String primary\n}\ntype A {\n\tid B primary\n}\n",
		"a supertype that is a datatype": "type Short = String[1, 5]\ntype A extends Short {\n\tid String primary\n}\n",
	} {
		snapshot, _ := testutil.AnalyzeText(t, "schema \"main\"\n"+src)
		idx := snapshot.SymbolIndexAt(snapshot.EntrySourceID)
		require.Len(t, idx.References, 1, name)
		assert.Nil(t, snapshot.ResolveTypeReference(&idx.References[0], snapshot.EntrySourceID), name)
	}
}

func TestReadsFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	lib := filepath.Join(dir, "lib")
	require.NoError(t, os.Mkdir(lib, 0o750))
	dep := writeFile(t, lib, "dep.yammm", `schema "dep"`)
	unread := writeFile(t, dir, "unread.yammm", `schema "unread"`)
	beside := filepath.Join(dir, "li")
	require.NoError(t, os.Mkdir(beside, 0o750))
	mainPath := writeFile(t, dir, "main.yammm", `schema "disk"`)

	main := testutil.DocumentAt(mainPath, []byte("schema \"main\"\nimport \"./lib/dep\"\nimport \"./lib/later\"\n"))
	importing, err := analyzer.Analyze(t.Context(), main, []analysis.Document{main}, dir)
	require.NoError(t, err)
	alone := testutil.DocumentAt(mainPath, []byte("schema \"main\"\n"))
	importless, err := analyzer.Analyze(t.Context(), alone, []analysis.Document{alone}, dir)
	require.NoError(t, err)

	for _, tt := range []struct {
		name, path string
		want       bool
	}{
		{"an import", dep, true},
		{"an import by another spelling", filepath.Join(lib, "..", "lib") + string(filepath.Separator) + "dep.yammm", true},
		{"a directory that holds imports", lib, true},
		{"a path an import names and no file holds", filepath.Join(lib, "later.yammm"), true},
		{"a path that no longer resolves", filepath.Join(dir, "gone.yammm"), true},
		{"a link", linkTo(t, unread), true},
		{"a file nothing imports", unread, false},
		{"a directory whose name starts an import's", beside, false},
		{"a file an open document holds", mainPath, false},
	} {
		change := analysis.NewFileChange(tt.path)
		assert.Equal(t, tt.want, importing.ReadsFile(change), tt.name)
		assert.False(t, importless.ReadsFile(change), "%s, with no import", tt.name)
	}
}

// A change names the path the server was told of, which can reach the import through a link.
func TestReadsFile_ThroughALinkedDirectory(t *testing.T) {
	t.Parallel()
	main, parts := openFile(t, "main.yammm"), openFile(t, "parts.yammm")
	snapshot, err := analyzer.Analyze(t.Context(), main, []analysis.Document{main}, filepath.Dir(main.Key))
	require.NoError(t, err)
	link := linkTo(t, filepath.Dir(parts.Key))
	assert.True(t, snapshot.ReadsFile(analysis.NewFileChange(filepath.Join(link, "parts.yammm"))))
	assert.False(t, snapshot.ReadsFile(analysis.NewFileChange(filepath.Join(link, "main.yammm"))))
}
