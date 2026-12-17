package workspace

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/hostpath"

	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/lsp/protocol"
	"github.com/simon-lentz/yammm/internal/lsp/testutil"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"

	"github.com/simon-lentz/yammm/internal/lsp/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/docstate"
	"github.com/simon-lentz/yammm/internal/lsp/lsputil"
	"github.com/simon-lentz/yammm/internal/lsp/markdown"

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
	changeText(ws, uri, 2, newText)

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

	changeText(ws, "file:///not/open.yammm", 1, "content")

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

// changeText replaces an open document's text and schedules nothing.
func changeText(w *Workspace, uri string, version int, text string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.docs.ChangeDocument(uri, version, text, w.logger)
	w.recordLocked(change{kind: changedText, uri: uri})
}

// markdownState returns the open markdown document at uri at its current version, with the blocks and
// analyses last accepted, or nil.
func markdownState(w *Workspace, uri string) *MarkdownDocumentSnapshot {
	w.mu.Lock()
	defer w.mu.Unlock()
	md := w.markdownDocs[uri]
	if md == nil {
		return nil
	}
	snap := md.snapshot()
	snap.Version = md.Version
	return snap
}

// latest returns the analysis last accepted for uri, or nil.
func latest(w *Workspace, uri string) *analysis.Snapshot {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.accepted[uri].snapshot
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

	ws.sched.cancelPending(uri)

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
			changeText(ws, uri, i+1, "new content")
		})
	}

	for range numGoroutines {
		wg.Go(func() {
			uri := "file:///test/file.yammm"
			_ = ws.GetDocumentSnapshot(uri)
			_ = latest(ws, uri)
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

	mainText := "schema \"main\"\nimport \"./parts\" as p\n"
	mainPath := actualDir + "/main.yammm"
	require.NoError(t, os.WriteFile(mainPath, []byte(mainText), 0o600))

	// The delay keeps the scheduled analysis from running.
	ws := newTestWorkspace(t, nil, Config{DebounceDelay: time.Hour})

	mainURI := lsputil.PathToURI(mainPath)
	ws.OpenDocument(mainURI, 1, mainText)
	require.True(t, latest(ws, mainURI).ReadsDisk(), "the fixture must read its import from disk")

	linkedParts := linkedDir + "/parts.yammm"
	ws.FileChanged(lsputil.PathToURI(linkedParts), protocol.FileChangeTypeChanged)

	ws.sched.debounceMu.Lock()
	_, scheduled := ws.sched.debounces[mainURI]
	ws.sched.debounceMu.Unlock()
	require.True(t, scheduled,
		"FileChanged via symlinked path must schedule re-analysis of the dependent entry")

	ws.sched.cancelPending(mainURI)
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

	ws.sched.cancelPending(uri)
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

	ws.sched.cancelPending(uri)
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
	changeText(ws, uri, 2, textWithCRLF)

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

	changeText(ws, uri, 3, "version3-stale")

	doc := ws.GetDocumentSnapshot(uri)
	require.NotNil(t, doc, "document not found")

	assert.Equal(t, "version5", doc.Text, "stale update should be ignored")
	assert.Equal(t, 5, doc.Version, "stale update should be ignored")

	changeText(ws, uri, 7, "version7")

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

	changeText(ws, uri, 0, "versionZero")

	doc := ws.GetDocumentSnapshot(uri)
	require.NotNil(t, doc, "document not found")

	assert.Equal(t, "versionZero", doc.Text, "version 0 should be accepted")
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
		{
			name: "a line that starts past a quote's marker",
			blocks: []markdown.CodeBlock{
				{StartLine: 3, EndLine: 5, Columns: []markdown.Column{{Start: 2}, {Start: 2}}},
			},
			line:      4,
			char:      9,
			wantBlock: 0,
			wantLine:  1,
			wantChar:  7,
		},
		{
			name: "on a quote's marker",
			blocks: []markdown.CodeBlock{
				{StartLine: 3, EndLine: 5, Columns: []markdown.Column{{Start: 2}, {Start: 2}}},
			},
			line:    4,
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
			name: "synthetic line 0 maps to the block's start",
			blocks: []markdown.CodeBlock{
				{StartLine: 5, EndLine: 10, PrefixLines: 1},
			},
			blockIndex: 0,
			localLine:  0,
			localChar:  7,
			wantLine:   5,
			wantChar:   0,
		},
		{
			name: "synthetic line 0 maps to the start of an indented block",
			blocks: []markdown.CodeBlock{
				{StartLine: 5, EndLine: 10, PrefixLines: 1, Columns: []markdown.Column{{Start: 3}}},
			},
			blockIndex: 0,
			localLine:  0,
			localChar:  7,
			wantLine:   5,
			wantChar:   3,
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

	snap := markdownState(w, uri)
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

	snap := markdownState(w, uri)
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

	snap := markdownState(w, uri)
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

	snap := markdownState(w, uri)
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

	snap := markdownState(w, uri)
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
				assert.Equal(t, protocol.DiagnosticSeverityError, *d.Severity,
					"E_IMPORT_NOT_ALLOWED keeps the loader's severity")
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

	snap := markdownState(w, uri)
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

	snap := markdownState(w, uri)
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

	w.mu.Lock()
	md := w.markdownDocs[uri]
	blocks, snapshots := md.Blocks, md.Snapshots
	w.mu.Unlock()
	assert.Nil(t, blocks, "stale analysis must not store blocks")
	assert.Nil(t, snapshots, "stale analysis must not store snapshots")
	assert.Empty(t, collector.DiagnosticsFor(uri), "stale analysis must not publish diagnostics")

	w.AnalyzeMarkdownAndPublish(t.Context(), uri)
	snap := markdownState(w, uri)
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
	changeText(w, uri, 2, content)
	w.publishDocumentAnalysis(uri, run)

	w.mu.Lock()
	_, stored := w.accepted[uri]
	w.mu.Unlock()
	assert.False(t, stored, "stale analysis must not store a snapshot")
	assert.Empty(t, collector.DiagnosticsFor(uri), "stale analysis must not publish diagnostics")

	w.analyzeAndPublish(t.Context(), uri)
	w.mu.Lock()
	snap := w.accepted[uri].snapshot
	w.mu.Unlock()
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

	snap := latest(w, uri)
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

	snap := markdownState(w, uri)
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
			},
		},
	}

	mdSnap.Blocks[0].SourceID, mdSnap.Blocks[0].SourceKey = markdown.VirtualSourceID(0)

	docSnap := BuildBlockDocumentSnapshot(mdSnap, mdSnap.Blocks[0])

	assert.Equal(t, mdSnap.URI, docSnap.URI, "URI should come from mdSnap")
	assert.Equal(t, 42, docSnap.Version, "Version should come from mdSnap")
	assert.Equal(t, mdSnap.Blocks[0].Content, docSnap.Text, "Text should be block content")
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

// An analysis whose open import changes or closes while it runs is not accepted, and the entry is analysed
// again.
func TestPublishDocumentAnalysis_AnImportChangedOrClosedInFlightIsAnalysedAgain(t *testing.T) {
	t.Parallel()
	main := "schema \"main\"\n\nimport \"./lib\" as l\n\ntype B extends l.A {\n}\n"
	lib := "schema \"lib\"\n\ntype A {\n\tid String primary\n}\n"
	for _, tc := range []struct {
		name string
		act  func(ws *Workspace, uri string)
	}{
		{"changed", func(ws *Workspace, uri string) { changeText(ws, uri, 2, "schema \"lib\"\n") }},
		{"closed", func(ws *Workspace, uri string) { ws.CloseDocument(uri) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			mainPath, libPath := filepath.Join(dir, "main.yammm"), filepath.Join(dir, "lib.yammm")
			require.NoError(t, os.WriteFile(mainPath, []byte(main), 0o600))
			require.NoError(t, os.WriteFile(libPath, []byte(lib), 0o600))
			ws := newTestWorkspace(t, quietLogger(), Config{DebounceDelay: time.Hour})
			mainURI, libURI := lsputil.PathToURI(mainPath), lsputil.PathToURI(libPath)
			ws.OpenDocument(libURI, 1, lib)
			ws.OpenDocument(mainURI, 1, main)

			run, ok := ws.analyzeDocument(t.Context(), mainURI)
			require.True(t, ok)
			require.True(t, run.snapshot.ReadsDocument(libURI), "the fixture must read the open import")
			accepted := latest(ws, mainURI)
			tc.act(ws, libURI)
			ws.sched.cancelPending(mainURI)

			assert.True(t, ws.publishDocumentAnalysis(mainURI, run), "the entry is not analysed again")
			assert.Same(t, accepted, latest(ws, mainURI), "the analysis of the import's old text was accepted")
		})
	}
}

// A change event names a link, a deleted file or a directory, and each reaches the entry that read through it.
func TestFileChanged_ReachesAnEntryThatReadThroughThePath(t *testing.T) {
	t.Parallel()
	lib := "schema \"lib\"\n\ntype A {\n\tid String primary\n}\n"
	for _, tc := range []struct {
		name   string
		target string // the import path
		change func(t *testing.T, dir string) string
	}{
		{"a retargeted link", "./link", func(t *testing.T, dir string) string {
			t.Helper()
			link := filepath.Join(dir, "link.yammm")
			require.NoError(t, os.Remove(link))
			require.NoError(t, os.Symlink("b.yammm", link))
			return link
		}},
		{"a deleted link", "./link", func(t *testing.T, dir string) string {
			t.Helper()
			link := filepath.Join(dir, "link.yammm")
			require.NoError(t, os.Remove(link))
			return link
		}},
		{"a link replaced by a file", "./link", func(t *testing.T, dir string) string {
			t.Helper()
			link := filepath.Join(dir, "link.yammm")
			require.NoError(t, os.Remove(link))
			require.NoError(t, os.WriteFile(link, []byte(lib), 0o600))
			return link
		}},
		{"a directory link replaced by a directory", "./dirlink/lib", func(t *testing.T, dir string) string {
			t.Helper()
			link := filepath.Join(dir, "dirlink")
			require.NoError(t, os.Remove(link))
			require.NoError(t, os.Mkdir(link, 0o750))
			require.NoError(t, os.WriteFile(filepath.Join(link, "lib.yammm"), []byte(lib), 0o600))
			return link
		}},
		{"a deleted directory", "./sub/lib", func(t *testing.T, dir string) string {
			t.Helper()
			sub := filepath.Join(dir, "sub")
			require.NoError(t, os.RemoveAll(sub))
			return sub
		}},
		{"a changed directory", "./sub/lib", func(_ *testing.T, dir string) string {
			return filepath.Join(dir, "sub")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			require.NoError(t, os.Mkdir(filepath.Join(dir, "sub"), 0o750))
			for _, name := range []string{"a.yammm", "b.yammm", "sub/lib.yammm"} {
				require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(lib), 0o600))
			}
			if err := os.Symlink("a.yammm", filepath.Join(dir, "link.yammm")); err != nil {
				t.Skip("symlinks not supported: " + err.Error())
			}
			require.NoError(t, os.Symlink("sub", filepath.Join(dir, "dirlink")))
			main := "schema \"main\"\n\nimport \"" + tc.target + "\" as l\n\ntype B extends l.A {\n}\n"
			mainPath := filepath.Join(dir, "main.yammm")
			require.NoError(t, os.WriteFile(mainPath, []byte(main), 0o600))
			ws := newTestWorkspace(t, quietLogger(), Config{DebounceDelay: time.Hour})
			mainURI := lsputil.PathToURI(mainPath)
			ws.OpenDocument(mainURI, 1, main)
			require.False(t, latest(ws, mainURI).Schema.IsZero(), "the fixture must load")

			other := filepath.Join(dir, "other.yammm")
			require.NoError(t, os.WriteFile(other, []byte(lib), 0o600))
			ws.FileChanged(lsputil.PathToURI(other), protocol.FileChangeTypeCreated)
			require.False(t, isScheduled(ws, mainURI), "a file the entry never read reached it")
			ws.FileChanged(lsputil.PathToURI(tc.change(t, dir)), protocol.FileChangeTypeChanged)
			assert.True(t, isScheduled(ws, mainURI))
			ws.sched.cancelPending(mainURI)
		})
	}
}

