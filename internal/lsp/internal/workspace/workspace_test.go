package workspace

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/hostpath"

	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/lsp/internal/protocol"
	"github.com/simon-lentz/yammm/internal/lsp/internal/testutil"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"

	"github.com/simon-lentz/yammm/internal/lsp/internal/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/internal/docstate"
	"github.com/simon-lentz/yammm/internal/lsp/internal/lsputil"
	"github.com/simon-lentz/yammm/internal/lsp/internal/markdown"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestURIToPath_Valid(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		uri  string
		want string
	}{
		{"simple path", "file:///foo/bar.yammm", "/foo/bar.yammm"},
		{"path with spaces (encoded)", "file:///foo/bar%20baz.yammm", "/foo/bar baz.yammm"},
		{"nested path", "file:///a/b/c/d/e.yammm", "/a/b/c/d/e.yammm"},
		{"root path", "file:///schema.yammm", "/schema.yammm"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			uri := yammmtest.FileURI(strings.TrimPrefix(tt.uri, "file://"))
			got, err := lsputil.URIToPath(uri)
			require.NoError(t, err, "lsputil.URIToPath(%q)", uri)
			assert.Equal(t, yammmtest.HostAbs(tt.want), got, "lsputil.URIToPath(%q)", uri)
		})
	}
}

func TestURIToPath_InvalidScheme(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		uri  string
	}{
		{"http scheme", "http://example.com/foo.yammm"},
		{"https scheme", "https://example.com/foo.yammm"},
		{"no scheme", "/foo/bar.yammm"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := lsputil.URIToPath(tt.uri)
			assert.Error(t, err, "lsputil.URIToPath(%q) should return error", tt.uri)
		})
	}
}

func TestURIToPath_InvalidURI(t *testing.T) {
	t.Parallel()

	_, err := lsputil.URIToPath("file://[::1%eth0/bad")
	assert.Error(t, err, "lsputil.URIToPath(malformed URI) should return error")
}

func TestPathToURI_Absolute(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		path string
		want string
	}{
		{"simple path", "/foo/bar.yammm", "file:///foo/bar.yammm"},
		{"path with spaces", "/foo/bar baz.yammm", "file:///foo/bar%20baz.yammm"},
		{"nested path", "/a/b/c/d.yammm", "file:///a/b/c/d.yammm"},
		{"root file", "/schema.yammm", "file:///schema.yammm"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := yammmtest.HostAbs(tt.path)
			got := lsputil.PathToURI(path)
			assert.Equal(t, yammmtest.FileURI(strings.TrimPrefix(tt.want, "file://")), got, "lsputil.PathToURI(%q)", path)
		})
	}
}

func TestURIPathRoundtrip(t *testing.T) {
	t.Parallel()

	paths := []string{
		"/foo/bar.yammm",
		"/home/user/project/schema.yammm",
		"/tmp/test.yammm",
	}

	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			host := yammmtest.HostAbs(path)
			uri := lsputil.PathToURI(host)
			got, err := lsputil.URIToPath(uri)
			require.NoError(t, err, "lsputil.URIToPath(lsputil.PathToURI(%q))", host)
			assert.Equal(t, host, got, "roundtrip(%q)", host)
		})
	}
}

func TestNewWorkspace(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	cfg := Config{}
	ws := newTestWorkspace(t, logger, cfg)

	require.NotNil(t, ws, "NewWorkspace() returned nil")
}

func TestWorkspace_DocumentLifecycle(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ws := newTestWorkspace(t, logger, Config{})

	uri := "file:///test/schema.yammm"
	text := "type Person { name: String }"

	ws.documentOpened(uri, 1, text)

	doc := ws.GetDocumentSnapshot(uri)
	require.NotNil(t, doc, "GetDocumentSnapshot() returned nil after open")
	assert.Equal(t, 1, doc.Version)
	assert.Equal(t, text, doc.Text)

	newText := "type Person { name: String, age: Integer }"
	ws.documentChanged(uri, 2, newText)

	doc = ws.GetDocumentSnapshot(uri)
	require.NotNil(t, doc, "GetDocumentSnapshot() returned nil after change")
	assert.Equal(t, 2, doc.Version)
	assert.Equal(t, newText, doc.Text)

	ws.mu.Lock()
	delete(ws.docs.Open, uri)
	ws.mu.Unlock()

	doc = ws.GetDocumentSnapshot(uri)
	assert.Nil(t, doc, "GetDocumentSnapshot() should return nil after close")
}

func TestWorkspace_documentOpened_InvalidURI(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ws := newTestWorkspace(t, logger, Config{})

	ws.documentOpened("http://invalid", 1, "content")

	doc := ws.GetDocumentSnapshot("http://invalid")
	assert.Nil(t, doc, "GetDocumentSnapshot() should return nil for invalid URI")
}

func TestDocumentOpened_OpensARefusedPath(t *testing.T) {
	t.Parallel()

	uri := lsputil.PathToURI(filepath.Join(t.TempDir(), "caf\xff.yammm"))
	path, err := lsputil.URIToPath(uri)
	require.NoError(t, err)
	_, err = hostpath.Resolve(path)
	require.ErrorIs(t, err, location.ErrInvalidUTF8Path, "the resolver must refuse %q", path)

	ws := newTestWorkspace(t, quietLogger(), Config{})
	ws.documentOpened(uri, 1, "content")

	doc := ws.GetDocumentSnapshot(uri)
	require.NotNil(t, doc, "a document whose path the resolver refuses must still be open")
	assert.Equal(t, "content", doc.Text)
}

func TestWorkspace_DocumentChanged_NotOpen(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ws := newTestWorkspace(t, logger, Config{})

	ws.documentChanged("file:///not/open.yammm", 1, "content")

	doc := ws.GetDocumentSnapshot("file:///not/open.yammm")
	assert.Nil(t, doc, "GetDocumentSnapshot() should return nil for document never opened")
}

func TestWorkspace_FindModuleRoot_Configured(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ws := newTestWorkspace(t, logger, Config{ModuleRoot: yammmtest.HostAbs("/configured/root")})

	got, origin := mustFindRoot(t, ws, yammmtest.HostAbs("/any/path/file.yammm"))
	assert.Equal(t, yammmtest.HostAbs("/configured/root"), got)
	assert.Equal(t, diag.ModuleRootExplicit, origin)
}

func TestWorkspace_FindModuleRoot_Fallback(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ws := newTestWorkspace(t, logger, Config{})

	got, origin := mustFindRoot(t, ws, yammmtest.HostAbs("/unrelated/path/file.yammm"))
	assert.Equal(t, yammmtest.HostAbs("/unrelated/path"), got)
	assert.Equal(t, diag.ModuleRootDefault, origin)
}

func TestWorkspace_LatestSnapshot(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ws := newTestWorkspace(t, logger, Config{})

	snap := ws.LatestSnapshot("file:///test.yammm")
	assert.Nil(t, snap, "LatestSnapshot() should return nil when no snapshot exists")

	ws.mu.Lock()
	ws.snapshots["file:///test.yammm"] = &analysis.Snapshot{
		CreatedAt:    time.Now(),
		EntryVersion: 1,
	}
	ws.mu.Unlock()

	snap = ws.LatestSnapshot("file:///test.yammm")
	require.NotNil(t, snap, "LatestSnapshot() should return snapshot after adding")
	assert.Equal(t, 1, snap.EntryVersion)
}

func TestWorkspace_CancelPendingAnalysis(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ws := newTestWorkspace(t, logger, Config{})

	uri := "file:///test.yammm"

	ws.sched.debounceMu.Lock()
	cancelCalled := false
	ws.sched.debounces[uri] = &debounceEntry{
		timer:  time.NewTimer(1 * time.Hour),
		cancel: func() { cancelCalled = true },
	}
	ws.sched.debounceMu.Unlock()

	ws.cancelPendingAnalysis(uri)

	ws.sched.debounceMu.Lock()
	_, hasEntry := ws.sched.debounces[uri]
	ws.sched.debounceMu.Unlock()

	assert.False(t, hasEntry, "cancelPendingAnalysis() should remove debounce entry")
	assert.True(t, cancelCalled, "cancelPendingAnalysis() should call cancel function")
}

func TestWorkspace_ConcurrentDocumentAccess(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ws := newTestWorkspace(t, logger, Config{})

	const numGoroutines = 50
	var wg sync.WaitGroup

	for i := range numGoroutines {
		wg.Go(func() {
			uri := "file:///test/file.yammm"
			ws.documentOpened(uri, i, "content")
			ws.documentChanged(uri, i+1, "new content")
		})
	}

	for range numGoroutines {
		wg.Go(func() {
			uri := "file:///test/file.yammm"
			_ = ws.GetDocumentSnapshot(uri)
			_ = ws.LatestSnapshot(uri)
		})
	}

	wg.Wait()
}

