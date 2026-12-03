package analysis

import (
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/yammmtest/sourcetest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"

	"github.com/simon-lentz/yammm/internal/lsp/internal/lsputil"
	"github.com/simon-lentz/yammm/internal/lsp/internal/protocol"
	"github.com/simon-lentz/yammm/internal/lsp/internal/symbols"
)

func TestNewAnalyzer(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	analyzer := NewAnalyzer(logger)

	require.NotNil(t, analyzer, "NewAnalyzer() returned nil")
}

func TestSnapshot_Fields(t *testing.T) {
	t.Parallel()

	// Test that Snapshot fields are properly initialized
	snapshot := &Snapshot{
		CreatedAt:       time.Now(),
		EntrySourceID:   sourcetest.ID("test://file.yammm"),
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

	// Test URIDiagnostic structure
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

	sourceID := sourcetest.ID("test://file.yammm")
	span := location.Span{Source: sourceID, Start: location.Position{Line: 10, Column: 5}, End: location.Position{Line: 10, Column: 5}}

	symbol := symbols.Symbol{
		Name:       "Person",
		Kind:       symbols.SymbolType,
		SourceID:   sourceID,
		Range:      span,
		Selection:  span,
		ParentName: "",
		Detail:     "type Person",
	}

	assert.Equal(t, "Person", symbol.Name)
	assert.Equal(t, symbols.SymbolType, symbol.Kind)
	assert.Equal(t, "type Person", symbol.Detail)
}

// Critical Test Gates: LSP Overlay and Registry Contracts
// These tests validate critical contracts for the LSP overlay and registry.
func TestOverlayPrecedenceOverDisk(t *testing.T) {
	// Validates overlay content wins over disk content.
	// Given: disk file contains schema "DiskVersion"
	// And: overlay provides different content for the same path
	// Then: analysis uses overlay content, not disk content
	t.Parallel()

	tmpDir := t.TempDir()

	// Create a file on disk with "DiskVersion"
	diskPath := filepath.Join(tmpDir, "main.yammm")
	diskContent := `schema "DiskVersion" type DiskType { id String primary }`
	err := os.WriteFile(diskPath, []byte(diskContent), 0o600)
	require.NoError(t, err, "failed to write disk file")

	// Create overlay with different content "OverlayVersion"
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

	// Verify the overlay content was used, not disk content
	require.False(t, snapshot.Schema.IsZero(), "snapshot.Schema is the zero Schema")
	assert.Equal(t, "OverlayVersion", snapshot.Schema.Name(), "overlay should win over disk")

	// Verify the type from overlay exists
	_, ok := snapshot.Schema.Type("OverlayType")
	assert.True(t, ok, "OverlayType should exist (from overlay content)")
	_, ok = snapshot.Schema.Type("DiskType")
	assert.False(t, ok, "DiskType should NOT exist (disk content should be ignored)")
}

func TestOverlayWithSymlinkPath_StillOverridesDisk(t *testing.T) {
	// Regression test: overlay provided under non-canonical path (via symlink)
	// should still take precedence over disk content.
	//
	// This validates that the loader's key canonicalization works correctly:
	// even if the overlay key uses a symlink path, the content should be found
	// and used instead of falling back to disk.
	//
	// Given: disk file at real/main.yammm with "DiskVersion"
	// And: symlink link -> real
	// And: overlay uses symlink path link/main.yammm with "OverlayVersion"
	// Then: analysis uses overlay content, not disk content
	t.Parallel()

	tmpDir := t.TempDir()

	// Create the real directory and file
	realDir := filepath.Join(tmpDir, "real")
	require.NoError(t, os.MkdirAll(realDir, 0o750), "failed to create real dir")

	realPath := filepath.Join(realDir, "main.yammm")
	diskContent := `schema "DiskVersion" type DiskType { id String primary }`
	require.NoError(t, os.WriteFile(realPath, []byte(diskContent), 0o600), "failed to write disk file")

	// Create symlink: link -> real
	linkDir := filepath.Join(tmpDir, "link")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Skipf("symlinks not supported: %v", err)
	}

	// Use the symlink path (non-canonical) for overlay
	symlinkPath := filepath.Join(linkDir, "main.yammm")

	// Verify symlink path differs from real path
	resolvedPath, err := filepath.EvalSymlinks(symlinkPath)
	require.NoError(t, err, "failed to resolve symlink")
	if resolvedPath == symlinkPath {
		t.Skip("symlink path equals resolved path; test not meaningful on this filesystem")
	}

	// Create overlay with different content using the SYMLINK path (non-canonical)
	overlayContent := `schema "OverlayVersion" type OverlayType { name String primary }`
	overlays := map[string][]byte{
		symlinkPath: []byte(overlayContent),
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	analyzer := NewAnalyzer(logger)

	ctx := t.Context()
	// Use symlink path as entry too (matches how workspace would call this)
	snapshot, err := analyzePaths(ctx, t, analyzer, symlinkPath, overlays, linkDir, true)
	require.NoError(t, err, "Analyze() error")
	require.NotNil(t, snapshot, "Analyze() returned nil snapshot")

	// Verify the overlay content was used, not disk content
	require.False(t, snapshot.Schema.IsZero(), "snapshot.Schema is the zero Schema")
	assert.Equal(t, "OverlayVersion", snapshot.Schema.Name(), "overlay via symlink path should win")

	// Verify the type from overlay exists
	_, ok := snapshot.Schema.Type("OverlayType")
	assert.True(t, ok, "OverlayType should exist (from overlay content)")
	_, ok = snapshot.Schema.Type("DiskType")
	assert.False(t, ok, "DiskType should NOT exist (overlay should override disk even via symlink)")
}

func TestSources_PopulatesSourceRegistry(t *testing.T) {
	// Validates the loader populates the source registry for all files in
	// the import closure.
	// Given: entry file that imports another file
	// And: imported file exists on disk (not in sources map)
	// Then: registry contains both entry and imported file
	// And: LineStartByte works for imported file (enables UTF-16 conversion)
	t.Parallel()

	tmpDir := t.TempDir()

	// Create imported file on disk
	partsPath := filepath.Join(tmpDir, "parts.yammm")
	partsContent := `schema "parts" type Wheel { id String primary diameter Integer }`
	err := os.WriteFile(partsPath, []byte(partsContent), 0o600)
	require.NoError(t, err, "failed to write parts file")

	// Create main file on disk too (for reference)
	mainPath := filepath.Join(tmpDir, "main.yammm")
	mainContent := `schema "main" import "./parts" type Car { vin String primary --> WHEELS (many) parts.Wheel }`
	err = os.WriteFile(mainPath, []byte(mainContent), 0o600)
	require.NoError(t, err, "failed to write main file")

	// Provide main in overlay using absolute path (parts is on disk only)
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
	// The closure-population contract below holds for completed loads; a
	// fixture invalidated by a future schema-contract tightening must fail
	// here rather than weaken the registry assertions.
	require.NoError(t, diagtest.Err(snapshot.Result),
		"fixture must load cleanly: %v", diagtest.Err(snapshot.Result))

	// Verify registry contains the entry file
	mainSourceID := spelledSourceID(t, mainPath)
	assert.True(t, hasSource(snapshot.Sources, mainSourceID), "registry should contain main file: %s", mainSourceID)

	// Verify registry contains the imported file
	partsSourceID := spelledSourceID(t, partsPath)
	assert.True(t, hasSource(snapshot.Sources, partsSourceID), "registry should contain imported file: %s", partsSourceID)

	// Verify LineStartByte works for imported file (critical for UTF-16 conversion)
	offset, ok := snapshot.Sources.LineStartByte(partsSourceID, 1)
	assert.True(t, ok, "LineStartByte() should return true for imported file")
	assert.Equal(t, 0, offset, "LineStartByte(1) should be 0 (first line starts at byte 0)")
}

// TestSources_FailedLoadKeepsEverySourceItRead holds the failure-path
// registry contract: when the load produces no schema, the registry still
// holds the overlays and every file the load read, so a diagnostic in an
// imported file converts from that file's content. The import's type starts
// at a comment that holds a rune outside the Basic Multilingual Plane. A count
// of runes leaves the range's start at 15 and puts its end at 54, one UTF-16
// unit short of 55.
func TestSources_FailedLoadKeepsEverySourceItRead(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()

	// The imported file is INVALID (no primary key), so the load fails
	// after reading it from disk.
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

	// The registry keys an overlay by the loader's identity for it: the
	// identity of the file's on-disk spelling.
	mainSourceID := spelledSourceID(t, mainPath)
	partsSourceID := spelledSourceID(t, partsPath)
	assert.True(t, hasSource(snapshot.Sources, mainSourceID), "overlay content stays available")
	assert.True(t, hasSource(snapshot.Sources, partsSourceID), "the import the failed load read is available")

	// The type's span runs from "type", after `schema "parts" ` and the
	// comment, to the closing brace: 15 units, then 3 + 2 + 3 for the comment,
	// whose emoji is two units, 1 for the space after it, and 31 for the
	// declaration.
	var ranges [][2]uint32
	for _, d := range snapshot.LSPDiagnostics {
		if d.Diagnostic.Code != nil && d.Diagnostic.Code.Value == "E_NO_PRIMARY_KEY" {
			ranges = append(ranges, [2]uint32{d.Diagnostic.Range.Start.Character, d.Diagnostic.Range.End.Character})
		}
	}
	assert.Equal(t, [][2]uint32{{24, 55}}, ranges, "the missing-key diagnostic's range in the import")
}

func TestSources_DiskFallback(t *testing.T) {
	// Validates that imports not in the overlay are resolved from disk
	// and participate in diagnostics.
	// Given: sources map with only the entry file
	// Then: imports not in the map are resolved from disk
	// And: types from disk imports are accessible
	t.Parallel()

	tmpDir := t.TempDir()

	// Create imported file on disk with a type
	utilsPath := filepath.Join(tmpDir, "utils.yammm")
	utilsContent := `schema "utils" type Helper { value String primary }`
	err := os.WriteFile(utilsPath, []byte(utilsContent), 0o600)
	require.NoError(t, err, "failed to write utils file")

	// Create main file on disk too (for reference)
	mainPath := filepath.Join(tmpDir, "main.yammm")
	mainContent := `schema "main" import "./utils" type Service extends utils.Helper { name String }`
	err = os.WriteFile(mainPath, []byte(mainContent), 0o600)
	require.NoError(t, err, "failed to write main file")

	// Provide only main in overlay - utils should be resolved from disk
	overlays := map[string][]byte{
		mainPath: []byte(mainContent),
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	analyzer := NewAnalyzer(logger)

	ctx := t.Context()
	snapshot, err := analyzePaths(ctx, t, analyzer, mainPath, overlays, tmpDir, true)
	require.NoError(t, err, "Analyze() error")
	require.NotNil(t, snapshot, "Analyze() returned nil snapshot")

	// Verify schema loaded successfully (no errors means disk fallback worked)
	if snapshot.Schema.IsZero() {
		// Print diagnostics for debugging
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

	// Verify the Service type exists and extends Helper (from disk)
	serviceType, ok := snapshot.Schema.Type("Service")
	require.True(t, ok, "Service type should exist")

	// Verify inheritance resolved correctly (confirms disk file was loaded)
	// Use SuperTypes() which returns resolved parent types
	supers := slices.Collect(serviceType.SuperTypes())
	require.NotEmpty(t, supers, "Service should inherit from utils.Helper")
	// The resolved parent should be "Helper" from the utils schema
	assert.Equal(t, "Helper", supers[0].Name(), "Parent type name")

	// Imports holds each import's identity: the on-disk spelling.
	utilsIdentity := spelledSourceID(t, utilsPath)
	assert.True(t, slices.Contains(snapshot.Imports, utilsIdentity),
		"Imports should include %s; got %v", utilsIdentity, snapshot.Imports)
}

func TestAnalyzer_MultiOpenDocs_CorrectEntrySelection(t *testing.T) {
	// Tests that when multiple documents are open (as overlays), the analyzer
	// uses the explicitly requested entry path rather than selecting by
	// lexicographic order.
	//
	// This validates the fix for the analyzer entry selection issue where
	// SourcesWithEntry is used to specify the exact entry file.
	t.Parallel()

	tmpDir := t.TempDir()

	// Create two schema files on disk
	// File A (lexicographically first): a_types.yammm
	aPath := filepath.Join(tmpDir, "a_types.yammm")
	aContent := `schema "ATypes"
type TypeA {
    id String primary
}`
	err := os.WriteFile(aPath, []byte(aContent), 0o600)
	require.NoError(t, err, "failed to write a_types.yammm")

	// File B (lexicographically second): b_main.yammm
	bPath := filepath.Join(tmpDir, "b_main.yammm")
	bContent := `schema "BMain"
import "./a_types" as types
type TypeB {
    name String primary
}`
	err = os.WriteFile(bPath, []byte(bContent), 0o600)
	require.NoError(t, err, "failed to write b_main.yammm")

	// Simulate both files being open with overlays (same content as disk)
	overlays := map[string][]byte{
		aPath: []byte(aContent),
		bPath: []byte(bContent),
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	analyzer := NewAnalyzer(logger)
	ctx := t.Context()

	// Analyze requesting b_main.yammm as entry (even though a_types is lexicographically first)
	snapshot, err := analyzePaths(ctx, t, analyzer, bPath, overlays, tmpDir, true)
	require.NoError(t, err, "Analyze() error")
	require.NotNil(t, snapshot, "Analyze() returned nil snapshot")

	// Verify the correct entry was used
	require.False(t, snapshot.Schema.IsZero(), "snapshot.Schema is the zero Schema")

	// The schema name should be "BMain", not "ATypes"
	// If lexicographic selection was used, it would incorrectly be "ATypes"
	assert.Equal(t, "BMain", snapshot.Schema.Name(), "explicit entry should be used, not lexicographic")

	// TypeB should exist in the schema
	_, ok := snapshot.Schema.Type("TypeB")
	assert.True(t, ok, "TypeB should exist (from entry file)")
}

func TestAnalyze_PartialSnapshotOnLoadError(t *testing.T) {
	t.Parallel()
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	analyzer := NewAnalyzer(logger)

	// Schema that imports a non-existent file — triggers load error but partial result
	overlays := map[string][]byte{
		"/test/entry.yammm": []byte("schema \"test\"\nimport \"missing.yammm\"\ntype Foo {\n}\n"),
	}

	snapshot, err := analyzePaths(t.Context(), t, analyzer, "/test/entry.yammm", overlays, "", true)
	// Should get both a snapshot (with diagnostics) and an error
	assert.NotNil(t, snapshot, "partial snapshot should be returned on load error")
	if snapshot != nil {
		assert.NotEmpty(t, snapshot.LSPDiagnostics, "partial snapshot should contain diagnostics")
	}
	// Note: err may or may not be non-nil depending on yammm's load behavior.
	// The important thing is that we get a usable snapshot either way.
	_ = err
}

// A diagnostic in an import no document holds goes out under the URI written
// from its file's host path, percent-encoded.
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

// An issue in a source with neither an open document nor a file is the
// entry's, at 0:0, and a related location there is left out: an identity's
// text is never written as a URI.
func TestConvertDiagnostics_AnIssueInASourceWithNoURIIsTheEntrys(t *testing.T) {
	t.Parallel()
	nowhere, err := location.NewSourceID("test:/a.yammm")
	require.NoError(t, err)
	span := location.Span{Source: nowhere, Start: location.Position{Line: 2, Column: 1}, End: location.Position{Line: 2, Column: 2}}
	collector := diag.NewCollector(diag.NoLimit)
	collector.Collect(diag.NewIssue(diag.Error, diag.E_DUPLICATE_TYPE, "collides").
		WithSpan(span).WithRelated(diag.RelatedInfo{Span: span, Message: "there"}).Build())

	entry := Document{URI: "file:///client/entry.yammm"}
	snapshot, _ := NewAnalyzer(nil).SnapshotForResult(entry, []Document{entry}, collector.Result())
	require.Len(t, snapshot.LSPDiagnostics, 1)
	got := snapshot.LSPDiagnostics[0]
	assert.Equal(t, entry.URI, got.URI)
	assert.Equal(t, protocol.Range{}, got.Diagnostic.Range)
	assert.Empty(t, got.Diagnostic.RelatedInformation)
}

// spelledSourceID returns the identity of path's on-disk spelling, which
// [yammmtest.DiskSpelling] reads without the location package's resolver.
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

// A related location is published under its own source's URI, whether or not
// the issue has a place, and a related location in a source with no URI is
// dropped.
func TestConvertDiagnostics_ARelatedLocationKeepsItsOwnPlace(t *testing.T) {
	t.Parallel()
	entryID, err := location.NewSourceID("test:/entry.yammm")
	require.NoError(t, err)
	nowhere, err := location.NewSourceID("test:/nowhere.yammm")
	require.NoError(t, err)
	inEntry := location.Span{Source: entryID, Start: location.Position{Line: 1, Column: 1}, End: location.Position{Line: 1, Column: 2}}
	inNowhere := location.Span{Source: nowhere, Start: location.Position{Line: 2, Column: 1}, End: location.Position{Line: 2, Column: 2}}
	collector := diag.NewCollector(diag.NoLimit)
	collector.Collect(diag.NewIssue(diag.Error, diag.E_DUPLICATE_TYPE, "placed, related nowhere").
		WithSpan(inEntry).WithRelated(diag.RelatedInfo{Span: inNowhere, Message: "there"}).Build())
	collector.Collect(diag.NewIssue(diag.Error, diag.E_DUPLICATE_TYPE, "no place, related in the entry").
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
