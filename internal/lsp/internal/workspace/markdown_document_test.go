package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/lsp/internal/lsputil"
	"github.com/simon-lentz/yammm/internal/lsp/internal/markdown"
	"github.com/simon-lentz/yammm/internal/lsp/internal/protocol"
	"github.com/simon-lentz/yammm/internal/lsp/internal/testutil"
	"github.com/simon-lentz/yammm/location"
)

const markdownWithAnError = "# Doc\n\n```yammm\nschema \"doc\"\n\ntype A {\n\tx Missing primary\n}\n```\n"

// The document's name leaves no room for a longer name beside it, so a block written as a file would fail.
func TestAnalyzeMarkdown_ABlockIsASyntheticSourceAndNoFile(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), strings.Repeat("d", 250)+".md")
	if err := os.WriteFile(path, []byte(markdownWithAnError), 0o600); err != nil {
		t.Fatal(err)
	}
	w := newTestWorkspace(t, quietLogger(), Config{})
	collector := &testutil.NotificationCollector{}
	w.SetNotifier(collector.Notify)
	uri := lsputil.PathToURI(path)
	w.OpenDocument(uri, 1, markdownWithAnError)

	snap := w.GetMarkdownDocumentSnapshot(uri)
	if snap == nil || len(snap.Blocks) != 1 || len(snap.Snapshots) != 1 || snap.Snapshots[0] == nil {
		t.Fatalf("the block was not analysed: %+v", snap)
	}
	if want, _ := markdown.VirtualSourceID(0); snap.Blocks[0].SourceID != want || snap.Snapshots[0].EntrySourceID != want {
		t.Errorf("the block is the source %q, analysed as %q, want %q", snap.Blocks[0].SourceID, snap.Snapshots[0].EntrySourceID, want)
	}
	diags := collector.DiagnosticsFor(uri)
	if len(diags) != 1 || diags[0].Range.Start.Line != 6 {
		t.Errorf("published %+v, want the block's one diagnostic on the document's line 6", diags)
	}
}

// The refusal is in the resolver's words, and nothing of the blocks shows.
func TestAnalyzeMarkdown_ARefusedDocumentShowsTheRefusal(t *testing.T) {
	t.Parallel()
	regular := filepath.Join(t.TempDir(), "regular")
	if err := os.WriteFile(regular, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(regular, "doc.md")
	_, _, want := location.ResolveSourcePath(path)
	if want == nil {
		t.Fatalf("the resolver must refuse %s", path)
	}
	w := newTestWorkspace(t, quietLogger(), Config{})
	collector := &testutil.NotificationCollector{}
	w.SetNotifier(collector.Notify)
	uri := lsputil.PathToURI(path)
	w.OpenDocument(uri, 1, markdownWithAnError)

	diags := collector.DiagnosticsFor(uri)
	if len(diags) != 1 || diags[0].Message != want.Error() {
		t.Errorf("published %+v, want the one refusal %q", diags, want.Error())
	}
	if snap := w.GetMarkdownDocumentSnapshot(uri); snap == nil || len(snap.Blocks) != 0 {
		t.Errorf("a refused document holds blocks: %+v", snap)
	}
	if version := lastPublishedVersion(collector, uri); version == nil || *version != 1 {
		t.Errorf("the refusal was published at version %v, want the document's 1", version)
	}

	w.CloseDocument(uri)
	if got := collector.DiagnosticsFor(uri); len(got) != 0 {
		t.Errorf("the closed document keeps the refusal %+v", got)
	}
}

func lastPublishedVersion(c *testutil.NotificationCollector, uri string) *protocol.Integer {
	var version *protocol.Integer
	for _, e := range c.Entries() {
		if p, ok := e.Params.(protocol.PublishDiagnosticsParams); ok && p.URI == uri {
			version = p.Version
		}
	}
	return version
}

func TestAnalyzeMarkdown_ADocumentRefusedAfterAPublishLosesItsEarlierDiagnostics(t *testing.T) {
	t.Parallel()
	sub := filepath.Join(t.TempDir(), "sub")
	if err := os.Mkdir(sub, 0o750); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(sub, "doc.md")
	if err := os.WriteFile(path, []byte(markdownWithAnError), 0o600); err != nil {
		t.Fatal(err)
	}
	w := newTestWorkspace(t, quietLogger(), Config{})
	collector := &testutil.NotificationCollector{}
	w.SetNotifier(collector.Notify)
	uri := lsputil.PathToURI(path)
	w.OpenDocument(uri, 1, markdownWithAnError)
	if got := collector.DiagnosticsFor(uri); len(got) != 1 {
		t.Fatalf("published %+v before the refusal, want the block's one diagnostic", got)
	}

	if err := os.RemoveAll(sub); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sub, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, want := location.ResolveSourcePath(path)
	if want == nil {
		t.Fatalf("the resolver must refuse %s", path)
	}
	w.markdownDocumentChanged(uri, 2, markdownWithAnError)
	w.AnalyzeMarkdownAndPublish(t.Context(), uri)

	if got := collector.DiagnosticsFor(uri); len(got) != 1 || got[0].Message != want.Error() {
		t.Errorf("published %+v after the refusal, want the refusal %q alone", got, want.Error())
	}
}
