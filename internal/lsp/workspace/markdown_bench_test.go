package workspace_test

import (
	"log/slog"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/lsp/workspace"
)

func BenchmarkAnalyzeMarkdownAndPublish_ManyBlocks(b *testing.B) {
	w := workspace.NewWorkspace(slog.New(slog.DiscardHandler), workspace.Config{})
	b.Cleanup(w.Shutdown)
	const uri = "file:///docs/doc.md"
	w.OpenMarkdownDocument(uri, 1, strings.Repeat("# A block\n\n```yammm\nschema \"a\"\n\ntype A {\n\tid String primary\n}\n```\n\n", 50))
	for b.Loop() {
		w.AnalyzeMarkdownAndPublish(b.Context(), uri)
	}
}
