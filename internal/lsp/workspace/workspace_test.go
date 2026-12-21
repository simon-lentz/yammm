package workspace_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/internal/lsp/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/lsputil"
	"github.com/simon-lentz/yammm/internal/lsp/workspace"
	"github.com/simon-lentz/yammm/internal/moduleroot"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

// broken has an error of its own, and no type A for an importer.
const broken = "schema \"broken\"\n\ntype Broken {\n\tid Missing primary\n}\n"

func TestGetDocumentSnapshot(t *testing.T) {
	t.Parallel()
	s := newSession(t, workspace.Config{})
	const uri = "file:///project/main.yammm"
	s.ChangeDocument(uri, 1, broken)
	s.CloseDocument(uri)
	assert.Nil(t, s.GetDocumentSnapshot(uri), "a document not open")
	assert.Empty(t, s.Entries())

	text := func() string { return s.GetDocumentSnapshot(uri).Text }
	s.OpenDocument(uri, 5, "schema\r\n\"a\"\r\n")
	assert.Equal(t, "schema\n\"a\"\n", text())
	s.ChangeDocument(uri, 3, "stale")
	assert.Equal(t, "schema\n\"a\"\n", text())
	s.ChangeDocument(uri, 7, "seventh\r\n")
	assert.Equal(t, "seventh\n", text())
	assert.Equal(t, 7, s.GetDocumentSnapshot(uri).Version)
	s.ChangeDocument(uri, 0, "a client that counts no versions")
	assert.Equal(t, "a client that counts no versions", text())
	s.CloseDocument(uri)
	assert.Nil(t, s.GetDocumentSnapshot(uri), "a closed document")
}

// spellings returns the URIs clients may send for a file named ~é.yammm at path.
func spellings(t *testing.T, path string) []string {
	t.Helper()
	uri := lsputil.PathToURI(path)
	dir, ok := strings.CutSuffix(uri, "/~%C3%A9.yammm")
	require.True(t, ok, uri)
	uris := []string{uri, dir + "/~%c3%a9.yammm", dir + "/%7E%C3%A9.yammm"}
	if runtime.GOOS == "windows" {
		rest, ok := strings.CutPrefix(uri, "file:///")
		require.True(t, ok, uri)
		drive, after, ok := strings.Cut(rest, ":")
		require.True(t, ok, uri)
		uris = append(uris, "file:///"+strings.ToLower(drive)+":"+after, "file:///"+strings.ToLower(drive)+"%3A"+after)
	}
	return uris
}

func TestOpenDocument_PublishesUnderTheURITheClientSent(t *testing.T) {
	t.Parallel()
	dir := project(t)
	for name, path := range map[string]string{
		"a document":                       filepath.Join(dir, "~é.yammm"),
		"a document at a path no file has": filepath.Join(dir, "lib.yammm", "~é.yammm"),
	} {
		for _, uri := range spellings(t, path) {
			s := newSession(t, workspace.Config{})
			s.OpenDocument(uri, 1, broken)
			assert.Len(t, s.DiagnosticsFor(uri), 1, "%s: %s", name, uri)
			assert.Equal(t, []string{uri}, s.URIs(), name)
		}
	}

	imported := filepath.Join(dir, "~é.yammm")
	for _, uri := range spellings(t, imported) {
		s := newSession(t, workspace.Config{})
		s.OpenDocument(uri, 1, broken)
		main := lsputil.PathToURI(filepath.Join(dir, "main.yammm"))
		s.OpenDocument(main, 1, "schema \"main\"\nimport \"./~é\" as l\ntype B extends l.A {\n}\n")
		assert.NotEmpty(t, s.DiagnosticsFor(main), uri)
		assert.ElementsMatch(t, []string{uri, main}, s.URIs(), "an open import")
	}
}

// refusal returns the error that the resolver, or else the search for a module root, refuses path with.
func refusal(path string) error {
	_, key, err := location.ResolveSourcePath(path)
	if err == nil {
		_, _, err = moduleroot.Resolve("", key)
	}
	return err
}

