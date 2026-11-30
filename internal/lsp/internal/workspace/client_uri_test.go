package workspace

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/simon-lentz/yammm/internal/lsp/internal/lsputil"
	"github.com/simon-lentz/yammm/internal/lsp/internal/protocol"
	"github.com/simon-lentz/yammm/internal/lsp/internal/testutil"
	"github.com/simon-lentz/yammm/location"
)

// respell returns uri spelled as another client may send it for the same file:
// on Windows with the drive letter in lower case, or as its percent escape;
// elsewhere with the file name's first letter as its percent escape.
func respell(t *testing.T, uri string, escapeDrive bool) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		const prefix = "file:///"
		if !strings.HasPrefix(uri, prefix) || len(uri) < len(prefix)+2 || uri[len(prefix)+1] != ':' {
			t.Fatalf("%s holds no drive letter", uri)
		}
		drive := strings.ToLower(uri[len(prefix) : len(prefix)+1])
		colon := ":"
		if escapeDrive {
			colon = "%3A"
		}
		return prefix + drive + colon + uri[len(prefix)+2:]
	}
	slash := strings.LastIndexByte(uri, '/')
	return uri[:slash+1] + "%" + strings.ToUpper(hexByte(uri[slash+1])) + uri[slash+2:]
}

func hexByte(b byte) string {
	const digits = "0123456789abcdef"
	return string([]byte{digits[b>>4], digits[b&0xf]})
}

// A publication for an open document goes out under the URI the client sent,
// byte for byte, however that URI spells the file: an ordinary document, a
// document the resolver refuses, and an import that is open.
func TestOpenDocument_PublishesUnderTheURITheClientSent(t *testing.T) {
	t.Parallel()
	for _, escapeDrive := range []bool{false, true} {
		t.Run(map[bool]string{false: "plain", true: "escaped drive"}[escapeDrive], func(t *testing.T) {
			t.Parallel()
			if escapeDrive && runtime.GOOS != "windows" {
				t.Skip("a drive letter's escape is a Windows spelling")
			}
			dir := t.TempDir()
			bad := "schema \"bad\"\n\ntype A {\n\tx Missing\n}\n"

			t.Run("an ordinary document", func(t *testing.T) {
				path := filepath.Join(dir, "plain.yammm")
				if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
					t.Fatal(err)
				}
				uri := respell(t, lsputil.PathToURI(path), escapeDrive)
				assertPublishedUnder(t, uri, map[string]string{uri: bad})
			})
			t.Run("a refused document", func(t *testing.T) {
				regular := filepath.Join(dir, "regular")
				if err := os.WriteFile(regular, []byte("x"), 0o600); err != nil {
					t.Fatal(err)
				}
				uri := respell(t, lsputil.PathToURI(filepath.Join(regular, "gone.yammm")), escapeDrive)
				assertPublishedUnder(t, uri, map[string]string{uri: bad})
			})
			t.Run("an open import", func(t *testing.T) {
				sub := filepath.Join(dir, "imports")
				if err := os.MkdirAll(sub, 0o750); err != nil {
					t.Fatal(err)
				}
				main := "schema \"main\"\n\nimport \"./dep\" as d\n\ntype B extends d.A {\n}\n"
				mainPath, depPath := filepath.Join(sub, "main.yammm"), filepath.Join(sub, "dep.yammm")
				for path, text := range map[string]string{mainPath: main, depPath: bad} {
					if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				depURI := respell(t, lsputil.PathToURI(depPath), escapeDrive)
				mainURI := respell(t, lsputil.PathToURI(mainPath), escapeDrive)
				assertPublishedUnder(t, depURI, map[string]string{depURI: bad, mainURI: main})
			})
		})
	}
}

// assertPublishedUnder opens every document of open, depURI's first, and holds
// every publication to a URI the client sent, with at least one under want.
func assertPublishedUnder(t *testing.T, want string, open map[string]string) {
	t.Helper()
	ws := newTestWorkspace(t, quietLogger(), Config{})
	collector := &testutil.NotificationCollector{}
	ws.SetNotifier(collector.Notify)
	ws.OpenDocument(want, 1, open[want])
	for uri, text := range open {
		if uri != want {
			ws.OpenDocument(uri, 1, text)
		}
	}
	if len(collector.DiagnosticsFor(want)) == 0 {
		t.Errorf("nothing was published under the client's URI %s", want)
	}
	for _, uri := range collector.URIs() {
		if _, sent := open[uri]; !sent {
			t.Errorf("published under %s, a URI the client did not send; it sent %v", uri, open)
		}
	}
}

