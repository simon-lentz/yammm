package workspace

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/simon-lentz/yammm/internal/hostpath"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/lsp/internal/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/internal/lsputil"
	"github.com/simon-lentz/yammm/internal/lsp/internal/testutil"
	"github.com/simon-lentz/yammm/internal/moduleroot"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

// hasCode reports whether res carries an issue with the given code.
func hasCode(res diag.Result, code diag.Code) bool {
	for issue := range res.Issues() {
		if issue.Code() == code {
			return true
		}
	}
	return false
}

// singleIssueResult wraps one issue as a diag.Result, the shape the workspace
// hands SnapshotForResult when discovery fails before any load.
func singleIssueResult(issue diag.Issue) diag.Result {
	c := diag.NewCollector(diag.NoLimit)
	c.Collect(issue)
	return c.Result()
}

// quietLogger keeps test output to real failures.
func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
}

// markerTree builds root/<marker>, root/lib/dep.yammm and root/sub/entry.yammm,
// where the entry's module-style import resolves only against root.
func markerTree(t *testing.T, markerContent string) (root, entry string) {
	t.Helper()
	root = t.TempDir()
	if err := os.WriteFile(filepath.Join(root, moduleroot.Marker), []byte(markerContent), 0o600); err != nil {
		t.Fatal(err)
	}
	return root, importTree(t, root)
}

// importTree builds root/lib/dep.yammm and root/sub/entry.yammm, where the
// entry's module-style import resolves only against root, and returns the entry.
func importTree(t *testing.T, root string) string {
	t.Helper()
	for _, d := range []string{"lib", "sub"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "lib", "dep.yammm"),
		[]byte("schema \"dep\"\n\ntype P {\n\tpid String primary\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(root, "sub", "entry.yammm")
	if err := os.WriteFile(entry,
		[]byte("schema \"entry\"\n\nimport \"lib/dep\" as dep\n\ntype T {\n\tid String primary\n\t--> USES (one) dep.P\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return entry
}

// TestModuleRoot_EditorAndLoaderAgree is the instrument the exported finder
// exists for. The editor never calls schema.Load — it loads through
// LoadSourcesWithEntry with the root as an argument — so a discovery mechanism
// placed inside Load alone would give `yammm validate` one root and the editor
// another for the same file. Nothing else pins that they agree.
func TestModuleRoot_EditorAndLoaderAgree(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)

	root, entry := markerTree(t, "# project root\n")
	canonical := mustDiskSpelling(t, root)

	direct, found, err := moduleroot.Find(filepath.Dir(entry))
	if err != nil || !found {
		t.Fatalf("moduleroot.Find = (%q, %v, %v)", direct, found, err)
	}
	if direct != canonical {
		t.Errorf("moduleroot.Find = %q, want %q", direct, canonical)
	}

	ws := newTestWorkspace(t, quietLogger(), Config{})
	editor, err := ws.FindModuleRoot(mustHostPath(t, entry))
	if err != nil {
		t.Fatalf("Workspace.FindModuleRoot: %v", err)
	}
	if editor != canonical {
		t.Errorf("Workspace.FindModuleRoot = %q, want %q — the editor and the CLI must answer one root", editor, canonical)
	}

	s, loadErr := schema.Load(t.Context(), entry)
	if loadErr != nil {
		t.Fatalf("schema.Load: %v", loadErr)
	}
	if s.ModuleRoot() != canonical {
		t.Errorf("Load recorded %q, want %q", s.ModuleRoot(), canonical)
	}
}

// TestModuleRoot_MarkerBeatsWorkspaceFolder pins the ladder's third rung: the
// marker is a file the author committed, the folder is wherever the editor
// happened to be opened.
func TestModuleRoot_MarkerBeatsWorkspaceFolder(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)

	root, entry := markerTree(t, "")
	outer := filepath.Dir(root)

	ws := newTestWorkspace(t, quietLogger(), Config{})
	ws.AddRoot(lsputil.PathToURI(outer))

	got, err := ws.FindModuleRoot(mustHostPath(t, entry))
	if err != nil {
		t.Fatalf("Workspace.FindModuleRoot: %v", err)
	}
	if want := mustDiskSpelling(t, root); got != want {
		t.Errorf("FindModuleRoot = %q, want the marker's directory %q over the workspace folder %q", got, want, outer)
	}
}

// TestModuleRoot_WorkspaceFolderHoldsAnotherSpellingOfItsDocument pins the
// folder rung for a document the client names through a symlink or in another
// case. The folder is stored as the disk spells it, so the document's path must
// be spelled the same way before it is matched against the folder.
func TestModuleRoot_WorkspaceFolderHoldsAnotherSpellingOfItsDocument(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)

	tests := []struct {
		name  string
		typed func(t *testing.T, dir, folder string) string
	}{
		{"through a symlinked directory", func(t *testing.T, dir, folder string) string {
			t.Helper()
			link := filepath.Join(dir, "link")
			if err := os.Symlink(folder, link); err != nil {
				t.Skip("symlinks not supported: " + err.Error())
			}
			return link
		}},
		{"in another case", func(t *testing.T, dir, folder string) string {
			t.Helper()
			if !yammmtest.CaseFoldingFilesystem(t, dir) {
				t.Skip("the filesystem does not fold case")
			}
			return filepath.Join(dir, strings.ToLower(filepath.Base(folder)))
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			folder := filepath.Join(dir, "Project")
			entry := importTree(t, folder)
			content, err := os.ReadFile(entry)
			if err != nil {
				t.Fatal(err)
			}
			rel, err := filepath.Rel(folder, entry)
			if err != nil {
				t.Fatal(err)
			}
			uri := lsputil.PathToURI(filepath.Join(tt.typed(t, dir, folder), rel))

			ws := newTestWorkspace(t, quietLogger(), Config{})
			ws.AddRoot(lsputil.PathToURI(folder))
			ws.OpenDocument(uri, 1, string(content))

			snap := ws.LatestSnapshot(uri)
			if snap == nil {
				t.Fatalf("no snapshot for %s", uri)
			}
			if want := mustDiskSpelling(t, folder); snap.Root != want {
				t.Errorf("analysis root = %q, want the workspace folder %q", snap.Root, want)
			}
			if snap.Schema.IsZero() {
				t.Errorf("the module-style import did not resolve against the workspace folder: %v", snap.Result)
			}
		})
	}
}