func TestOpenDocument_ARefusedPathIsOpenAndShowsItsRefusal(t *testing.T) {
	t.Parallel()
	dir := project(t)
	for name, path := range map[string]string{
		"no UTF-8":            filepath.Join(dir, "caf\xff.yammm"),
		"through a file":      filepath.Join(dir, "lib.yammm", "gone.yammm"),
		"a name of 300 bytes": filepath.Join(dir, strings.Repeat("n", 300), "main.yammm"),
	} {
		want := refusal(path)
		if want == nil {
			assert.Equal(t, "a name of 300 bytes", name, "this host resolves the path")
			continue
		}
		s := newSession(t, workspace.Config{})
		uri := lsputil.PathToURI(path)
		s.OpenDocument(uri, 1, broken)
		require.Len(t, s.DiagnosticsFor(uri), 1, name)
		assert.Equal(t, moduleroot.Issue(want).Message(), s.DiagnosticsFor(uri)[0].Message, name)
		assert.Equal(t, moduleroot.Issue(want).Code().String(), s.DiagnosticsFor(uri)[0].Code, name)
		assert.Equal(t, broken, s.GetDocumentSnapshot(uri).Text, name)
		assert.True(t, s.current(t, uri).Schema.IsZero(), name)
	}
}

func TestOpenDocument_AURIThatNamesNoFileOfThisHostIsNotOpened(t *testing.T) {
	t.Parallel()
	uris := []string{"http://host/a.yammm", "untitled:a.yammm"}
	if runtime.GOOS != "windows" {
		uris = append(uris, "file://server/share/a.yammm")
	}
	for _, uri := range uris {
		s := newSession(t, workspace.Config{})
		s.OpenDocument(uri, 1, broken)
		s.FileChanged(uri)
		assert.Nil(t, s.GetDocumentSnapshot(uri), uri)
		assert.Empty(t, s.Entries(), uri)
	}
}

