package lsp_test

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
	lsp "github.com/simon-lentz/yammm/internal/lsp"
	"github.com/simon-lentz/yammm/internal/lsp/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/docstate"
	"github.com/simon-lentz/yammm/internal/lsp/markdown"
	"github.com/simon-lentz/yammm/internal/lsp/protocol"
	"github.com/simon-lentz/yammm/internal/lsp/testutil"
	"github.com/simon-lentz/yammm/internal/lsp/workspace"
	"github.com/simon-lentz/yammm/internal/moduleroot"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

// newTestHarnessWithServer returns an initialized client of a new server whose diagnostics it records, and
// the server.
func newTestHarnessWithServer(t *testing.T, root string) (*testutil.Harness, *lsp.Server) {
	t.Helper()
	return newTestHarnessWithServerConfig(t, root, lsp.Config{ModuleRoot: root})
}

func newTestHarnessWithServerConfig(t *testing.T, root string, cfg lsp.Config) (*testutil.Harness, *lsp.Server) {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	server := lsp.NewServer(logger, cfg)
	// A debounce timer or an analysis must not outlive the test.
	t.Cleanup(func() { _ = server.Close() })
	ctx := t.Context()
	h := testutil.NewHarness(t, server.Mux(), root)
	server.Workspace().SetNotifier(func(method string, params any) {
		_ = h.JRPCServer().Notify(ctx, method, params)
	})
	require.NoError(t, h.Initialize(), "harness initialization failed")
	return h, server
}

func newTestHarness(t *testing.T, root string) *testutil.Harness {
	t.Helper()
	h, _ := newTestHarnessWithServer(t, root)
	return h
}

func TestNewServer(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	server := lsp.NewServer(logger, lsp.Config{ModuleRoot: "/test/root"})

	require.NotNil(t, server)
	assert.NotNil(t, server.Mux())
	assert.NotNil(t, server.Workspace())
}

func TestConfig_ModuleRoot(t *testing.T) {
	t.Parallel()

	cfg := lsp.Config{ModuleRoot: "/custom/path"}
	assert.Equal(t, "/custom/path", cfg.ModuleRoot)
}

func TestConfig_Empty(t *testing.T) {
	t.Parallel()

	cfg := lsp.Config{}
	assert.Empty(t, cfg.ModuleRoot)
}

func TestServer_Close_BeforeRunStdio(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	server := lsp.NewServer(logger, lsp.Config{})

	_ = server.Close()
}

func TestServer_Close(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	server := lsp.NewServer(logger, lsp.Config{})

	assert.NoError(t, server.Close())

	assert.NoError(t, server.Close())

	assert.NoError(t, server.Close())
}

func TestServer_WorkspaceCreated(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	configured := yammmtest.HostAbs("/test")
	server := lsp.NewServer(logger, lsp.Config{ModuleRoot: configured})

	require.NotNil(t, server.Workspace())

	root, _, err := server.Workspace().FindModuleRoot(yammmtest.HostAbs("/any/path/file.yammm"))
	require.NoError(t, err)
	assert.Equal(t, configured, root)
}

func TestIntegration_InitializeSuccess(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	h := newTestHarness(t, tmpDir)
	defer h.Close()
}

func TestIntegration_FormattingWithoutOpen(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()

	content := "schema \"test\"\n\n\ntype Person {\n\tname String\n}\n\n\n"
	filePath := filepath.Join(tmpDir, "main.yammm")
	err := os.WriteFile(filePath, []byte(content), 0o600)
	require.NoError(t, err, "failed to write file")

	h := newTestHarness(t, tmpDir)
	defer h.Close()

	edits, err := h.Formatting("main.yammm")
	require.NoError(t, err, "Formatting failed")

	testutil.AssertNoFormattingNeeded(t, edits)
}

func TestIntegration_HoverWithoutOpen(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()

	content := "schema \"test\"\n\ntype Person {\n\tname String required\n\tage Integer\n}\n"
	filePath := filepath.Join(tmpDir, "main.yammm")
	err := os.WriteFile(filePath, []byte(content), 0o600)
	require.NoError(t, err, "failed to write file")

	h := newTestHarness(t, tmpDir)
	defer h.Close()

	hover, err := h.Hover("main.yammm", 2, 5)
	require.NoError(t, err, "Hover returned error")

	assert.Nil(t, hover, "Hover should return nil for unopened documents")
}

func TestIntegration_DefinitionWithoutOpen(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()

	partsContent := "schema \"parts\"\n\ntype Wheel {\n\tid String primary\n\tdiameter Integer\n}\n"
	partsPath := filepath.Join(tmpDir, "parts.yammm")
	err := os.WriteFile(partsPath, []byte(partsContent), 0o600)
	require.NoError(t, err, "failed to write parts file")

	mainContent := "schema \"main\"\n\nimport \"./parts\" as parts\n\ntype Car {\n\t*-> WHEELS (many) parts.Wheel\n}\n"
	mainPath := filepath.Join(tmpDir, "main.yammm")
	err = os.WriteFile(mainPath, []byte(mainContent), 0o600)
	require.NoError(t, err, "failed to write main file")

	h := newTestHarness(t, tmpDir)
	defer h.Close()

	result, err := h.Definition("main.yammm", 5, 22)
	require.NoError(t, err, "Definition returned error")

	assert.Nil(t, result, "Definition should return nil for unopened documents")
}

func TestIntegration_OverlayOverridesDisk(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()

	diskContent := "schema \"test\"\n\ntype Person {\n\tdiskField String primary\n}\n"
	filePath := filepath.Join(tmpDir, "main.yammm")
	err := os.WriteFile(filePath, []byte(diskContent), 0o600)
	require.NoError(t, err, "failed to write file")

	h := newTestHarness(t, tmpDir)
	defer h.Close()

	overlayContent := "schema \"test\"\n\ntype Person {\n\toverlayField String primary\n}\n"
	err = h.OpenDocument("main.yammm", overlayContent)
	require.NoError(t, err, "OpenDocument failed")

	hover, err := h.Hover("main.yammm", 3, 1)
	require.NoError(t, err, "Hover failed")

	if hover != nil {
		testutil.AssertHoverContains(t, hover, "overlayField")
	} else {
		symbols, err := h.DocumentSymbols("main.yammm")
		require.NoError(t, err, "DocumentSymbols failed")
		testutil.AssertDocumentSymbolExists(t, symbols, "overlayField")
	}
}

func TestIntegration_DiskFallbackForUnopened(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()

	partsContent := "schema \"parts\"\n\ntype Wheel {\n\tid String primary\n\tdiameter Integer\n}\n"
	partsPath := filepath.Join(tmpDir, "parts.yammm")
	err := os.WriteFile(partsPath, []byte(partsContent), 0o600)
	require.NoError(t, err, "failed to write parts file")

	mainContent := "schema \"main\"\n\nimport \"./parts\" as parts\n\ntype Car extends parts.Wheel {\n\tcolor String\n}\n"
	mainPath := filepath.Join(tmpDir, "main.yammm")
	err = os.WriteFile(mainPath, []byte(mainContent), 0o600)
	require.NoError(t, err, "failed to write main file")

	h := newTestHarness(t, tmpDir)
	defer h.Close()

	err = h.OpenDocument("main.yammm", mainContent)
	require.NoError(t, err, "OpenDocument failed")

	result, err := h.Definition("main.yammm", 4, 24)
	require.NoError(t, err, "Definition failed")

	require.NotNil(t, result, "Definition returned nil - schema may be invalid or symbol index missing")

	testutil.AssertLocationURI(t, *result, "parts.yammm")
}

func TestIntegration_OpenedImportOverridesDisk(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()

	partsContentDisk := "schema \"parts\"\n\ntype DiskWheel {\n\tid String primary\n\tdiskDiameter Integer\n}\n"
	partsPath := filepath.Join(tmpDir, "parts.yammm")
	err := os.WriteFile(partsPath, []byte(partsContentDisk), 0o600)
	require.NoError(t, err, "failed to write parts file")

	h := newTestHarness(t, tmpDir)
	defer h.Close()

	partsContentOverlay := "schema \"parts\"\n\ntype OverlayWheel {\n\tid String primary\n\toverlayDiameter Integer\n}\n"
	err = h.OpenDocument("parts.yammm", partsContentOverlay)
	require.NoError(t, err, "OpenDocument parts failed")

	symbols, err := h.DocumentSymbols("parts.yammm")
	require.NoError(t, err, "DocumentSymbols failed")

	testutil.AssertDocumentSymbolExists(t, symbols, "OverlayWheel")
}