// The load is handed one key for both.
func TestResolveOpen_ALinkAndItsTargetShareTheHostPath(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	realPath := filepath.Join(tmpDir, "real.yammm")
	require.NoError(t, os.WriteFile(realPath, []byte("content"), 0o600))
	linkPath := filepath.Join(tmpDir, "link.yammm")
	if err := os.Symlink(realPath, linkPath); err != nil {
		t.Skip("symlinks not supported: " + err.Error())
	}
	want := mustDiskSpelling(t, realPath)

	ws := newTestWorkspace(t, quietLogger(), Config{})
	linkURI, realURI := lsputil.PathToURI(linkPath), lsputil.PathToURI(realPath)
	open, entry, err, ok := ws.resolveOpen([]docstate.Opened{{URI: linkURI}, {URI: realURI}}, realURI)
	require.True(t, ok)
	require.NoError(t, err)
	require.Len(t, open, 2)
	for _, doc := range open {
		assert.Equal(t, want, doc.Key, "the key of the document opened as %s", doc.URI)
	}
	assert.Equal(t, open[0].ID, entry.ID)
	assert.Equal(t, realURI, entry.URI)
}

func TestUpdateDeps_AddsReverseDeps(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ws := newTestWorkspace(t, logger, Config{})

	entryURI := "file:///main.yammm"
	imports := ids(t, "/parts.yammm", "/utils.yammm")

	ws.updateDeps(entryURI, imports)

	ws.mu.RLock()
	defer ws.mu.RUnlock()

	assert.Len(t, ws.deps.importsByEntry[entryURI], 2)

	partsURI := idOf(t, "/parts.yammm")
	utilsURI := idOf(t, "/utils.yammm")

	assert.Contains(t, ws.deps.reverseDeps[partsURI], entryURI)
	assert.Contains(t, ws.deps.reverseDeps[utilsURI], entryURI)
}

func TestUpdateDeps_ClearsOldDeps(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ws := newTestWorkspace(t, logger, Config{})

	entryURI := "file:///main.yammm"

	ws.updateDeps(entryURI, ids(t, "/parts.yammm"))

	ws.updateDeps(entryURI, ids(t, "/utils.yammm"))

	ws.mu.RLock()
	defer ws.mu.RUnlock()

	assert.Len(t, ws.deps.importsByEntry[entryURI], 1)

	partsURI := idOf(t, "/parts.yammm")
	assert.NotContains(t, ws.deps.reverseDeps, partsURI, "reverseDeps[%s] should be deleted (empty)", partsURI)

	utilsURI := idOf(t, "/utils.yammm")
	assert.Contains(t, ws.deps.reverseDeps[utilsURI], entryURI)
}

func TestUpdateDeps_ClearsAllOnNil(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ws := newTestWorkspace(t, logger, Config{})

	entryURI := "file:///main.yammm"

	ws.updateDeps(entryURI, ids(t, "/parts.yammm"))

	ws.updateDeps(entryURI, nil)

	ws.mu.RLock()
	defer ws.mu.RUnlock()

	assert.NotContains(t, ws.deps.importsByEntry, entryURI, "importsByEntry[%s] should be deleted", entryURI)

	partsURI := idOf(t, "/parts.yammm")
	assert.NotContains(t, ws.deps.reverseDeps, partsURI, "reverseDeps[%s] should be deleted", partsURI)
}

func TestUpdateDeps_MultipleEntries(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ws := newTestWorkspace(t, logger, Config{})

	entry1 := "file:///main1.yammm"
	entry2 := "file:///main2.yammm"

	ws.updateDeps(entry1, ids(t, "/parts.yammm"))
	ws.updateDeps(entry2, ids(t, "/parts.yammm"))

	ws.mu.RLock()

	partsURI := idOf(t, "/parts.yammm")
	assert.Len(t, ws.deps.reverseDeps[partsURI], 2)
	ws.mu.RUnlock()

	ws.updateDeps(entry1, nil)

	ws.mu.RLock()
	defer ws.mu.RUnlock()

	assert.Len(t, ws.deps.reverseDeps[partsURI], 1)
	assert.Contains(t, ws.deps.reverseDeps[partsURI], entry2)
}

// A diagnostic and its related location in the document both carry the URI the client sent.
func TestAnalyzeAndPublish_ALinkedDocumentPublishesUnderItsOwnURI(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	realDir := filepath.Join(tmpDir, "real")
	require.NoError(t, os.MkdirAll(realDir, 0o750))
	content := "schema \"test\"\n\ntype A {\n\tid String primary\n}\n\ntype A {\n\tid String primary\n}\n"
	realPath := filepath.Join(realDir, "schema.yammm")
	require.NoError(t, os.WriteFile(realPath, []byte(content), 0o600))
	linkPath := filepath.Join(tmpDir, "link.yammm")
	if err := os.Symlink(realPath, linkPath); err != nil {
		t.Skip("symlinks not supported: " + err.Error())
	}

	ws := newTestWorkspace(t, quietLogger(), Config{})
	collector := &testutil.NotificationCollector{}
	ws.SetNotifier(collector.Notify)
	linkURI := lsputil.PathToURI(linkPath)
	ws.OpenDocument(linkURI, 1, content)

	diags := collector.DiagnosticsFor(linkURI)
	require.NotEmpty(t, diags, "the duplicate type must be reported on the URI the client opened")
	var related int
	for _, d := range diags {
		for _, rel := range d.RelatedInformation {
			related++
			assert.Equal(t, linkURI, rel.Location.URI, "a related location in the open document")
		}
	}
	assert.NotZero(t, related, "the duplicate type must name its first declaration")
	assert.Empty(t, collector.DiagnosticsFor(lsputil.PathToURI(mustDiskSpelling(t, realPath))),
		"nothing is published under a URI the client did not send")
}

// mustFindRoot returns a file's module root and its origin, and fails the test on a discovery error.
func mustFindRoot(t *testing.T, ws *Workspace, path string) (root, origin string) {
	t.Helper()
	root, origin, err := ws.FindModuleRoot(path)
	require.NoError(t, err, "FindModuleRoot(%q)", path)
	return root, origin
}

// mustDiskSpelling returns path as the filesystem lists it, spelled by [yammmtest.DiskSpelling] without the
// location package's resolver.
func mustDiskSpelling(t *testing.T, path string) string {
	t.Helper()
	spelled, err := yammmtest.DiskSpelling(path)
	if err != nil {
		t.Fatalf("DiskSpelling(%q): %v", path, err)
	}
	return spelled
}

// spelledIdentity returns the identity of path's on-disk spelling, the form the workspace keys documents and
// imports by.
func spelledIdentity(t *testing.T, path string) string {
	t.Helper()
	spelled := mustDiskSpelling(t, path)
	id, err := location.SourceIDFromPath(spelled)
	if err != nil {
		t.Fatalf("SourceIDFromPath(%q): %v", spelled, err)
	}
	return id.String()
}

func newTestWorkspace(t *testing.T, logger *slog.Logger, cfg Config) *Workspace {
	t.Helper()
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	}
	ws := NewWorkspace(logger, cfg)
	t.Cleanup(ws.Shutdown)
	return ws
}

func mockDiagnostic(message string) protocol.Diagnostic {
	severity := protocol.DiagnosticSeverityError
	return protocol.Diagnostic{
		Range: protocol.Range{
			Start: protocol.Position{Line: 0, Character: 0},
			End:   protocol.Position{Line: 0, Character: 10},
		},
		Severity: &severity,
		Message:  message,
	}
}