func TestOpenDocument_AnUnopenedImportOnAShareIsNamedByItsServer(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "windows" {
		t.Skip("a UNC path is a Windows path")
	}
	dir := project(t)
	writeFile(t, filepath.Join(dir, "lib.yammm"), broken)
	volume := filepath.VolumeName(dir)
	share := `\\localhost\` + strings.TrimSuffix(volume, ":") + `$` + strings.TrimPrefix(dir, volume)
	if _, err := os.Stat(share); err != nil {
		t.Skipf("the administrative share of %s cannot be read: %v", dir, err)
	}
	s := newSession(t, workspace.Config{})
	main := s.open(t, filepath.Join(share, "main.yammm"))
	require.True(t, strings.HasPrefix(main, "file://localhost/"), main)
	// The import is named by its resolved path, where main's may hold a short name such as RUNNER~1.
	lib := slices.DeleteFunc(s.URIs(), func(uri string) bool { return uri == main })
	require.Len(t, lib, 1)
	assert.True(t, strings.HasPrefix(lib[0], "file://localhost/"), lib[0])
	assert.True(t, strings.HasSuffix(lib[0], "/project/lib.yammm"), lib[0])
}

func TestOpenDocument_AnUnsavedDocumentLoads(t *testing.T) {
	t.Parallel()
	s := newSession(t, workspace.Config{})
	uri := lsputil.PathToURI(filepath.Join(t.TempDir(), "missing", "unsaved.yammm"))
	s.OpenDocument(uri, 1, "schema \"unsaved\"\n")
	assert.Empty(t, s.DiagnosticsFor(uri))
	assert.Equal(t, "unsaved", s.current(t, uri).Schema.Name())
}

// The editor finds the module root itself and hands it to the loader. A message names the root and how it was
// found.
func TestOpenDocument_ReportsWhatTheLoaderReports(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)
	const valid, malformed = "# a root\n", "module example.com/thing\n"
	for name, tt := range map[string]struct {
		marker     *string // the marker file's text in the project's directory
		configured string  // the configured root, relative to that directory
		target     string
		fails      bool
	}{
		"an import under the marker":                {marker: new(valid), target: "lib"},
		"a missing import under the marker":         {marker: new(valid), target: "gone", fails: true},
		"an import above the entry, with no marker": {target: "lib", fails: true},
		"a malformed marker":                        {marker: new(malformed), target: "lib", fails: true},
		"an import under a configured root":         {configured: "/sub/..", target: "lib"},
		"a missing import under a configured root":  {configured: "/sub/..", target: "gone", fails: true},
		"a configured root over a malformed marker": {configured: "/.", marker: new(malformed), target: "lib"},
		"a configured root that is refused":         {configured: "/caf\xff", target: "lib", fails: true},
	} {
		dir := project(t)
		if tt.marker != nil {
			writeFile(t, filepath.Join(dir, moduleroot.Marker), *tt.marker)
		}
		entry := filepath.Join(dir, "sub", "entry.yammm")
		require.NoError(t, os.Mkdir(filepath.Dir(entry), 0o750))
		writeFile(t, entry, "schema \"entry\"\nimport \""+tt.target+"\" as l\ntype B extends l.A {\n}\n")
		var cfg workspace.Config
		var opts []schema.Option
		if tt.configured != "" {
			cfg.ModuleRoot = dir + filepath.FromSlash(tt.configured)
			opts = append(opts, schema.WithModuleRoot(cfg.ModuleRoot))
		}

		_, err := schema.Load(t.Context(), entry, opts...)
		var want []string
		for issue := range diagnostictest.Failures(t, err).Issues() {
			want = append(want, issue.Message())
		}
		require.Equal(t, tt.fails, want != nil, "%s: %v", name, want)
		s := newSession(t, cfg)
		assert.Equal(t, want, s.messages(s.open(t, entry)), name)
	}
}

// Each change breaks the import that main.yammm names by target, and names the path that the client reports.
func TestFileChanged_AnEntryThatReadThroughThePathIsAnalysedAgain(t *testing.T) {
	t.Parallel()
	replaceLink := func(t *testing.T, dir, target string) string {
		t.Helper()
		path := filepath.Join(dir, "link.yammm")
		require.NoError(t, os.Remove(path))
		if target != "" {
			link(t, target, path)
		}
		return path
	}
	for name, tt := range map[string]struct {
		target string
		change func(t *testing.T, dir string) string
	}{
		"an edited file": {"./lib", func(t *testing.T, dir string) string {
			t.Helper()
			writeFile(t, filepath.Join(dir, "lib.yammm"), broken)
			return filepath.Join(dir, "lib.yammm")
		}},
		"an edited file, named through a link": {"./sub/lib", func(t *testing.T, dir string) string {
			t.Helper()
			writeFile(t, filepath.Join(dir, "sub", "lib.yammm"), broken)
			return filepath.Join(dir, "sublink", "lib.yammm")
		}},
		"a directory that holds an edited file": {"./sub/lib", func(t *testing.T, dir string) string {
			t.Helper()
			writeFile(t, filepath.Join(dir, "sub", "lib.yammm"), broken)
			return filepath.Join(dir, "sub")
		}},
		"a deleted directory": {"./sub/lib", func(t *testing.T, dir string) string {
			t.Helper()
			require.NoError(t, os.RemoveAll(filepath.Join(dir, "sub")))
			return filepath.Join(dir, "sub")
		}},
		"a link to another file": {"./link", func(t *testing.T, dir string) string {
			t.Helper()
			return replaceLink(t, dir, "other.yammm")
		}},
		"a deleted link": {"./link", func(t *testing.T, dir string) string {
			t.Helper()
			return replaceLink(t, dir, "")
		}},
		"a file in a link's place": {"./link", func(t *testing.T, dir string) string {
			t.Helper()
			path := replaceLink(t, dir, "")
			writeFile(t, path, broken)
			return path
		}},
		"a directory in a link's place": {"./sublink/lib", func(t *testing.T, dir string) string {
			t.Helper()
			path := filepath.Join(dir, "sublink")
			require.NoError(t, os.Remove(path))
			require.NoError(t, os.Mkdir(path, 0o750))
			writeFile(t, filepath.Join(path, "lib.yammm"), broken)
			return path
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				dir := project(t)
				require.NoError(t, os.CopyFS(filepath.Join(dir, "sub"), os.DirFS(filepath.Join("testdata", "project"))))
				link(t, "lib.yammm", filepath.Join(dir, "link.yammm"))
				link(t, "sub", filepath.Join(dir, "sublink"))
				writeFile(t, filepath.Join(dir, "main.yammm"), "schema \"main\"\nimport \""+tt.target+"\" as l\ntype B extends l.A {\n}\n")
				s := newSession(t, workspace.Config{})
				main := s.open(t, filepath.Join(dir, "main.yammm"))
				require.Empty(t, s.DiagnosticsFor(main))

				writeFile(t, filepath.Join(dir, "other.yammm"), broken)
				s.changed(filepath.Join(dir, "other.yammm"))
				settle()
				require.EqualValues(t, 1, s.started.Load(), "a file the entry did not read reached it")
				s.changed(tt.change(t, dir))
				settle()
				assert.EqualValues(t, 2, s.started.Load())
				assert.NotEmpty(t, s.DiagnosticsFor(main))
			})
		})
	}
}

// Any file may be the one whose absence or text failed the load.
func TestFileChanged_AnEntryWithNoSchemaIsAnalysedAgainAtAnyChange(t *testing.T) {
	t.Parallel()
	for name, spoil := range map[string]func(path string) error{
		"a missing import":     os.Remove,
		"a broken import":      func(path string) error { return os.WriteFile(path, []byte(broken), 0o600) },
		"an unreadable import": func(path string) error { return os.Chmod(path, 0) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if name == "an unreadable import" && (runtime.GOOS == "windows" || os.Geteuid() == 0) {
				t.Skip("a mode that refuses the owner's read needs a POSIX host and no root")
			}
			synctest.Test(t, func(t *testing.T) {
				dir := project(t)
				lib := filepath.Join(dir, "lib.yammm")
				text, err := os.ReadFile(lib)
				require.NoError(t, err)
				require.NoError(t, spoil(lib))
				s := newSession(t, workspace.Config{})
				main := s.open(t, filepath.Join(dir, "main.yammm"))
				require.NotEmpty(t, s.DiagnosticsFor(main))

				require.NoError(t, os.RemoveAll(lib))
				writeFile(t, lib, string(text))
				s.changed(filepath.Join(dir, "other.yammm"))
				settle()
				assert.Empty(t, s.DiagnosticsFor(main))
			})
		})
	}
}

// No document imports a marker, so its event alone says that a root moved.
func TestFileChanged_AMarkerMovesTheRootOfEveryOpenDocument(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)
	synctest.Test(t, func(t *testing.T) {
		dir := project(t)
		require.NoError(t, os.Mkdir(filepath.Join(dir, "sub"), 0o750))
		s := newSession(t, workspace.Config{})
		var open []string
		for _, name := range []string{"a.yammm", "b.yammm"} {
			path := filepath.Join(dir, "sub", name)
			writeFile(t, path, "schema \"s\"\nimport \"lib\" as l\ntype B extends l.A {\n}\n")
			open = append(open, s.open(t, path))
			require.NotEmpty(t, s.DiagnosticsFor(open[len(open)-1]))
		}
		// near.yammm lies under the root of now alone.
		writeFile(t, filepath.Join(dir, "sub", "near.yammm"), "schema \"near\"\n")
		loaded := lsputil.PathToURI(filepath.Join(dir, "sub", "c.yammm"))
		s.OpenDocument(loaded, 1, "schema \"c\"\nimport \"near\" as n\n")
		require.Empty(t, s.DiagnosticsFor(loaded))

		marker := filepath.Join(dir, moduleroot.Marker)
		writeFile(t, marker, "")
		s.changed(marker)
		assert.True(t, s.current(t, loaded).Schema.IsZero(), "a request before the scheduled analysis")
		settle()
		assert.NotEmpty(t, s.DiagnosticsFor(loaded))
		for _, uri := range open {
			assert.Empty(t, s.DiagnosticsFor(uri), uri)
		}
	})
}

// Each row opens or closes a document beside main.yammm, which imports target.
func TestOpenDocument_AnEntryThatReadsTheFileIsAnalysedAgain(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		target, opened, text string
		analysed, loads      bool // after the open
		closed               bool // analysed after the close
	}{
		"the file the entry read":         {"./lib", "lib.yammm", broken, true, false, true},
		"a file the entry did not read":   {"./lib", "other.yammm", broken, false, true, false},
		"the file the entry did not find": {"./gone", "gone.yammm", "schema \"gone\"\ntype A {\n\tid String primary\n}\n", true, true, true},
		"any file, after a failed load":   {"./gone", "other.yammm", "schema \"other\"\n", true, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				dir := project(t)
				writeFile(t, filepath.Join(dir, "main.yammm"), "schema \"main\"\nimport \""+tt.target+"\" as l\ntype B extends l.A {\n}\n")
				s := newSession(t, workspace.Config{})
				main := s.open(t, filepath.Join(dir, "main.yammm"))
				first := s.current(t, main)

				opened := lsputil.PathToURI(filepath.Join(dir, tt.opened))
				s.OpenDocument(opened, 1, tt.text)
				settle()
				assert.Equal(t, tt.loads, len(s.DiagnosticsFor(main)) == 0)
				assert.Equal(t, tt.analysed, first != s.current(t, main))

				// The close takes the open text away again.
				second := s.current(t, main)
				s.CloseDocument(opened)
				settle()
				assert.Equal(t, tt.target == "./lib", len(s.DiagnosticsFor(main)) == 0)
				assert.Equal(t, tt.closed, second != s.current(t, main))
				assert.Empty(t, s.DiagnosticsFor(opened))
			})
		})
	}
}

// An edit is analysed once the client pauses, with every entry that read the document.
func TestChangeDocument(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		dir := project(t)
		s := newSession(t, workspace.Config{DebounceDelay: time.Second})
		lib, main := s.open(t, filepath.Join(dir, "lib.yammm")), s.open(t, filepath.Join(dir, "main.yammm"))
		s.open(t, filepath.Join(dir, "other.yammm"))
		require.EqualValues(t, 3, s.started.Load())
		for version := 2; version < 5; version++ {
			s.ChangeDocument(lib, version, broken)
			time.Sleep(time.Second - time.Nanosecond)
		}
		synctest.Wait()
		require.EqualValues(t, 3, s.started.Load())
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		assert.EqualValues(t, 5, s.started.Load())
		assert.NotEmpty(t, s.DiagnosticsFor(lib))
		assert.NotEmpty(t, s.DiagnosticsFor(main))
	})
}

// A link and its target are one source, whose text is that of the document opened first.
func TestOpenDocument_ALinkAndItsTarget(t *testing.T) {
	t.Parallel()
	for _, names := range [][2]string{{"target.yammm", "link.yammm"}, {"link.yammm", "target.yammm"}} {
		t.Run(names[0]+" first", func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				dir := t.TempDir()
				writeFile(t, filepath.Join(dir, "target.yammm"), "schema \"disk\"\n")
				link(t, "target.yammm", filepath.Join(dir, "link.yammm"))
				first, second := lsputil.PathToURI(filepath.Join(dir, names[0])), lsputil.PathToURI(filepath.Join(dir, names[1]))
				s := newSession(t, workspace.Config{})
				s.OpenDocument(first, 1, "schema \"first\"\n")
				s.OpenDocument(second, 1, broken)
				assert.Equal(t, "first", s.current(t, first).Schema.Name())
				assert.Equal(t, "first", s.current(t, second).Schema.Name())

				s.CloseDocument(first)
				settle()
				assert.Empty(t, s.DiagnosticsFor(first))
				assert.Len(t, s.DiagnosticsFor(second), 1)
			})
		})
	}
}

// A related location in the document has the document's URI too.
func TestOpenDocument_ALinkPublishesUnderItsOwnURI(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "target.yammm"), "schema \"a\"\ntype A {\n\tid String primary\n}\ntype A {\n\tid String primary\n}\n")
	link(t, "target.yammm", filepath.Join(dir, "link.yammm"))
	s := newSession(t, workspace.Config{})
	uri := s.open(t, filepath.Join(dir, "link.yammm"))
	assert.Equal(t, []string{uri}, s.URIs())
	require.Len(t, s.DiagnosticsFor(uri), 1)
	related := s.DiagnosticsFor(uri)[0].RelatedInformation
	require.Len(t, related, 1)
	assert.Equal(t, uri, related[0].Location.URI)
}

// A relative import resolves beside the file the link names at the time of the analysis.
func TestChangeDocument_FollowsALinkRetargetedSinceTheDocumentOpened(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		dir := project(t)
		at := filepath.Join(t.TempDir(), "link.yammm")
		link(t, filepath.Join(t.TempDir(), "elsewhere.yammm"), at)
		s := newSession(t, workspace.Config{})
		uri := lsputil.PathToURI(at)
		main, err := os.ReadFile(filepath.Join(dir, "main.yammm"))
		require.NoError(t, err)
		s.OpenDocument(uri, 1, string(main))
		require.NotEmpty(t, s.DiagnosticsFor(uri))

		require.NoError(t, os.Remove(at))
		link(t, filepath.Join(dir, "main.yammm"), at)
		s.ChangeDocument(uri, 2, string(main))
		settle()
		assert.Empty(t, s.DiagnosticsFor(uri))
		id, err := location.SourceIDFromPath(filepath.Join(dir, "main.yammm"))
		require.NoError(t, err)
		assert.Equal(t, id, s.current(t, uri).EntrySourceID)
	})
}

// Where a filesystem keeps both, two names that differ in Unicode normalization alone share one identity.
func TestOpenDocument_NormalizationTwins(t *testing.T) {
	t.Parallel()
	dir := project(t)
	composed, decomposed := filepath.Join(dir, "caf\xc3\xa9.yammm"), filepath.Join(dir, "cafe\xcc\x81.yammm")
	writeFile(t, composed, "schema \"composed\"\n")
	if _, err := os.Stat(decomposed); err == nil {
		t.Skip("the filesystem reads both names as one file")
	}
	writeFile(t, decomposed, "schema \"decomposed\"\n")
	s := newSession(t, workspace.Config{})
	for _, path := range []string{composed, decomposed, filepath.Join(dir, "main.yammm")} {
		uri := s.open(t, path)
		want := "main"
		if filepath.Base(path) != "main.yammm" {
			want = "composed"
		}
		assert.Equal(t, want, s.current(t, uri).Schema.Name(), path)
	}
}

// Each change is made while an analysis of main.yammm runs. One that reaches the analysis has the entry
// analysed again at once, and never shows the outdated result.
func TestOpenDocument_AChangeWhileTheAnalysisRuns(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		change  func(t *testing.T, s *session, dir, main string)
		started int
		loads   bool
	}{
		"an edit of the entry": {func(_ *testing.T, s *session, _, main string) {
			s.ChangeDocument(main, 3, broken)
		}, 2, false},
		"an edit of an open import": {func(_ *testing.T, s *session, dir, _ string) {
			s.ChangeDocument(lsputil.PathToURI(filepath.Join(dir, "lib.yammm")), 2, broken)
		}, 2, false},
		"a close of an open import": {func(t *testing.T, s *session, dir, _ string) {
			t.Helper()
			writeFile(t, filepath.Join(dir, "lib.yammm"), broken)
			s.CloseDocument(lsputil.PathToURI(filepath.Join(dir, "lib.yammm")))
		}, 2, false},
		"a file it did not read": {func(_ *testing.T, s *session, dir, _ string) {
			s.changed(filepath.Join(dir, "other.yammm"))
		}, 1, true},
		"an open of a file it did not read": {func(t *testing.T, s *session, dir, _ string) {
			t.Helper()
			s.open(t, filepath.Join(dir, "other.yammm"))
		}, 2, true}, // the other document's own analysis is the second
		// The workspace cannot tell whether a change it no longer keeps reached the analysis.
		"more changes than are kept": {func(_ *testing.T, s *session, dir, _ string) {
			for range 3000 {
				s.changed(filepath.Join(dir, "other.yammm"))
			}
		}, 2, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				dir := project(t)
				s := newSession(t, workspace.Config{})
				s.open(t, filepath.Join(dir, "lib.yammm"))
				main := s.open(t, filepath.Join(dir, "main.yammm"))
				text := s.GetDocumentSnapshot(main).Text
				before := s.started.Load()
				s.once(func() { tt.change(t, s, dir, main) })
				s.OpenDocument(main, 2, text)
				assert.EqualValues(t, tt.started, s.started.Load()-before)
				assert.Equal(t, tt.loads, len(s.DiagnosticsFor(main)) == 0)
			})
		})
	}
}

// The root is refused, so the analysis reads no document.
func TestOpenDocument_AnEditWhileAnAnalysisThatReadNothingRuns(t *testing.T) {
	t.Parallel()
	s := newSession(t, workspace.Config{ModuleRoot: filepath.Join(t.TempDir(), "caf\xff")})
	uri := lsputil.PathToURI(filepath.Join(project(t), "main.yammm"))
	s.once(func() { s.ChangeDocument(uri, 2, "schema \"b\"\n") })
	s.OpenDocument(uri, 1, "schema \"a\"\n")
	assert.EqualValues(t, 2, s.started.Load())
	assert.Equal(t, 2, s.current(t, uri).EntryVersion)
}

func TestOpenDocument_AnEntryClosedWhileItsAnalysisRunsPublishesNothing(t *testing.T) {
	t.Parallel()
	s := newSession(t, workspace.Config{})
	uri := lsputil.PathToURI(filepath.Join(project(t), "main.yammm"))
	s.once(func() { s.CloseDocument(uri) })
	s.OpenDocument(uri, 1, broken)
	assert.EqualValues(t, 1, s.started.Load())
	assert.Empty(t, s.DiagnosticsFor(uri))
	snapshot, doc := s.Current(t.Context(), uri)
	assert.Nil(t, snapshot)
	assert.Nil(t, doc)
}

func TestCurrent_AnAnalysisNoChangeReachedIsReturned(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		dir := project(t)
		s := newSession(t, workspace.Config{})
		main := s.open(t, filepath.Join(dir, "main.yammm"))
		first := s.current(t, main)
		other := filepath.Join(dir, "other.yammm")
		for range 3000 {
			s.changed(other)
		}
		s.CloseDocument(s.open(t, other))
		assert.Same(t, first, s.current(t, main))

		// A change that reached it still does after more changes than are kept.
		s.changed(filepath.Join(dir, "lib.yammm"))
		for range 3000 {
			s.changed(other)
		}
		assert.NotSame(t, first, s.current(t, main))
	})
}

// The scheduled analysis has not run yet, so the request runs one, which is accepted as its own would be.
func TestCurrent_AnOutdatedAnalysisIsReplaced(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		dir := project(t)
		s := newSession(t, workspace.Config{})
		lib, main := s.open(t, filepath.Join(dir, "lib.yammm")), s.open(t, filepath.Join(dir, "main.yammm"))
		s.ChangeDocument(lib, 2, broken)
		snapshot, doc := s.Current(t.Context(), main)
		require.NotNil(t, snapshot)
		id, err := location.SourceIDFromPath(filepath.Join(dir, "lib.yammm"))
		require.NoError(t, err)
		read, ok := snapshot.Sources.ContentBySource(id)
		require.True(t, ok)
		assert.Equal(t, broken, string(read))
		assert.Equal(t, s.GetDocumentSnapshot(main), doc)
		assert.NotEmpty(t, s.DiagnosticsFor(main))
		assert.Same(t, snapshot, s.current(t, main))
	})
}

// requests are the two kinds of document a request can ask about, each open at version 1 and changed to
// version 2, with no analysis of version 2.
var requests = map[string]struct {
	name string
	open func(s *session, uri string, version int, text string)
	text string
}{
	"a schema": {"main.yammm", func(s *session, uri string, version int, text string) {
		s.OpenDocument(uri, version, text)
	}, "schema \"main\"\n// %d\n"},
	"a Markdown document": {"doc.md", func(s *session, uri string, version int, text string) {
		s.OpenMarkdownDocument(uri, version, text)
	}, "```yammm\nschema \"main\"\n// %d\n```\n"},
}

