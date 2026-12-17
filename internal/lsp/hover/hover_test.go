package hover

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"

	"github.com/simon-lentz/yammm/internal/lsp/symbols"
)

func TestBuildHoverForSymbol_NilData(t *testing.T) {
	t.Parallel()

	sym := &symbols.Symbol{
		Name: "Unknown",
		Kind: symbols.SymbolType,
		Data: nil,
	}

	h, err := BuildHoverForSymbolWithRange(sym, nil, nil)
	require.NoError(t, err)
	assert.Nil(t, h, "hover should be nil when symbol has no data")
}

func TestBuildHoverForSymbol_UnknownKind(t *testing.T) {
	t.Parallel()

	sym := &symbols.Symbol{
		Name: "Unknown",
		Kind: symbols.SymbolKind(99),
	}

	h, err := BuildHoverForSymbolWithRange(sym, nil, nil)
	require.NoError(t, err)
	assert.Nil(t, h, "hover should be nil for unknown symbol kind")
}

func TestBuildHoverForSymbolWithRange_AcceptsOverrideParameter(t *testing.T) {
	t.Parallel()

	sourceID := yammmtest.Must(location.NewSourceID("test://main.yammm"))
	targetSourceID := yammmtest.Must(location.NewSourceID("test://imported.yammm"))

	targetSymSpan := location.Span{Source: targetSourceID, Start: location.Position{Line: 10, Column: 1}, End: location.Position{Line: 10, Column: 20}}
	sym := &symbols.Symbol{
		Name:      "TargetType",
		Kind:      symbols.SymbolType,
		SourceID:  targetSourceID,
		Selection: targetSymSpan,
		Data:      schema.Type{},
	}

	refSpan := location.Span{Source: sourceID, Start: location.Position{Line: 5, Column: 10}, End: location.Position{Line: 5, Column: 20}}

	hoverWithoutOverride, err := BuildHoverForSymbolWithRange(sym, nil, nil)
	require.NoError(t, err)

	hoverWithOverride, err := BuildHoverForSymbolWithRange(sym, nil, &refSpan)
	require.NoError(t, err)

	_ = hoverWithoutOverride
	_ = hoverWithOverride
}
