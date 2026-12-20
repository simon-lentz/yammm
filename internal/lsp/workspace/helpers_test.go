package workspace_test

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/lsp/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/lsputil"
	"github.com/simon-lentz/yammm/internal/lsp/protocol"
	"github.com/simon-lentz/yammm/internal/lsp/testutil"
	"github.com/simon-lentz/yammm/internal/lsp/workspace"
)

// session is a workspace, what it sent its client, and its analyses.
type session struct {
	*workspace.Workspace
	testutil.NotificationCollector
	analyses
}

// analyses is the log handler that counts the analyses a workspace starts. during, when not nil, runs inside
// each one, after it read the open documents and before it read the disk.
type analyses struct {
	started atomic.Int32
	during  func()
}

func (a *analyses) Enabled(context.Context, slog.Level) bool { return true }
func (a *analyses) WithAttrs([]slog.Attr) slog.Handler       { return a }
func (a *analyses) WithGroup(string) slog.Handler            { return a }

func (a *analyses) Handle(_ context.Context, r slog.Record) error {
	if r.Message == "starting analysis" {
		a.started.Add(1)
		if a.during != nil {
			a.during()
		}
	}
	return nil
}

// once runs act inside the next analysis alone.
func (a *analyses) once(act func()) {
	a.during = func() {
		a.during = nil
		act()
	}
}

func newSession(t *testing.T, cfg workspace.Config) *session {
	t.Helper()
	s := &session{}
	s.Workspace = workspace.NewWorkspace(slog.New(&s.analyses), cfg)
	s.SetNotifier(s.Notify)
	t.Cleanup(s.Shutdown)
	return s
}

// open opens the file at path with its text on disk, and returns its URI.
func (s *session) open(t *testing.T, path string) string {
	t.Helper()
	text, err := os.ReadFile(path)
	require.NoError(t, err)
	uri := lsputil.PathToURI(path)
	s.OpenDocument(uri, 1, string(text))
	return uri
}

// changed reports a change of the file at path.
func (s *session) changed(path string) {
	s.FileChanged(lsputil.PathToURI(path), protocol.FileChangeTypeChanged)
}

// current returns the analysis of the document at uri, which the request runs itself when none is current.
func (s *session) current(t *testing.T, uri string) *analysis.Snapshot {
	t.Helper()
	snapshot, _ := s.Current(t.Context(), uri)
	require.NotNil(t, snapshot)
	return snapshot
}

func (s *session) messages(uri string) []string {
	var messages []string
	for _, d := range s.DiagnosticsFor(uri) {
		messages = append(messages, d.Message)
	}
	return messages
}

// settle lets every scheduled analysis run, in a synctest bubble.
func settle() {
	time.Sleep(workspace.DefaultDebounceDelay)
	synctest.Wait()
}

// project returns a directory that holds a copy of testdata/project: main.yammm imports lib.yammm, and nothing
// imports other.yammm.
func project(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "project")
	require.NoError(t, os.CopyFS(dir, os.DirFS(filepath.Join("testdata", "project"))))
	return dir
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
}

// link makes a link at path to target, and skips the test on a host that makes none.
func link(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		t.Skipf("symlinks not supported: %v", err)
	}
}
