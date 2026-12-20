package markdown_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/lsp/markdown"
)

func BenchmarkExtractCodeBlocks_ManyBlocks(b *testing.B) {
	var sb strings.Builder
	for i := range 50 {
		fmt.Fprintf(&sb, "# Block %d\n\n```yammm\nschema \"block_%d\"\n\ntype Type%d {\n\tid String primary\n}\n```\n\n", i, i, i)
	}
	content := sb.String()
	for b.Loop() {
		markdown.ExtractCodeBlocks(content)
	}
}
