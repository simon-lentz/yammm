package lsp_test

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/lsp"
	"github.com/simon-lentz/yammm/internal/lsp/protocol"
)

func TestDefinition(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		e := startEditor(t, lsp.Config{})
		main, lib, cars := e.openProject(t)
		definition := func(p protocol.TextDocumentPositionParams) *protocol.Location {
			var result *protocol.Location
			e.request(t, "textDocument/definition", p, &result)
			return result
		}
		vehicle := func(uri string, line, char uint32) *protocol.Location {
			return &protocol.Location{URI: uri, Range: protocol.Range{
				Start: protocol.Position{Line: line, Character: char},
				End:   protocol.Position{Line: line, Character: char + 7},
			}}
		}
		assert.Equal(t, vehicle(lib, 2, 5), definition(position(main, 4, 22)))
		assert.Equal(t, vehicle(cars, 5, 16), definition(position(cars, 9, 23)))
		assert.Nil(t, definition(position(main, 3, 0)), "an empty line")
		assert.Nil(t, definition(position(cars, 2, 8)), "prose")
		assert.Nil(t, definition(position(lib, 2, 6)), "a document not open")
	})
}
