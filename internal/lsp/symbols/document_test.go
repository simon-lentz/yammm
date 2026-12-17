package symbols

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/lsp/protocol"

	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"

	"github.com/simon-lentz/yammm/internal/lsp/lsputil"
)

// testSources returns an empty registry, so positions fall back to rune columns.
func testSources() *lsputil.Texts {
	return lsputil.NewTexts()
}

func TestBuildDocumentSymbols_Empty(t *testing.T) {
	t.Parallel()

	sources := testSources()

	result := BuildDocumentSymbols(nil, sources)
	assert.Nil(t, result, "expected nil for nil index")

	idx := &SymbolIndex{Symbols: []Symbol{}}
	result = BuildDocumentSymbols(idx, sources)
	assert.Nil(t, result, "expected nil for empty index")
}

// Each scenario indexes a source as parsed, so the tree is the one the outline shows.
func TestBuildDocumentSymbols_Golden(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		src  string
	}{
		{"schema only", "schema \"MySchema\"\n"},
		{"type with members", "schema \"s\"\n\ntype Person {\n\tname String\n}\n"},
		{"schema with imports and types", "schema \"Main\"\nimport \"./parts\" as parts\n\ntype Car {\n\tid String primary\n}\n"},
		{"multiple types", "schema \"s\"\n\ntype Person {\n\tname String\n}\n\ntype Company {\n\ttitle String\n}\n"},
		{"relations", "schema \"s\"\n\ntype Person {\n\t--> EMPLOYER Company\n\t--> MANAGES (one:many) Company\n\t*-> DOCUMENTS (many) Document\n}\n"},
		{"edge properties", "schema \"s\"\n\ntype Company {\n\t--> OWNS (many) Company {\n\t\tsince Date required\n\t}\n}\n"},
		{"invariants", "schema \"s\"\n\ntype Person {\n\tage Integer\n\t! \"age must be positive\" age > 0\n}\n"},
		{"datatype", "schema \"s\"\n\ntype ShortName = String[1, 50]\ntype Codes = List<ShortName>\n"},
		{"no schema declaration", "import \"./parts\" as parts\n\ntype Car {\n\tid String primary\n}\n"},
		{"schema name equals type name", "schema \"Person\"\n\ntype Person {\n\tname String required\n}\n"},
		{"doc comment", "// header\n/* The model. */\nschema \"s\"\n\ntype A {\n\tid String primary\n}\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			id := yammmtest.Must(location.NewSourceID("test://outline.yammm"))
			sources := lsputil.NewTexts()
			require.NoError(t, sources.Register(id, []byte(tt.src)))
			result := BuildDocumentSymbols(NewIndex([]byte(tt.src), id, schema.Schema{}), sources)
			yammmtest.GoldenJSON(t, "document_symbols_"+strings.ReplaceAll(tt.name, " ", "_"), result)
		})
	}
}

func TestSymbolKindToLSP(t *testing.T) {
	t.Parallel()

	tests := []struct {
		kind     SymbolKind
		expected protocol.SymbolKind
	}{
		{SymbolSchema, protocol.SymbolKindModule},
		{SymbolImport, protocol.SymbolKindPackage},
		{SymbolType, protocol.SymbolKindClass},
		{SymbolDataType, protocol.SymbolKindTypeParameter},
		{SymbolProperty, protocol.SymbolKindField},
		{SymbolAssociation, protocol.SymbolKindProperty},
		{SymbolComposition, protocol.SymbolKindProperty},
		{SymbolInvariant, protocol.SymbolKindEvent},
		{SymbolKind(99), protocol.SymbolKindVariable},
	}

	for _, tt := range tests {
		t.Run(tt.kind.String(), func(t *testing.T) {
			t.Parallel()
			result := SymbolKindToLSP(tt.kind)
			assert.Equal(t, tt.expected, result, "SymbolKindToLSP(%v)", tt.kind)
		})
	}
}

func TestSymbolToDocumentSymbol(t *testing.T) {
	t.Parallel()

	sources := testSources()

	sourceID := yammmtest.Must(location.NewSourceID("test://sym.yammm"))
	fullSpan := location.Span{Source: sourceID, Start: location.Position{Line: 1, Column: 1}, End: location.Position{Line: 5, Column: 1}}
	nameSpan := location.Span{Source: sourceID, Start: location.Position{Line: 1, Column: 6}, End: location.Position{Line: 1, Column: 12}}

	sym := &Symbol{
		Name:      "Person",
		Kind:      SymbolType,
		SourceID:  sourceID,
		Range:     fullSpan,
		Selection: nameSpan,
		Detail:    "type Person",
	}

	result := SymbolToDocumentSymbol(sym, sources)

	assert.Equal(t, "Person", result.Name)

	assert.Equal(t, protocol.SymbolKindClass, result.Kind)

	require.NotNil(t, result.Detail)
	assert.Equal(t, "type Person", *result.Detail)

	assert.Equal(t, uint32(0), result.Range.Start.Line, "Range.Start.Line")
	assert.Equal(t, uint32(0), result.Range.Start.Character, "Range.Start.Character")

	assert.Equal(t, uint32(0), result.SelectionRange.Start.Line, "SelectionRange.Start.Line")
	assert.Equal(t, uint32(5), result.SelectionRange.Start.Character, "SelectionRange.Start.Character")
}

func TestSymbolToDocumentSymbol_NoDetail(t *testing.T) {
	t.Parallel()

	sources := testSources()

	sourceID := yammmtest.Must(location.NewSourceID("test://sym.yammm"))
	span := location.Span{Source: sourceID, Start: location.Position{Line: 1, Column: 1}, End: location.Position{Line: 1, Column: 10}}

	sym := &Symbol{
		Name:      "Test",
		Kind:      SymbolType,
		SourceID:  sourceID,
		Range:     span,
		Selection: span,
		Detail:    "",
	}

	result := SymbolToDocumentSymbol(sym, sources)

	require.NotNil(t, result.Detail)
	assert.Equal(t, "Type", *result.Detail)
}