func TestComputePublicationPlan_PerEntryIsolation(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ws := newTestWorkspace(t, logger, Config{})

	mainURI := "file:///main.yammm"
	partsURI := "file:///parts.yammm"
	otherURI := "file:///other.yammm"

	ws.documentOpened(mainURI, 1, "import parts")
	ws.documentOpened(otherURI, 1, "standalone")

	mainSnapshot := &analysis.Snapshot{
		CreatedAt:    time.Now(),
		EntryVersion: 1,
		LSPDiagnostics: []analysis.URIDiagnostic{
			{URI: mainURI, Diagnostic: mockDiagnostic("error in main")},
			{URI: partsURI, Diagnostic: mockDiagnostic("error in parts")},
		},
	}

	diagsByURI, staleURIs, _ := ws.computePublicationPlan(mainURI, mainSnapshot)

	assert.Len(t, diagsByURI, 2)
	assert.Empty(t, staleURIs, "staleURIs should be empty on first run")

	otherSnapshot := &analysis.Snapshot{
		CreatedAt:    time.Now(),
		EntryVersion: 1,
		LSPDiagnostics: []analysis.URIDiagnostic{
			{URI: otherURI, Diagnostic: mockDiagnostic("error in other")},
		},
	}

	diagsByURI, _, _ = ws.computePublicationPlan(otherURI, otherSnapshot)

	assert.Len(t, diagsByURI, 1)
	assert.Contains(t, diagsByURI, otherURI, "diagsByURI should contain other.yammm")

	// main's new analysis has no diagnostics, so main and parts are cleared and other is not.
	emptyMainSnapshot := &analysis.Snapshot{
		CreatedAt:      time.Now(),
		EntryVersion:   2,
		LSPDiagnostics: []analysis.URIDiagnostic{},
	}

	diagsByURI, staleURIs, _ = ws.computePublicationPlan(mainURI, emptyMainSnapshot)

	assert.Empty(t, diagsByURI, "diagsByURI should be empty")
	assert.Len(t, staleURIs, 2)

	ws.mu.RLock()
	otherPublished := ws.mapper.publishedByEntry[otherURI]
	ws.mu.RUnlock()

	assert.Contains(t, otherPublished, otherURI, "other.yammm should still be tracked in publishedByEntry")
}

func TestComputePublicationPlan_SharedImportMultipleEntries(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ws := newTestWorkspace(t, logger, Config{})

	mainURI := "file:///main.yammm"
	otherURI := "file:///other.yammm"
	sharedURI := "file:///shared.yammm"

	ws.documentOpened(mainURI, 1, "import shared")
	ws.documentOpened(otherURI, 1, "import shared")

	mainSnapshot := &analysis.Snapshot{
		CreatedAt:    time.Now(),
		EntryVersion: 1,
		LSPDiagnostics: []analysis.URIDiagnostic{
			{URI: mainURI, Diagnostic: mockDiagnostic("error in main")},
			{URI: sharedURI, Diagnostic: mockDiagnostic("error in shared via main")},
		},
	}
	ws.computePublicationPlan(mainURI, mainSnapshot)

	otherSnapshot := &analysis.Snapshot{
		CreatedAt:    time.Now(),
		EntryVersion: 1,
		LSPDiagnostics: []analysis.URIDiagnostic{
			{URI: otherURI, Diagnostic: mockDiagnostic("error in other")},
			{URI: sharedURI, Diagnostic: mockDiagnostic("error in shared via other")},
		},
	}
	ws.computePublicationPlan(otherURI, otherSnapshot)

	ws.mu.RLock()
	mainPublished := ws.mapper.publishedByEntry[mainURI]
	otherPublished := ws.mapper.publishedByEntry[otherURI]
	ws.mu.RUnlock()

	assert.Contains(t, mainPublished, sharedURI, "main should track shared.yammm")
	assert.Contains(t, otherPublished, sharedURI, "other should track shared.yammm")

	emptyMainSnapshot := &analysis.Snapshot{
		CreatedAt:      time.Now(),
		EntryVersion:   2,
		LSPDiagnostics: []analysis.URIDiagnostic{},
	}
	_, staleURIs, _ := ws.computePublicationPlan(mainURI, emptyMainSnapshot)

	staleSet := make(map[string]struct{})
	for _, u := range staleURIs {
		staleSet[u] = struct{}{}
	}
	assert.Contains(t, staleSet, mainURI, "main.yammm should be stale")
	assert.Contains(t, staleSet, sharedURI, "shared.yammm should be stale for main's entry")

	ws.mu.RLock()
	otherPublished = ws.mapper.publishedByEntry[otherURI]
	ws.mu.RUnlock()

	assert.Contains(t, otherPublished, sharedURI, "other should still track shared.yammm after main cleared")
}

func TestComputePublicationPlan_DocumentCloseClearsAllEntryURIs(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ws := newTestWorkspace(t, logger, Config{})

	mainURI := "file:///main.yammm"
	partsURI := "file:///parts.yammm"

	ws.documentOpened(mainURI, 1, "import parts")

	snapshot := &analysis.Snapshot{
		CreatedAt:    time.Now(),
		EntryVersion: 1,
		LSPDiagnostics: []analysis.URIDiagnostic{
			{URI: mainURI, Diagnostic: mockDiagnostic("error in main")},
			{URI: partsURI, Diagnostic: mockDiagnostic("error in parts")},
		},
	}
	ws.computePublicationPlan(mainURI, snapshot)

	ws.mu.RLock()
	published := ws.mapper.publishedByEntry[mainURI]
	ws.mu.RUnlock()

	assert.Len(t, published, 2)

	closeSnapshot := &analysis.Snapshot{
		CreatedAt:      time.Now(),
		EntryVersion:   2,
		LSPDiagnostics: nil,
	}
	_, staleURIs, _ := ws.computePublicationPlan(mainURI, closeSnapshot)

	assert.Len(t, staleURIs, 2)

	ws.mu.RLock()
	published = ws.mapper.publishedByEntry[mainURI]
	ws.mu.RUnlock()

	assert.Empty(t, published, "published should be empty after close")
}

// The change arrives under the symlink, and the entry imported the real path.
func TestWorkspace_FileChanged_SymlinkResolution(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	actualDir := tmpDir + "/actual"
	require.NoError(t, os.MkdirAll(actualDir, 0o750), "failed to create actual dir")

	actualParts := actualDir + "/parts.yammm"
	require.NoError(t, os.WriteFile(actualParts, []byte("schema \"parts\""), 0o600), "failed to write parts")

	linkedDir := tmpDir + "/linked"
	if err := os.Symlink(actualDir, linkedDir); err != nil {
		t.Skip("symlinks not supported: " + err.Error())
	}

	canonicalParts := spelledIdentity(t, actualParts)

	// The delay keeps the scheduled analysis from running.
	ws := newTestWorkspace(t, nil, Config{DebounceDelay: time.Hour})

	mainURI := "file:///main.yammm"
	ws.documentOpened(mainURI, 1, "import parts")
	ws.updateDeps(mainURI, ids(t, canonicalParts))

	linkedParts := linkedDir + "/parts.yammm"
	ws.FileChanged(lsputil.PathToURI(linkedParts), protocol.FileChangeTypeChanged)

	ws.sched.debounceMu.Lock()
	_, scheduled := ws.sched.debounces[mainURI]
	ws.sched.debounceMu.Unlock()
	require.True(t, scheduled,
		"FileChanged via symlinked path must schedule re-analysis of the dependent entry")

	ws.cancelPendingAnalysis(mainURI)
}

func TestWorkspace_FileChanged_CanonicalPathMatching(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ws := newTestWorkspace(t, logger, Config{})

	mainURI := "file:///main.yammm"
	ws.documentOpened(mainURI, 1, "content")

	canonicalPath := "/canonical/parts.yammm"
	ws.updateDeps(mainURI, ids(t, canonicalPath))

	canonicalURI := idOf(t, canonicalPath)

	ws.mu.RLock()
	deps := ws.deps.reverseDeps[canonicalURI]
	ws.mu.RUnlock()

	assert.Contains(t, deps, mainURI, "reverse deps should contain main for canonical URI")

	ws.mu.RLock()
	entries := make(map[string]struct{})
	for k := range ws.deps.reverseDeps[canonicalURI] {
		entries[k] = struct{}{}
	}
	ws.mu.RUnlock()

	assert.Contains(t, entries, mainURI, "canonical path lookup should find main.yammm")
}

func TestScheduleAnalysis_RescheduleWhilePending(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ws := newTestWorkspace(t, logger, Config{})

	uri := "file:///test.yammm"

	ws.scheduleAnalysis(uri)

	ws.sched.debounceMu.Lock()
	entry1 := ws.sched.debounces[uri]
	ws.sched.debounceMu.Unlock()

	require.NotNil(t, entry1, "first scheduleAnalysis should create entry")

	ws.scheduleAnalysis(uri)

	ws.sched.debounceMu.Lock()
	entry2 := ws.sched.debounces[uri]
	ws.sched.debounceMu.Unlock()

	require.NotNil(t, entry2, "second scheduleAnalysis should create entry")

	assert.NotSame(t, entry1, entry2, "second scheduleAnalysis should create a new entry, not reuse the old one")

	ws.cancelPendingAnalysis(uri)
}