// An analysis that read a file from disk which changed while it ran is not accepted, and the entry is analysed
// again.
func TestPublishDocumentAnalysis_AFileChangedInFlightIsAnalysedAgain(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	mainPath, libPath := filepath.Join(dir, "main.yammm"), filepath.Join(dir, "lib.yammm")
	main := "schema \"main\"\n\nimport \"./lib\" as l\n\ntype B extends l.A {\n}\n"
	require.NoError(t, os.WriteFile(mainPath, []byte(main), 0o600))
	require.NoError(t, os.WriteFile(libPath, []byte("schema \"lib\"\n\ntype A {\n\tid String primary\n}\n"), 0o600))
	ws := newTestWorkspace(t, quietLogger(), Config{DebounceDelay: time.Hour})
	mainURI := lsputil.PathToURI(mainPath)
	ws.OpenDocument(mainURI, 1, main)

	run, ok := ws.analyzeDocument(t.Context(), mainURI)
	require.True(t, ok)
	require.True(t, run.snapshot.ReadsDisk(), "the fixture must read its import from disk")
	accepted := latest(ws, mainURI)
	ws.FileChanged(lsputil.PathToURI(libPath), protocol.FileChangeTypeChanged)
	ws.sched.cancelPending(mainURI)

	assert.True(t, ws.publishDocumentAnalysis(mainURI, run), "the entry is not analysed again")
	assert.Same(t, accepted, latest(ws, mainURI), "the analysis of the file's old content was accepted")
}

