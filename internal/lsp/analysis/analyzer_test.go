package analysis

import (
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/simon-lentz/yammm/schema"

	"github.com/simon-lentz/yammm/internal/diagtest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"

	"github.com/simon-lentz/yammm/internal/lsp/lsputil"
	"github.com/simon-lentz/yammm/internal/lsp/protocol"
	"github.com/simon-lentz/yammm/internal/lsp/symbols"
)

func TestNewAnalyzer(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	analyzer := NewAnalyzer(logger)

	require.NotNil(t, analyzer, "NewAnalyzer() returned nil")
}

func TestSnapshot_Fields(t *testing.T) {
	t.Parallel()

	snapshot := &Snapshot{
		CreatedAt:       time.Now(),
		EntrySourceID:   yammmtest.Must(location.NewSourceID("test://file.yammm")),
		EntryVersion:    5,
		Root:            "/project",
		SymbolsBySource: make(map[location.SourceID]*symbols.SymbolIndex),
	}

	assert.Equal(t, 5, snapshot.EntryVersion)
	assert.Equal(t, "/project", snapshot.Root)
	assert.NotNil(t, snapshot.SymbolsBySource, "SymbolsBySource should not be nil")
}

func TestURIDiagnostic(t *testing.T) {
	t.Parallel()

	uriDiag := URIDiagnostic{
		URI: "file:///test/file.yammm",
	}

	assert.Equal(t, "file:///test/file.yammm", uriDiag.URI)
}

func TestSymbolKind_String(t *testing.T) {
	t.Parallel()

	tests := []struct {
		kind symbols.SymbolKind
		want string
	}{
		{symbols.SymbolSchema, "Schema"},
		{symbols.SymbolImport, "Import"},
		{symbols.SymbolType, "Type"},
		{symbols.SymbolDataType, "DataType"},
		{symbols.SymbolProperty, "Property"},
		{symbols.SymbolAssociation, "Association"},
		{symbols.SymbolComposition, "Composition"},
		{symbols.SymbolInvariant, "Invariant"},
		{symbols.SymbolKind(99), "Unknown"},
	}

	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			t.Parallel()
			got := tt.kind.String()
			assert.Equal(t, tt.want, got, "SymbolKind(%d).String()", tt.kind)
		})
	}
}

func TestSymbol_Fields(t *testing.T) {
	t.Parallel()

	sourceID := yammmtest.Must(location.NewSourceID("test://file.yammm"))
	span := location.Span{Source: sourceID, Start: location.Position{Line: 10, Column: 5}, End: location.Position{Line: 10, Column: 5}}

	symbol := symbols.Symbol{
		Name:      "Person",
		Kind:      symbols.SymbolType,
		SourceID:  sourceID,
		Range:     span,
		Selection: span,
		Detail:    "type Person",
	}

	assert.Equal(t, "Person", symbol.Name)
	assert.Equal(t, symbols.SymbolType, symbol.Kind)
	assert.Equal(t, "type Person", symbol.Detail)
}