func TestScheduleMarkdownAnalysis_RescheduleWhilePending(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ws := newTestWorkspace(t, logger, Config{})

	uri := "file:///test.md"

	ws.markdownDocumentOpened(uri, 1, "# Test\n\n```yammm\nschema \"test\"\n```\n")

	ws.scheduleMarkdownAnalysis(uri)

	ws.sched.debounceMu.Lock()
	entry1 := ws.sched.debounces[uri]
	ws.sched.debounceMu.Unlock()

	require.NotNil(t, entry1, "first scheduleMarkdownAnalysis should create entry")

	ws.scheduleMarkdownAnalysis(uri)

	ws.sched.debounceMu.Lock()
	entry2 := ws.sched.debounces[uri]
	ws.sched.debounceMu.Unlock()

	require.NotNil(t, entry2, "second scheduleMarkdownAnalysis should create entry")

	assert.NotSame(t, entry1, entry2, "second scheduleMarkdownAnalysis should create a new entry, not reuse the old one")

	ws.cancelPendingAnalysis(uri)
}

func TestComputeBraceDepths_CRLF(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		text string
		want []int
	}{
		{
			name: "LF only",
			text: "type Foo {\n  name string\n}",
			want: []int{1, 1, 0},
		},
		{
			name: "CRLF only",
			text: "type Foo {\r\n  name string\r\n}",
			want: []int{1, 1, 0},
		},
		{
			name: "mixed CRLF and LF",
			text: "type Foo {\r\n  name string\n}",
			want: []int{1, 1, 0},
		},
		{
			name: "CR only (old Mac style)",
			text: "type Foo {\r  name string\r}",
			want: []int{1, 1, 0},
		},
		{
			name: "nested braces with CRLF",
			text: "type Outer {\r\n  type Inner {\r\n    value int\r\n  }\r\n}",
			want: []int{1, 2, 2, 1, 0},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, _ := docstate.ComputeBraceDepths(tt.text)
			require.Len(t, got, len(tt.want), "ComputeBraceDepths() line count mismatch")
			for i := range got {
				assert.Equal(t, tt.want[i], got[i], "ComputeBraceDepths() line %d depth", i)
			}
		})
	}
}

func TestComputeBraceDepths_CommentLikeStrings(t *testing.T) {
	// A "//" or "/*" inside a string starts no comment.
	t.Parallel()

	tests := []struct {
		name string
		text string
		want []int
	}{
		{
			name: "URL in property",
			text: "type Foo {\n    url \"http://example.com\"\n}",
			want: []int{1, 1, 0},
		},
		{
			name: "block comment sequence in string",
			text: "type Foo {\n    note \"/* not a comment */\"\n}",
			want: []int{1, 1, 0},
		},
		{
			name: "double slash in string",
			text: "type Foo {\n    path \"C://path//to//file\"\n}",
			want: []int{1, 1, 0},
		},
		{
			name: "braces inside string",
			text: "type Foo {\n    json \"{nested: {deep}}\"\n}",
			want: []int{1, 1, 0},
		},
		{
			name: "closing brace in string",
			text: "type Foo {\n    val \"}\"\n}",
			want: []int{1, 1, 0},
		},
		{
			name: "mixed real and string braces",
			text: "type Foo {\n    val \"{\"\n    name String\n}",
			want: []int{1, 1, 1, 0},
		},
		{
			name: "actual line comment after string",
			text: "type Foo {\n    url \"http://x\" // comment\n}",
			want: []int{1, 1, 0}, // The
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, _ := docstate.ComputeBraceDepths(tt.text)
			require.Len(t, got, len(tt.want), "ComputeBraceDepths() line count mismatch\ntext: %q", tt.text)
			for i := range got {
				assert.Equal(t, tt.want[i], got[i], "line %d depth\ntext: %q", i, tt.text)
			}
		})
	}
}

func TestComputeBraceDepths_MultiLineBlockComments(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		text       string
		wantDepths []int
		wantInBlk  []bool
	}{
		{
			name:       "block comment spans two lines with brace",
			text:       "type Foo {\n/* {\n*/\n    name String\n}",
			wantDepths: []int{1, 1, 1, 1, 0},
			wantInBlk:  []bool{false, true, false, false, false},
		},
		{
			name:       "block comment with multiple braces inside",
			text:       "type Foo {\n/* { } { } */\n    id String\n}",
			wantDepths: []int{1, 1, 1, 0},
			wantInBlk:  []bool{false, false, false, false},
		},
		{
			name:       "multi-line block comment spanning three lines",
			text:       "type Foo {\n/*\n{\n*/\n}",
			wantDepths: []int{1, 1, 1, 1, 0},
			wantInBlk:  []bool{false, true, true, false, false},
		},
		{
			name:       "block comment before type body",
			text:       "/* docs\n   with { braces } */\ntype Foo {\n}",
			wantDepths: []int{0, 0, 1, 0},
			wantInBlk:  []bool{true, false, false, false},
		},
		{
			name:       "nested-looking braces in block comment",
			text:       "type A {\n    /* {{{}}} */\n    name String\n}",
			wantDepths: []int{1, 1, 1, 0},
			wantInBlk:  []bool{false, false, false, false},
		},
		{
			name:       "block comment with closing brace only",
			text:       "type A {\n/* } */\n}",
			wantDepths: []int{1, 1, 0},
			wantInBlk:  []bool{false, false, false},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			gotDepths, gotInBlk := docstate.ComputeBraceDepths(tt.text)

			require.Len(t, gotDepths, len(tt.wantDepths), "depths line count\ntext: %q\ngot: %v", tt.text, gotDepths)

			for i := range gotDepths {
				assert.Equal(t, tt.wantDepths[i], gotDepths[i], "depths[%d]\ntext: %q\ngot: %v", i, tt.text, gotDepths)
			}

			require.Len(t, gotInBlk, len(tt.wantInBlk), "inBlockComment line count")

			for i := range gotInBlk {
				assert.Equal(t, tt.wantInBlk[i], gotInBlk[i], "inBlockComment[%d]\ntext: %q", i, tt.text)
			}
		})
	}
}

func Test_documentOpened_CRLFNormalization(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "test.yammm")
	require.NoError(t, os.WriteFile(path, []byte("type Test {}"), 0o600))

	ws := newTestWorkspace(t, nil, Config{})
	uri := lsputil.PathToURI(path)

	textWithCRLF := "type Person {\r\n\tname string\r\n}\r\n"
	ws.documentOpened(uri, 1, textWithCRLF)

	doc := ws.GetDocumentSnapshot(uri)
	require.NotNil(t, doc, "document not found after open")

	assert.NotContains(t, doc.Text, "\r", "stored text still contains CR; want CRLF normalized to LF")

	expectedLines := 4 // the last is empty
	actualLines := len(strings.Split(doc.Text, "\n"))
	assert.Equal(t, expectedLines, actualLines, "LF normalization may have failed")
}

func TestDocumentChanged_CRLFNormalization(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "test.yammm")
	require.NoError(t, os.WriteFile(path, []byte("type Test {}"), 0o600))

	ws := newTestWorkspace(t, nil, Config{})
	uri := lsputil.PathToURI(path)

	ws.documentOpened(uri, 1, "type Test {}\n")

	textWithCRLF := "type Updated {\r\n\tfield int\r\n}\r\n"
	ws.documentChanged(uri, 2, textWithCRLF)

	doc := ws.GetDocumentSnapshot(uri)
	require.NotNil(t, doc, "document not found after change")

	assert.NotContains(t, doc.Text, "\r", "stored text still contains CR after change; want CRLF normalized to LF")
}

func TestDocumentChanged_VersionOrdering(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "test.yammm")
	require.NoError(t, os.WriteFile(path, []byte("type Test {}"), 0o600))

	ws := newTestWorkspace(t, nil, Config{})
	uri := lsputil.PathToURI(path)

	ws.documentOpened(uri, 5, "version5")

	ws.documentChanged(uri, 3, "version3-stale")

	doc := ws.GetDocumentSnapshot(uri)
	require.NotNil(t, doc, "document not found")

	assert.Equal(t, "version5", doc.Text, "stale update should be ignored")
	assert.Equal(t, 5, doc.Version, "stale update should be ignored")

	ws.documentChanged(uri, 7, "version7")

	doc = ws.GetDocumentSnapshot(uri)
	assert.Equal(t, "version7", doc.Text)
	assert.Equal(t, 7, doc.Version)
}

func TestDocumentChanged_VersionZeroAccepted(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "test.yammm")
	require.NoError(t, os.WriteFile(path, []byte("type Test {}"), 0o600))

	ws := newTestWorkspace(t, nil, Config{})
	uri := lsputil.PathToURI(path)

	ws.documentOpened(uri, 5, "version5")

	ws.documentChanged(uri, 0, "versionZero")

	doc := ws.GetDocumentSnapshot(uri)
	require.NotNil(t, doc, "document not found")

	assert.Equal(t, "versionZero", doc.Text, "version 0 should be accepted")
}