// forEachRequest runs test for each kind of document, with change to make a version of the document and ask to
// request the version and the analysis that answer.
func forEachRequest(t *testing.T, test func(t *testing.T, s *session, change func(version int), ask func(ctx context.Context) (int, *analysis.Snapshot))) {
	t.Helper()
	for name, r := range requests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				s := newSession(t, workspace.Config{DebounceDelay: time.Hour})
				uri := lsputil.PathToURI(filepath.Join(t.TempDir(), r.name))
				r.open(s, uri, 1, fmt.Sprintf(r.text, 1))
				change := func(version int) { s.ChangeDocument(uri, version, fmt.Sprintf(r.text, version)) }
				ask := func(ctx context.Context) (int, *analysis.Snapshot) {
					units := s.ResolveAllUnits(ctx, uri)
					if len(units) == 0 {
						return 0, nil
					}
					assert.Contains(t, units[0].Doc.Text, fmt.Sprintf("// %d", units[0].Doc.Version))
					return units[0].Doc.Version, units[0].Snapshot
				}
				change(2)
				s.started.Store(0)
				test(t, s, change, ask)
			})
		})
	}
}

// A user who types outdates every analysis before it ends.
func TestResolveAllUnits_ARequestIsAnsweredWhileTheUserTypes(t *testing.T) {
	t.Parallel()
	forEachRequest(t, func(t *testing.T, s *session, change func(int), ask func(context.Context) (int, *analysis.Snapshot)) {
		t.Helper()
		s.once(func() { change(3) })
		version, _ := ask(t.Context())
		assert.Equal(t, 2, version)
		assert.EqualValues(t, 1, s.started.Load())
		version, _ = ask(t.Context())
		assert.Equal(t, 3, version, "the outdated analysis was accepted")
	})
}

