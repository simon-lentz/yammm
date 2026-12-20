package lsp_test

import (
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/lsp"
	"github.com/simon-lentz/yammm/internal/lsp/lsputil"
	"github.com/simon-lentz/yammm/internal/lsp/protocol"
)

// The language ID decides how a document is read, whatever its file's extension.
func TestDidOpen_TheLanguageOfADocument(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		e := startEditor(t, lsp.Config{})
		for _, tt := range []struct {
			uri, language, text string
			outline             []string
		}{
			{"file:///a.md", "yammm", "schema \"a\"\n", []string{"a"}},
			{"file:///b.yammm", "markdown", "```yammm\nschema \"b\"\n```\n", []string{"b"}},
			{"file:///c.yammm", "plaintext", "schema \"c\"\n", nil},
			{"file:///d.md", "plaintext", "```yammm\nschema \"d\"\n```\n", nil},
		} {
			e.open(t, tt.uri, tt.language, tt.text)
			assert.Equal(t, tt.outline, e.outline(t, tt.uri), tt.language)
		}
	})
}

func TestDidChangeAndDidClose(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		const uri = "file:///a.yammm"
		e := startEditor(t, lsp.Config{})
		e.open(t, uri, "yammm", "schema \"a\"\n")
		e.change(t, uri, 2, protocol.ContentChange{Text: "schema \"b\"\ntype B {}\n"})
		assert.Equal(t, []string{"b"}, e.outline(t, uri))
		assert.Len(t, e.messages(uri), 1)

		e.change(t, uri, 3, protocol.ContentChange{Text: "c", Range: &protocol.Range{}})
		assert.Equal(t, []string{"b"}, e.outline(t, uri), "a change of a range")
		assert.Contains(t, e.log.String(), "non-full-sync change ignored")

		e.notify(t, "textDocument/didClose", document(uri))
		assert.Empty(t, e.messages(uri))
		assert.Empty(t, e.outline(t, uri))
	})
}

func TestDidChangeWatchedFiles(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		main, lib := filepath.Join(dir, "main.yammm"), filepath.Join(dir, "lib.yammm")
		e := startEditor(t, lsp.Config{ModuleRoot: dir})
		require.NoError(t, os.WriteFile(lib, []byte("schema \"lib\"\n"), 0o600))
		e.open(t, lsputil.PathToURI(main), "yammm", "schema \"main\"\nimport \"./lib\" as lib\n")
		require.Empty(t, e.messages(lsputil.PathToURI(main)))

		require.NoError(t, os.WriteFile(lib, []byte("schema\n"), 0o600))
		other := filepath.Join(dir, "other.yammm")
		require.NoError(t, os.WriteFile(other, nil, 0o600))
		e.notify(t, "workspace/didChangeWatchedFiles", protocol.DidChangeWatchedFilesParams{Changes: []protocol.FileEvent{
			{URI: lsputil.PathToURI(other), Type: protocol.FileChangeTypeCreated},
			{URI: lsputil.PathToURI(lib), Type: protocol.FileChangeTypeCreated},
		}})
		settle()
		assert.NotEmpty(t, e.messages(lsputil.PathToURI(main)))
	})
}