func TestDocumentChanged_Version0_InvalidatesLineStateCache(t *testing.T) {
	// Version 0 equals version 0, so a comparison of versions would keep the old LineState.
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "test.yammm")
	require.NoError(t, os.WriteFile(path, []byte(""), 0o600))

	ws := newTestWorkspace(t, nil, Config{})
	uri := lsputil.PathToURI(path)

	ws.documentOpened(uri, 0, "type A {")

	doc1 := ws.GetDocumentSnapshot(uri)
	require.NotNil(t, doc1, "document not found")
	require.NotNil(t, doc1.LineState, "LineState should be computed on first access")
	require.Len(t, doc1.LineState.BraceDepth, 1)
	assert.Equal(t, 1, doc1.LineState.BraceDepth[0], "initial BraceDepth")

	ws.documentChanged(uri, 0, "type A {}")

	doc2 := ws.GetDocumentSnapshot(uri)
	require.NotNil(t, doc2, "document not found after change")
	require.NotNil(t, doc2.LineState, "LineState should be recomputed after change")
	require.Len(t, doc2.LineState.BraceDepth, 1)
	assert.Equal(t, 0, doc2.LineState.BraceDepth[0], "updated BraceDepth (cache should have been invalidated)")
}

func TestPublishDiagnostics_HashDedup_SuppressesIdentical(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ws := newTestWorkspace(t, logger, Config{})
	collector := &testutil.NotificationCollector{}
	ws.SetNotifier(collector.Notify)
	uri := "file:///test.yammm"

	diags := []protocol.Diagnostic{
		{Message: "error one", Range: protocol.Range{}},
	}

	ws.publishDiagnostics(uri, nil, diags)
	require.Len(t, collector.Entries(), 1, "after first publish")

	ws.publishDiagnostics(uri, nil, diags)
	assert.Len(t, collector.Entries(), 1, "identical should be suppressed")
}

func TestPublishDiagnostics_HashDedup_AllowsDifferent(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ws := newTestWorkspace(t, logger, Config{})
	collector := &testutil.NotificationCollector{}
	ws.SetNotifier(collector.Notify)
	uri := "file:///test.yammm"

	diagsA := []protocol.Diagnostic{
		{Message: "error A", Range: protocol.Range{}},
	}
	diagsB := []protocol.Diagnostic{
		{Message: "error B", Range: protocol.Range{}},
	}

	ws.publishDiagnostics(uri, nil, diagsA)
	ws.publishDiagnostics(uri, nil, diagsB)

	assert.Len(t, collector.Entries(), 2, "different diagnostics should both be published")
}

func TestPublishDiagnostics_HashDedup_EmptyDiagnostics(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ws := newTestWorkspace(t, logger, Config{})
	collector := &testutil.NotificationCollector{}
	ws.SetNotifier(collector.Notify)
	uri := "file:///test.yammm"

	ws.publishDiagnostics(uri, nil, nil)
	ws.publishDiagnostics(uri, nil, []protocol.Diagnostic{})

	assert.Len(t, collector.Entries(), 1, "empty diagnostics should be deduped")
}

func TestPublishDiagnostics_ClearHashOnClose_AllowsFreshPublish(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ws := newTestWorkspace(t, logger, Config{})
	collector := &testutil.NotificationCollector{}
	ws.SetNotifier(collector.Notify)
	uri := "file:///test.yammm"

	diags := []protocol.Diagnostic{
		{Message: "error", Range: protocol.Range{}},
	}

	ws.publishDiagnostics(uri, nil, diags)

	ws.clearDiagHash(uri)

	ws.publishDiagnostics(uri, nil, diags)

	assert.Len(t, collector.Entries(), 2, "after hash clear")
}

func TestPublishDiagnostics_NilNotify_NoHash(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ws := newTestWorkspace(t, logger, Config{})
	uri := "file:///test.yammm"

	diags := []protocol.Diagnostic{
		{Message: "error", Range: protocol.Range{}},
	}

	ws.publishDiagnostics(uri, nil, diags)

	ws.diagHash.mu.Lock()
	_, exists := ws.diagHash.hashes[uri]
	ws.diagHash.mu.Unlock()

	assert.False(t, exists, "hash should not be stored when notify is nil")
}

func TestHashDiagnostics_Deterministic(t *testing.T) {
	t.Parallel()

	diags := []protocol.Diagnostic{
		{
			Message: "some error",
			Range: protocol.Range{
				Start: protocol.Position{Line: 1, Character: 5},
				End:   protocol.Position{Line: 1, Character: 10},
			},
		},
		{
			Message: "another error",
			Range: protocol.Range{
				Start: protocol.Position{Line: 3, Character: 0},
				End:   protocol.Position{Line: 3, Character: 7},
			},
		},
	}

	h1, ok1 := hashDiagnostics(diags)
	h2, ok2 := hashDiagnostics(diags)

	require.True(t, ok1, "hashDiagnostics returned !ok")
	require.True(t, ok2, "hashDiagnostics returned !ok")
	assert.Equal(t, h1, h2, "hash should be deterministic")

	different := []protocol.Diagnostic{
		{Message: "different error", Range: protocol.Range{}},
	}
	h3, ok3 := hashDiagnostics(different)
	require.True(t, ok3, "hashDiagnostics returned !ok for different input")
	assert.NotEqual(t, h1, h3, "different diagnostics should produce different hash")
}

func TestMarkdownPositionToBlock(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		blocks    []markdown.CodeBlock
		line      int
		char      int
		wantNil   bool
		wantBlock int
		wantLine  int
		wantChar  int
	}{
		{
			name: "inside block at start",
			blocks: []markdown.CodeBlock{
				{StartLine: 3, EndLine: 8},
			},
			line:      3,
			char:      5,
			wantBlock: 0,
			wantLine:  0,
			wantChar:  5,
		},
		{
			name: "inside block at last content line",
			blocks: []markdown.CodeBlock{
				{StartLine: 3, EndLine: 8},
			},
			line:      7,
			char:      0,
			wantBlock: 0,
			wantLine:  4,
			wantChar:  0,
		},
		{
			name: "on closing fence line",
			blocks: []markdown.CodeBlock{
				{StartLine: 3, EndLine: 8},
			},
			line:    8,
			char:    0,
			wantNil: true,
		},
		{
			name: "outside all blocks (prose)",
			blocks: []markdown.CodeBlock{
				{StartLine: 3, EndLine: 8},
			},
			line:    0,
			char:    5,
			wantNil: true,
		},
		{
			name: "between two blocks",
			blocks: []markdown.CodeBlock{
				{StartLine: 1, EndLine: 3},
				{StartLine: 6, EndLine: 9},
			},
			line:    4,
			char:    0,
			wantNil: true,
		},
		{
			name: "inside second block",
			blocks: []markdown.CodeBlock{
				{StartLine: 1, EndLine: 3},
				{StartLine: 6, EndLine: 9},
			},
			line:      7,
			char:      10,
			wantBlock: 1,
			wantLine:  1,
			wantChar:  10,
		},
		{
			name:    "no blocks",
			blocks:  []markdown.CodeBlock{},
			line:    5,
			char:    0,
			wantNil: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			snap := &MarkdownDocumentSnapshot{Blocks: tt.blocks}
			pos := snap.MarkdownPositionToBlock(tt.line, tt.char)

			if tt.wantNil {
				assert.Nil(t, pos)
				return
			}

			require.NotNil(t, pos)
			assert.Equal(t, tt.wantBlock, pos.BlockIndex)
			assert.Equal(t, tt.wantLine, pos.LocalLine)
			assert.Equal(t, tt.wantChar, pos.LocalChar)
		})
	}
}

func TestBlockPositionToMarkdown(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		blocks     []markdown.CodeBlock
		blockIndex int
		localLine  int
		localChar  int
		wantLine   int
		wantChar   int
	}{
		{
			name: "valid block index",
			blocks: []markdown.CodeBlock{
				{StartLine: 3, EndLine: 8},
			},
			blockIndex: 0,
			localLine:  2,
			localChar:  5,
			wantLine:   5,
			wantChar:   5,
		},
		{
			name: "second block",
			blocks: []markdown.CodeBlock{
				{StartLine: 1, EndLine: 3},
				{StartLine: 6, EndLine: 9},
			},
			blockIndex: 1,
			localLine:  0,
			localChar:  0,
			wantLine:   6,
			wantChar:   0,
		},
		{
			name: "invalid negative index",
			blocks: []markdown.CodeBlock{
				{StartLine: 3, EndLine: 8},
			},
			blockIndex: -1,
			localLine:  0,
			localChar:  0,
			wantLine:   -1,
			wantChar:   -1,
		},
		{
			name: "invalid out-of-bounds index",
			blocks: []markdown.CodeBlock{
				{StartLine: 3, EndLine: 8},
			},
			blockIndex: 5,
			localLine:  0,
			localChar:  0,
			wantLine:   -1,
			wantChar:   -1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			snap := &MarkdownDocumentSnapshot{Blocks: tt.blocks}
			line, char := snap.BlockPositionToMarkdown(tt.blockIndex, tt.localLine, tt.localChar)
			assert.Equal(t, tt.wantLine, line)
			assert.Equal(t, tt.wantChar, char)
		})
	}
}

