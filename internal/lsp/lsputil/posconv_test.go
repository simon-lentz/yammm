package lsputil

import (
	"testing"

	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestToUInteger_Positive(t *testing.T) {
	t.Parallel()

	tests := []struct {
		input int
		want  uint32
	}{
		{0, 0},
		{1, 1},
		{100, 100},
		{65535, 65535},
	}

	for _, tt := range tests {
		got := ToUInteger(tt.input)
		assert.Equal(t, tt.want, got, "ToUInteger(%d)", tt.input)
	}
}

func TestToUInteger_Negative(t *testing.T) {
	t.Parallel()

	tests := []int{-1, -10, -1000}

	for _, input := range tests {
		got := ToUInteger(input)
		assert.Equal(t, uint32(0), got, "ToUInteger(%d) want 0 for negative", input)
	}
}

func TestByteOffsetFromLSP_UTF16_ASCII(t *testing.T) {
	t.Parallel()

	sources := NewTexts()
	sourceID := yammmtest.Must(location.NewSourceID("test://ascii.yammm"))
	// Line 1 is bytes 0 to 5, and line 2 is bytes 6 to 11.
	content := []byte("hello\nworld\n")
	require.NoError(t, sources.Register(sourceID, content), "Register()")

	tests := []struct {
		name     string
		line     int
		char     int
		wantByte int
	}{
		{"start of file", 0, 0, 0},
		{"middle of line 1", 0, 2, 2},
		{"end of line 1 content", 0, 5, 5},
		{"start of line 2", 1, 0, 6},
		{"middle of line 2", 1, 2, 8},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := ByteOffsetFromLSP(sources, sourceID, tt.line, tt.char)
			require.True(t, ok, "ByteOffsetFromLSP returned ok=false")
			assert.Equal(t, tt.wantByte, got,
				"ByteOffsetFromLSP(line=%d, char=%d)", tt.line, tt.char)
		})
	}
}

func TestByteOffsetFromLSP_UTF16_BMP(t *testing.T) {
	t.Parallel()

	sources := NewTexts()
	sourceID := yammmtest.Must(location.NewSourceID("test://bmp.yammm"))
	// é is 2 bytes and 1 UTF-16 unit.
	content := []byte("héllo\n")
	require.NoError(t, sources.Register(sourceID, content), "Register()")

	tests := []struct {
		name     string
		char     int
		wantByte int
	}{
		{"before h", 0, 0},
		{"after h (before é)", 1, 1},
		{"after é (before first l)", 2, 3},
		{"after first l", 3, 4},
		{"after second l", 4, 5},
		{"after o", 5, 6},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := ByteOffsetFromLSP(sources, sourceID, 0, tt.char)
			require.True(t, ok, "ByteOffsetFromLSP returned ok=false")
			assert.Equal(t, tt.wantByte, got,
				"ByteOffsetFromLSP(char=%d)", tt.char)
		})
	}
}

func TestByteOffsetFromLSP_UTF16_Surrogate(t *testing.T) {
	t.Parallel()

	sources := NewTexts()
	sourceID := yammmtest.Must(location.NewSourceID("test://emoji.yammm"))
	// 😀 is 4 bytes and 2 UTF-16 units.
	content := []byte("a😀b\n")
	require.NoError(t, sources.Register(sourceID, content), "Register()")

	tests := []struct {
		name     string
		char     int
		wantByte int
	}{
		{"before a", 0, 0},
		{"after a (at emoji)", 1, 1},
		{"mid-surrogate (second half of emoji)", 2, 1},
		{"after emoji (at b)", 3, 5},
		{"after b", 4, 6},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := ByteOffsetFromLSP(sources, sourceID, 0, tt.char)
			require.True(t, ok, "ByteOffsetFromLSP returned ok=false")
			assert.Equal(t, tt.wantByte, got,
				"ByteOffsetFromLSP(char=%d)", tt.char)
		})
	}
}