func TestOverlayPrecedenceOverDisk(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()

	diskPath := filepath.Join(tmpDir, "main.yammm")
	diskContent := `schema "DiskVersion" type DiskType { id String primary }`
	err := os.WriteFile(diskPath, []byte(diskContent), 0o600)
	require.NoError(t, err, "failed to write disk file")

	overlayContent := `schema "OverlayVersion" type OverlayType { name String primary }`
	overlays := map[string][]byte{
		diskPath: []byte(overlayContent),
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	analyzer := NewAnalyzer(logger)

	ctx := t.Context()
	snapshot, err := analyzePaths(ctx, t, analyzer, diskPath, overlays, tmpDir, true)
	require.NoError(t, err, "Analyze() error")
	require.NotNil(t, snapshot, "Analyze() returned nil snapshot")

	require.False(t, snapshot.Schema.IsZero(), "snapshot.Schema is the zero Schema")
	assert.Equal(t, "OverlayVersion", snapshot.Schema.Name(), "overlay should win over disk")

	_, ok := snapshot.Schema.Type("OverlayType")
	assert.True(t, ok, "OverlayType should exist (from overlay content)")
	_, ok = snapshot.Schema.Type("DiskType")
	assert.False(t, ok, "DiskType should NOT exist (disk content should be ignored)")
}

func TestOverlayWithSymlinkPath_StillOverridesDisk(t *testing.T) {
	// An overlay given through a symlink still wins over the file on disk.
	t.Parallel()

	tmpDir := t.TempDir()

	realDir := filepath.Join(tmpDir, "real")
	require.NoError(t, os.MkdirAll(realDir, 0o750), "failed to create real dir")

	realPath := filepath.Join(realDir, "main.yammm")
	diskContent := `schema "DiskVersion" type DiskType { id String primary }`
	require.NoError(t, os.WriteFile(realPath, []byte(diskContent), 0o600), "failed to write disk file")

	linkDir := filepath.Join(tmpDir, "link")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Skipf("symlinks not supported: %v", err)
	}

	symlinkPath := filepath.Join(linkDir, "main.yammm")

	resolvedPath, err := filepath.EvalSymlinks(symlinkPath)
	require.NoError(t, err, "failed to resolve symlink")
	if resolvedPath == symlinkPath {
		t.Skip("symlink path equals resolved path; test not meaningful on this filesystem")
	}

	overlayContent := `schema "OverlayVersion" type OverlayType { name String primary }`
	overlays := map[string][]byte{
		symlinkPath: []byte(overlayContent),
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	analyzer := NewAnalyzer(logger)

	ctx := t.Context()
	// The workspace passes the symlink path as the entry too.
	snapshot, err := analyzePaths(ctx, t, analyzer, symlinkPath, overlays, linkDir, true)
	require.NoError(t, err, "Analyze() error")
	require.NotNil(t, snapshot, "Analyze() returned nil snapshot")

	require.False(t, snapshot.Schema.IsZero(), "snapshot.Schema is the zero Schema")
	assert.Equal(t, "OverlayVersion", snapshot.Schema.Name(), "overlay via symlink path should win")

	_, ok := snapshot.Schema.Type("OverlayType")
	assert.True(t, ok, "OverlayType should exist (from overlay content)")
	_, ok = snapshot.Schema.Type("DiskType")
	assert.False(t, ok, "DiskType should NOT exist (overlay should override disk even via symlink)")
}

func TestSources_PopulatesSourceRegistry(t *testing.T) {
	// A UTF-16 position in an imported file needs its line starts.
	t.Parallel()

	tmpDir := t.TempDir()

	partsPath := filepath.Join(tmpDir, "parts.yammm")
	partsContent := `schema "parts" type Wheel { id String primary diameter Integer }`
	err := os.WriteFile(partsPath, []byte(partsContent), 0o600)
	require.NoError(t, err, "failed to write parts file")

	mainPath := filepath.Join(tmpDir, "main.yammm")
	mainContent := `schema "main" import "./parts" type Car { vin String primary --> WHEELS (many) parts.Wheel }`
	err = os.WriteFile(mainPath, []byte(mainContent), 0o600)
	require.NoError(t, err, "failed to write main file")

	// parts is on disk only.
	overlays := map[string][]byte{
		mainPath: []byte(mainContent),
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	analyzer := NewAnalyzer(logger)

	ctx := t.Context()
	snapshot, err := analyzePaths(ctx, t, analyzer, mainPath, overlays, tmpDir, true)
	require.NoError(t, err, "Analyze() error")
	require.NotNil(t, snapshot, "Analyze() returned nil snapshot")
	require.NotNil(t, snapshot.Sources, "snapshot.Sources is nil")
	// The sources hold the whole closure only after a completed load.
	require.NoError(t, diagtest.Err(snapshot.Result),
		"fixture must load cleanly: %v", diagtest.Err(snapshot.Result))

	mainSourceID := spelledSourceID(t, mainPath)
	assert.True(t, hasSource(snapshot.Sources, mainSourceID), "registry should contain main file: %s", mainSourceID)

	partsSourceID := spelledSourceID(t, partsPath)
	assert.True(t, hasSource(snapshot.Sources, partsSourceID), "registry should contain imported file: %s", partsSourceID)

	offset, ok := snapshot.Sources.LineStartByte(partsSourceID, 1)
	assert.True(t, ok, "LineStartByte() should return true for imported file")
	assert.Equal(t, 0, offset, "LineStartByte(1) should be 0 (first line starts at byte 0)")
}

// When the load produces no schema, the registry still holds every file it read. The import's comment holds a
// rune outside the Basic Multilingual Plane, so a count of runes ends the range one unit short.
func TestSources_FailedLoadKeepsEverySourceItRead(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()

	// The imported file has no primary key, so the load fails after reading it.
	partsPath := filepath.Join(tmpDir, "parts.yammm")
	partsContent := "schema \"parts\" /* \U0001F600 */ type Wheel { diameter Integer }"
	require.NoError(t, os.WriteFile(partsPath, []byte(partsContent), 0o600))

	mainPath := filepath.Join(tmpDir, "main.yammm")
	mainContent := `schema "main" import "./parts" type Car { vin String primary --> WHEELS (many) parts.Wheel }`
	require.NoError(t, os.WriteFile(mainPath, []byte(mainContent), 0o600))

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	analyzer := NewAnalyzer(logger)

	snapshot, err := analyzePaths(t.Context(), t, analyzer, mainPath, map[string][]byte{
		mainPath: []byte(mainContent),
	}, tmpDir, true)
	require.NoError(t, err, "a semantic load failure is not an Analyze error")
	require.NotNil(t, snapshot)
	require.True(t, snapshot.Schema.IsZero(), "the load must fail for this contract to apply")
	require.Error(t, diagtest.Err(snapshot.Result))

	// The registry keys an overlay by the identity of its on-disk spelling.
	mainSourceID := spelledSourceID(t, mainPath)
	partsSourceID := spelledSourceID(t, partsPath)
	assert.True(t, hasSource(snapshot.Sources, mainSourceID), "overlay content stays available")
	assert.True(t, hasSource(snapshot.Sources, partsSourceID), "the import the failed load read is available")

	// The span starts at unit 15 and ends at 55: 8 units for the comment, whose emoji is two, 1 for the space
	// and 31 for the declaration.
	var ranges [][2]uint32
	for _, d := range snapshot.LSPDiagnostics {
		if d.Diagnostic.Code != nil && d.Diagnostic.Code.Value == "E_NO_PRIMARY_KEY" {
			ranges = append(ranges, [2]uint32{d.Diagnostic.Range.Start.Character, d.Diagnostic.Range.End.Character})
		}
	}
	assert.Equal(t, [][2]uint32{{24, 55}}, ranges, "the missing-key diagnostic's range in the import")
}

func TestSources_DiskFallback(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()

	utilsPath := filepath.Join(tmpDir, "utils.yammm")
	utilsContent := `schema "utils" type Helper { value String primary }`
	err := os.WriteFile(utilsPath, []byte(utilsContent), 0o600)
	require.NoError(t, err, "failed to write utils file")

	mainPath := filepath.Join(tmpDir, "main.yammm")
	mainContent := `schema "main" import "./utils" type Service extends utils.Helper { name String }`
	err = os.WriteFile(mainPath, []byte(mainContent), 0o600)
	require.NoError(t, err, "failed to write main file")

	// utils is on disk only.
	overlays := map[string][]byte{
		mainPath: []byte(mainContent),
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	analyzer := NewAnalyzer(logger)

	ctx := t.Context()
	snapshot, err := analyzePaths(ctx, t, analyzer, mainPath, overlays, tmpDir, true)
	require.NoError(t, err, "Analyze() error")
	require.NotNil(t, snapshot, "Analyze() returned nil snapshot")

	if snapshot.Schema.IsZero() {
		for issue := range snapshot.Result.Issues() {
			t.Logf("Diagnostic: %v", issue)
		}
		require.False(t, snapshot.Schema.IsZero(), "snapshot.Schema is the zero Schema: the disk fallback can have failed")
	}
	if diagtest.Err(snapshot.Result) != nil {
		for issue := range snapshot.Result.Issues() {
			t.Logf("Issue: %v", issue)
		}
		require.NoError(t, diagtest.Err(snapshot.Result), "Result should be OK - import resolution from disk should succeed")
	}

	serviceType, ok := snapshot.Schema.Type("Service")
	require.True(t, ok, "Service type should exist")

	supers := slices.Collect(serviceType.SuperTypes())
	require.NotEmpty(t, supers, "Service should inherit from utils.Helper")
	assert.Equal(t, "Helper", supers[0].Name(), "Parent type name")

	// The read set holds each import's identity: the on-disk spelling.
	utilsIdentity := spelledSourceID(t, utilsPath)
	assert.True(t, snapshot.Reads(utilsIdentity), "the snapshot should read %s", utilsIdentity)
	assert.True(t, snapshot.ReadsDisk(), "the import was read from disk")
}

func TestAnalyzer_MultiOpenDocs_CorrectEntrySelection(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()

	aPath := filepath.Join(tmpDir, "a_types.yammm")
	aContent := `schema "ATypes"
type TypeA {
    id String primary
}`
	err := os.WriteFile(aPath, []byte(aContent), 0o600)
	require.NoError(t, err, "failed to write a_types.yammm")

	bPath := filepath.Join(tmpDir, "b_main.yammm")
	bContent := `schema "BMain"
import "./a_types" as types
type TypeB {
    name String primary
}`
	err = os.WriteFile(bPath, []byte(bContent), 0o600)
	require.NoError(t, err, "failed to write b_main.yammm")

	overlays := map[string][]byte{
		aPath: []byte(aContent),
		bPath: []byte(bContent),
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	analyzer := NewAnalyzer(logger)
	ctx := t.Context()

	// a_types sorts first, and b_main is the entry.
	snapshot, err := analyzePaths(ctx, t, analyzer, bPath, overlays, tmpDir, true)
	require.NoError(t, err, "Analyze() error")
	require.NotNil(t, snapshot, "Analyze() returned nil snapshot")

	require.False(t, snapshot.Schema.IsZero(), "snapshot.Schema is the zero Schema")

	assert.Equal(t, "BMain", snapshot.Schema.Name(), "explicit entry should be used, not lexicographic")

	_, ok := snapshot.Schema.Type("TypeB")
	assert.True(t, ok, "TypeB should exist (from entry file)")
}

func TestAnalyze_PartialSnapshotOnLoadError(t *testing.T) {
	t.Parallel()
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	analyzer := NewAnalyzer(logger)

	overlays := map[string][]byte{
		"/test/entry.yammm": []byte("schema \"test\"\nimport \"missing.yammm\"\ntype Foo {\n}\n"),
	}

	snapshot, err := analyzePaths(t.Context(), t, analyzer, "/test/entry.yammm", overlays, "", true)
	assert.NotNil(t, snapshot, "partial snapshot should be returned on load error")
	if snapshot != nil {
		assert.NotEmpty(t, snapshot.LSPDiagnostics, "partial snapshot should contain diagnostics")
	}
	_ = err
}

// The URI is written from the file's host path, percent-encoded.
func TestConvertDiagnostics_AClosedImportIsNamedByItsFilesURI(t *testing.T) {
	t.Parallel()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	dep := filepath.Join(dir, "my dep.yammm")
	require.NoError(t, os.WriteFile(dep, []byte("schema \"dep\"\n\ntype T {\n\tid String primary\n\tx Missing\n}\n"), 0o600))
	entry := filepath.Join(dir, "main.yammm")
	text := []byte("schema \"main\"\n\nimport \"./my dep\" as d\n\ntype U extends d.T {\n}\n")

	snapshot, _ := analyzePaths(t.Context(), t, NewAnalyzer(nil), entry, map[string][]byte{entry: text}, dir, true)
	require.NotNil(t, snapshot)
	want := lsputil.PathToURI(dep)
	require.Contains(t, want, "my%20dep.yammm")
	var uris []string
	for _, d := range snapshot.LSPDiagnostics {
		uris = append(uris, d.URI)
	}
	assert.Contains(t, uris, want)
}

// The issue is shown at 0:0. An identity's text is never written as a URI.
func TestConvertDiagnostics_AnIssueInASourceWithNoURIIsTheEntrys(t *testing.T) {
	t.Parallel()
	nowhere, err := location.NewSourceID("test:/a.yammm")
	require.NoError(t, err)
	span := location.Span{Source: nowhere, Start: location.Position{Line: 2, Column: 1}, End: location.Position{Line: 2, Column: 2}}
	collector := diag.NewCollector(diag.NoLimit)
	collector.Collect(diag.NewIssue(diag.Error, schema.E_DUPLICATE_TYPE, "collides").
		WithSpan(span).WithRelated(diag.RelatedInfo{Span: span, Message: "there"}).Build())

	entry := Document{URI: "file:///client/entry.yammm"}
	snapshot, _ := NewAnalyzer(nil).SnapshotForResult(entry, []Document{entry}, collector.Result())
	require.Len(t, snapshot.LSPDiagnostics, 1)
	got := snapshot.LSPDiagnostics[0]
	assert.Equal(t, entry.URI, got.URI)
	assert.Equal(t, protocol.Range{}, got.Diagnostic.Range)
	assert.Empty(t, got.Diagnostic.RelatedInformation)
}

// spelledSourceID returns the identity of path's on-disk spelling, which [yammmtest.DiskSpelling] reads
// without the location package's resolver.
func spelledSourceID(t *testing.T, path string) location.SourceID {
	t.Helper()
	spelled, err := yammmtest.DiskSpelling(path)
	if err != nil {
		t.Fatalf("DiskSpelling(%q): %v", path, err)
	}
	id, err := location.SourceIDFromPath(spelled)
	if err != nil {
		t.Fatalf("SourceIDFromPath(%q): %v", spelled, err)
	}
	return id
}

func hasSource(texts *lsputil.Texts, id location.SourceID) bool {
	_, ok := texts.ContentBySource(id)
	return ok
}

// The issue may have no place of its own, and a related location in a source with no URI is dropped.
func TestConvertDiagnostics_ARelatedLocationKeepsItsOwnPlace(t *testing.T) {
	t.Parallel()
	entryID, err := location.NewSourceID("test:/entry.yammm")
	require.NoError(t, err)
	nowhere, err := location.NewSourceID("test:/nowhere.yammm")
	require.NoError(t, err)
	inEntry := location.Span{Source: entryID, Start: location.Position{Line: 1, Column: 1}, End: location.Position{Line: 1, Column: 2}}
	inNowhere := location.Span{Source: nowhere, Start: location.Position{Line: 2, Column: 1}, End: location.Position{Line: 2, Column: 2}}
	collector := diag.NewCollector(diag.NoLimit)
	collector.Collect(diag.NewIssue(diag.Error, schema.E_DUPLICATE_TYPE, "placed, related nowhere").
		WithSpan(inEntry).WithRelated(diag.RelatedInfo{Span: inNowhere, Message: "there"}).Build())
	collector.Collect(diag.NewIssue(diag.Error, schema.E_DUPLICATE_TYPE, "no place, related in the entry").
		WithRelated(diag.RelatedInfo{Span: inEntry, Message: "here"}).Build())

	entry := Document{URI: "file:///client/entry.yammm", ID: entryID, Key: "/client/entry.yammm"}
	snapshot, _ := NewAnalyzer(nil).SnapshotForResult(entry, []Document{entry}, collector.Result())
	require.Len(t, snapshot.LSPDiagnostics, 2)
	for _, d := range snapshot.LSPDiagnostics {
		switch d.Diagnostic.Message {
		case "placed, related nowhere":
			assert.Empty(t, d.Diagnostic.RelatedInformation, "a related location in a source with no URI")
		case "no place, related in the entry":
			require.Len(t, d.Diagnostic.RelatedInformation, 1)
			assert.Equal(t, entry.URI, d.Diagnostic.RelatedInformation[0].Location.URI)
			assert.Equal(t, "here", d.Diagnostic.RelatedInformation[0].Message)
		}
	}
}