func TestMarkdownPositionToBlock_WithPrefixLines(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		blocks    []markdown.CodeBlock
		line      int
		char      int
		wantNil   bool
		wantBlock int
		wantLine  int
		wantChar  int
	}{
		{
			name: "snippet block first content line maps to prefixed line 1",
			blocks: []markdown.CodeBlock{
				{StartLine: 5, EndLine: 10, PrefixLines: 1},
			},
			line:      5,
			char:      0,
			wantBlock: 0,
			wantLine:  1, // 5 - 5 + 1, after the synthetic schema line
			wantChar:  0,
		},
		{
			name: "snippet block middle line",
			blocks: []markdown.CodeBlock{
				{StartLine: 5, EndLine: 10, PrefixLines: 1},
			},
			line:      7,
			char:      10,
			wantBlock: 0,
			wantLine:  3, // 7 - 5 + 1
			wantChar:  10,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			snap := &MarkdownDocumentSnapshot{Blocks: tt.blocks}
			pos := snap.MarkdownPositionToBlock(tt.line, tt.char)

			if tt.wantNil {
				assert.Nil(t, pos)
				return
			}

			require.NotNil(t, pos)
			assert.Equal(t, tt.wantBlock, pos.BlockIndex)
			assert.Equal(t, tt.wantLine, pos.LocalLine)
			assert.Equal(t, tt.wantChar, pos.LocalChar)
		})
	}
}

func TestBlockPositionToMarkdown_WithPrefixLines(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		blocks     []markdown.CodeBlock
		blockIndex int
		localLine  int
		localChar  int
		wantLine   int
		wantChar   int
	}{
		{
			name: "prefixed line 1 maps back to block start",
			blocks: []markdown.CodeBlock{
				{StartLine: 5, EndLine: 10, PrefixLines: 1},
			},
			blockIndex: 0,
			localLine:  1,
			localChar:  0,
			wantLine:   5, // 5 + 1 - 1
			wantChar:   0,
		},
		{
			name: "prefixed line 3 maps to StartLine+2",
			blocks: []markdown.CodeBlock{
				{StartLine: 5, EndLine: 10, PrefixLines: 1},
			},
			blockIndex: 0,
			localLine:  3,
			localChar:  10,
			wantLine:   7, // 5 + 3 - 1
			wantChar:   10,
		},
		{
			name: "synthetic line 0 maps to fence line (StartLine-1)",
			blocks: []markdown.CodeBlock{
				{StartLine: 5, EndLine: 10, PrefixLines: 1},
			},
			blockIndex: 0,
			localLine:  0,
			localChar:  0,
			wantLine:   4, // 5 + 0 - 1, the fence's line
			wantChar:   0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			snap := &MarkdownDocumentSnapshot{Blocks: tt.blocks}
			line, char := snap.BlockPositionToMarkdown(tt.blockIndex, tt.localLine, tt.localChar)
			assert.Equal(t, tt.wantLine, line)
			assert.Equal(t, tt.wantChar, char)
		})
	}
}

func TestPositionConversion_RoundTrip_WithPrefixLines(t *testing.T) {
	t.Parallel()

	snap := &MarkdownDocumentSnapshot{
		Blocks: []markdown.CodeBlock{
			{StartLine: 5, EndLine: 10, PrefixLines: 1},
			{StartLine: 15, EndLine: 20, PrefixLines: 0},
		},
	}

	tests := []struct {
		name string
		line int
		char int
	}{
		{"snippet block start", 5, 0},
		{"snippet block middle", 7, 5},
		{"snippet block last content", 9, 3},
		{"normal block start", 15, 0},
		{"normal block middle", 17, 5},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			pos := snap.MarkdownPositionToBlock(tt.line, tt.char)
			require.NotNil(t, pos)

			gotLine, gotChar := snap.BlockPositionToMarkdown(pos.BlockIndex, pos.LocalLine, pos.LocalChar)
			assert.Equal(t, tt.line, gotLine)
			assert.Equal(t, tt.char, gotChar)
		})
	}
}

func TestPositionConversion_RoundTrip(t *testing.T) {
	t.Parallel()

	snap := &MarkdownDocumentSnapshot{
		Blocks: []markdown.CodeBlock{
			{StartLine: 3, EndLine: 8},
			{StartLine: 12, EndLine: 15},
		},
	}

	tests := []struct {
		name string
		line int
		char int
	}{
		{"block 0 start", 3, 0},
		{"block 0 middle", 5, 10},
		{"block 0 last content", 7, 3},
		{"block 1 start", 12, 0},
		{"block 1 middle", 13, 5},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			pos := snap.MarkdownPositionToBlock(tt.line, tt.char)
			require.NotNil(t, pos)

			gotLine, gotChar := snap.BlockPositionToMarkdown(pos.BlockIndex, pos.LocalLine, pos.LocalChar)
			assert.Equal(t, tt.line, gotLine)
			assert.Equal(t, tt.char, gotChar)
		})
	}
}

func Test_markdownDocumentOpened_CreatesEntry(t *testing.T) {
	t.Parallel()

	w := newTestWorkspace(t, slog.Default(), Config{})
	uri := "file:///test/doc.md"

	w.markdownDocumentOpened(uri, 1, "# Hello\n\n```yammm\nschema \"test\"\n```\n")

	snap := w.GetMarkdownDocumentSnapshot(uri)
	require.NotNil(t, snap)
	assert.Equal(t, uri, snap.URI)
	assert.Equal(t, 1, snap.Version)
	assert.Empty(t, snap.Blocks)
	assert.Empty(t, snap.Snapshots)
}

func TestMarkdownDocumentChanged_RejectsStale(t *testing.T) {
	t.Parallel()

	w := newTestWorkspace(t, slog.Default(), Config{})
	uri := "file:///test/doc.md"

	w.markdownDocumentOpened(uri, 1, "original")
	w.markdownDocumentChanged(uri, 2, "updated")
	w.markdownDocumentChanged(uri, 1, "stale")

	text, ok := w.MarkdownCurrentTextForTest(uri)
	require.True(t, ok)
	assert.Equal(t, "updated", text)
}

func TestMarkdownDocumentChanged_AcceptsZeroVersion(t *testing.T) {
	t.Parallel()

	w := newTestWorkspace(t, slog.Default(), Config{})
	uri := "file:///test/doc.md"

	w.markdownDocumentOpened(uri, 0, "original")
	w.markdownDocumentChanged(uri, 0, "updated")

	text, ok := w.MarkdownCurrentTextForTest(uri)
	require.True(t, ok)
	assert.Equal(t, "updated", text)
}

func TestMarkdownCurrentTextForTest_AnswersNoTextForADocumentNotOpen(t *testing.T) {
	t.Parallel()

	w := newTestWorkspace(t, slog.Default(), Config{})

	text, ok := w.MarkdownCurrentTextForTest("file:///test/unopened.md")
	assert.False(t, ok)
	assert.Empty(t, text)
}

func TestMarkdownDocumentClosed_CleansUp(t *testing.T) {
	t.Parallel()

	w := newTestWorkspace(t, slog.Default(), Config{})
	uri := "file:///test/doc.md"
	collector := &testutil.NotificationCollector{}
	w.SetNotifier(collector.Notify)

	w.markdownDocumentOpened(uri, 1, "# Test")
	w.markdownDocumentClosed(uri)

	snap := w.GetMarkdownDocumentSnapshot(uri)
	assert.Nil(t, snap)
}

func TestMarkdownDocumentClosed_PublishesClearDiagnostics(t *testing.T) {
	t.Parallel()

	w := newTestWorkspace(t, slog.Default(), Config{})
	uri := "file:///test/close_diag.md"
	collector := &testutil.NotificationCollector{}
	w.SetNotifier(collector.Notify)

	content := "# Test\n\n```yammm\nnot valid schema!!!\n```\n"
	w.markdownDocumentOpened(uri, 1, content)
	w.AnalyzeMarkdownAndPublish(t.Context(), uri)

	diags := collector.DiagnosticsFor(uri)
	require.NotEmpty(t, diags, "precondition: diagnostics published for invalid content")

	w.markdownDocumentClosed(uri)

	snap := w.GetMarkdownDocumentSnapshot(uri)
	assert.Nil(t, snap)

	// nil would mean that the close published nothing.
	finalDiags := collector.DiagnosticsFor(uri)
	require.NotNil(t, finalDiags, "expected PublishDiagnostics notification after close")
	assert.Empty(t, finalDiags, "expected empty diagnostics to clear editor squiggles")
}