// Opening a file an entry read from disk analyses the entry again, and so does opening any file while an entry
// found no schema, which the file may explain.
func TestOpenDocument_AnalysesTheEntriesThatReadTheFile(t *testing.T) {
	t.Parallel()
	lib := "schema \"lib\"\n\ntype A {\n\tid String primary\n}\n"
	for _, tc := range []struct {
		name, target, opened string
		want                 bool
	}{
		{"the file it read", "./lib", "lib.yammm", true},
		{"another file", "./lib", "other.yammm", false},
		{"any file, after no schema", "./gone", "other.yammm", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			main := "schema \"main\"\n\nimport \"" + tc.target + "\" as l\n\ntype B extends l.A {\n}\n"
			mainPath := filepath.Join(dir, "main.yammm")
			require.NoError(t, os.WriteFile(mainPath, []byte(main), 0o600))
			for _, name := range []string{"lib.yammm", "other.yammm"} {
				require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(lib), 0o600))
			}
			ws := newTestWorkspace(t, quietLogger(), Config{DebounceDelay: time.Hour})
			mainURI := lsputil.PathToURI(mainPath)
			ws.OpenDocument(mainURI, 1, main)
			require.False(t, isScheduled(ws, mainURI))

			ws.OpenDocument(lsputil.PathToURI(filepath.Join(dir, tc.opened)), 1, lib)
			assert.Equal(t, tc.want, isScheduled(ws, mainURI))
			ws.sched.cancelPending(mainURI)
		})
	}
}

