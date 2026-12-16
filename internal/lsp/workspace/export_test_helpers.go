// The lsp package's tests call these helpers, so the file has no _test.go suffix. A helper only this
// package's tests need belongs in a _test.go file.
package workspace

import (
	"github.com/simon-lentz/yammm/internal/lsp/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/markdown"
)

func (w *Workspace) MarkdownDocumentOpenedForTest(uri string, version int, text string) {
	w.markdownDocumentOpened(uri, version, text)
}

// MarkdownCurrentTextForTest returns the text of an open markdown document, or false when it is not open.
func (w *Workspace) MarkdownCurrentTextForTest(uri string) (string, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	md := w.markdownDocs[uri]
	if md == nil {
		return "", false
	}
	return md.Text, true
}

// SetMarkdownBlocksForTest sets the blocks and snapshots of an open markdown document, such as nil snapshots,
// which no analysis produces. It does nothing when the document is not open.
func (w *Workspace) SetMarkdownBlocksForTest(uri string, blocks []markdown.CodeBlock, snapshots []*analysis.Snapshot) {
	w.mu.Lock()
	defer w.mu.Unlock()
	md := w.markdownDocs[uri]
	if md == nil {
		return
	}
	md.Blocks, md.Snapshots = blocks, snapshots
	md.AnalyzedVersion, md.analyzed = md.Version, true
}