func TestAnalyzeMarkdownAndPublish_ProducesDiagnostics(t *testing.T) {
	t.Parallel()

	w := newTestWorkspace(t, slog.Default(), Config{})
	uri := "file:///test/doc.md"
	collector := &testutil.NotificationCollector{}
	w.SetNotifier(collector.Notify)

	content := "# Test\n\n```yammm\nnot valid schema!!!\n```\n"
	w.markdownDocumentOpened(uri, 1, content)
	w.AnalyzeMarkdownAndPublish(t.Context(), uri)

	diags := collector.DiagnosticsFor(uri)
	assert.NotEmpty(t, diags, "expected diagnostics for syntax error")

	snap := w.GetMarkdownDocumentSnapshot(uri)
	require.NotNil(t, snap)
	assert.Len(t, snap.Blocks, 1)
	assert.Len(t, snap.Snapshots, 1)
}

func TestAnalyzeMarkdownAndPublish_EmptyBlocks(t *testing.T) {
	t.Parallel()

	w := newTestWorkspace(t, slog.Default(), Config{})
	uri := "file:///test/doc.md"
	collector := &testutil.NotificationCollector{}
	w.SetNotifier(collector.Notify)

	content := "# Just prose\n\nNo code here.\n"
	w.markdownDocumentOpened(uri, 1, content)
	w.AnalyzeMarkdownAndPublish(t.Context(), uri)

	snap := w.GetMarkdownDocumentSnapshot(uri)
	require.NotNil(t, snap)
	assert.Empty(t, snap.Blocks)
	assert.Empty(t, snap.Snapshots)
}

func TestAnalyzeMarkdownAndPublish_ImportRejection(t *testing.T) {
	t.Parallel()

	w := newTestWorkspace(t, slog.Default(), Config{})
	uri := "file:///test/doc.md"
	collector := &testutil.NotificationCollector{}
	w.SetNotifier(collector.Notify)

	content := "# Import Test\n\n```yammm\nschema \"import_test\"\n\nimport \"./sibling\" as s\n\ntype Foo {\n    id String primary\n}\n```\n"
	w.markdownDocumentOpened(uri, 1, content)
	w.AnalyzeMarkdownAndPublish(t.Context(), uri)

	diags := collector.DiagnosticsFor(uri)
	require.NotEmpty(t, diags, "expected diagnostics for import rejection")

	var found bool
	for _, d := range diags {
		if d.Code != nil {
			if codeVal, ok := d.Code.Value.(string); ok && codeVal == "E_IMPORT_NOT_ALLOWED" {
				found = true
				require.NotNil(t, d.Severity, "E_IMPORT_NOT_ALLOWED diagnostic should have severity set")
				assert.Equal(t, protocol.DiagnosticSeverityHint, *d.Severity,
					"E_IMPORT_NOT_ALLOWED should be downgraded to Hint in markdown")
				break
			}
		}
	}
	assert.True(t, found, "expected E_IMPORT_NOT_ALLOWED diagnostic, got: %+v", diags)
}

func TestAnalyzeMarkdownAndPublish_SnippetBlock(t *testing.T) {
	t.Parallel()

	w := newTestWorkspace(t, slog.Default(), Config{})
	uri := "file:///test/snippet.md"
	collector := &testutil.NotificationCollector{}
	w.SetNotifier(collector.Notify)

	content := "# Snippet Example\n\n```yammm\ntype Foo {\n    id String primary\n    name String required\n}\n```\n"
	w.markdownDocumentOpened(uri, 1, content)
	w.AnalyzeMarkdownAndPublish(t.Context(), uri)

	snap := w.GetMarkdownDocumentSnapshot(uri)
	require.NotNil(t, snap)
	require.Len(t, snap.Blocks, 1)
	require.Len(t, snap.Snapshots, 1)

	assert.Equal(t, 1, snap.Blocks[0].PrefixLines, "snippet block should have PrefixLines=1")

	require.NotNil(t, snap.Snapshots[0], "snapshot should be non-nil for snippet block")
	require.NoError(t, diagtest.Err(snap.Snapshots[0].Result), "snippet block should produce no errors, got: %v", snap.Snapshots[0].Result)

	diags := collector.DiagnosticsFor(uri)
	for _, d := range diags {
		if d.Severity != nil {
			assert.NotEqual(t, protocol.DiagnosticSeverityError, *d.Severity,
				"snippet block should not produce Error diagnostics: %s", d.Message)
		}
	}
}

func TestAnalyzeMarkdownAndPublish_SnippetBlockWithSchemaSkipsPrefix(t *testing.T) {
	t.Parallel()

	w := newTestWorkspace(t, slog.Default(), Config{})
	uri := "file:///test/full.md"

	content := "# Full Schema\n\n```yammm\nschema \"test\"\n\ntype Foo {\n    id String primary\n}\n```\n"
	w.markdownDocumentOpened(uri, 1, content)
	w.AnalyzeMarkdownAndPublish(t.Context(), uri)

	snap := w.GetMarkdownDocumentSnapshot(uri)
	require.NotNil(t, snap)
	require.Len(t, snap.Blocks, 1)

	assert.Equal(t, 0, snap.Blocks[0].PrefixLines, "block with schema declaration should have PrefixLines=0")
}

// The document moves to a newer version between the analysis and the gate.
func TestAnalyzeMarkdownAndPublish_VersionGate(t *testing.T) {
	t.Parallel()

	w := newTestWorkspace(t, slog.Default(), Config{})
	uri := "file:///test/doc.md"
	collector := &testutil.NotificationCollector{}
	w.SetNotifier(collector.Notify)

	// The block has an error, so a publication that passed the gate would show.
	content := "# Test\n\n```yammm\nschema \"test\"\n\ntype Broken {\n\tid Unknown primary\n}\n```\n"
	w.markdownDocumentOpened(uri, 1, content)

	run, ok := w.analyzeMarkdown(t.Context(), uri)
	require.True(t, ok)
	w.markdownDocumentChanged(uri, 2, content)
	w.publishMarkdownAnalysis(uri, run)

	w.mu.RLock()
	md := w.markdownDocs[uri]
	blocks, snapshots := md.Blocks, md.Snapshots
	w.mu.RUnlock()
	assert.Nil(t, blocks, "stale analysis must not store blocks")
	assert.Nil(t, snapshots, "stale analysis must not store snapshots")
	assert.Empty(t, collector.DiagnosticsFor(uri), "stale analysis must not publish diagnostics")

	w.AnalyzeMarkdownAndPublish(t.Context(), uri)
	snap := w.GetMarkdownDocumentSnapshot(uri)
	require.NotNil(t, snap)
	assert.Equal(t, 2, snap.Version)
	assert.NotEmpty(t, snap.Blocks, "current-version analysis must store blocks")
	assert.NotEmpty(t, collector.DiagnosticsFor(uri), "invalid block must publish diagnostics once current")
}

// The document moves to a newer version between the analysis and the gate.
func TestAnalyzeAndPublish_VersionGate(t *testing.T) {
	t.Parallel()

	w := newTestWorkspace(t, slog.Default(), Config{})
	uri := "file:///test/doc.yammm"
	collector := &testutil.NotificationCollector{}
	w.SetNotifier(collector.Notify)

	// The schema has an error, so a publication that passed the gate would show.
	content := "schema \"test\"\n\ntype Broken {\n\tid Unknown primary\n}\n"
	w.documentOpened(uri, 1, content)

	run, ok := w.analyzeDocument(t.Context(), uri)
	require.True(t, ok)
	w.documentChanged(uri, 2, content)
	w.publishDocumentAnalysis(uri, run)

	w.mu.RLock()
	_, stored := w.snapshots[uri]
	w.mu.RUnlock()
	assert.False(t, stored, "stale analysis must not store a snapshot")
	assert.Empty(t, collector.DiagnosticsFor(uri), "stale analysis must not publish diagnostics")

	w.analyzeAndPublish(t.Context(), uri)
	w.mu.RLock()
	snap := w.snapshots[uri]
	w.mu.RUnlock()
	require.NotNil(t, snap, "current-version analysis must store a snapshot")
	assert.Equal(t, 2, snap.EntryVersion)
	assert.NotEmpty(t, collector.DiagnosticsFor(uri), "invalid schema must publish diagnostics once current")
}