// The refusal of a document's path is published as the resolver words it, with
// no prefix or path added on the way.
func TestOpenDocument_ARefusedPathsMessageIsTheResolvers(t *testing.T) {
	t.Parallel()
	regular := filepath.Join(t.TempDir(), "regular")
	if err := os.WriteFile(regular, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(regular, "gone.yammm")
	_, _, want := location.ResolveSourcePath(path)
	if want == nil {
		t.Fatalf("the resolver must refuse %s", path)
	}

	ws := newTestWorkspace(t, quietLogger(), Config{})
	collector := &testutil.NotificationCollector{}
	ws.SetNotifier(collector.Notify)
	uri := lsputil.PathToURI(path)
	ws.OpenDocument(uri, 1, "schema \"gone\"\n")

	diags := collector.DiagnosticsFor(uri)
	if len(diags) != 1 || diags[0].Message != want.Error() {
		t.Errorf("published %+v, want one diagnostic with the message %q", diags, want.Error())
	}
}

// A workspace folder the resolver refuses is logged with the resolver's own error.
func TestAddRoot_ARefusedFoldersErrorIsTheResolvers(t *testing.T) {
	t.Parallel()
	regular := filepath.Join(t.TempDir(), "regular")
	if err := os.WriteFile(regular, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(regular, "folder")
	_, _, want := location.ResolveSourcePath(folder)
	if want == nil {
		t.Fatalf("the resolver must refuse %s", folder)
	}

	logs := &recordingHandler{}
	ws := newTestWorkspace(t, slog.New(logs), Config{})
	ws.AddRoot(lsputil.PathToURI(folder))

	got := logs.errors()
	if len(got) != 1 || got[0] != want.Error() {
		t.Errorf("logged the errors %q, want the resolver's %q", got, want.Error())
	}
}

// A workspace folder the resolver refuses at its removal is logged with the
// resolver's own error.
func TestRemoveRoot_ARefusedFoldersErrorIsTheResolvers(t *testing.T) {
	t.Parallel()
	regular := filepath.Join(t.TempDir(), "regular")
	if err := os.WriteFile(regular, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(regular, "folder")
	_, _, want := location.ResolveSourcePath(folder)
	if want == nil {
		t.Fatalf("the resolver must refuse %s", folder)
	}

	logs := &recordingHandler{}
	ws := newTestWorkspace(t, slog.New(logs), Config{})
	ws.RemoveRoot(lsputil.PathToURI(folder))

	got := logs.errors()
	if len(got) != 1 || got[0] != want.Error() {
		t.Errorf("logged the errors %q, want the resolver's %q", got, want.Error())
	}
}

// A root the workspace discovers is opened at the first import that needs it,
// so a document in a directory that does not exist yet, which imports nothing,
// loads; only a configured root is opened at the start.
func TestOpenDocument_ADiscoveredRootIsNotOpenedAtTheStart(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "missing", "unsaved.yammm")
	ws := newTestWorkspace(t, quietLogger(), Config{})
	collector := &testutil.NotificationCollector{}
	ws.SetNotifier(collector.Notify)
	uri := lsputil.PathToURI(path)
	ws.OpenDocument(uri, 1, "schema \"unsaved\"\n\ntype A {\n\tid String primary\n}\n")
	if got := collector.DiagnosticsFor(uri); len(got) != 0 {
		t.Errorf("an unsaved document under a discovered root drew %+v", got)
	}
	if snapshot := ws.LatestSnapshot(uri); snapshot == nil || snapshot.Schema.IsZero() {
		t.Error("an unsaved document under a discovered root did not load")
	}
}

// On a host with no network paths a file URI's authority names a file this
// host cannot open, so the document is not opened under another path.
func TestOpenDocument_AnAuthorityURIIsRefusedOffWindows(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows reads an authority as a UNC path")
	}
	ws := newTestWorkspace(t, quietLogger(), Config{})
	collector := &testutil.NotificationCollector{}
	ws.SetNotifier(collector.Notify)
	const uri = "file://server/share/a.yammm"
	ws.OpenDocument(uri, 1, "schema \"a\"\n")
	if doc := ws.GetDocumentSnapshot(uri); doc != nil {
		t.Errorf("opened %s as a document", uri)
	}
	if got := collector.URIs(); len(got) != 0 {
		t.Errorf("published under %v", got)
	}
}

// An import no document holds, on a network share, is named by a URI with the
// server as its authority, never file:////server/....
func TestOpenDocument_AnUnopenedImportOnAShareIsNamedByItsServer(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "windows" {
		t.Skip("a UNC path is a Windows path")
	}
	dir := t.TempDir()
	volume := filepath.VolumeName(dir)
	share := `\\localhost\` + strings.TrimSuffix(volume, ":") + `$` + strings.TrimPrefix(dir, volume)
	if _, err := os.Stat(share); err != nil {
		t.Skipf("the administrative share of %s cannot be read: %v", dir, err)
	}
	main := "schema \"main\"\n\nimport \"./dep\" as d\n\ntype B extends d.A {\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "main.yammm"), []byte(main), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "dep.yammm"), []byte("schema \"dep\"\n\ntype A {\n\tx Missing\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	ws := newTestWorkspace(t, quietLogger(), Config{})
	collector := &testutil.NotificationCollector{}
	ws.SetNotifier(collector.Notify)
	ws.OpenDocument(lsputil.PathToURI(filepath.Join(share, "main.yammm")), 1, main)

	var dep string
	for _, uri := range collector.URIs() {
		if strings.HasSuffix(uri, "/dep.yammm") {
			dep = uri
		}
	}
	if !strings.HasPrefix(dep, "file://localhost/") {
		t.Errorf("the import's diagnostics went out under %q, want a URI with the server as its authority; published %v", dep, collector.URIs())
	}
}

// recordingHandler keeps the error attribute of every record logged at Warn
// or above.
type recordingHandler struct {
	mu   sync.Mutex
	errs []string
}

func (h *recordingHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *recordingHandler) Handle(_ context.Context, r slog.Record) error {
	if r.Level < slog.LevelWarn {
		return nil
	}
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == "error" {
			h.mu.Lock()
			h.errs = append(h.errs, a.Value.String())
			h.mu.Unlock()
		}
		return true
	})
	return nil
}

func (h *recordingHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *recordingHandler) WithGroup(string) slog.Handler      { return h }

func (h *recordingHandler) errors() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.errs...)
}

// An analysis that fails keeps the entry's dependencies, an Error or a Fatal
// failure: a dependency broken and repaired still names its importer, and the
// importer's next analysis clears the failure.
func TestAnalyzeAndPublish_AFailedAnalysisKeepsTheEntrysDependencies(t *testing.T) {
	t.Parallel()
	main := "schema \"main\"\n\nimport \"./dep\" as d\n\ntype B extends d.A {\n}\n"
	dep := "schema \"dep\"\n\ntype A {\n\tid String primary\n}\n"
	for _, tt := range []struct {
		name          string
		spoil, repair func(path string) error
	}{
		{"a deleted import, an Error", os.Remove, func(path string) error { return os.WriteFile(path, []byte(dep), 0o600) }},
		{"an unreadable import, a Fatal", func(path string) error { return os.Chmod(path, 0) }, func(path string) error { return os.Chmod(path, 0o600) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if strings.Contains(tt.name, "unreadable") && (runtime.GOOS == "windows" || os.Geteuid() == 0) {
				t.Skip("a mode that refuses the owner's read needs a POSIX host and no root")
			}
			dir := t.TempDir()
			mainPath, depPath := filepath.Join(dir, "main.yammm"), filepath.Join(dir, "dep.yammm")
			for path, text := range map[string]string{mainPath: main, depPath: dep} {
				if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			depID, err := location.SourceIDFromPath(mustDiskSpelling(t, depPath))
			if err != nil {
				t.Fatal(err)
			}
			ws := newTestWorkspace(t, quietLogger(), Config{})
			collector := &testutil.NotificationCollector{}
			ws.SetNotifier(collector.Notify)
			uri := lsputil.PathToURI(mainPath)
			ws.OpenDocument(uri, 1, main)
			dependents := func() map[string]struct{} {
				ws.mu.RLock()
				defer ws.mu.RUnlock()
				return ws.deps.reverseDependents(depID)
			}
			if _, ok := dependents()[uri]; !ok {
				t.Fatalf("the import's dependents %v do not hold %s", dependents(), uri)
			}

			if err := tt.spoil(depPath); err != nil {
				t.Fatal(err)
			}
			ws.analyzeAndPublish(t.Context(), uri)
			if len(collector.DiagnosticsFor(uri)) == 0 {
				t.Fatal("the broken import drew no diagnostic")
			}
			if _, ok := dependents()[uri]; !ok {
				t.Fatalf("after the failed analysis the import's dependents %v do not hold %s", dependents(), uri)
			}

			if err := tt.repair(depPath); err != nil {
				t.Fatal(err)
			}
			ws.analyzeAndPublish(t.Context(), uri)
			if got := collector.DiagnosticsFor(uri); len(got) != 0 {
				t.Errorf("the repaired import left %+v", got)
			}
		})
	}
}

// An entry whose analysis failed is analysed again at any schema file's change,
// since it may depend on a file it could not read or that did not exist; an
// entry whose analysis succeeded waits for a change in its imports.
func TestFileChanged_AFailedEntryIsAnalysedAgainAtAnySchemaChange(t *testing.T) {
	t.Parallel()
	main := "schema \"main\"\n\nimport \"./lib\" as l\n\ntype B extends l.A {\n}\n"
	lib := "schema \"lib\"\n\ntype A {\n\tid String primary\n}\n"
	for name, broken := range map[string]*string{"a broken import": new("schema \"lib\"\n\ntype A {\n\tx Missing\n}\n"), "a missing import": nil} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			mainPath, libPath := filepath.Join(dir, "main.yammm"), filepath.Join(dir, "lib.yammm")
			other := filepath.Join(dir, "other.yammm")
			for path, text := range map[string]string{mainPath: main, other: "schema \"other\"\n"} {
				if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if broken != nil {
				if err := os.WriteFile(libPath, []byte(*broken), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			ws := newTestWorkspace(t, quietLogger(), Config{DebounceDelay: time.Hour})
			collector := &testutil.NotificationCollector{}
			ws.SetNotifier(collector.Notify)
			uri := lsputil.PathToURI(mainPath)
			ws.OpenDocument(uri, 1, main)
			if len(collector.DiagnosticsFor(uri)) == 0 {
				t.Fatal("the failed import drew no diagnostic")
			}

			if err := os.WriteFile(libPath, []byte(lib), 0o600); err != nil {
				t.Fatal(err)
			}
			ws.FileChanged(lsputil.PathToURI(libPath), protocol.FileChangeTypeChanged)
			if !isScheduled(ws, uri) {
				t.Fatal("the import's change scheduled no analysis of the failed entry")
			}
			ws.cancelPendingAnalysis(uri)
			ws.analyzeAndPublish(t.Context(), uri)
			if got := collector.DiagnosticsFor(uri); len(got) != 0 {
				t.Fatalf("the repaired import left %+v", got)
			}

			ws.FileChanged(lsputil.PathToURI(other), protocol.FileChangeTypeChanged)
			if isScheduled(ws, uri) {
				t.Error("a change outside the imports of an entry that loaded scheduled its analysis")
			}
			ws.cancelPendingAnalysis(uri)
		})
	}
}

func isScheduled(ws *Workspace, uri string) bool {
	ws.sched.debounceMu.Lock()
	defer ws.sched.debounceMu.Unlock()
	_, ok := ws.sched.debounces[uri]
	return ok
}

// Closing a document analyses again each entry whose last analysis read its
// text, though that analysis published nothing under it, and no other entry.
func TestCloseDocument_AnalysesOnlyTheEntriesThatReadTheClosedText(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	mainPath, libPath, otherPath := filepath.Join(dir, "main.yammm"), filepath.Join(dir, "lib.yammm"), filepath.Join(dir, "other.yammm")
	main := "schema \"main\"\n\nimport \"./lib\" as l\n\ntype B extends l.A {\n}\n"
	lib := "schema \"lib\"\n\ntype A {\n\tid String primary\n}\n"
	other := "schema \"other\"\n"
	for path, text := range map[string]string{mainPath: main, libPath: lib, otherPath: other} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ws := newTestWorkspace(t, quietLogger(), Config{DebounceDelay: time.Hour})
	collector := &testutil.NotificationCollector{}
	ws.SetNotifier(collector.Notify)
	mainURI, libURI, otherURI := lsputil.PathToURI(mainPath), lsputil.PathToURI(libPath), lsputil.PathToURI(otherPath)
	ws.OpenDocument(libURI, 1, lib+"\ntype C {\n\tid String primary\n}\n")
	ws.OpenDocument(otherURI, 1, other)
	ws.OpenDocument(mainURI, 1, main)
	for _, uri := range []string{mainURI, libURI, otherURI} {
		ws.cancelPendingAnalysis(uri)
	}
	ws.analyzeAndPublish(t.Context(), mainURI)
	if got := collector.DiagnosticsFor(mainURI); len(got) != 0 {
		t.Fatalf("the fixture drew %+v", got)
	}

	ws.CloseDocument(otherURI)
	if isScheduled(ws, mainURI) {
		t.Error("closing a document the entry's analysis did not read scheduled its analysis")
	}
	ws.CloseDocument(libURI)
	if !isScheduled(ws, mainURI) {
		t.Error("closing the open import the entry read scheduled no analysis of the entry")
	}
	ws.cancelPendingAnalysis(mainURI)
}