func TestResolveAllUnits_RequestsShareOneAnalysis(t *testing.T) {
	t.Parallel()
	forEachRequest(t, func(t *testing.T, s *session, _ func(int), ask func(context.Context) (int, *analysis.Snapshot)) {
		t.Helper()
		release := make(chan struct{})
		s.during = func() { <-release }
		leaving, leave := context.WithCancel(t.Context())
		left := make(chan *analysis.Snapshot, 1)
		go func() {
			_, snapshot := ask(leaving)
			left <- snapshot
		}()
		synctest.Wait()
		answers := make(chan *analysis.Snapshot, 8)
		for range cap(answers) {
			go func() {
				_, snapshot := ask(t.Context())
				answers <- snapshot
			}()
		}
		synctest.Wait()

		// The request that started the analysis leaves it to the others.
		leave()
		assert.Nil(t, <-left)
		close(release)
		first := <-answers
		assert.NotNil(t, first)
		for range cap(answers) - 1 {
			assert.Same(t, first, <-answers)
		}
		_, later := ask(t.Context())
		assert.Same(t, first, later, "the analysis was not kept")
		assert.EqualValues(t, 1, s.started.Load())
	})
}

// The analysis of the old text still runs when the request comes.
func TestResolveAllUnits_ARequestAfterAChangeIsAnsweredFromTheNewText(t *testing.T) {
	t.Parallel()
	forEachRequest(t, func(t *testing.T, s *session, change func(int), ask func(context.Context) (int, *analysis.Snapshot)) {
		t.Helper()
		release, first := make(chan struct{}), make(chan int, 1)
		s.once(func() { <-release })
		go func() {
			version, _ := ask(t.Context())
			first <- version
		}()
		synctest.Wait()
		change(3)
		version, _ := ask(t.Context())
		assert.Equal(t, 3, version)
		close(release)
		assert.Equal(t, 2, <-first)
	})
}