// With no yammm.mod above it, a document's root is its own directory, as on the command line.
func TestIntegration_AWorkspaceFolderIsNoModuleRoot(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)

	folder := t.TempDir()
	for _, d := range []string{"lib", "sub"} {
		require.NoError(t, os.MkdirAll(filepath.Join(folder, d), 0o750))
	}
	require.NoError(t, os.WriteFile(filepath.Join(folder, "lib", "dep.yammm"),
		[]byte("schema \"dep\"\n\ntype P {\n\tpid String primary\n}\n"), 0o600))
	content := "schema \"entry\"\n\nimport \"lib/dep\" as dep\n\ntype T {\n\tid String primary\n}\n"
	entry := filepath.Join(folder, "sub", "entry.yammm")
	require.NoError(t, os.WriteFile(entry, []byte(content), 0o600))

	_, loadErr := schema.Load(t.Context(), entry)
	re, ok := errors.AsType[*diag.ResultError](loadErr)
	require.True(t, ok, "the command line's load = %v, want a refusal", loadErr)
	var want []string
	for issue := range re.Result.Issues() {
		want = append(want, issue.Message())
	}

	h, _ := newTestHarnessWithServerConfig(t, folder, lsp.Config{})
	defer h.Close()
	require.NoError(t, h.OpenDocument(entry, content))

	uri := testutil.PathToURI(entry)
	require.Eventually(t, func() bool {
		h.Sync()
		return len(h.Diagnostics(uri)) > 0
	}, analysisTimeout, 10*time.Millisecond, "the unresolved import should produce a diagnostic")
	var got []string
	for _, d := range h.Diagnostics(uri) {
		got = append(got, d.Message)
	}
	assert.Equal(t, want, got, "the editor and the command line report one refusal")
}

func TestIntegration_MultiDocumentWorkflow(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()

	typesContent := "schema \"types\"\n\ntype Entity {\n\tid UUID primary\n\tcreatedAt Timestamp required\n}\n"
	typesPath := filepath.Join(tmpDir, "types.yammm")
	err := os.WriteFile(typesPath, []byte(typesContent), 0o600)
	require.NoError(t, err, "failed to write types.yammm")

	mainContent := "schema \"main\"\nimport \"./types\" as types\n\ntype User extends types.Entity {\n\tname String required\n\temail String required\n}\n"
	mainPath := filepath.Join(tmpDir, "main.yammm")
	err = os.WriteFile(mainPath, []byte(mainContent), 0o600)
	require.NoError(t, err, "failed to write main.yammm")

	h := newTestHarness(t, tmpDir)
	defer h.Close()

	err = h.OpenDocument(typesPath, typesContent)
	require.NoError(t, err, "OpenDocument types.yammm failed")
	err = h.OpenDocument(mainPath, mainContent)
	require.NoError(t, err, "OpenDocument main.yammm failed")

	typesSymbols, err := h.DocumentSymbols(typesPath)
	require.NoError(t, err, "DocumentSymbols types.yammm failed")
	testutil.AssertDocumentSymbolExists(t, typesSymbols, "Entity")

	mainSymbols, err := h.DocumentSymbols(mainPath)
	require.NoError(t, err, "DocumentSymbols main.yammm failed")
	testutil.AssertDocumentSymbolExists(t, mainSymbols, "User")

	result, err := h.Definition(mainPath, 3, 26)
	require.NoError(t, err, "Definition failed")

	require.NotNil(t, result, "Definition returned nil - schema may be invalid or symbol index missing")

	testutil.AssertLocationURI(t, *result, "types.yammm")
}

func TestIntegration_FormattingRoundTrip_ASCII(t *testing.T) {
	t.Parallel()

	unformatted, err := os.ReadFile("testdata/lsp/formatting/unformatted.yammm")
	require.NoError(t, err, "failed to read unformatted fixture")

	tmpDir := t.TempDir()
	filePath := filepath.Join(tmpDir, "main.yammm")
	err = os.WriteFile(filePath, unformatted, 0o600)
	require.NoError(t, err, "failed to write file")

	h := newTestHarness(t, tmpDir)
	defer h.Close()

	err = h.OpenDocument("main.yammm", string(unformatted))
	require.NoError(t, err, "OpenDocument failed")

	edits, err := h.Formatting("main.yammm")
	require.NoError(t, err, "Formatting failed")

	testutil.AssertFormattingApplied(t, edits)

	result := testutil.ApplyEdits(string(unformatted), edits)
	yammmtest.Golden(t, "lsp/formatting/formatted.yammm", []byte(result))
}

func TestFormatting_UsesTheFormatterForIntraLineSpacing(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	content := "schema \"test\"\n\ntype   A{\n\tname String\n}\n"
	filePath := filepath.Join(tmpDir, "test.yammm")
	err := os.WriteFile(filePath, []byte(content), 0o600)
	require.NoError(t, err, "failed to write file")

	h := newTestHarness(t, tmpDir)
	defer h.Close()

	err = h.OpenDocument("test.yammm", content)
	require.NoError(t, err, "OpenDocument failed")

	edits, err := h.Formatting("test.yammm")
	require.NoError(t, err, "Formatting failed")

	require.NotEmpty(t, edits, "expected formatting edits for intra-line spacing normalization")

	result := testutil.ApplyEdits(content, edits)
	assert.Contains(t, result, "type A {", "expected formatted text to normalize type spacing")
}

func TestNewServer_TakesANilLogger(t *testing.T) {
	t.Parallel()

	server := lsp.NewServer(nil, lsp.Config{})
	defer server.Close()

	assert.NotNil(t, server.Workspace())
}

func TestFormatting_MultibyteDocumentEditStartsAtTheOrigin(t *testing.T) {
	t.Parallel()

	content := "schema \"日本語\"\n\ntype Person {    \n\tname String\n}\n"

	tmpDir := t.TempDir()
	filePath := filepath.Join(tmpDir, "test.yammm")
	err := os.WriteFile(filePath, []byte(content), 0o600)
	require.NoError(t, err, "failed to write file")

	h := newTestHarness(t, tmpDir)
	defer h.Close()

	err = h.OpenDocument("test.yammm", content)
	require.NoError(t, err, "OpenDocument failed")

	edits, err := h.Formatting("test.yammm")
	require.NoError(t, err, "Formatting failed")

	if len(edits) == 0 {
		return
	}

	edit := edits[0]
	assert.Equal(t, uint32(0), edit.Range.Start.Line, "edit range should start at line 0")
	assert.Equal(t, uint32(0), edit.Range.Start.Character, "edit range should start at character 0")
}

func TestIntegration_FormattingRoundTrip_Multibyte(t *testing.T) {
	t.Parallel()

	unformatted := "schema \"nihongo\" // 日本語\n\ntype   Person{\n    name String  primary // 名前\n    tag String\n}\n// 最後 😀\n"
	expected := "schema \"nihongo\" // 日本語\n\ntype Person {\n\tname String primary // 名前\n\ttag  String\n}\n// 最後 😀\n"

	tmpDir := t.TempDir()
	filePath := filepath.Join(tmpDir, "test.yammm")
	err := os.WriteFile(filePath, []byte(unformatted), 0o600)
	require.NoError(t, err, "failed to write file")

	h := newTestHarness(t, tmpDir)
	defer h.Close()

	err = h.OpenDocument("test.yammm", unformatted)
	require.NoError(t, err, "OpenDocument failed")

	edits, err := h.Formatting("test.yammm")
	require.NoError(t, err, "Formatting failed")

	require.NotEmpty(t, edits, "expected formatting edits, got none")

	result := testutil.ApplyEdits(unformatted, edits)
	assert.Equal(t, expected, result, "round-trip result != expected")

	ctx := t.Context()
	s, loadErr := schema.LoadString(ctx, result, "test.yammm")
	require.NoError(t, loadErr, "formatted output failed to load: %s", loadErr)
	assert.Equal(t, "nihongo", s.Name(), "schema name mismatch")
}