func TestByteOffsetFromLSP_UTF16_CJK(t *testing.T) {
	t.Parallel()

	sources := NewTexts()
	sourceID := yammmtest.Must(location.NewSourceID("test://cjk.yammm"))
	// Each character is 3 bytes and 1 UTF-16 unit.
	content := []byte("日本語\n")
	require.NoError(t, sources.Register(sourceID, content), "Register()")

	tests := []struct {
		name     string
		char     int
		wantByte int
	}{
		{"at 日", 0, 0},
		{"at 本", 1, 3},
		{"at 語", 2, 6},
		{"after 語", 3, 9},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := ByteOffsetFromLSP(sources, sourceID, 0, tt.char)
			require.True(t, ok, "ByteOffsetFromLSP returned ok=false")
			assert.Equal(t, tt.wantByte, got,
				"ByteOffsetFromLSP(char=%d)", tt.char)
		})
	}
}

func TestByteOffsetFromLSP_MultiLine(t *testing.T) {
	t.Parallel()

	sources := NewTexts()
	sourceID := yammmtest.Must(location.NewSourceID("test://multiline.yammm"))
	// 日 and 本 are 3 bytes and 1 UTF-16 unit each, so line 2 starts at byte 14.
	content := []byte("type 日本 {\n  name\n")
	require.NoError(t, sources.Register(sourceID, content), "Register()")

	tests := []struct {
		name     string
		line     int
		char     int
		wantByte int
	}{
		{"line 1, start", 0, 0, 0},
		{"line 1, at 日", 0, 5, 5},
		{"line 1, at 本", 0, 6, 8},
		{"line 1, after 本", 0, 7, 11},
		{"line 2, start", 1, 0, 14},
		{"line 2, at 'n'", 1, 2, 16},
		{"line 2, at 'a'", 1, 3, 17},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := ByteOffsetFromLSP(sources, sourceID, tt.line, tt.char)
			require.True(t, ok, "ByteOffsetFromLSP returned ok=false")
			assert.Equal(t, tt.wantByte, got,
				"ByteOffsetFromLSP(line=%d, char=%d)", tt.line, tt.char)
		})
	}
}

func TestByteOffsetFromLSP_InvalidLine(t *testing.T) {
	t.Parallel()

	sources := NewTexts()
	sourceID := yammmtest.Must(location.NewSourceID("test://invalid.yammm"))
	content := []byte("hello\n")
	require.NoError(t, sources.Register(sourceID, content), "Register()")

	_, ok := ByteOffsetFromLSP(sources, sourceID, 10, 0)
	assert.False(t, ok, "ByteOffsetFromLSP(line=10) should return ok=false for invalid line")
}

func TestByteOffsetFromLSP_UnknownSource(t *testing.T) {
	t.Parallel()

	sources := NewTexts()
	sourceID := yammmtest.Must(location.NewSourceID("test://unknown.yammm"))

	_, ok := ByteOffsetFromLSP(sources, sourceID, 0, 5)
	assert.False(t, ok, "ByteOffsetFromLSP(unknown source) should return ok=false")
}

func TestUtf16CharToByteOffset_Negative(t *testing.T) {
	t.Parallel()

	content := []byte("hello")
	got := UTF16CharToByteOffset(content, 0, -1)
	assert.Equal(t, 0, got, "UTF16CharToByteOffset(charOffset=-1)")

	got = UTF16CharToByteOffset(content, 0, 0)
	assert.Equal(t, 0, got, "UTF16CharToByteOffset(charOffset=0)")
}

func TestUtf16CharToByteOffset_StopsAtNewline(t *testing.T) {
	t.Parallel()

	content := []byte("ab\ncd")
	got := UTF16CharToByteOffset(content, 0, 10)
	assert.Equal(t, 2, got, "UTF16CharToByteOffset(past newline)")
}

func TestUtf16CharToByteOffset_InvalidUTF8(t *testing.T) {
	t.Parallel()

	content := []byte{0x80, 0x81, 'a', 'b'}
	got := UTF16CharToByteOffset(content, 0, 2)
	// Each invalid byte counts as one unit.
	assert.Equal(t, 2, got, "UTF16CharToByteOffset(invalid UTF-8)")
}