func TestResolveAllUnits_ShutdownLeavesARequestUnanswered(t *testing.T) {
	t.Parallel()
	forEachRequest(t, func(t *testing.T, s *session, _ func(int), ask func(context.Context) (int, *analysis.Snapshot)) {
		t.Helper()
		sent := len(s.Entries())
		s.once(func() {
			go s.Shutdown()
			synctest.Sleep(time.Second)
		})
		_, snapshot := ask(context.WithoutCancel(t.Context()))
		assert.Nil(t, snapshot)
		_, snapshot = ask(context.WithoutCancel(t.Context()))
		assert.Nil(t, snapshot, "a request after the shutdown")
		assert.EqualValues(t, 1, s.started.Load())
		assert.Len(t, s.Entries(), sent)
	})
}

// Four analyses may run at once, and a request for a fifth waits.
func TestCurrent_WaitsForAFreeSlot(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s := newSession(t, workspace.Config{DebounceDelay: time.Hour})
		var uris []string
		for i := range 5 {
			uri := lsputil.PathToURI(filepath.Join(t.TempDir(), fmt.Sprintf("%d.yammm", i)))
			uris = append(uris, uri)
			s.OpenDocument(uri, 1, "schema \"a\"\n")
			s.ChangeDocument(uri, 2, "schema \"b\"\n")
		}
		s.started.Store(0)
		release := make(chan struct{})
		s.during = func() { <-release }
		for _, uri := range uris {
			go s.Current(t.Context(), uri)
		}
		synctest.Wait()
		assert.EqualValues(t, 4, s.started.Load())
		release <- struct{}{}
		synctest.Wait()
		assert.EqualValues(t, 5, s.started.Load())
		close(release)
	})
}