func TestCompletion_MultibyteDocument_Integration(t *testing.T) {
	t.Parallel()

	content := "schema \"日本語テスト\"\n\ntype 人物 {\n\t名前 String\n}\n"

	tests := []struct {
		name string
		line int
		char int
	}{
		{"line 0, start", 0, 0},
		{"line 0, at schema name start", 0, 8},
		{"line 0, mid CJK char", 0, 9},
		{"line 2, before type name", 2, 5},
		{"line 2, mid first CJK char", 2, 6},
		{"line 2, at opening brace", 2, 12},
		{"line 3, at property name", 3, 1},
		{"line 3, mid property name", 3, 2},
		{"line 3, after property name", 3, 8},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			tmpDir := t.TempDir()
			filePath := filepath.Join(tmpDir, "main.yammm")
			err := os.WriteFile(filePath, []byte(content), 0o600)
			require.NoError(t, err, "failed to write file")

			h := newTestHarness(t, tmpDir)
			defer h.Close()

			err = h.OpenDocument(filePath, content)
			require.NoError(t, err, "OpenDocument failed")

			result, err := h.Completion(filePath, tt.line, tt.char)
			require.NoError(t, err, "completion failed")

			t.Logf("got %d completion items", len(result))
		})
	}
}

func TestCompletion_TypeBodyOffersItems(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	content := "schema \"test\"\n\ntype Person {\n\tname String\n}\n"
	filePath := filepath.Join(tmpDir, "main.yammm")
	err := os.WriteFile(filePath, []byte(content), 0o600)
	require.NoError(t, err, "failed to write file")

	h := newTestHarness(t, tmpDir)
	defer h.Close()

	err = h.OpenDocument(filePath, content)
	require.NoError(t, err, "OpenDocument failed")

	result, err := h.Completion(filePath, 3, 0)
	require.NoError(t, err, "completion failed")

	assert.NotEmpty(t, result, "expected completion items for type body context")
}

const (
	analysisTimeout   = 5 * time.Second
	testDebounceDelay = 1 * time.Millisecond
)

func TestTemporal_DebouncePipeline(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	h, _ := newTestHarnessWithServerConfig(t, tmpDir,
		lsp.Config{ModuleRoot: tmpDir, DebounceDelay: testDebounceDelay})
	defer h.Close()

	contentA := "schema \"test\"\n\ntype Alpha {\n\tname String primary\n}\n"
	require.NoError(t, h.OpenDocument("test.yammm", contentA))
	h.Sync()

	symbols, err := h.DocumentSymbols("test.yammm")
	require.NoError(t, err)
	testutil.AssertDocumentSymbolExists(t, symbols, "Alpha")

	contentB := "schema \"test\"\n\ntype Beta {\n\tid String primary\n\tage Integer\n}\n"
	require.NoError(t, h.ChangeDocument("test.yammm", contentB, 2))

	require.Eventually(t, func() bool {
		h.Sync()
		syms, symErr := h.DocumentSymbols("test.yammm")
		return symErr == nil && testutil.HasDocumentSymbol(syms, "Beta")
	}, analysisTimeout, 10*time.Millisecond, "expected Beta symbol after change is analyzed")
}

func TestTemporal_RapidEditsSettle(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	h, _ := newTestHarnessWithServerConfig(t, tmpDir,
		lsp.Config{ModuleRoot: tmpDir, DebounceDelay: testDebounceDelay})
	defer h.Close()

	require.NoError(t, h.OpenDocument("test.yammm", "schema \"test\"\n"))
	h.Sync()

	for i := range 9 {
		require.NoError(t, h.ChangeDocument("test.yammm",
			fmt.Sprintf("schema \"test\"\n\ntype Intermediate%d {\n\tf String primary\n}\n", i), i+2))
	}

	finalContent := "schema \"test\"\n\ntype Final {\n\tname String primary\n}\n"
	require.NoError(t, h.ChangeDocument("test.yammm", finalContent, 11))

	require.Eventually(t, func() bool {
		h.Sync()
		syms, err := h.DocumentSymbols("test.yammm")
		if err != nil {
			return false
		}
		return testutil.HasDocumentSymbol(syms, "Final")
	}, analysisTimeout, 10*time.Millisecond, "expected Final symbol after rapid edits settle")
}

// The clock is fake, since a real sleep past the default debounce is too long for a test.
func TestTemporal_CloseCancelsPendingAnalysis(t *testing.T) {
	tmpDir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		h, _ := newTestHarnessWithServer(t, tmpDir)
		defer h.Close()

		require.NoError(t, h.OpenDocument("test.yammm",
			"schema \"test\"\n\ntype Alpha {\n\tname String primary\n}\n"))
		h.Sync()
		synctest.Wait()

		uri := testutil.PathToURI(filepath.Join(tmpDir, "test.yammm"))
		require.Eventually(t, func() bool {
			syms, err := h.DocumentSymbols("test.yammm")
			return err == nil && testutil.HasDocumentSymbol(syms, "Alpha")
		}, time.Second, 10*time.Millisecond, "the outline should exist after open")

		require.NoError(t, h.ChangeDocument("test.yammm", "not valid!!!", 2))
		require.NoError(t, h.CloseDocument("test.yammm"))
		h.Sync()

		time.Sleep(2 * workspace.DefaultDebounceDelay)
		synctest.Wait()

		syms, err := h.DocumentSymbols("test.yammm")
		require.NoError(t, err)
		assert.Empty(t, syms, "a closed document has no outline")
		assert.Empty(t, h.Diagnostics(uri), "diagnostics should be cleared after close")
	})
}

func TestTemporal_ConcurrentOpenChangeClose(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ws := workspace.NewWorkspace(logger, workspace.Config{DebounceDelay: testDebounceDelay})

	const numURIs = 10
	const iterations = 20
	var wg sync.WaitGroup

	for i := range numURIs {
		uri := fmt.Sprintf("file:///test/file%d.yammm", i)

		wg.Go(func() {
			for j := range iterations {
				content := fmt.Sprintf("schema \"test%d\"\n\ntype T%d_%d {\n\tf String\n}\n", i, i, j)
				if j == 0 {
					ws.OpenDocument(uri, 1, content)
				} else {
					ws.ChangeDocument(uri, j+1, content)
				}
			}
		})

		wg.Go(func() {
			for range iterations {
				_ = ws.GetDocumentSnapshot(uri)
			}
		})
	}

	wg.Wait()

	for i := range numURIs {
		uri := fmt.Sprintf("file:///test/file%d.yammm", i)
		ws.CloseDocument(uri)
	}
	ws.Shutdown()
}

func TestTemporal_ConcurrentOpenCloseRace(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ws := workspace.NewWorkspace(logger, workspace.Config{DebounceDelay: testDebounceDelay})

	const iterations = 50
	uri := "file:///test/race.yammm"
	var wg sync.WaitGroup

	wg.Go(func() {
		for i := range iterations {
			content := fmt.Sprintf("schema \"test\"\n\ntype T%d {\n\tf String\n}\n", i)
			ws.OpenDocument(uri, i+1, content)
		}
	})

	wg.Go(func() {
		for range iterations {
			ws.CloseDocument(uri)
		}
	})

	wg.Wait()
	ws.Shutdown()
}

func TestMarkdownIntegration_DiagnosticsInCodeBlock(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	h, server := newTestHarnessWithServer(t, tmpDir)
	defer h.Close()

	content := "# Test\n\n```yammm\nnot valid schema!!!\n```\n"
	mdPath := filepath.Join(tmpDir, "test.md")
	require.NoError(t, os.WriteFile(mdPath, []byte(content), 0o600))

	uri := testutil.PathToURI(mdPath)
	server.Workspace().MarkdownDocumentOpenedForTest(uri, 1, content)

	collector := &testutil.NotificationCollector{}
	server.Workspace().SetNotifier(collector.Notify)
	server.Workspace().AnalyzeMarkdownAndPublish(t.Context(), uri)

	diags := collector.DiagnosticsFor(uri)
	assert.NotEmpty(t, diags, "expected diagnostics for syntax error in code block")

	var hasMarkdownCoords bool
	for _, d := range diags {
		if int(d.Range.Start.Line) >= 3 {
			hasMarkdownCoords = true
			break
		}
	}
	assert.True(t, hasMarkdownCoords,
		"expected at least one diagnostic with markdown-coordinate line >= 3, got: %+v", diags)
}

