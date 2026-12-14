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
	editor, origin, err := ws.FindModuleRoot(mustHostPath(t, entry))
	if err != nil {
		t.Fatalf("Workspace.FindModuleRoot: %v", err)
	}
	if editor != canonical || origin != diag.ModuleRootDiscovered {
		t.Errorf("Workspace.FindModuleRoot = (%q, %q), want (%q, %q) — the editor and the CLI must answer one root",
			editor, origin, canonical, diag.ModuleRootDiscovered)
	}

	s, loadErr := schema.Load(t.Context(), entry)
	if loadErr != nil {
		t.Fatalf("schema.Load: %v", loadErr)
	}
	if s.ModuleRoot() != canonical {
		t.Errorf("Load recorded %q, want %q", s.ModuleRoot(), canonical)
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
	got, origin, err := ws.FindModuleRoot(mustHostPath(t, entry))
	if err != nil {
		t.Fatalf("Workspace.FindModuleRoot: %v", err)
	}
	if got != configured || origin != diag.ModuleRootExplicit {
		t.Errorf("FindModuleRoot = (%q, %q), want the configured root, explicit", got, origin)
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
	if _, _, err := ws.FindModuleRoot(mustHostPath(t, entry)); err == nil {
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

// A discovery failure that is no malformed marker reaches the editor as the
// error the loader receives, so the editor's issue is the command line's.
func TestModuleRoot_ADiscoveryFailureReadsAsTheLoadersOwn(t *testing.T) {
	t.Parallel()
	entry := filepath.Join(t.TempDir(), strings.Repeat("n", 300), "main.yammm")
	_, _, want := moduleroot.Resolve("", entry)
	if want == nil {
		t.Skip("this host resolves a 300-byte path element")
	}
	ws := newTestWorkspace(t, quietLogger(), Config{})
	_, _, got := ws.FindModuleRoot(entry)
	if got == nil {
		t.Fatalf("Workspace.FindModuleRoot returned no error where moduleroot.Resolve returned %v", want)
	}
	if g, w := moduleroot.Issue(got), moduleroot.Issue(want); g.Code() != w.Code() || g.Message() != w.Message() {
		t.Errorf("the editor reports %s %q, the loader %s %q", g.Code(), g.Message(), w.Code(), w.Message())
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

// TestModuleRoot_TheEditorNamesTheRootsOriginAsTheLoaderDoes pins that an
// import the root cannot serve draws one message in the editor and the CLI:
// the editor's load states the origin its ladder found, never "given
// explicitly" for a root the editor discovered or defaulted.
func TestModuleRoot_TheEditorNamesTheRootsOriginAsTheLoaderDoes(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)

	for _, tt := range []struct {
		name   string
		marker bool
		origin string
	}{
		{"under a marker", true, diag.ModuleRootDiscovered},
		{"with no marker", false, diag.ModuleRootDefault},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			if tt.marker {
				if err := os.WriteFile(filepath.Join(root, moduleroot.Marker), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			entry := filepath.Join(root, "entry.yammm")
			content := "schema \"entry\"\n\nimport \"lib/absent\" as absent\n\ntype T {\n\tid String primary\n}\n"
			if err := os.WriteFile(entry, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}

			_, loadErr := schema.Load(t.Context(), entry)
			want := onlyIssue(t, loadErr)

			uri := lsputil.PathToURI(entry)
			ws := newTestWorkspace(t, quietLogger(), Config{})
			ws.OpenDocument(uri, 1, content)
			snap := ws.LatestSnapshot(uri)
			if snap == nil {
				t.Fatalf("no snapshot for %s", uri)
			}
			var got []diag.Issue
			for issue := range snap.Result.Issues() {
				if issue.Code() == want.Code() {
					got = append(got, issue)
				}
			}
			if len(got) != 1 || got[0].Message() != want.Message() {
				t.Fatalf("the editor reported %v, want the loader's %q", got, want.Message())
			}
			if origin := detailValue(got[0], diag.DetailKeyModuleRootOrigin); origin != tt.origin {
				t.Errorf("the editor's origin = %q, want %q", origin, tt.origin)
			}
		})
	}
}

// onlyIssue returns the one issue of a failed load.
func onlyIssue(t *testing.T, err error) diag.Issue {
	t.Helper()
	re, ok := errors.AsType[*diag.ResultError](err)
	if !ok || re.Result.Len() != 1 {
		t.Fatalf("the load returned %v, want one issue", err)
	}
	for issue := range re.Result.Issues() {
		return issue
	}
	panic("unreachable")
}

// detailValue returns the value of the issue's detail under key, or "".
func detailValue(issue diag.Issue, key string) string {
	for _, d := range issue.Details() {
		if d.Key == key {
			return d.Value
		}
	}
	return ""
}