func TestWorkspace_ADocumentIsOpenInTheLanguageItWasLastOpenedIn(t *testing.T) {
	t.Parallel()
	s := newSession(t, workspace.Config{})
	uri := lsputil.PathToURI(filepath.Join(project(t), "doc"))
	s.OpenDocument(uri, 1, broken)
	require.Len(t, s.DiagnosticsFor(uri), 1)
	s.OpenMarkdownDocument(uri, 2, "# A heading\n")
	assert.Empty(t, s.DiagnosticsFor(uri))
	assert.Nil(t, s.GetDocumentSnapshot(uri))
	assert.Empty(t, s.ResolveAllUnits(t.Context(), uri))
	s.OpenDocument(uri, 3, broken)
	assert.Len(t, s.DiagnosticsFor(uri), 1)
	assert.Equal(t, 3, s.GetDocumentSnapshot(uri).Version)
	assert.Len(t, s.ResolveAllUnits(t.Context(), uri), 1)
}

// The race detector reads this one.
func TestWorkspace_IsSafeForConcurrentUse(t *testing.T) {
	t.Parallel()
	dir := project(t)
	s := newSession(t, workspace.Config{DebounceDelay: time.Nanosecond})
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for _, name := range []string{"lib.yammm", "main.yammm"} {
				uri := lsputil.PathToURI(filepath.Join(dir, name))
				s.OpenDocument(uri, i, broken)
				s.ChangeDocument(uri, i+1, broken)
				s.changed(filepath.Join(dir, name))
				s.Current(t.Context(), uri)
				s.GetDocumentSnapshot(uri)
				s.CloseDocument(uri)
			}
		})
	}
	wg.Wait()
}
