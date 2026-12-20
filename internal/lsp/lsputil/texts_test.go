package lsputil_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/lsp/lsputil"
	"github.com/simon-lentz/yammm/location"
)

const mark = "\xef\xbb\xbf"

// markedLines puts a at byte 3, é at 4, 😀 at 6, b at 10, the line feed at 11 and c at 12.
const markedLines = mark + "aé\U0001F600b\ncd\n"

type register func(*lsputil.Texts, location.SourceID, []byte) error

func sent(texts *lsputil.Texts, id location.SourceID, content []byte) error {
	return texts.Register(id, content)
}

func readFromDisk(texts *lsputil.Texts, id location.SourceID, content []byte) error {
	return texts.RegisterFile(id, content)
}

// characters returns the characters a client counts for the bytes from start to end of one line.
func characters(t *testing.T, texts *lsputil.Texts, start, end int) [2]int {
	t.Helper()
	span := location.Span{Source: sourceID, Start: texts.PositionAt(sourceID, start), End: texts.PositionAt(sourceID, end)}
	r := lsputil.SpanToProtocolRange(texts, span)
	assert.Equal(t, [2]int{span.Start.Line - 1, span.End.Line - 1}, [2]int{int(r.Start.Line), int(r.End.Line)})
	return [2]int{int(r.Start.Character), int(r.End.Character)}
}

// A client that sent the mark counts it as one unit of line 0. An editor's text of a file starts after it.
func TestTexts_CountAFileFromAfterItsMark(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name             string
		register         register
		line, start, end int
		want             [2]int
	}{
		{"sent, the mark", sent, 0, 0, 3, [2]int{0, 1}},
		{"sent, b", sent, 0, 10, 11, [2]int{5, 6}},
		{"sent, line 1", sent, 1, 13, 14, [2]int{1, 2}},
		{"file, a", readFromDisk, 0, 3, 4, [2]int{0, 1}},
		{"file, b", readFromDisk, 0, 10, 11, [2]int{4, 5}},
		{"file, line 1", readFromDisk, 1, 13, 14, [2]int{1, 2}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			texts := lsputil.NewTexts()
			require.NoError(t, tt.register(texts, sourceID, []byte(markedLines)))
			assert.Equal(t, tt.want, characters(t, texts, tt.start, tt.end))

			offset, ok := lsputil.ByteOffsetFromLSP(texts, sourceID, tt.line, tt.want[0])
			require.True(t, ok)
			assert.Equal(t, tt.start, offset, "character %d back", tt.want[0])
		})
	}
}

func TestTexts_AFilesMarkIsAtItsFirstCharacter(t *testing.T) {
	t.Parallel()
	texts := lsputil.NewTexts()
	require.NoError(t, texts.RegisterFile(sourceID, []byte(markedLines)))
	assert.Equal(t, [2]int{0, 0}, characters(t, texts, 0, 0))
	assert.Equal(t, [2]int{0, 0}, characters(t, texts, 0, 3))
	assert.Equal(t, [2]int{0, 1}, characters(t, texts, 0, 4))

	// The position's column is the schema's own, which counts the mark.
	position, ok := lsputil.PositionFromLSP(texts, sourceID, 0, 0)
	require.True(t, ok)
	assert.Equal(t, location.Position{Line: 1, Column: 2, Offset: 3}, position)
}

func TestTexts_OnlyAMarkAtAFilesFirstByteIsLeftOut(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		content    string
		start, end int
		want       [2]int
	}{
		"no mark":                       {"ab\n", 0, 1, [2]int{0, 1}},
		"a second mark":                 {mark + mark + "a\n", 6, 7, [2]int{1, 2}},
		"a mark past the first byte":    {"a" + mark + "b\n", 4, 5, [2]int{2, 3}},
		"a mark at the start of line 1": {"a\n" + mark + "b\n", 5, 6, [2]int{1, 2}},
	} {
		texts := lsputil.NewTexts()
		require.NoError(t, texts.RegisterFile(sourceID, []byte(tt.content)), name)
		assert.Equal(t, tt.want, characters(t, texts, tt.start, tt.end), name)
	}
}

func TestTexts_ASourceKeepsItsFirstRegistration(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		first, second register
		want          [2]int // the characters of a
	}{
		"sent, then read": {sent, readFromDisk, [2]int{1, 2}},
		"read, then sent": {readFromDisk, sent, [2]int{0, 1}},
	} {
		texts := lsputil.NewTexts()
		require.NoError(t, tt.first(texts, sourceID, []byte(markedLines)), name)
		require.NoError(t, tt.second(texts, sourceID, []byte(markedLines)), name)
		assert.Equal(t, tt.want, characters(t, texts, 3, 4), name)
	}
}

func TestTexts_RefuseOtherContentForARegisteredSource(t *testing.T) {
	t.Parallel()
	for name, again := range map[string]register{"sent": sent, "read": readFromDisk} {
		texts := lsputil.NewTexts()
		require.NoError(t, texts.Register(sourceID, []byte("a\n")), name)
		require.Error(t, again(texts, sourceID, []byte(mark+"a\n")), name)

		content, ok := texts.ContentBySource(sourceID)
		assert.True(t, ok, name)
		assert.Equal(t, "a\n", string(content), name)
		assert.Equal(t, [2]int{0, 1}, characters(t, texts, 0, 1), "%s: the refused content's mark is not recorded", name)
	}
}

func TestTexts_AnUnknownSourceHasNoContent(t *testing.T) {
	t.Parallel()
	_, ok := lsputil.NewTexts().ContentBySource(sourceID)
	assert.False(t, ok)
}
