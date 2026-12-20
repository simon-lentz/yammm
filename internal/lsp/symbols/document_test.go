package symbols_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/lsp/lsputil"
	"github.com/simon-lentz/yammm/internal/lsp/protocol"
	"github.com/simon-lentz/yammm/internal/lsp/symbols"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

func outlineSource(t *testing.T) string {
	t.Helper()
	src, err := os.ReadFile(filepath.Join("testdata", "outline.yammm"))
	require.NoError(t, err)
	return string(src)
}

func TestBuildDocumentSymbols(t *testing.T) {
	t.Parallel()
	_, undeclared, found := strings.Cut(outlineSource(t), "schema \"Fleet\"\n")
	require.True(t, found)
	for name, src := range map[string]string{
		"outline":                outlineSource(t),
		"outline_without_schema": undeclared,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			texts := lsputil.NewTexts()
			require.NoError(t, texts.Register(sourceID, []byte(src)))
			var b strings.Builder
			writeSymbols(&b, "", symbols.BuildDocumentSymbols(index(src), texts))
			yammmtest.Golden(t, name, []byte(b.String()))
		})
	}
}

// writeSymbols writes one line for each symbol: its name, protocol kind, range, selection and detail.
func writeSymbols(b *strings.Builder, indent string, outline []protocol.DocumentSymbol) {
	written := func(r protocol.Range) string {
		return fmt.Sprintf("%d:%d-%d:%d", r.Start.Line, r.Start.Character, r.End.Line, r.End.Character)
	}
	for _, s := range outline {
		fmt.Fprintf(b, "%s%s kind=%d range=%s selection=%s detail=%s\n", indent, s.Name, s.Kind, written(s.Range), written(s.SelectionRange), *s.Detail)
		writeSymbols(b, indent+"  ", s.Children)
	}
}

func TestBuildDocumentSymbols_OfASourceWithNoSymbol(t *testing.T) {
	t.Parallel()
	texts := lsputil.NewTexts()
	assert.Nil(t, symbols.BuildDocumentSymbols(nil, texts), "no index")
	assert.Nil(t, symbols.BuildDocumentSymbols(symbols.NewIndex(nil, sourceID, schema.Schema{}), texts), "an empty source")
}