// The document is opened through a symlink, under a module root the loader refuses. The diagnostic has no
// span, so it goes out under the URI the client sent.
func TestAnalyzeAndPublish_AnalyzesTheResolvedHostPath(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	content := "schema \"test\"\n"
	realPath := filepath.Join(tmpDir, "real.yammm")
	require.NoError(t, os.WriteFile(realPath, []byte(content), 0o600))
	linkPath := filepath.Join(tmpDir, "link.yammm")
	if err := os.Symlink(realPath, linkPath); err != nil {
		t.Skip("symlinks not supported: " + err.Error())
	}

	w := newTestWorkspace(t, quietLogger(), Config{ModuleRoot: filepath.Join(tmpDir, "caf\xff")})
	collector := &testutil.NotificationCollector{}
	w.SetNotifier(collector.Notify)
	uri := lsputil.PathToURI(linkPath)
	w.OpenDocument(uri, 1, content)

	snap := w.LatestSnapshot(uri)
	require.NotNil(t, snap, "a failed load must still store a snapshot")
	require.Len(t, snap.LSPDiagnostics, 1, "diagnostics: %+v", snap.LSPDiagnostics)
	assert.Equal(t, spelledIdentity(t, realPath), snap.EntrySourceID.String(),
		"the analyzer must be given the host path the link resolves to")
	assert.Equal(t, uri, snap.LSPDiagnostics[0].URI, "a span-less diagnostic is the entry document's")
	assert.Len(t, collector.DiagnosticsFor(uri), 1, "the diagnostic must be published on the URI the client opened")
}

func TestAnalyzeMarkdownAndPublish_ValidSchema(t *testing.T) {
	t.Parallel()

	w := newTestWorkspace(t, slog.Default(), Config{})
	uri := "file:///test/doc.md"
	collector := &testutil.NotificationCollector{}
	w.SetNotifier(collector.Notify)

	content := "# Valid Schema\n\n```yammm\nschema \"test\"\n\ntype Foo {\n    id String primary\n}\n```\n"
	w.markdownDocumentOpened(uri, 1, content)
	w.AnalyzeMarkdownAndPublish(t.Context(), uri)

	snap := w.GetMarkdownDocumentSnapshot(uri)
	require.NotNil(t, snap)
	assert.Len(t, snap.Blocks, 1)
	require.Len(t, snap.Snapshots, 1)

	if snap.Snapshots[0] != nil {
		require.NoError(t, diagtest.Err(snap.Snapshots[0].Result), "expected valid schema to produce no errors")
	}

	diags := collector.DiagnosticsFor(uri)
	assert.Empty(t, diags, "expected no diagnostics for valid schema")
}

func TestBuildBlockDocumentSnapshot(t *testing.T) {
	t.Parallel()

	mdSnap := &MarkdownDocumentSnapshot{
		URI:     "file:///test/doc.md",
		Version: 42,
		Blocks: []markdown.CodeBlock{
			{
				Content:   "schema \"test\"\n\ntype Foo {\n    id String primary\n}",
				StartLine: 3,
				EndLine:   8,
				FenceChar: '`',
			},
		},
	}

	mdSnap.Blocks[0].SourceID, mdSnap.Blocks[0].SourceKey = markdown.VirtualSourceID(0)

	docSnap := BuildBlockDocumentSnapshot(mdSnap, mdSnap.Blocks[0])

	assert.Equal(t, mdSnap.URI, docSnap.URI, "URI should come from mdSnap")
	assert.Equal(t, 42, docSnap.Version, "Version should come from mdSnap")
	assert.Equal(t, mdSnap.Blocks[0].Content, docSnap.Text, "Text should be block content")
	require.NotNil(t, docSnap.LineState, "lineState should be computed")
	assert.Equal(t, 42, docSnap.LineState.Version, "lineState version should match mdSnap")

	assert.Len(t, docSnap.LineState.BraceDepth, 5, "BraceDepth should have one entry per line")
}

func BenchmarkAnalyzeMarkdownAndPublish_ManyBlocks(b *testing.B) {
	var sb strings.Builder
	for i := range 50 {
		fmt.Fprintf(&sb, "# Block %d\n\n```yammm\nschema \"block_%d\"\n\ntype Type%d {\n\tid String primary\n}\n```\n\n", i, i, i)
	}
	content := sb.String()

	w := NewWorkspace(slog.Default(), Config{})
	b.Cleanup(w.Shutdown)
	uri := "file:///bench/many_blocks.md"
	w.markdownDocumentOpened(uri, 1, content)

	ctx := b.Context()
	b.ResetTimer()
	for b.Loop() {
		w.AnalyzeMarkdownAndPublish(ctx, uri)
	}
}

func TestRemapDocumentSymbolRanges(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		symbols    []protocol.DocumentSymbol
		blockIndex int
		blocks     []markdown.CodeBlock
		wantNil    bool
		check      func(t *testing.T, result []protocol.DocumentSymbol)
	}{
		{
			name:    "empty input returns nil",
			symbols: nil,
			blocks:  []markdown.CodeBlock{{StartLine: 5, EndLine: 10}},
			wantNil: true,
		},
		{
			name: "single symbol remapped",
			symbols: []protocol.DocumentSymbol{
				{
					Name: "Foo",
					Range: protocol.Range{
						Start: protocol.Position{Line: 0, Character: 5},
						End:   protocol.Position{Line: 2, Character: 1},
					},
					SelectionRange: protocol.Range{
						Start: protocol.Position{Line: 0, Character: 5},
						End:   protocol.Position{Line: 0, Character: 8},
					},
				},
			},
			blockIndex: 0,
			blocks:     []markdown.CodeBlock{{StartLine: 5, EndLine: 10}},
			check: func(t *testing.T, result []protocol.DocumentSymbol) {
				t.Helper()
				require.Len(t, result, 1)
				assert.Equal(t, protocol.UInteger(5), result[0].Range.Start.Line)
				assert.Equal(t, protocol.UInteger(5), result[0].Range.Start.Character)
				assert.Equal(t, protocol.UInteger(7), result[0].Range.End.Line)
				assert.Equal(t, protocol.UInteger(1), result[0].Range.End.Character)
				assert.Equal(t, protocol.UInteger(5), result[0].SelectionRange.Start.Line)
				assert.Equal(t, protocol.UInteger(8), result[0].SelectionRange.End.Character)
			},
		},
		{
			name: "nested children recursively remapped",
			symbols: []protocol.DocumentSymbol{
				{
					Name: "Parent",
					Range: protocol.Range{
						Start: protocol.Position{Line: 0, Character: 0},
						End:   protocol.Position{Line: 3, Character: 1},
					},
					SelectionRange: protocol.Range{
						Start: protocol.Position{Line: 0, Character: 0},
						End:   protocol.Position{Line: 0, Character: 6},
					},
					Children: []protocol.DocumentSymbol{
						{
							Name: "Child",
							Range: protocol.Range{
								Start: protocol.Position{Line: 1, Character: 4},
								End:   protocol.Position{Line: 1, Character: 20},
							},
							SelectionRange: protocol.Range{
								Start: protocol.Position{Line: 1, Character: 4},
								End:   protocol.Position{Line: 1, Character: 9},
							},
						},
					},
				},
			},
			blockIndex: 0,
			blocks:     []markdown.CodeBlock{{StartLine: 10, EndLine: 15}},
			check: func(t *testing.T, result []protocol.DocumentSymbol) {
				t.Helper()
				require.Len(t, result, 1)
				assert.Equal(t, protocol.UInteger(10), result[0].Range.Start.Line)
				assert.Equal(t, protocol.UInteger(13), result[0].Range.End.Line)
				require.Len(t, result[0].Children, 1)
				assert.Equal(t, protocol.UInteger(11), result[0].Children[0].Range.Start.Line)
				assert.Equal(t, protocol.UInteger(11), result[0].Children[0].SelectionRange.Start.Line)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			mdSnap := &MarkdownDocumentSnapshot{Blocks: tt.blocks}
			remap := &BlockRemap{mdSnap: mdSnap, blockIndex: tt.blockIndex}
			result := RemapDocumentSymbolRanges(tt.symbols, remap)

			if tt.wantNil {
				assert.Nil(t, result)
				return
			}
			require.NotNil(t, result)
			tt.check(t, result)
		})
	}
}

func TestChangeDocument_MultipleFullSyncChanges(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ws := newTestWorkspace(t, logger, Config{})

	uri := "file:///test/multi-full-sync.yammm"

	ws.documentOpened(uri, 1, "initial content")

	ws.ChangeDocument(uri, 2, "third full sync - this should be the final content")

	doc := ws.GetDocumentSnapshot(uri)
	require.NotNil(t, doc, "document not found after changes")

	expected := "third full sync - this should be the final content"
	assert.Equal(t, expected, doc.Text, "after multiple full-sync changes")
}
