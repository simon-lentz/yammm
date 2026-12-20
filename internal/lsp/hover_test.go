package lsp_test

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/lsp"
	"github.com/simon-lentz/yammm/internal/lsp/protocol"
)

func TestHover(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		e := startEditor(t, lsp.Config{})
		main, lib, cars := e.openProject(t)
		hover := func(p protocol.TextDocumentPositionParams) *protocol.Hover {
			var result *protocol.Hover
			e.request(t, "textDocument/hover", p, &result)
			return result
		}
		for _, tt := range []struct {
			at, start, end protocol.TextDocumentPositionParams
		}{
			{position(main, 4, 22), position(main, 4, 17), position(main, 4, 28)},
			{position(cars, 9, 23), position(cars, 9, 19), position(cars, 9, 26)},
		} {
			result := hover(tt.at)
			require.NotNil(t, result)
			assert.Contains(t, result.Contents.Value, "Vehicle")
			assert.Equal(t, &protocol.Range{Start: tt.start.Position, End: tt.end.Position}, result.Range)
		}
		assert.Nil(t, hover(position(main, 3, 0)), "an empty line")
		assert.Nil(t, hover(position(cars, 2, 8)), "prose")
		assert.Nil(t, hover(position(cars, 8, 1)), "an empty line of a block")
		assert.Nil(t, hover(position(lib, 2, 6)), "a document not open")
	})
}
