package lsp_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/creachadair/jrpc2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/format"
	"github.com/simon-lentz/yammm/internal/lsp"
	"github.com/simon-lentz/yammm/internal/lsp/protocol"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

func TestFormatting(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		e := startEditor(t, lsp.Config{})
		const uri = "file:///a.yammm"
		e.open(t, uri, "yammm", "")
		version := protocol.Integer(1)
		// edit returns the answer for a document that holds text, and the one edit it holds.
		edit := func(text string) (answer string, edit protocol.TextEdit) {
			version++
			e.change(t, uri, version, protocol.ContentChange{Text: text})
			var raw json.RawMessage
			e.request(t, "textDocument/formatting", document(uri), &raw)
			var edits []protocol.TextEdit
			require.NoError(t, json.Unmarshal(raw, &edits))
			if len(edits) > 0 {
				require.Len(t, edits, 1)
				edit = edits[0]
			}
			return string(raw), edit
		}

		source, err := os.ReadFile(filepath.Join("testdata", "unformatted.yammm"))
		require.NoError(t, err)
		_, got := edit(string(source))
		yammmtest.Golden(t, "formatted.yammm", []byte(got.NewText))
		assert.Equal(t, protocol.Position{}, got.Range.Start)
		assert.EqualValues(t, strings.Count(string(source), "\n"), got.Range.End.Line)

		// The edit ends at the document's last UTF-16 unit.
		_, got = edit("schema   \"a\"\n\n// 日本😀")
		assert.Equal(t, "schema \"a\"\n\n// 日本😀\n", got.NewText)
		assert.Equal(t, protocol.Range{End: protocol.Position{Line: 2, Character: 7}}, got.Range)

		for _, text := range []string{
			got.NewText,
			// A schema does not parse between most keystrokes.
			"schema \"a\"\n\ntype   A {\n",
			"type   A {\n\tid String primary\n}\n",
		} {
			answer, _ := edit(text)
			assert.Equal(t, "[]", answer, text)
		}

		// The grammar takes what the analysis refuses in a comment or a literal.
		for _, text := range []string{
			"schema   \"a\"\n\n// a \x00 b\n",
			"schema   \"a\"\n\n/* a \xef\xbb\xbf b */\ntype T {\n\tid String primary\n}\n",
			"schema   \"a\"\n\ntype T {\n\tid Enum[\"\x00\", \"b\"] primary\n}\n",
			"schema   \"a\"\n\ntype T {\n\tid Enum[\"\\xff\", \"b\"] primary\n}\n",
		} {
			_, got := edit(text)
			assert.Equal(t, strings.Replace(text, "   ", " ", 1), got.NewText)
			assert.NotEmpty(t, e.messages(uri))
		}

		_, _, cars := e.openProject(t)
		for name, uri := range map[string]string{"Markdown": cars, "a document not open": "file:///other.yammm"} {
			var raw json.RawMessage
			e.request(t, "textDocument/formatting", document(uri), &raw)
			assert.Equal(t, "null", string(raw), name)
		}
	})
}

// A refusal is a defect of the formatter. A parse error is the normal state of a text as it is typed.
func TestFormatting_LogsARefusalAsAWarning(t *testing.T) {
	t.Parallel()
	server, _ := newServer(t, lsp.Config{})
	t.Cleanup(func() { _ = server.Close() })
	server.Workspace().OpenDocument("file:///a.yammm", 1, "schema \"a\"\n")
	for refusal, want := range map[error]string{
		format.ErrNotPreserved: "level=WARN msg=\"formatting refused",
		assert.AnError:         "level=DEBUG msg=\"formatting skipped",
	} {
		log := &logBuffer{}
		h := lsp.FormattingHandler(server.Workspace(), log.logger(), func([]byte) ([]byte, error) { return nil, refusal })
		reqs, err := jrpc2.ParseRequests([]byte(`{"jsonrpc":"2.0","id":1,"method":"m","params":{"textDocument":{"uri":"file:///a.yammm"}}}`))
		require.NoError(t, err)
		edits, err := h(t.Context(), reqs[0].ToRequest())
		require.NoError(t, err)
		assert.Equal(t, []protocol.TextEdit{}, edits)
		assert.Contains(t, log.String(), want)
		assert.Equal(t, errors.Is(refusal, format.ErrNotPreserved), strings.Contains(log.String(), "level=WARN"))
	}
}