// A request about an entry waits for the analysis of an open import's new text.
func TestCurrent_WaitsForTheAnalysisOfAnOpenImportsNewText(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	mainPath, libPath := filepath.Join(dir, "main.yammm"), filepath.Join(dir, "lib.yammm")
	main := "schema \"main\"\n\nimport \"./lib\" as l\n\ntype B extends l.A {\n}\n"
	lib := "schema \"lib\"\n\ntype A {\n\tid String primary\n}\n"
	libV2 := "schema \"lib\"\n\n// moved\n\ntype A {\n\tid String primary\n\tname String\n}\n"
	require.NoError(t, os.WriteFile(mainPath, []byte(main), 0o600))
	require.NoError(t, os.WriteFile(libPath, []byte(lib), 0o600))
	ws := newTestWorkspace(t, quietLogger(), Config{DebounceDelay: time.Hour})
	mainURI, libURI := lsputil.PathToURI(mainPath), lsputil.PathToURI(libPath)
	ws.OpenDocument(libURI, 1, lib)
	ws.OpenDocument(mainURI, 1, main)
	before := latest(ws, mainURI)
	require.True(t, before.ReadsDocument(libURI), "the fixture must read the open import")

	ws.ChangeDocument(libURI, 2, libV2)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	s, doc := ws.Current(ctx, mainURI)
	require.NotNil(t, s)
	assert.NotSame(t, before, s, "the analysis of the import's old text was returned")
	libID, err := location.SourceIDFromPath(libPath)
	require.NoError(t, err)
	read, _ := s.Sources.ContentBySource(libID)
	assert.Equal(t, libV2, string(read))
	assert.Equal(t, main, doc.Text)
	assert.Same(t, s, latest(ws, mainURI), "a current analysis the request ran was not accepted")
}

// A change the analysis did not read leaves it current, so a request returns it at once, also past the
// changes the workspace keeps.
func TestCurrent_AChangeTheAnalysisDidNotReadLeavesItCurrent(t *testing.T) {
	lib := "schema \"lib\"\n\ntype A {\n\tid String primary\n}\n"
	for _, tc := range []struct {
		name string
		act  func(ws *Workspace, otherURI string)
	}{
		{"an open", func(ws *Workspace, otherURI string) { ws.OpenDocument(otherURI, 1, lib) }},
		{"a close", func(ws *Workspace, otherURI string) {
			ws.OpenDocument(otherURI, 1, lib)
			ws.CloseDocument(otherURI)
		}},
		{"more file changes than are kept", func(ws *Workspace, otherURI string) {
			for range 2*maxChanges + 1 {
				ws.FileChanged(otherURI, protocol.FileChangeTypeChanged)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				dir := t.TempDir()
				main := "schema \"main\"\n\nimport \"./lib\" as l\n\ntype B extends l.A {\n}\n"
				mainPath := filepath.Join(dir, "main.yammm")
				require.NoError(t, os.WriteFile(mainPath, []byte(main), 0o600))
				for _, name := range []string{"lib.yammm", "other.yammm"} {
					require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(lib), 0o600))
				}
				ws := NewWorkspace(quietLogger(), Config{DebounceDelay: time.Hour})
				defer ws.Shutdown()
				mainURI := lsputil.PathToURI(mainPath)
				ws.OpenDocument(mainURI, 1, main)
				before := latest(ws, mainURI)
				require.False(t, before.Schema.IsZero(), "the fixture must load")

				tc.act(ws, lsputil.PathToURI(filepath.Join(dir, "other.yammm")))
				require.False(t, isScheduled(ws, mainURI), "a change the entry did not read scheduled it")
				ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
				defer cancel()
				s, _ := ws.Current(ctx, mainURI)
				assert.Same(t, before, s)
			})
		})
	}
}