// TestModuleRoot_ExplicitConfigBeatsMarker pins tier 1 in the editor, matching
// the loader's own rule that an explicit root is never overridden.
func TestModuleRoot_ExplicitConfigBeatsMarker(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)

	_, entry := markerTree(t, "")

	configured := yammmtest.HostAbs("/configured/root")
	ws := newTestWorkspace(t, quietLogger(), Config{ModuleRoot: configured})
	got, err := ws.FindModuleRoot(mustHostPath(t, entry))
	if err != nil {
		t.Fatalf("Workspace.FindModuleRoot: %v", err)
	}
	if got != configured {
		t.Errorf("FindModuleRoot = %q, want the configured root", got)
	}
}

// TestModuleRoot_MalformedMarkerReachesTheEditor pins that the editor reports
// the same failure the CLI reports. Without a failure path the editor's only
// options were a silent fall-through to the workspace folder — the ignored
// marker this mechanism exists to remove — or nothing at all.
func TestModuleRoot_MalformedMarkerReachesTheEditor(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)

	_, entry := markerTree(t, "module example.com/thing\n")

	// The CLI half.
	_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), entry, schema.WithWarnings(warn))
	})
	if !hasCode(res, diag.E_LOAD_MODULE_ROOT_MALFORMED) {
		t.Fatalf("Load did not report the malformed marker: %v", res)
	}

	// The editor half: discovery fails, and the failure becomes a document
	// diagnostic rather than a dropped analysis.
	ws := newTestWorkspace(t, quietLogger(), Config{})
	if _, err := ws.FindModuleRoot(mustHostPath(t, entry)); err == nil {
		t.Fatal("Workspace.FindModuleRoot returned no error for a malformed marker")
	} else {
		issue := moduleroot.Issue(err)
		if issue.Code() != diag.E_LOAD_MODULE_ROOT_MALFORMED {
			t.Errorf("editor issue code = %v, want E_LOAD_MODULE_ROOT_MALFORMED", issue.Code())
		}
		if issue.Severity() != diag.Error {
			t.Errorf("editor issue severity = %v, want Error", issue.Severity())
		}
	}
}

// TestSnapshotForResult_KeepsAnalyzeContract pins the entry the workspace uses
// when it must publish a diagnostic without loading: an Error-only result
// publishes through the success path, a Fatal one returns the error, exactly
// as Analyze does.
func TestSnapshotForResult_KeepsAnalyzeContract(t *testing.T) {
	t.Parallel()

	a := analysis.NewAnalyzer(quietLogger())
	entryPath := filepath.Join(t.TempDir(), "entry.yammm")
	entry := testutil.DocumentAt(entryPath, nil)
	open := []analysis.Document{entry}

	errorOnly := singleIssueResult(diag.NewIssue(diag.Error, diag.E_LOAD_MODULE_ROOT_MALFORMED, "bad marker").Build())
	snap, err := a.SnapshotForResult(entry, open, errorOnly)
	if err != nil {
		t.Errorf("SnapshotForResult on an Error-only result returned %v, want nil", err)
	}
	if snap == nil {
		t.Fatal("SnapshotForResult returned no snapshot")
	}
	if !snap.Schema.IsZero() {
		t.Error("snapshot carries a schema; nothing was loaded")
	}
	if len(snap.LSPDiagnostics) != 1 {
		t.Fatalf("snapshot carries %d diagnostics, want 1", len(snap.LSPDiagnostics))
	}
	if want := entry.URI; snap.LSPDiagnostics[0].URI != want {
		t.Errorf("diagnostic URI = %q, want the entry document %q", snap.LSPDiagnostics[0].URI, want)
	}

	fatal := singleIssueResult(diag.NewIssue(diag.Fatal, diag.E_LOAD_IO_FAILURE, "cannot read marker").Build())
	if _, err := a.SnapshotForResult(entry, open, fatal); err == nil {
		t.Error("SnapshotForResult on a Fatal result returned nil, want the error Analyze returns")
	}
}