func TestMarkdownIntegration_HoverInCodeBlock(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	h := newTestHarness(t, tmpDir)
	defer h.Close()

	content := "# Test\n\n```yammm\nschema \"test\"\n\ntype Foo {\n    id String primary\n}\n```\n"
	mdPath := filepath.Join(tmpDir, "hover.md")
	require.NoError(t, os.WriteFile(mdPath, []byte(content), 0o600))

	err := h.OpenMarkdownDocument(mdPath, content)
	require.NoError(t, err)

	hover, err := h.Hover(mdPath, 5, 5)
	require.NoError(t, err)
	require.NotNil(t, hover, "expected hover result for type name in code block")

	if hover.Range != nil {
		assert.GreaterOrEqual(t, int(hover.Range.Start.Line), 3,
			"hover range should be in markdown coordinates")
	}
}

func TestMarkdownIntegration_OutsideCodeBlock(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	h := newTestHarness(t, tmpDir)
	defer h.Close()

	content := "# Test\n\nSome prose here.\n\n```yammm\nschema \"test\"\n```\n"
	mdPath := filepath.Join(tmpDir, "outside.md")
	require.NoError(t, os.WriteFile(mdPath, []byte(content), 0o600))

	err := h.OpenMarkdownDocument(mdPath, content)
	require.NoError(t, err)

	hover, err := h.Hover(mdPath, 2, 0)
	require.NoError(t, err)
	assert.Nil(t, hover, "expected nil hover for prose position outside code block")
}

func TestMarkdownIntegration_CompletionOutsideCodeBlock(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	h := newTestHarness(t, tmpDir)
	defer h.Close()

	content := "# Test\n\nSome prose here.\n\n```yammm\nschema \"test\"\n```\n"
	mdPath := filepath.Join(tmpDir, "comp_outside.md")
	require.NoError(t, os.WriteFile(mdPath, []byte(content), 0o600))

	err := h.OpenMarkdownDocument(mdPath, content)
	require.NoError(t, err)

	result, err := h.Completion(mdPath, 2, 0)
	require.NoError(t, err)
	assert.Nil(t, result, "expected nil completion for prose position outside code block")
}

func TestMarkdownIntegration_DefinitionOutsideCodeBlock(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	h := newTestHarness(t, tmpDir)
	defer h.Close()

	content := "# Test\n\nSome prose here.\n\n```yammm\nschema \"test\"\n```\n"
	mdPath := filepath.Join(tmpDir, "def_outside.md")
	require.NoError(t, os.WriteFile(mdPath, []byte(content), 0o600))

	err := h.OpenMarkdownDocument(mdPath, content)
	require.NoError(t, err)

	result, err := h.Definition(mdPath, 2, 0)
	require.NoError(t, err)
	assert.Nil(t, result, "expected nil definition for prose position outside code block")
}

func TestMarkdownIntegration_SymbolsNoCodeBlocks(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	h := newTestHarness(t, tmpDir)
	defer h.Close()

	content := "# Just Prose\n\nNo code blocks here.\n\nMore text.\n"
	mdPath := filepath.Join(tmpDir, "no_blocks.md")
	require.NoError(t, os.WriteFile(mdPath, []byte(content), 0o600))

	err := h.OpenMarkdownDocument(mdPath, content)
	require.NoError(t, err)

	symbols, err := h.DocumentSymbols(mdPath)
	require.NoError(t, err)
	assert.Nil(t, symbols, "expected nil symbols for markdown with no code blocks")
}

func TestMarkdownIntegration_MultipleBlocks(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	h := newTestHarness(t, tmpDir)
	defer h.Close()

	content := "# Block One\n\n```yammm\nschema \"block_one\"\n\ntype Alpha {\n    id String primary\n}\n```\n\n# Block Two\n\n```yammm\nschema \"block_two\"\n\ntype Beta {\n    name String primary\n}\n```\n"
	mdPath := filepath.Join(tmpDir, "multi.md")
	require.NoError(t, os.WriteFile(mdPath, []byte(content), 0o600))

	err := h.OpenMarkdownDocument(mdPath, content)
	require.NoError(t, err)

	hover1, err := h.Hover(mdPath, 5, 5)
	require.NoError(t, err)
	require.NotNil(t, hover1, "expected hover in first block")

	hover2, err := h.Hover(mdPath, 15, 5)
	require.NoError(t, err)
	require.NotNil(t, hover2, "expected hover in second block")

	symbols, err := h.DocumentSymbols(mdPath)
	require.NoError(t, err)
	require.NotNil(t, symbols, "expected symbols from both blocks")

	assert.GreaterOrEqual(t, len(symbols), 2, "expected symbols from both blocks")
}

func TestMarkdownIntegration_CompletionInBlock(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	h := newTestHarness(t, tmpDir)
	defer h.Close()

	content := "# Test\n\n```yammm\nschema \"test\"\n\ntype Foo {\n    \n}\n```\n"
	mdPath := filepath.Join(tmpDir, "completion.md")
	require.NoError(t, os.WriteFile(mdPath, []byte(content), 0o600))

	err := h.OpenMarkdownDocument(mdPath, content)
	require.NoError(t, err)

	result, err := h.Completion(mdPath, 6, 4)
	require.NoError(t, err)
	require.NotNil(t, result, "expected completion items inside code block")

	assert.NotEmpty(t, result, "expected completion items")
}

func TestMarkdownIntegration_ImportRejection(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	h, server := newTestHarnessWithServer(t, tmpDir)
	defer h.Close()

	content := "# Import Test\n\n```yammm\nschema \"import_test\"\n\nimport \"./sibling\" as s\n\ntype Foo {\n    id String primary\n}\n```\n"
	mdPath := filepath.Join(tmpDir, "imports.md")
	require.NoError(t, os.WriteFile(mdPath, []byte(content), 0o600))

	uri := testutil.PathToURI(mdPath)
	server.Workspace().MarkdownDocumentOpenedForTest(uri, 1, content)

	collector := &testutil.NotificationCollector{}
	server.Workspace().SetNotifier(collector.Notify)
	server.Workspace().AnalyzeMarkdownAndPublish(t.Context(), uri)

	diags := collector.DiagnosticsFor(uri)
	require.NotEmpty(t, diags, "expected diagnostics for import rejection")

	var found bool
	for _, d := range diags {
		if d.Code == nil {
			continue
		}
		codeVal, ok := d.Code.Value.(string)
		if !ok || codeVal != "E_IMPORT_NOT_ALLOWED" {
			continue
		}
		found = true
		require.NotNil(t, d.Severity, "E_IMPORT_NOT_ALLOWED diagnostic should have severity")
		assert.Equal(t, protocol.DiagnosticSeverityError, *d.Severity,
			"E_IMPORT_NOT_ALLOWED is an error in markdown as in a file")
		assert.GreaterOrEqual(t, int(d.Range.Start.Line), 3,
			"diagnostic should be in markdown coordinates")
		break
	}
	assert.True(t, found, "expected E_IMPORT_NOT_ALLOWED diagnostic, got: %+v", diags)

	err := h.OpenMarkdownDocument(mdPath, content)
	require.NoError(t, err)
	h.Sync()
	_, err = h.DocumentSymbols(mdPath)
	require.NoError(t, err, "document symbols should not error despite import rejection")
}

// severityByCode returns the severity of each published code, and skips a diagnostic without a code or
// severity.
func severityByCode(diags []protocol.Diagnostic) map[string]protocol.DiagnosticSeverity {
	byCode := make(map[string]protocol.DiagnosticSeverity)
	for _, d := range diags {
		if d.Code == nil || d.Severity == nil {
			continue
		}
		if codeVal, ok := d.Code.Value.(string); ok {
			byCode[codeVal] = *d.Severity
		}
	}
	return byCode
}