func TestSpanToLSPRange_ZeroSpan(t *testing.T) {
	t.Parallel()

	sources := NewTexts()
	var span location.Span

	_, _, ok := SpanToLSPRange(sources, span)
	assert.False(t, ok, "SpanToLSPRange(zero span) = ok; want !ok")
}

func TestSpanToLSPRange_UnknownStart(t *testing.T) {
	t.Parallel()

	sources := NewTexts()
	sourceID := yammmtest.Must(location.NewSourceID("test://file.yammm"))
	span := location.Span{
		Source: sourceID,
	}

	_, _, ok := SpanToLSPRange(sources, span)
	assert.False(t, ok, "SpanToLSPRange(unknown start) = ok; want !ok")
}

func TestSpanToLSPRange_Valid(t *testing.T) {
	t.Parallel()

	sources := NewTexts()
	sourceID := yammmtest.Must(location.NewSourceID("test://file.yammm"))
	span := location.Span{
		Source: sourceID,
		Start:  location.Position{Line: 10, Column: 5, Offset: 100},
		End:    location.Position{Line: 10, Column: 15, Offset: 110},
	}

	// The content is not registered, so the rune columns are used.
	start, end, ok := SpanToLSPRange(sources, span)
	require.True(t, ok, "SpanToLSPRange() = !ok; want ok")

	startLine, startChar := start[0], start[1]
	endLine, endChar := end[0], end[1]

	assert.Equal(t, 9, startLine, "start[0] (line)")
	assert.Equal(t, 4, startChar, "start[1] (char)")

	assert.Equal(t, 9, endLine, "end[0] (line)")
	assert.Equal(t, 14, endChar, "end[1] (char)")
}

func TestSpanToLSPRange_PointSpan(t *testing.T) {
	t.Parallel()

	sources := NewTexts()
	sourceID := yammmtest.Must(location.NewSourceID("test://file.yammm"))
	span := location.Span{
		Source: sourceID,
		Start:  location.Position{Line: 5, Column: 10, Offset: 50},
	}

	start, end, ok := SpanToLSPRange(sources, span)
	require.True(t, ok, "SpanToLSPRange(point span) = !ok; want ok")

	startLine, startChar := start[0], start[1]
	endLine, endChar := end[0], end[1]

	assert.Equal(t, 4, startLine, "start line")
	assert.Equal(t, 9, startChar, "start char")

	assert.Equal(t, startLine, endLine, "end line should equal start line for point span")
	assert.Equal(t, startChar, endChar, "end char should equal start char for point span")
}

func TestSpanToLSPRange_NegativeLine(t *testing.T) {
	t.Parallel()

	sources := NewTexts()
	sourceID := yammmtest.Must(location.NewSourceID("test://file.yammm"))
	span := location.Span{
		Source: sourceID,
		Start:  location.Position{Line: 1, Column: 1, Offset: 0},
	}

	start, _, ok := SpanToLSPRange(sources, span)
	require.True(t, ok, "SpanToLSPRange() = !ok; want ok")

	startLine, startChar := start[0], start[1]

	assert.Equal(t, 0, startLine, "start[0] for line 1")
	assert.Equal(t, 0, startChar, "start[1] for column 1")
}

func TestUTF16Offsets_CountInvalidUTF8ByMaximalSubpart(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name    string
		content string
		units   int
	}{
		{"a truncated three-byte sequence", "a\xE2\x82b", 3},
		{"a truncated four-byte sequence", "a\xF0\x9F\x98b", 3},
		{"a byte no sequence starts with", "a\xFFb", 3},
		{"two lone continuation bytes", "a\x80\x80b", 4},
		{"an encoded surrogate", "a\xED\xA0\x80b", 5},
		{"an overlong lead", "a\xE0\x80b", 4},
		{"a lead past U+10FFFF", "a\xF4\x90b", 4},
		{"a sequence cut by the end", "a\xF0\x9F", 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			content := []byte(tt.content)
			assert.Equal(t, tt.units, ByteToUTF16Offset(content, 0, len(content)))
			assert.Equal(t, len(content), UTF16CharToByteOffset(content, 0, tt.units))
		})
	}
}
