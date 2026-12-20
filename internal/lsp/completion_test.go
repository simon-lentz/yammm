package lsp_test

import (
	"slices"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/lsp"
	"github.com/simon-lentz/yammm/internal/lsp/protocol"
)

func TestCompletion(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		e := startEditor(t, lsp.Config{})
		main, lib, cars := e.openProject(t)
		complete := func(p protocol.TextDocumentPositionParams) []string {
			var items []protocol.CompletionItem
			e.request(t, "textDocument/completion", p, &items)
			var labels []string
			for _, item := range items {
				labels = append(labels, item.Label)
			}
			slices.Sort(labels)
			return labels
		}
		assert.Equal(t, []string{"lib.Vehicle"}, complete(position(main, 4, 17)))
		assert.Equal(t, []string{"Vehicle"}, complete(position(cars, 9, 19)))
		assert.Nil(t, complete(position(cars, 2, 0)), "prose")
		assert.Nil(t, complete(position(lib, 2, 0)), "a document not open")
	})
}