// The rejected import does not hide the block's own error, and a reference through the rejected alias draws no
// unknown-type diagnostic.
func TestMarkdownIntegration_ImportRejectionDoesNotSuppressOtherDiagnostics(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	h, server := newTestHarnessWithServer(t, tmpDir)
	defer h.Close()

	content := "# Import Test\n\n```yammm\nschema \"import_test\"\n\nimport \"./sibling\" as s\n\ntype NoKey {\n    name String\n}\n\ntype Keyed extends s.Base {\n    id String primary\n}\n```\n"
	mdPath := filepath.Join(tmpDir, "imports_continue.md")
	require.NoError(t, os.WriteFile(mdPath, []byte(content), 0o600))

	uri := testutil.PathToURI(mdPath)
	server.Workspace().MarkdownDocumentOpenedForTest(uri, 1, content)

	collector := &testutil.NotificationCollector{}
	server.Workspace().SetNotifier(collector.Notify)
	server.Workspace().AnalyzeMarkdownAndPublish(t.Context(), uri)

	diags := collector.DiagnosticsFor(uri)
	require.NotEmpty(t, diags, "expected diagnostics for the block")

	byCode := severityByCode(diags)

	assert.Equal(t, protocol.DiagnosticSeverityError, byCode["E_IMPORT_NOT_ALLOWED"])
	assert.Equal(t, protocol.DiagnosticSeverityError, byCode["E_NO_PRIMARY_KEY"],
		"the block's own error is reported beside the rejection")
	assert.NotContains(t, byCode, "E_UNKNOWN_TYPE",
		"references through the rejected alias are deferred, not unknown")
	assert.NotContains(t, byCode, "E_IMPORT_RESOLVE",
		"rejected imports are never probed")
}

// Every import-declaration code keeps the loader's severity in a block.
func TestMarkdownIntegration_ImportDeclarationErrorsAreErrors(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	h, server := newTestHarnessWithServer(t, tmpDir)
	defer h.Close()

	content := "# Dup Import\n\n```yammm\nschema \"dup\"\n\nimport \"./a\" as x\nimport \"./b\" as x\n\ntype NoKey {\n    name String\n}\n```\n"
	mdPath := filepath.Join(tmpDir, "dup_import.md")
	require.NoError(t, os.WriteFile(mdPath, []byte(content), 0o600))

	uri := testutil.PathToURI(mdPath)
	server.Workspace().MarkdownDocumentOpenedForTest(uri, 1, content)

	collector := &testutil.NotificationCollector{}
	server.Workspace().SetNotifier(collector.Notify)
	server.Workspace().AnalyzeMarkdownAndPublish(t.Context(), uri)

	diags := collector.DiagnosticsFor(uri)
	require.NotEmpty(t, diags, "expected diagnostics for the block")

	byCode := severityByCode(diags)

	for _, code := range []string{"E_IMPORT_NOT_ALLOWED", "E_DUPLICATE_IMPORT", "E_NO_PRIMARY_KEY"} {
		assert.Equal(t, protocol.DiagnosticSeverityError, byCode[code], code)
	}
}

func TestMarkdownIntegration_CloseCleansDiagnostics(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	h := newTestHarness(t, tmpDir)
	defer h.Close()

	content := "# Test\n\n```yammm\nschema \"test\"\n\ntype Foo {\n    id String primary\n}\n```\n"
	mdPath := filepath.Join(tmpDir, "close.md")
	require.NoError(t, os.WriteFile(mdPath, []byte(content), 0o600))

	err := h.OpenMarkdownDocument(mdPath, content)
	require.NoError(t, err)

	hover, err := h.Hover(mdPath, 5, 5)
	require.NoError(t, err)
	require.NotNil(t, hover, "expected hover before close")

	err = h.CloseDocument(mdPath)
	require.NoError(t, err)

	hover, err = h.Hover(mdPath, 5, 5)
	require.NoError(t, err)
	assert.Nil(t, hover, "expected nil hover after close")
}

func TestMarkdownIntegration_StaleVersionRejection(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	h, server := newTestHarnessWithServer(t, tmpDir)
	defer h.Close()

	content := "# Test\n\n```yammm\nschema \"test\"\n\ntype Foo {\n    id String primary\n}\n```\n"
	mdPath := filepath.Join(tmpDir, "stale.md")
	require.NoError(t, os.WriteFile(mdPath, []byte(content), 0o600))

	err := h.OpenMarkdownDocument(mdPath, content)
	require.NoError(t, err)

	updatedContent := "# Updated\n\n```yammm\nschema \"updated\"\n\ntype Bar {\n    name String primary\n}\n```\n"
	err = h.ChangeDocument(mdPath, updatedContent, 2)
	require.NoError(t, err)

	err = h.ChangeDocument(mdPath, content, 1)
	require.NoError(t, err)

	h.Sync()

	uri := testutil.PathToURI(mdPath)
	text, ok := server.Workspace().MarkdownCurrentTextForTest(uri)
	require.True(t, ok, "markdown document should still be tracked")
	assert.Equal(t, updatedContent, text, "stale v1 change should not overwrite v2 content")
}

func TestMarkdownIntegration_FormattingReturnsEmpty(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	h := newTestHarness(t, tmpDir)
	defer h.Close()

	content := "# Test\n\n```yammm\nschema \"test\"\n\ntype Foo {\n    id String primary\n}\n```\n"
	mdPath := filepath.Join(tmpDir, "format.md")
	require.NoError(t, os.WriteFile(mdPath, []byte(content), 0o600))

	err := h.OpenMarkdownDocument(mdPath, content)
	require.NoError(t, err)

	edits, err := h.Formatting(mdPath)
	require.NoError(t, err)
	assert.Empty(t, edits, "formatting should return empty edits for markdown files")
}

func TestMarkdownIntegration_IgnoreNonMarkdownExtension(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	h := newTestHarness(t, tmpDir)
	defer h.Close()

	content := "# Test\n\n```yammm\nschema \"test\"\n\ntype Foo {\n    id String primary\n}\n```\n"
	txtPath := filepath.Join(tmpDir, "test.txt")
	require.NoError(t, os.WriteFile(txtPath, []byte(content), 0o600))

	uri := testutil.PathToURI(txtPath)
	err := h.OpenDocumentRaw(uri, "plaintext", content)
	require.NoError(t, err)

	hover, err := h.Hover(txtPath, 5, 5)
	require.NoError(t, err)
	assert.Nil(t, hover, "expected nil hover for .txt file")
}

func TestMarkdownIntegration_SnippetBlockNoSchema(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	h := newTestHarness(t, tmpDir)
	defer h.Close()

	content := "# Snippet Example\n\n```yammm\ntype Foo {\n    id String primary\n    name String required\n}\n```\n"
	mdPath := filepath.Join(tmpDir, "snippet.md")
	require.NoError(t, os.WriteFile(mdPath, []byte(content), 0o600))

	err := h.OpenMarkdownDocument(mdPath, content)
	require.NoError(t, err)

	hover, err := h.Hover(mdPath, 3, 5)
	require.NoError(t, err)
	require.NotNil(t, hover, "expected hover result for type name in snippet block")

	if hover.Range != nil {
		assert.GreaterOrEqual(t, int(hover.Range.Start.Line), 3,
			"hover range should be in markdown coordinates")
	}

	symbols, err := h.DocumentSymbols(mdPath)
	require.NoError(t, err)
	require.NotNil(t, symbols, "expected document symbols for snippet block")

	{
		var foundFoo bool
		for _, sym := range symbols {
			if sym.Name == "Foo" {
				foundFoo = true
				assert.GreaterOrEqual(t, int(sym.Range.Start.Line), 3,
					"Foo symbol range should be in markdown coordinates")
				break
			}
			for _, child := range sym.Children {
				if child.Name == "Foo" {
					foundFoo = true
					break
				}
			}
		}
		assert.True(t, foundFoo, "expected Foo symbol in document symbols")
	}
}

