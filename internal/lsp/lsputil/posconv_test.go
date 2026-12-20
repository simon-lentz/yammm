package lsputil_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/lsp/lsputil"
	"github.com/simon-lentz/yammm/internal/lsp/protocol"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
)

var sourceID = yammmtest.Must(location.NewSourceID("test://source.yammm"))

func TestToUInteger(t *testing.T) {
	t.Parallel()
	for input, want := range map[int]protocol.UInteger{0: 0, 1: 1, 65536: 65536, -1: 0, -1000: 0} {
		assert.Equal(t, want, lsputil.ToUInteger(input), input)
	}
}

// é is 2 bytes and 1 UTF-16 unit, 日 and 本 are 3 bytes and 1 unit, and 😀 is 4 bytes and 2 units.
func TestByteOffsetFromLSP(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, content      string
		line, char, offset int
	}{
		{"the start", "hello\nworld\n", 0, 0, 0},
		{"inside line 0", "hello\nworld\n", 0, 2, 2},
		{"the end of line 0", "hello\nworld\n", 0, 5, 5},
		{"past the end of line 0", "hello\nworld\n", 0, 9, 5},
		{"a negative character", "hello\nworld\n", 1, -1, 6},
		{"inside line 1", "hello\nworld\n", 1, 2, 8},
		{"past the end of a last line with no LF", "hello\nworld", 1, 9, 11},
		{"the empty last line", "hello\n", 1, 0, 6},
		{"before é", "hélo\n", 0, 1, 1},
		{"after é", "hélo\n", 0, 2, 3},
		{"before 😀", "a😀b\n", 0, 1, 1},
		{"inside 😀", "a😀b\n", 0, 2, 1},
		{"after 😀", "a😀b\n", 0, 3, 5},
		{"after the rune after 😀", "a😀b\n", 0, 4, 6},
		{"between wide runes", "type 日本 {\n  name\n", 0, 6, 8},
		{"after wide runes", "type 日本 {\n  name\n", 0, 7, 11},
		{"the line after wide runes", "type 日本 {\n  name\n", 1, 2, 16},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			texts := lsputil.NewTexts()
			require.NoError(t, texts.Register(sourceID, []byte(tt.content)))
			offset, ok := lsputil.ByteOffsetFromLSP(texts, sourceID, tt.line, tt.char)
			require.True(t, ok)
			assert.Equal(t, tt.offset, offset)
		})
	}
}

func TestPositionFromLSP_AnUnknownSourceOrLineHasNoPosition(t *testing.T) {
	t.Parallel()
	texts := lsputil.NewTexts()
	_, ok := lsputil.PositionFromLSP(texts, sourceID, 0, 0)
	assert.False(t, ok, "an unknown source")

	require.NoError(t, texts.Register(sourceID, []byte("a\nb")))
	_, ok = lsputil.PositionFromLSP(texts, sourceID, 2, 0)
	assert.False(t, ok, "a line past the end")

	got, ok := lsputil.PositionFromLSP(texts, sourceID, 1, 1)
	assert.True(t, ok)
	assert.Equal(t, location.Position{Line: 2, Column: 2, Offset: 3}, got)
}

func TestUTF16Offsets_CountInvalidUTF8ByMaximalSubpart(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, content string
		units         int
	}{
		{"a truncated two-byte sequence", "a\xC3b", 3},
		{"a truncated three-byte sequence", "a\xE2\x82b", 3},
		{"a truncated four-byte sequence", "a\xF0\x9F\x98b", 3},
		{"a truncated four-byte sequence whose third byte is low", "a\xF0\x90\x80b", 3},
		{"a truncated four-byte sequence of a later plane", "a\xF1\x80\x80b", 3},
		{"a byte no sequence starts with", "a\xFFb", 3},
		{"two lone continuation bytes", "a\x80\x80b", 4},
		{"an encoded surrogate", "a\xED\xA0\x80b", 5},
		{"a truncated sequence below the surrogates", "a\xED\x9Fb", 3},
		{"an overlong three-byte lead", "a\xE0\x80b", 4},
		{"an overlong four-byte lead", "a\xF0\x80b", 4},
		{"a lead past U+10FFFF", "a\xF4\x90b", 4},
		{"a truncated sequence up to U+10FFFF", "a\xF4\x8Fb", 3},
		{"a sequence cut by the end", "a\xF0\x9F", 2},
	} {
		content := []byte(tt.content)
		assert.Equal(t, tt.units, lsputil.ByteToUTF16Offset(content, 0, len(content)), tt.name)
		assert.Equal(t, len(content), lsputil.UTF16CharToByteOffset(content, 0, tt.units), tt.name)
	}
}

func TestByteToUTF16Offset_CountsWholeRunesOfOneLine(t *testing.T) {
	t.Parallel()
	content := []byte("a\nb😀c\nd")
	for target, want := range map[int]int{
		0: 0, // before the line
		2: 0,
		3: 1,
		5: 1, // inside 😀
		7: 3,
		8: 4,
		9: 4, // past the line feed
	} {
		assert.Equal(t, want, lsputil.ByteToUTF16Offset(content, 2, target), "byte %d", target)
	}
}

func TestSpanToProtocolRange(t *testing.T) {
	t.Parallel()
	texts := lsputil.NewTexts()
	require.NoError(t, texts.Register(sourceID, []byte("type 日本 {\n  a😀b\n}\n")))
	at := func(offset int) location.Position { return texts.PositionAt(sourceID, offset) }
	for _, tt := range []struct {
		name string
		span location.Span
		want protocol.Range
	}{
		{"in one line", location.Span{Source: sourceID, Start: at(5), End: at(11)}, lineRange(0, 5, 0, 7)},
		{"over two lines", location.Span{Source: sourceID, Start: at(5), End: at(21)}, lineRange(0, 5, 1, 5)},
		{"a point", location.Span{Source: sourceID, Start: at(21), End: at(21)}, lineRange(1, 5, 1, 5)},
		{"an unknown end", location.Span{Source: sourceID, Start: at(5)}, lineRange(0, 5, 0, 5)},
		{"no span", location.Span{}, lineRange(0, 0, 0, 0)},
		{"lines of a later text", location.Span{Source: sourceID, Start: location.Position{Line: 8, Column: 3, Offset: 70}, End: location.Position{Line: 9, Column: 1, Offset: 80}}, lineRange(7, 2, 8, 0)},
	} {
		assert.Equal(t, tt.want, lsputil.SpanToProtocolRange(texts, tt.span), tt.name)
	}
}

func lineRange(startLine, startChar, endLine, endChar uint32) protocol.Range {
	return protocol.Range{
		Start: protocol.Position{Line: startLine, Character: startChar},
		End:   protocol.Position{Line: endLine, Character: endChar},
	}
}

func TestLineBounds(t *testing.T) {
	t.Parallel()
	const text = "ab\n\ncd"
	for line, want := range []string{"ab", "", "cd"} {
		start, end, ok := lsputil.LineBounds(text, line)
		require.True(t, ok, "line %d", line)
		assert.Equal(t, want, text[start:end], "line %d", line)
	}
	_, _, ok := lsputil.LineBounds(text, 3)
	assert.False(t, ok)
}
