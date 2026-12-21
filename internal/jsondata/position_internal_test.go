package jsondata

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
)

// A minified document is one line, so counting each position from the line start would cost the line's length
// per issue. The lower bound fails a parse that reads positions from another table.
func TestParse_PositionsOnOneLineCostTheDocumentLinearly(t *testing.T) {
	t.Parallel()
	// A position decodes at most markStride bytes past its checkpoint, so this document costs about 19
	// bytes a byte.
	const perByte = 64
	for _, repeats := range []int{2_000, 16_000} {
		var b strings.Builder
		b.WriteString(`{"Person": [{"a": 0`)
		for range repeats {
			b.WriteString(`, "a": 0`)
		}
		b.WriteString(`}]}`)
		doc := []byte(b.String())
		table := newPositionTable(doc)
		_, result := parseWith(t.Context(), yammmtest.Must(location.NewSourceID("test://minified.json")), doc, table)
		require.Equal(t, repeats, result.Len())
		assert.GreaterOrEqual(t, table.counted, len(doc), "%d repeats", repeats)
		assert.LessOrEqual(t, table.counted, perByte*len(doc), "%d repeats", repeats)
	}
}