func TestMarkdownIntegration_FeaturesWithMarkdownOnly(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	h := newTestHarness(t, tmpDir)
	defer h.Close()

	content := "# Only Markdown\n\n```yammm\nschema \"md_only\"\n\ntype Solo {\n    id String primary\n}\n```\n"
	mdPath := filepath.Join(tmpDir, "only.md")
	require.NoError(t, os.WriteFile(mdPath, []byte(content), 0o600))

	err := h.OpenMarkdownDocument(mdPath, content)
	require.NoError(t, err)

	hover, err := h.Hover(mdPath, 5, 5)
	require.NoError(t, err)
	require.NotNil(t, hover, "hover should work with only .md files open")

	result, err := h.Completion(mdPath, 6, 4)
	require.NoError(t, err)
	require.NotNil(t, result, "completion should work with only .md files open")

	symbols, err := h.DocumentSymbols(mdPath)
	require.NoError(t, err)
	require.NotNil(t, symbols, "symbols should work with only .md files open")

	edits, err := h.Formatting(mdPath)
	require.NoError(t, err)
	assert.Empty(t, edits, "formatting returns empty for markdown")
}

func TestMarkdownIntegration_Fixtures(t *testing.T) {
	t.Parallel()

	fixtureDir := filepath.Join("testdata", "lsp", "markdown")

	tests := []struct {
		name      string
		file      string
		hoverLine int
	}{
		{name: "simple", file: "simple.md", hoverLine: 7},
		{name: "errors", file: "errors.md", hoverLine: -1},
		{name: "imports", file: "imports.md", hoverLine: 7},
		{name: "indented", file: "indented.md", hoverLine: 19},
		{name: "multiple", file: "multiple.md", hoverLine: 7},
		{name: "nested", file: "nested.md", hoverLine: -1},
		{name: "empty", file: "empty.md", hoverLine: -1},
		{name: "malformed", file: "malformed.md", hoverLine: -1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			tmpDir := t.TempDir()
			h := newTestHarness(t, tmpDir)
			defer h.Close()

			data, err := os.ReadFile(filepath.Join(fixtureDir, tt.file))
			require.NoError(t, err)
			content := docstate.NormalizeLineEndings(string(data))

			mdPath := filepath.Join(tmpDir, tt.file)
			require.NoError(t, os.WriteFile(mdPath, []byte(content), 0o600))

			err = h.OpenMarkdownDocument(mdPath, content)
			require.NoError(t, err, "opening fixture %s should not error", tt.file)

			_, err = h.DocumentSymbols(mdPath)
			require.NoError(t, err, "symbols for fixture %s should not error", tt.file)

			if tt.hoverLine >= 0 {
				_, err = h.Hover(mdPath, tt.hoverLine, 5)
				require.NoError(t, err, "hover for fixture %s should not error", tt.file)
			}
		})
	}
}

func TestMarkdownIntegration_CompletionNilSnapshot(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()

	mdContent := "```yammm\nschema \"test\"\n```\n"
	mdPath := filepath.Join(tmpDir, "completion.md")
	require.NoError(t, os.WriteFile(mdPath, []byte(mdContent), 0o600))

	h, server := newTestHarnessWithServer(t, tmpDir)
	defer h.Close()

	uri := testutil.PathToURI(mdPath)
	server.Workspace().MarkdownDocumentOpenedForTest(uri, 1, mdContent)

	id, _ := markdown.VirtualSourceID(0)

	server.Workspace().SetMarkdownBlocksForTest(uri, []markdown.CodeBlock{
		{
			Content:   "schema \"test\"\n",
			SourceID:  id,
			StartLine: 1,
			EndLine:   2,
		},
	}, []*analysis.Snapshot{nil})

	result, err := h.Completion(mdPath, 1, 0)
	require.NoError(t, err)
	require.NotNil(t, result, "completion should return items even with nil snapshot (graceful degradation)")

	assert.NotEmpty(t, result, "expected keyword/snippet completions")
}

func TestMarkdownIntegration_DefinitionRemapsURI(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()

	// The Foo reference is on line 11 at character 19.
	content := "# Test\n\n```yammm\nschema \"test\"\n\ntype Foo {\n    id String primary\n}\n\ntype Bar {\n    id String primary\n    --> OWNS (one) Foo\n}\n```\n"
	mdPath := filepath.Join(tmpDir, "definition.md")
	require.NoError(t, os.WriteFile(mdPath, []byte(content), 0o600))

	h, server := newTestHarnessWithServer(t, tmpDir)
	defer h.Close()

	uri := testutil.PathToURI(mdPath)
	server.Workspace().MarkdownDocumentOpenedForTest(uri, 1, content)
	server.Workspace().AnalyzeMarkdownAndPublish(t.Context(), uri)

	require.NoError(t, h.OpenMarkdownDocument(mdPath, content))
	h.Sync()

	result, err := h.Definition(mdPath, 11, 19)
	require.NoError(t, err)
	require.NotNil(t, result, "definition on an association target inside a code block should resolve")

	assert.Contains(t, result.URI, "definition.md",
		"definition URI should be remapped to the markdown file")
	assert.Equal(t, 5, int(result.Range.Start.Line),
		"definition range should land on `type Foo` in markdown coordinates")
	assert.Equal(t, 5, int(result.Range.Start.Character),
		"definition range should select the Foo name")
}

func TestMarkdownIntegration_DocumentSymbolsNilSnapshots(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()

	mdContent := "```yammm\ninvalid\n```\n\n```yammm\nalso invalid\n```\n"
	mdPath := filepath.Join(tmpDir, "nil_snap.md")
	require.NoError(t, os.WriteFile(mdPath, []byte(mdContent), 0o600))

	h, server := newTestHarnessWithServer(t, tmpDir)
	defer h.Close()

	uri := testutil.PathToURI(mdPath)
	server.Workspace().MarkdownDocumentOpenedForTest(uri, 1, mdContent)
	server.Workspace().SetMarkdownBlocksForTest(uri, []markdown.CodeBlock{
		{Content: "invalid", StartLine: 1, EndLine: 2},
		{Content: "also invalid", StartLine: 5, EndLine: 6},
	}, []*analysis.Snapshot{nil, nil})

	require.NoError(t, h.OpenMarkdownDocument(mdPath, mdContent))
	h.Sync()

	symbols, err := h.DocumentSymbols(mdPath)
	require.NoError(t, err)
	assert.Nil(t, symbols, "expected nil when all snapshots are nil")
}

func TestIntegration_FulltextAnnotationsAnalyzeClean(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	h, _ := newTestHarnessWithServer(t, tmpDir)
	defer h.Close()

	valid := "schema \"test\"\n\ntype Doc {\n\tid String primary\n\ttitle String @fulltext\n\tbody String\n\t@@fulltext(title, body)\n}\n"
	require.NoError(t, h.OpenDocument("test.yammm", valid))
	h.Sync()

	uri := testutil.PathToURI(filepath.Join(tmpDir, "test.yammm"))
	require.Eventually(t, func() bool {
		syms, err := h.DocumentSymbols("test.yammm")
		return err == nil && testutil.HasDocumentSymbol(syms, "Doc")
	}, analysisTimeout, 10*time.Millisecond, "the outline should exist after open")
	assert.Empty(t, h.Diagnostics(uri), "fulltext placements should produce zero diagnostics")

	// An analyzer that validated no annotation would pass without this control.
	invalid := "schema \"test\"\n\ntype Doc {\n\tid String primary\n\tviews Integer @fulltext\n}\n"
	require.NoError(t, h.ChangeDocument("test.yammm", invalid, 2))
	require.Eventually(t, func() bool {
		h.Sync()
		return len(h.Diagnostics(uri)) > 0
	}, analysisTimeout, 10*time.Millisecond, "an ineligible @fulltext target should produce a diagnostic")
}

// stdioPipes points os.Stdin and os.Stdout at pipes, so a test that calls it cannot run in parallel. It
// returns the input's write end and the output's read end.
func stdioPipes(t *testing.T) (input, output *os.File) {
	t.Helper()
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdin, stdout := os.Stdin, os.Stdout
	os.Stdin, os.Stdout = inR, outW
	t.Cleanup(func() {
		os.Stdin, os.Stdout = stdin, stdout
		// On Windows a close can wait for the server's running read or write, so the test's end closes first.
		for _, f := range []*os.File{inW, inR, outR, outW} {
			_ = f.Close()
		}
	})
	return inW, outR
}