// A request while the user types is answered from one analysis, though every keystroke cancels the scheduled
// one and outdates any that ends.
func TestCurrent_ARequestWhileTheUserTypesIsAnswered(t *testing.T) {
	t.Parallel()
	main := "schema \"main\"\n\nimport \"./lib\" as l\n\ntype B extends l.A {\n}\n"
	lib := "schema \"lib\"\n\ntype A {\n\tid String primary\n}\n"
	for _, typedIn := range []string{"main.yammm", "lib.yammm"} {
		t.Run(typedIn, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			mainPath, libPath := filepath.Join(dir, "main.yammm"), filepath.Join(dir, "lib.yammm")
			require.NoError(t, os.WriteFile(mainPath, []byte(main), 0o600))
			require.NoError(t, os.WriteFile(libPath, []byte(lib), 0o600))
			ws := newTestWorkspace(t, quietLogger(), Config{DebounceDelay: time.Hour})
			mainURI, libURI := lsputil.PathToURI(mainPath), lsputil.PathToURI(libPath)
			ws.OpenDocument(libURI, 1, lib)
			ws.OpenDocument(mainURI, 1, main)
			typed := map[string]string{"main.yammm": main, "lib.yammm": lib}[typedIn]
			typedURI := lsputil.PathToURI(filepath.Join(dir, typedIn))

			stop, typing := make(chan struct{}), make(chan struct{})
			go func() {
				defer close(typing)
				for version := 2; ; version++ {
					select {
					case <-stop:
						return
					default:
					}
					ws.ChangeDocument(typedURI, version, fmt.Sprintf("%s// %d\n", typed, version))
				}
			}()
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			for ws.GetDocumentSnapshot(typedURI).Version < 3 {
				runtime.Gosched()
			}
			s, doc := ws.Current(ctx, mainURI)
			close(stop)
			<-typing

			require.NotNil(t, s, "the request was not answered while the user typed")
			read := doc.Text
			if typedIn == "main.yammm" {
				assert.Equal(t, fmt.Sprintf("%s// %d\n", typed, doc.Version), doc.Text, "the text is not that of the version returned")
			} else {
				libID, err := location.SourceIDFromPath(libPath)
				require.NoError(t, err)
				content, _ := s.Sources.ContentBySource(libID)
				read = string(content)
			}
			assert.NotEqual(t, typed, read, "the analysis read the text from before the typing")
		})
	}
}

// The analysis a Markdown request ran is accepted and published when the document did not change meanwhile.
func TestResolveAllUnits_AMarkdownAnalysisARequestRanIsAccepted(t *testing.T) {
	t.Parallel()
	ws := newTestWorkspace(t, quietLogger(), Config{DebounceDelay: time.Hour})
	collector := &testutil.NotificationCollector{}
	ws.SetNotifier(collector.Notify)
	uri := lsputil.PathToURI(filepath.Join(t.TempDir(), "doc.md"))
	ws.OpenMarkdownDocument(uri, 1, "```yammm\nschema \"m\"\n```\n")
	ws.markdownDocumentChanged(uri, 2, markdownWithAnError)

	require.Len(t, ws.ResolveAllUnits(t.Context(), uri), 1)
	ws.mu.Lock()
	analyzed := ws.markdownDocs[uri].AnalyzedVersion
	ws.mu.Unlock()
	assert.Equal(t, 2, analyzed)
	assert.Len(t, collector.DiagnosticsFor(uri), 1)
}

// A request after the workspace shut down starts no analysis.
func TestResolveAllUnits_ARequestAfterShutdownStartsNoAnalysis(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"m.yammm", "m.md"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ws := newTestWorkspace(t, quietLogger(), Config{DebounceDelay: time.Hour})
			uri := lsputil.PathToURI(filepath.Join(t.TempDir(), name))
			if name == "m.md" {
				ws.OpenMarkdownDocument(uri, 1, "```yammm\nschema \"m\"\n```\n")
				ws.markdownDocumentChanged(uri, 2, "```yammm\nschema \"n\"\n```\n")
			} else {
				ws.OpenDocument(uri, 1, "schema \"m\"\n")
				changeText(ws, uri, 2, "schema \"n\"\n")
			}
			ws.Shutdown()

			assert.Nil(t, ws.ResolveAllUnits(t.Context(), uri))
		})
	}
}

// manyTypes returns a schema of n types, whose analysis takes long enough for a test to act while it runs.
func manyTypes(n int) string {
	var b strings.Builder
	b.WriteString("schema \"main\"\n")
	for i := range n {
		fmt.Fprintf(&b, "\ntype T%d {\n\tid String primary\n\tname String\n}\n", i)
	}
	return b.String()
}

// requestInFlight returns the request analysis that runs for uri, or nil.
func requestInFlight(ws *Workspace, uri string) *requestRun {
	ws.sched.requestsMu.Lock()
	defer ws.sched.requestsMu.Unlock()
	for key, run := range ws.sched.requests {
		if key.uri == uri {
			return run
		}
	}
	return nil
}

// waiters returns the number of requests that wait on run.
func waiters(ws *Workspace, run *requestRun) int {
	ws.sched.requestsMu.Lock()
	defer ws.sched.requestsMu.Unlock()
	return run.waiters
}

// openOutdated opens a .yammm document of text whose accepted analysis a later edit outdates, and returns its
// URI.
func openOutdated(t *testing.T, ws *Workspace, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "main.yammm")
	require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
	uri := lsputil.PathToURI(path)
	ws.OpenDocument(uri, 1, text)
	changeText(ws, uri, 2, text+"// 2\n")
	return uri
}

