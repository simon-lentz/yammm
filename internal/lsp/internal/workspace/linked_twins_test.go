package workspace

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/simon-lentz/yammm/internal/lsp/internal/lsputil"
	"github.com/simon-lentz/yammm/internal/lsp/internal/testutil"
)

// linkedTwins writes target.yammm and a link to it, and returns both URIs.
func linkedTwins(t *testing.T) (target, link string) {
	t.Helper()
	dir := t.TempDir()
	targetPath, linkPath := filepath.Join(dir, "target.yammm"), filepath.Join(dir, "link.yammm")
	if err := os.WriteFile(targetPath, []byte("schema \"disk\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(targetPath, linkPath); err != nil {
		t.Skipf("symlinks not supported: %v", err)
	}
	return lsputil.PathToURI(targetPath), lsputil.PathToURI(linkPath)
}

// Of a link and its target, both open, the first opened is the text every
// analysis reads, whichever of them is analysed.
func TestAnalyze_TheFirstOpenedOfALinkAndItsTargetIsTheText(t *testing.T) {
	t.Parallel()
	target, link := linkedTwins(t)
	ws := newTestWorkspace(t, quietLogger(), Config{})
	ws.OpenDocument(link, 1, "schema \"first\"\n")
	ws.OpenDocument(target, 1, "schema \"second\"\n")
	for _, uri := range []string{link, target} {
		snapshot := ws.LatestSnapshot(uri)
		if snapshot == nil || snapshot.Schema.IsZero() {
			t.Fatalf("%s was not analysed", uri)
		}
		if got := snapshot.Schema.Name(); got != "first" {
			t.Errorf("the analysis of %s read the schema %q, want the first opened document's \"first\"", uri, got)
		}
	}
}

// Closing the first opened of a link and its target analyses the other from its
// own text: the closed URI keeps no diagnostic, and the open one shows its own.
func TestCloseDocument_TheNextTwinIsAnalysedFromItsOwnText(t *testing.T) {
	t.Parallel()
	bad := "schema \"bad\"\n\ntype A {\n\tx Missing\n}\n"
	for name, firstIsTarget := range map[string]bool{"the target closed": true, "the link closed": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			target, link := linkedTwins(t)
			first, second := link, target
			if firstIsTarget {
				first, second = target, link
			}
			ws := newTestWorkspace(t, quietLogger(), Config{DebounceDelay: time.Millisecond})
			collector := &testutil.NotificationCollector{}
			ws.SetNotifier(collector.Notify)
			ws.OpenDocument(first, 1, bad)
			ws.OpenDocument(second, 1, bad)
			if len(collector.DiagnosticsFor(first)) == 0 {
				t.Fatalf("the first opened %s shows no diagnostic", first)
			}

			ws.CloseDocument(first)
			deadline := time.Now().Add(10 * time.Second)
			for len(collector.DiagnosticsFor(second)) == 0 || len(collector.DiagnosticsFor(first)) != 0 {
				if time.Now().After(deadline) {
					t.Fatalf("after the close %s shows %d diagnostics and the closed %s %d; want the open one's alone",
						second, len(collector.DiagnosticsFor(second)), first, len(collector.DiagnosticsFor(first)))
				}
				time.Sleep(5 * time.Millisecond)
			}
		})
	}
}