// writeFrame writes a request for a method no server handles, which draws a response.
func writeFrame(t *testing.T, w io.Writer, id int) {
	t.Helper()
	writeMessage(t, w, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"no/such/method"}`, id))
}

func writeMessage(t *testing.T, w io.Writer, body string) {
	t.Helper()
	if _, err := fmt.Fprintf(w, "Content-Length: %d\r\n\r\n%s", len(body), body); err != nil {
		t.Fatal(err)
	}
}

func awaitRunStdio(t *testing.T, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("RunStdio = %v, want nil", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("RunStdio did not return after Close")
	}
}

// The input stays open, so Close alone must end RunStdio. The race detector judges this test too.
func TestServer_CloseBesideRunStdio(t *testing.T) {
	stdioPipes(t)
	server := lsp.NewServer(slog.New(slog.DiscardHandler), lsp.Config{})

	done := make(chan error, 1)
	go func() { done <- server.RunStdio() }()
	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	awaitRunStdio(t, done)
}

func TestServer_RunStdioRunsUntilClose(t *testing.T) {
	input, output := stdioPipes(t)
	server := lsp.NewServer(slog.New(slog.DiscardHandler), lsp.Config{})

	done := make(chan error, 1)
	go func() { done <- server.RunStdio() }()

	// A response proves the server's read is running.
	writeFrame(t, input, 1)
	if _, err := output.Read(make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		t.Fatalf("RunStdio = %v with its input open and no Close", err)
	case <-time.After(200 * time.Millisecond):
	}

	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	awaitRunStdio(t, done)
}

// The byte stays in the pipe for a later reader.
func TestServer_RunStdioAfterClose_ReadsNothing(t *testing.T) {
	input, _ := stdioPipes(t)
	server := lsp.NewServer(slog.New(slog.DiscardHandler), lsp.Config{})
	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := input.WriteString("X"); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		done := make(chan error, 1)
		go func() { done <- server.RunStdio() }()
		awaitRunStdio(t, done)
	}

	// A read that started would take the byte inside this wait.
	time.Sleep(200 * time.Millisecond)
	// A Windows pipe takes no deadline, and a closed write end bounds the read on every host.
	if err := input.Close(); err != nil {
		t.Fatal(err)
	}
	held, err := io.ReadAll(os.Stdin)
	if err != nil {
		t.Fatal(err)
	}
	if string(held) != "X" {
		t.Errorf("the input held %q after RunStdio, want the byte", held)
	}
}

// The in-process harness of the other tests installs its own notifier.
func TestServer_RunStdioDeliversDiagnostics(t *testing.T) {
	input, output := stdioPipes(t)
	server := lsp.NewServer(slog.New(slog.DiscardHandler), lsp.Config{DebounceDelay: time.Millisecond})

	done := make(chan error, 1)
	go func() { done <- server.RunStdio() }()

	writeMessage(t, input, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":null,"rootUri":null,"capabilities":{}}}`)
	writeMessage(t, input, `{"jsonrpc":"2.0","method":"initialized","params":{}}`)
	uri := testutil.PathToURI(filepath.Join(t.TempDir(), "a.yammm"))
	writeMessage(t, input, fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":%q,"languageId":"yammm","version":1,"text":"schema \"a\"\ntype A extends Missing { }\n"}}}`, uri))

	// A Windows pipe takes no deadline, and a closed write end bounds the read on every host.
	serverOutput := os.Stdout
	timer := time.AfterFunc(30*time.Second, func() { _ = serverOutput.Close() })
	defer timer.Stop()
	var seen strings.Builder
	buf := make([]byte, 4096)
	for !strings.Contains(seen.String(), "textDocument/publishDiagnostics") {
		n, err := output.Read(buf)
		if err != nil {
			t.Fatalf("no diagnostic through RunStdio: %v, after %q", err, seen.String())
		}
		seen.Write(buf[:n])
	}

	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	awaitRunStdio(t, done)
}

// A message can already be on its way when Close runs. A stopped jrpc2 server that takes one panics.
func TestServer_AMessageAfterCloseIsDropped(t *testing.T) {
	input, output := stdioPipes(t)
	server := lsp.NewServer(slog.New(slog.DiscardHandler), lsp.Config{})

	done := make(chan error, 1)
	go func() { done <- server.RunStdio() }()

	// A response proves the server's read is running.
	writeFrame(t, input, 1)
	if _, err := output.Read(make([]byte, 1)); err != nil {
		t.Fatal(err)
	}

	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	writeFrame(t, input, 2)
	awaitRunStdio(t, done)
}

// labelsOf returns the labels of items, sorted.
func labelsOf(items []protocol.CompletionItem) []string {
	labels := make([]string, 0, len(items))
	for _, it := range items {
		labels = append(labels, it.Label)
	}
	slices.Sort(labels)
	return labels
}

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600))
	}
}

func TestPublication_AnEditToAnOpenImportAnalysesItsReaders(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	main := "schema \"main\"\n\nimport \"./lib\" as l\n\ntype B extends l.A {\n}\n"
	writeFiles(t, dir, map[string]string{"lib.yammm": "schema \"lib\"\n", "main.yammm": main})
	h := newTestHarness(t, dir)
	defer h.Close()
	mainURI := testutil.PathToURI(filepath.Join(dir, "main.yammm"))

	require.NoError(t, h.OpenDocument("lib.yammm", "schema \"lib\"\n"))
	require.NoError(t, h.OpenDocument("main.yammm", main))
	require.Eventually(t, func() bool { return len(h.Diagnostics(mainURI)) > 0 }, analysisTimeout, 10*time.Millisecond)

	require.NoError(t, h.ChangeDocument("lib.yammm", "schema \"lib\"\n\ntype A {\n\tid String primary\n}\n", 2))
	assert.Eventually(t, func() bool { return len(h.Diagnostics(mainURI)) == 0 }, analysisTimeout, 10*time.Millisecond,
		"main still shows %v after its import gained A", h.Diagnostics(mainURI))
}

const outlineSource = "schema \"s\"\n\ntype A {\n\tid String primary\n\tname String required\n\t--> OWNS (one:many) A {\n\t\tsince Date\n\t}\n\tbad Missing\n}\n"

// The outline is the parsed text's, so the unknown type leaves it whole.
func TestDocumentSymbols_TheOutlineOfATextWithAnError(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	h := newTestHarness(t, dir)
	defer h.Close()
	require.NoError(t, h.OpenDocument("s.yammm", outlineSource))
	h.Sync()

	var syms []protocol.DocumentSymbol
	require.Eventually(t, func() bool {
		var err error
		syms, err = h.DocumentSymbols("s.yammm")
		return err == nil && len(syms) > 0
	}, analysisTimeout, 10*time.Millisecond, "a text with an error has no outline")
	require.Len(t, syms, 1)
	schemaSym := syms[0]
	assert.Equal(t, "s", schemaSym.Name)
	assert.Equal(t, protocol.Position{Line: 10, Character: 0}, schemaSym.Range.End, "the schema holds the file")
	require.Len(t, schemaSym.Children, 1)
	details := map[string]string{}
	var walk func([]protocol.DocumentSymbol)
	walk = func(level []protocol.DocumentSymbol) {
		for _, s := range level {
			if s.Detail != nil {
				details[s.Name] = *s.Detail
			}
			walk(s.Children)
		}
	}
	walk(schemaSym.Children)
	assert.Equal(t, "id String primary", details["id"])
	assert.Equal(t, "name String required", details["name"])
	assert.Equal(t, "--> OWNS (one:many) A", details["OWNS"])
	assert.Equal(t, "since Date", details["since"])
	assert.Contains(t, details, "bad")
}

// The element of a list names the datatype it holds.
func TestDefinition_AListElementNavigatesToItsDatatype(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	h := newTestHarness(t, dir)
	defer h.Close()
	src := "schema \"s\"\n\ntype Name = String\n\ntype A {\n\tid String primary\n\ttags List<Name>\n}\n"
	require.NoError(t, h.OpenDocument("s.yammm", src))
	h.Sync()

	var loc *protocol.Location
	require.Eventually(t, func() bool {
		var err error
		loc, err = h.Definition("s.yammm", 6, 12)
		return err == nil && loc != nil
	}, analysisTimeout, 10*time.Millisecond, "the list element names no definition")
	assert.Equal(t, protocol.Position{Line: 2, Character: 5}, loc.Range.Start)
}

// The association and its type start and end on the same lines, and the association is smaller in bytes.
func TestHover_TheInnermostSymbolByBytes(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	h := newTestHarness(t, dir)
	defer h.Close()
	src := "schema \"s\"\n\ntype T {\n\tid String primary\n}\n\nabstract type Company { --> OWNS (many) T {\n\t\tsince Date\n\t} }\n"
	require.NoError(t, h.OpenDocument("s.yammm", src))
	h.Sync()

	var hover *protocol.Hover
	require.Eventually(t, func() bool {
		var err error
		hover, err = h.Hover("s.yammm", 6, 29)
		return err == nil && hover != nil
	}, analysisTimeout, 10*time.Millisecond)
	assert.Contains(t, hover.Contents.Value, "**association**")
}

// A file's name may begin with two dots and still lie within the root.
func TestHover_TheSourceOfAFileNamedWithLeadingDots(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	h := newTestHarness(t, dir)
	defer h.Close()
	src := "schema \"x\"\n\ntype A {\n\tid String primary\n}\n"
	require.NoError(t, h.OpenDocument("..x.yammm", src))
	h.Sync()

	var hover *protocol.Hover
	require.Eventually(t, func() bool {
		var err error
		hover, err = h.Hover("..x.yammm", 2, 5)
		return err == nil && hover != nil
	}, analysisTimeout, 10*time.Millisecond)
	assert.Contains(t, hover.Contents.Value, "`./..x.yammm`")
}

// The completion reads the text the client holds, though its analysis has not run. The old line 7 is
// multi-byte, so its UTF-16 position maps to a later byte of the new line, past the property's type.
func TestCompletion_ReadsTheCurrentText(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	h := newTestHarness(t, dir)
	defer h.Close()
	head := "schema \"s\"\n\ntype A {\n\tid String primary\n}\n\ntype B {\n"
	tail := "\tid String primary\n}\n"
	require.NoError(t, h.OpenDocument("s.yammm", head+"\t// 日本語日本語\n"+tail))
	require.Eventually(t, func() bool {
		syms, err := h.DocumentSymbols("s.yammm")
		return err == nil && testutil.HasDocumentSymbol(syms, "B")
	}, analysisTimeout, 10*time.Millisecond)

	require.NoError(t, h.ChangeDocument("s.yammm", head+"\tnickname String required\n"+tail, 2))
	items, err := h.Completion("s.yammm", 7, 10)
	require.NoError(t, err)
	labels := labelsOf(items)
	assert.Contains(t, labels, "String")
	assert.NotContains(t, labels, "property", "the cursor read as past the property's type")
}

// A comment, and a line whose quote never closes, read as the lexer reads them.
func TestCompletion_ReadsTheTextAsTheLexerDoes(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	h := newTestHarness(t, dir)
	defer h.Close()
	inComment := "schema \"s\"\n\ntype A {\n\tid String primary\n}\n// type B extends "
	require.NoError(t, h.OpenDocument("c.yammm", inComment))
	items, err := h.Completion("c.yammm", 5, 18)
	require.NoError(t, err)
	assert.Empty(t, labelsOf(items), "a comment offers nothing")

	openQuote := "schema \"s\"\n\ntype A {\n\tx \"open {\n\t}\n\t\n}\n"
	require.NoError(t, h.OpenDocument("q.yammm", openQuote))
	items, err = h.Completion("q.yammm", 5, 1)
	require.NoError(t, err)
	labels := labelsOf(items)
	assert.Contains(t, labels, "property", "the brace after the quote opens a block, and the cursor is in A's body")
	assert.NotContains(t, labels, "schema")
}

// A position in a Markdown document is read against its current layout, though the edit that moved the block
// is not yet analysed.
func TestMarkdownIntegration_HoverReadsTheCurrentLayout(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	h := newTestHarness(t, dir)
	defer h.Close()
	block := "```yammm\nschema \"s\"\ntype A {\n\tid String primary\n}\n```\n"
	path := filepath.Join(dir, "doc.md")
	require.NoError(t, h.OpenMarkdownDocument(path, block))
	require.Eventually(t, func() bool {
		hover, err := h.Hover(path, 2, 5)
		return err == nil && hover != nil
	}, analysisTimeout, 10*time.Millisecond)

	require.NoError(t, h.ChangeDocument(path, "# Title\n\nText\n\n"+block, 2))
	hover, err := h.Hover(path, 6, 5)
	require.NoError(t, err)
	require.NotNil(t, hover, "the block's new place reads as no block")
	assert.Contains(t, hover.Contents.Value, "`A`")
}

