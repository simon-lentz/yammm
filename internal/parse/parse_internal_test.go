package parse

import (
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/source"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
)

// Telling whether an annotation begins a line must read only the blanks before it. On a line indented far, a read
// back to the line's start for each annotation would grow with the square of the source.
func TestParse_ReadsTheBlanksBeforeAnAnnotationOnce(t *testing.T) {
	t.Parallel()
	perByte := func(n int) float64 {
		var b strings.Builder
		b.WriteString("schema \"s\"\ntype T { id String primary" + strings.Repeat(" ", 20*n))
		for i := range n {
			b.WriteString(" p" + strconv.Itoa(i) + " String @index")
		}
		b.WriteString(" }\n")
		built := parsed(b.String(), yammmtest.Must(location.NewSourceID("s.yammm")))
		require.Empty(t, built.unparsed)
		require.Positive(t, built.counted)
		return float64(built.counted) / float64(b.Len())
	}
	assert.LessOrEqual(t, perByte(2000), 2*perByte(250))
}

// An offset inside a character reports the character's start, so a column never falls as the offset grows. One on
// a byte that is no character stays, since the lexer gives each such byte its own token.
func TestBuilder_PositionAt(t *testing.T) {
	t.Parallel()
	for src, want := range map[string][]string{
		"€x":               {"1:1 0", "1:1 0", "1:1 0", "1:2 3", "1:3 4"},
		"a\n\x82\xe2\x82c": {"1:1 0", "1:2 1", "2:1 2", "2:2 3", "2:3 4", "2:4 5", "2:5 6"},
		"\x82x":            {"1:1 0", "1:2 1", "1:3 2"},
	} {
		b := &builder{src: src, text: source.NewText([]byte(src))}
		var got []string
		for offset := range len(src) + 1 {
			p := b.positionAt(offset)
			got = append(got, strconv.Itoa(p.Line)+":"+strconv.Itoa(p.Column)+" "+strconv.Itoa(p.Offset))
		}
		assert.Equal(t, want, got, "%q", src)
	}
}