// Shutdown cancels an analysis a request started, so the request is not answered and nothing is published
// after Shutdown returns.
func TestCurrent_ShutdownCancelsARequestsAnalysis(t *testing.T) {
	t.Parallel()
	ws := NewWorkspace(quietLogger(), Config{DebounceDelay: time.Hour})
	notes := &testutil.NotificationCollector{}
	ws.SetNotifier(notes.Notify)
	uri := openOutdated(t, ws, manyTypes(500))

	answered := make(chan *analysis.Snapshot)
	go func() {
		s, _ := ws.Current(context.Background(), uri)
		answered <- s
	}()
	for requestInFlight(ws, uri) == nil {
		runtime.Gosched()
	}
	ws.Shutdown()
	published := len(notes.Entries())

	assert.Nil(t, <-answered, "the request was answered from an analysis Shutdown did not cancel")
	assert.Len(t, notes.Entries(), published, "the request's analysis published after Shutdown returned")
}

// Concurrent requests about one outdated document are answered from one analysis.
func TestCurrent_ConcurrentRequestsShareOneAnalysis(t *testing.T) {
	t.Parallel()
	const requests = 8
	for _, name := range []string{"main.yammm", "doc.md"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ws := newTestWorkspace(t, quietLogger(), Config{DebounceDelay: time.Hour})
			var request func() any
			if name == "doc.md" {
				uri := lsputil.PathToURI(filepath.Join(t.TempDir(), name))
				text := "```yammm\n" + manyTypes(300) + "```\n"
				ws.OpenMarkdownDocument(uri, 1, text)
				ws.markdownDocumentChanged(uri, 2, text+"\n")
				request = func() any {
					if md := ws.currentMarkdown(t.Context(), uri); md != nil && len(md.Snapshots) == 1 {
						return md.Snapshots[0]
					}
					return nil
				}
			} else {
				uri := openOutdated(t, ws, manyTypes(300))
				request = func() any {
					s, _ := ws.Current(t.Context(), uri)
					return s
				}
			}

			got := make([]any, requests)
			var wg sync.WaitGroup
			for i := range requests {
				wg.Go(func() { got[i] = request() })
			}
			wg.Wait()

			require.NotNil(t, got[0])
			analyses := map[any]bool{}
			for _, s := range got {
				analyses[s] = true
			}
			assert.Len(t, analyses, 1, "concurrent requests ran more than one analysis of one text")
			assert.Empty(t, ws.sched.sem, "an analysis slot stayed taken after the requests returned")
		})
	}
}

// A request that leaves does not end the analysis it shares with a request that still waits.
func TestCurrent_ARequestThatLeavesLeavesTheSharedAnalysisRunning(t *testing.T) {
	t.Parallel()
	ws := newTestWorkspace(t, quietLogger(), Config{DebounceDelay: time.Hour})
	uri := openOutdated(t, ws, manyTypes(500))

	ctx, leave := context.WithCancel(t.Context())
	left, waited := make(chan *analysis.Snapshot), make(chan *analysis.Snapshot)
	go func() {
		s, _ := ws.Current(ctx, uri)
		left <- s
	}()
	var run *requestRun
	for run == nil {
		runtime.Gosched()
		run = requestInFlight(ws, uri)
	}
	go func() {
		s, _ := ws.Current(t.Context(), uri)
		waited <- s
	}()
	for waiters(ws, run) < 2 {
		runtime.Gosched()
	}
	leave()

	assert.Nil(t, <-left)
	s := <-waited
	<-run.done
	shared, ok := run.result.(documentAnalysis)
	require.True(t, ok, "the shared analysis ended with the request that left")
	assert.Same(t, shared.snapshot, s)
}

// Requests that leave while the user types end the analyses they started.
func TestCurrent_RequestsThatLeaveWhileTheUserTypesLeaveNoAnalysisRunning(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "main.yammm")
	text := manyTypes(500)
	require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
	ws := newTestWorkspace(t, quietLogger(), Config{DebounceDelay: time.Hour})
	uri := lsputil.PathToURI(path)
	ws.OpenDocument(uri, 1, text)

	for version := 2; version < 26; version++ {
		changeText(ws, uri, version, fmt.Sprintf("%s// %d\n", text, version))
		ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
		ws.Current(ctx, uri)
		cancel()
	}
	assert.Nil(t, requestInFlight(ws, uri), "an analysis no request waits for still runs")
	s, _ := ws.Current(t.Context(), uri)
	assert.NotNil(t, s)
}

// A request after a change is answered from the new text, not from the analysis of the old text that runs.
func TestCurrent_ARequestAfterAChangeIsAnsweredFromTheNewText(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"main.yammm", "doc.md"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ws := newTestWorkspace(t, quietLogger(), Config{DebounceDelay: time.Hour})
			path := filepath.Join(t.TempDir(), name)
			uri := lsputil.PathToURI(path)
			var change func(version int)
			var answer func() int
			if name == "doc.md" {
				text := "```yammm\n" + manyTypes(500) + "```\n"
				ws.OpenMarkdownDocument(uri, 1, text)
				change = func(version int) { ws.markdownDocumentChanged(uri, version, text+strings.Repeat("\n", version)) }
				answer = func() int {
					if md := ws.currentMarkdown(t.Context(), uri); md != nil {
						return md.Version
					}
					return 0
				}
			} else {
				text := manyTypes(500)
				require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
				ws.OpenDocument(uri, 1, text)
				change = func(version int) { changeText(ws, uri, version, fmt.Sprintf("%s// %d\n", text, version)) }
				answer = func() int {
					if _, doc := ws.Current(t.Context(), uri); doc != nil {
						return doc.Version
					}
					return 0
				}
			}

			change(2)
			first := make(chan int, 1)
			go func() { first <- answer() }()
			for requestInFlight(ws, uri) == nil || len(ws.sched.sem) == 0 {
				runtime.Gosched()
			}
			change(3)

			assert.Equal(t, 3, answer())
			<-first
		})
	}
}