// A yammm fence inside another fence is that fence's text, and a block in a blockquote is read at its own
// columns.
func TestMarkdownIntegration_BlocksAreReadAsGitHubReadsThem(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	h, server := newTestHarnessWithServer(t, dir)
	defer h.Close()
	content := "# Doc\n\n````markdown\n```yammm\ntype Broken {\n```\n````\n\n" +
		"> ```yammm\n> type NoKey {\n>     name String\n> }\n> ```\n"
	mdPath := filepath.Join(dir, "quoted.md")
	uri := testutil.PathToURI(mdPath)

	collector := &testutil.NotificationCollector{}
	server.Workspace().SetNotifier(collector.Notify)
	server.Workspace().MarkdownDocumentOpenedForTest(uri, 1, content)
	server.Workspace().AnalyzeMarkdownAndPublish(t.Context(), uri)
	diags := collector.DiagnosticsFor(uri)
	require.Len(t, diags, 1, "diagnostics: %+v", diags)
	assert.Equal(t, "E_NO_PRIMARY_KEY", diags[0].Code.Value)
	assert.Equal(t, protocol.UInteger(9), diags[0].Range.Start.Line)
	assert.GreaterOrEqual(t, diags[0].Range.Start.Character, protocol.UInteger(2), "a column inside the quote's marker")

	require.NoError(t, h.OpenMarkdownDocument(mdPath, content))
	syms, err := h.DocumentSymbols(mdPath)
	require.NoError(t, err)
	require.Len(t, syms, 1)
	assert.Equal(t, "NoKey", syms[0].Name)
	assert.Equal(t, protocol.Range{
		Start: protocol.Position{Line: 9, Character: 7},
		End:   protocol.Position{Line: 9, Character: 12},
	}, syms[0].SelectionRange)
}

// A block that starts with a type is a snippet, though a property in it is named schema.
func TestMarkdownIntegration_APropertyNamedSchemaLeavesTheBlockASnippet(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	h, server := newTestHarnessWithServer(t, dir)
	defer h.Close()
	uri := testutil.PathToURI(filepath.Join(dir, "snippet.md"))
	collector := &testutil.NotificationCollector{}
	server.Workspace().SetNotifier(collector.Notify)
	server.Workspace().MarkdownDocumentOpenedForTest(uri, 1, "```yammm\ntype A {\n    id String primary\n    schema String\n}\n```\n")
	server.Workspace().AnalyzeMarkdownAndPublish(t.Context(), uri)
	assert.Empty(t, collector.DiagnosticsFor(uri))
}

// The language ID decides how a document is read: Markdown under any extension, and a .md file opened as
// plain text not at all.
func TestMarkdownIntegration_ADocumentIsReadByItsLanguageID(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	h := newTestHarness(t, dir)
	defer h.Close()
	content := "# Doc\n\n```yammm\ntype Foo {\n    id String primary\n}\n```\n"
	for file, languageID := range map[string]string{"notes.mdown": "markdown", "plain.md": "plaintext"} {
		path := filepath.Join(dir, file)
		require.NoError(t, h.OpenDocumentRaw(testutil.PathToURI(path), languageID, content))
		hover, err := h.Hover(path, 3, 6)
		require.NoError(t, err)
		assert.Equal(t, languageID == "markdown", hover != nil, "%s opened as %s", file, languageID)
	}
}
