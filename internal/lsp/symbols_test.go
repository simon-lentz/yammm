package lsp_test

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/lsp"
	"github.com/simon-lentz/yammm/internal/lsp/protocol"
)

func TestDocumentSymbol(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		e := startEditor(t, lsp.Config{})
		main, lib, cars := e.openProject(t)
		var syms []protocol.DocumentSymbol
		e.request(t, "textDocument/documentSymbol", document(main), &syms)
		require.Len(t, syms, 1)
		assert.Equal(t, "main", syms[0].Name)
		assert.Equal(t, protocol.Position{Line: 4, Character: 5}, syms[0].Children[1].SelectionRange.Start)

		e.request(t, "textDocument/documentSymbol", document(cars), &syms)
		require.Len(t, syms, 2)
		assert.Equal(t, protocol.Position{Line: 9, Character: 7}, syms[1].SelectionRange.Start)
		assert.Empty(t, e.outline(t, lib), "a document not open")

		e.change(t, cars, 2, protocol.ContentChange{Text: "```yammm\ntype A {\n```\n\n```yammm\ntype B {}\n```\n\n```yammm\ntype C {}\n```\n"})
		assert.Equal(t, []string{"A", "B", "C"}, e.outline(t, cars), "the first block does not parse")
	})
}