// A request's analysis waits for a free analysis slot, and Shutdown ends the wait.
func TestCurrent_ARequestsAnalysisWaitsForAFreeSlot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ws := NewWorkspace(quietLogger(), Config{DebounceDelay: time.Hour})
		uri := openOutdated(t, ws, "schema \"main\"\n")
		for range maxConcurrentAnalysis {
			ws.sched.sem <- struct{}{}
		}

		answered := make(chan *analysis.Snapshot, 1)
		go func() {
			s, _ := ws.Current(context.Background(), uri)
			answered <- s
		}()
		synctest.Wait()
		assert.Empty(t, answered, "a request's analysis ran with every slot taken")

		start := time.Now()
		ws.Shutdown()
		assert.Less(t, time.Since(start), 3*time.Second, "Shutdown waited out its bound for an analysis waiting for a slot")
		assert.Nil(t, <-answered)
	})
}

// A request about a Markdown document while the user types is answered from one analysis, though every
// keystroke cancels the scheduled one.
func TestResolveAllUnits_AMarkdownRequestWhileTheUserTypesIsAnswered(t *testing.T) {
	t.Parallel()
	ws := newTestWorkspace(t, quietLogger(), Config{DebounceDelay: time.Hour})
	uri := lsputil.PathToURI(filepath.Join(t.TempDir(), "doc.md"))
	text := func(version int) string {
		return fmt.Sprintf("# Doc\n\n```yammm\nschema \"doc\"\n// %d\n```\n", version)
	}
	ws.OpenMarkdownDocument(uri, 1, text(1))

	stop, typing := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(typing)
		for version := 2; ; version++ {
			select {
			case <-stop:
				return
			default:
			}
			ws.ChangeDocument(uri, version, text(version))
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	for v, _ := ws.MarkdownCurrentTextForTest(uri); v == text(1) || v == text(2); v, _ = ws.MarkdownCurrentTextForTest(uri) {
		runtime.Gosched()
	}
	units := ws.ResolveAllUnits(ctx, uri)
	close(stop)
	<-typing

	require.Len(t, units, 1, "the request was not answered while the user typed")
	assert.Contains(t, units[0].Doc.Text, fmt.Sprintf("// %d", units[0].Doc.Version), "the block is not that of the version returned")
	assert.Greater(t, units[0].Doc.Version, 1, "the analysis read the text from before the typing")
}

// A file change the analysis did not read leaves it current, and one that came before the oldest change kept
// outdates it.
func TestPublishDocumentAnalysis_AFileItDidNotReadLeavesItCurrent(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	mainPath, libPath, otherPath := filepath.Join(dir, "main.yammm"), filepath.Join(dir, "lib.yammm"), filepath.Join(dir, "other.yammm")
	main := "schema \"main\"\n\nimport \"./lib\" as l\n\ntype B extends l.A {\n}\n"
	require.NoError(t, os.WriteFile(mainPath, []byte(main), 0o600))
	for _, p := range []string{libPath, otherPath} {
		require.NoError(t, os.WriteFile(p, []byte("schema \"lib\"\n\ntype A {\n\tid String primary\n}\n"), 0o600))
	}
	ws := newTestWorkspace(t, quietLogger(), Config{DebounceDelay: time.Hour})
	mainURI := lsputil.PathToURI(mainPath)
	ws.OpenDocument(mainURI, 1, main)

	run, ok := ws.analyzeDocument(t.Context(), mainURI)
	require.True(t, ok)
	ws.FileChanged(lsputil.PathToURI(otherPath), protocol.FileChangeTypeChanged)
	assert.False(t, ws.publishDocumentAnalysis(mainURI, run), "a change it did not read outdated the analysis")
	assert.Same(t, run.snapshot, latest(ws, mainURI))

	run, ok = ws.analyzeDocument(t.Context(), mainURI)
	require.True(t, ok)
	for range 2*maxChanges + 1 {
		ws.FileChanged(lsputil.PathToURI(otherPath), protocol.FileChangeTypeChanged)
	}
	assert.True(t, ws.publishDocumentAnalysis(mainURI, run), "an analysis older than the changes kept was accepted")
}

// An open of a file the analysis did not read while it ran leaves it current.
func TestPublishDocumentAnalysis_AnOpenOfAFileItDidNotReadLeavesItCurrent(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	mainPath, otherPath := filepath.Join(dir, "main.yammm"), filepath.Join(dir, "other.yammm")
	main := "schema \"main\"\n\nimport \"./lib\" as l\n\ntype B extends l.A {\n}\n"
	lib := "schema \"lib\"\n\ntype A {\n\tid String primary\n}\n"
	require.NoError(t, os.WriteFile(mainPath, []byte(main), 0o600))
	for _, p := range []string{filepath.Join(dir, "lib.yammm"), otherPath} {
		require.NoError(t, os.WriteFile(p, []byte(lib), 0o600))
	}
	ws := newTestWorkspace(t, quietLogger(), Config{DebounceDelay: time.Hour})
	mainURI := lsputil.PathToURI(mainPath)
	ws.OpenDocument(mainURI, 1, main)

	run, ok := ws.analyzeDocument(t.Context(), mainURI)
	require.True(t, ok)
	ws.OpenDocument(lsputil.PathToURI(otherPath), 1, lib)
	assert.False(t, ws.publishDocumentAnalysis(mainURI, run), "an open it did not read outdated the analysis")
	assert.Same(t, run.snapshot, latest(ws, mainURI))
}

// An edit of the entry outdates an analysis that read none of its text, such as one under a module root the
// loader refuses.
func TestPublishDocumentAnalysis_AnEditOfTheEntryOutdatesAnAnalysisThatReadNoneOfIt(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ws := newTestWorkspace(t, quietLogger(), Config{ModuleRoot: filepath.Join(dir, "caf\xff"), DebounceDelay: time.Hour})
	uri := lsputil.PathToURI(filepath.Join(dir, "m.yammm"))
	ws.OpenDocument(uri, 1, "schema \"m\"\n")

	run, ok := ws.analyzeDocument(t.Context(), uri)
	require.True(t, ok)
	require.False(t, run.snapshot.ReadsDocument(uri), "the fixture must read none of the entry's text")
	changeText(ws, uri, 2, "schema \"n\"\n")
	assert.True(t, ws.publishDocumentAnalysis(uri, run), "the entry is not analysed again")
}

// A change the workspace no longer keeps still outdates the accepted analysis it reached.
func TestRecordLocked_AnAnalysisAChangeReachedStaysOutdatedPastTheChangesKept(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	mainPath, libPath, otherPath := filepath.Join(dir, "main.yammm"), filepath.Join(dir, "lib.yammm"), filepath.Join(dir, "other.yammm")
	main := "schema \"main\"\n\nimport \"./lib\" as l\n\ntype B extends l.A {\n}\n"
	require.NoError(t, os.WriteFile(mainPath, []byte(main), 0o600))
	for _, p := range []string{libPath, otherPath} {
		require.NoError(t, os.WriteFile(p, []byte("schema \"lib\"\n\ntype A {\n\tid String primary\n}\n"), 0o600))
	}
	ws := newTestWorkspace(t, quietLogger(), Config{DebounceDelay: time.Hour})
	mainURI := lsputil.PathToURI(mainPath)
	ws.OpenDocument(mainURI, 1, main)
	ws.FileChanged(lsputil.PathToURI(libPath), protocol.FileChangeTypeChanged)
	ws.sched.cancelPending(mainURI)
	for range 2*maxChanges + 1 {
		ws.FileChanged(lsputil.PathToURI(otherPath), protocol.FileChangeTypeChanged)
	}

	ws.mu.Lock()
	defer ws.mu.Unlock()
	assert.False(t, ws.currentLocked(mainURI, ws.accepted[mainURI]))
}

// A document opened in one language and then in the other is open in the second alone.
func TestWorkspace_AnOpenInTheOtherLanguageClosesTheFirst(t *testing.T) {
	t.Parallel()
	ws := newTestWorkspace(t, testutil.DiscardLogger(), Config{})
	uri := "file:///test/doc.md"
	ws.OpenDocument(uri, 1, "schema \"x\"\n")
	ws.OpenMarkdownDocument(uri, 2, "# x\n")
	assert.False(t, ws.isOpen(uri))
	assert.True(t, ws.isMarkdown(uri))
	ws.OpenDocument(uri, 3, "schema \"x\"\n")
	assert.True(t, ws.isOpen(uri))
	assert.False(t, ws.isMarkdown(uri))
}

// A change of a document that is not open schedules no analysis, and its close leaves the open set as it was.
func TestWorkspace_AChangeOrCloseOfADocumentNotOpenIsIgnored(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ws := NewWorkspace(testutil.DiscardLogger(), Config{})
		defer ws.Shutdown()
		uri := "file:///test/never_opened.yammm"

		ws.ChangeDocument(uri, 2, "schema \"x\"\n")
		ws.sched.debounceMu.Lock()
		_, pending := ws.sched.debounces[uri]
		ws.sched.debounceMu.Unlock()
		assert.False(t, pending)

		ws.mu.Lock()
		before := ws.seq
		ws.mu.Unlock()
		ws.CloseDocument(uri)
		ws.mu.Lock()
		defer ws.mu.Unlock()
		assert.Equal(t, before, ws.seq)
	})
}
