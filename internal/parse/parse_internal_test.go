package parse

import (
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
)

// Counting runes from the line's start at every position costs the square of the line's length, so the count of a
// source eight times as large may grow at most twice as fast as the source.
func TestParse_PositionsCostALinesLengthOnce(t *testing.T) {
	t.Parallel()
	members := func(m string) string { return "schema \"s\"\ntype T { id String primary" + m + " }\n" }
	each := func(n int, unit func(i string) string) string {
		var b strings.Builder
		for i := range n {
			b.WriteString(unit(strconv.Itoa(i)))
		}
		return b.String()
	}
	for name, tc := range map[string]struct {
		n      int
		source func(n int) string
	}{
		"refused runs in a comment": {1000, func(n int) string {
			return members("\n// " + strings.Repeat("\x00a", n) + "\n")
		}},
		"byte order marks in a comment": {1000, func(n int) string {
			return members("\n// " + strings.Repeat("\uFEFFa", n) + "\n")
		}},
		"refused runs in a string": {1000, func(n int) string {
			return members(" e Enum[\"a" + strings.Repeat("\x00b", n) + "\", \"c\"]")
		}},
		"properties on one line": {1000, func(n int) string {
			return members(each(n, func(i string) string { return " p" + i + " Integer[5, 1]" }))
		}},
		"enum values on one line": {1000, func(n int) string {
			return members(" e Enum[" + each(n, func(i string) string { return `"v` + i + `", ` }) + "]")
		}},
		// Telling whether an annotation begins a line must read only the blanks before it, so the line is indented far.
		"annotations on one line": {250, func(n int) string {
			return members(strings.Repeat(" ", 20*n) + each(n, func(i string) string { return " p" + i + " String @index" }))
		}},
		// A nested List's start is asked for after the enclosing List's end. The deeper source is inside MaxNesting.
		"a List nested on one line": {120, func(n int) string {
			return members(" v " + strings.Repeat("List<", n) + "String" + strings.Repeat(">", n))
		}},
		"parentheses nested on one line": {120, func(n int) string {
			return members(" ! \"m\" " + strings.Repeat("(", n) + "id" + strings.Repeat(")", n) + " != nil")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			perByte := func(n int) float64 {
				src := tc.source(n)
				b := parsed(src, yammmtest.Must(location.NewSourceID("s.yammm")))
				require.Empty(t, b.unparsed)
				require.Positive(t, b.counted)
				return float64(b.counted) / float64(len(src))
			}
			assert.LessOrEqual(t, perByte(8*tc.n), 2*perByte(tc.n))
		})
	}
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
		b := &builder{src: src, lineStarts: lineStarts(src)}
		var got []string
		for offset := range len(src) + 1 {
			p := b.positionAt(offset)
			got = append(got, strconv.Itoa(p.Line)+":"+strconv.Itoa(p.Column)+" "+strconv.Itoa(p.Offset))
		}
		assert.Equal(t, want, got, "%q", src)
	}
}