// TestFileChanged_MarkerReanalyzesOpenDocuments pins that creating, editing or
// deleting a marker refreshes the editor. Nothing is cached, so a marker event
// is the only signal that a root moved.
func TestFileChanged_MarkerReanalyzesOpenDocuments(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)

	root, entry := markerTree(t, "")
	ws := newTestWorkspace(t, quietLogger(), Config{})

	uri := lsputil.PathToURI(mustHostPath(t, entry))
	content, err := os.ReadFile(entry)
	if err != nil {
		t.Fatal(err)
	}
	ws.OpenDocument(uri, 1, string(content))
	opened := ws.LatestSnapshot(uri)
	if opened == nil {
		t.Fatal("opening the document stored no snapshot")
	}

	markerURI := lsputil.PathToURI(filepath.Join(root, moduleroot.Marker))
	ws.FileChanged(markerURI, 2 /* Changed */)

	deadline := time.Now().Add(5 * time.Second)
	for ws.LatestSnapshot(uri) == opened {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for a new analysis of %s", uri)
		}
		time.Sleep(time.Millisecond)
	}
}

// TestHostPath_RefusedPathMintsNoKey pins that a path the resolver refuses
// yields an error and no key, so no caller files it under a spelling the loader
// never produces.
func TestHostPath_RefusedPathMintsNoKey(t *testing.T) {
	t.Parallel()

	refused := filepath.Join(t.TempDir(), "\xff")
	got, err := hostpath.Resolve(refused)
	if !errors.Is(err, location.ErrInvalidUTF8Path) {
		t.Errorf("hostpath.Resolve(%q) error = %v, want %v", refused, err, location.ErrInvalidUTF8Path)
	}
	if got != "" {
		t.Errorf("hostpath.Resolve(%q) = %q, want no key", refused, got)
	}

	ws := newTestWorkspace(t, quietLogger(), Config{})
	ws.AddRoot(lsputil.PathToURI(refused))
	if len(ws.roots) != 0 {
		t.Errorf("AddRoot of a refused folder registered %q", ws.roots)
	}
}

// TestAnalyzeAndPublish_PublishesTheRefusalOfAnUnresolvablePath pins that a
// document whose path the resolver refuses gets the refusal as a diagnostic, as
// a discovery failure does, rather than no analysis at all.
func TestAnalyzeAndPublish_PublishesTheRefusalOfAnUnresolvablePath(t *testing.T) {
	t.Parallel()

	uri := lsputil.PathToURI(filepath.Join(t.TempDir(), "caf\xff.yammm"))
	ws := newTestWorkspace(t, quietLogger(), Config{})
	collector := &testutil.NotificationCollector{}
	ws.SetNotifier(collector.Notify)

	ws.OpenDocument(uri, 1, "schema \"refused\"\n")

	if ws.LatestSnapshot(uri) == nil {
		t.Error("no snapshot stored for a document whose path the resolver refuses")
	}
	diags := collector.DiagnosticsFor(uri)
	if len(diags) != 1 {
		t.Fatalf("published %d diagnostics on %s, want the refusal alone: %+v", len(diags), uri, diags)
	}
	if code, _ := diags[0].Code.Value.(string); diags[0].Code == nil || code != diag.E_LOAD_IO_FAILURE.String() {
		t.Errorf("diagnostic code = %v, want %v", diags[0].Code, diag.E_LOAD_IO_FAILURE)
	}
	if !strings.Contains(diags[0].Message, location.ErrInvalidUTF8Path.Error()) {
		t.Errorf("diagnostic message = %q, want the resolver's refusal %q", diags[0].Message, location.ErrInvalidUTF8Path)
	}
}

func mustHostPath(t *testing.T, path string) string {
	t.Helper()
	resolved, err := hostpath.Resolve(path)
	if err != nil {
		t.Fatalf("hostpath.Resolve(%q): %v", path, err)
	}
	return resolved
}
