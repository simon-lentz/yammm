package source_test

import (
	"math/rand/v2"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/source"
	"github.com/simon-lentz/yammm/location"
)

func TestText_Position(t *testing.T) {
	t.Parallel()
	type row struct{ offset, line, column int }
	for name, tc := range map[string]struct {
		content string
		rows    []row
	}{
		"LF": {"hello\nworld\n!\n", []row{
			{0, 1, 1},
			{2, 1, 3},
			{4, 1, 5},
			{5, 1, 6},
			{6, 2, 1},
			{8, 2, 3},
			{12, 3, 1},
			{14, 4, 1},
			{-1, 0, 0},
			{15, 0, 0},
		}},
		"three short lines": {"a\nb\nc", []row{{0, 1, 1}, {1, 1, 2}, {2, 2, 1}, {3, 2, 2}, {4, 3, 1}, {5, 3, 2}}},
		"CR LF": {"ab\r\ncd\r\ne", []row{
			{0, 1, 1}, {1, 1, 2}, {2, 1, 3}, {3, 1, 4}, {4, 2, 1}, {6, 2, 3}, {8, 3, 1}, {9, 3, 2},
		}},
		"bare CR":    {"a\rb", []row{{1, 1, 2}, {2, 2, 1}, {3, 2, 2}}},
		"no newline": {"hello", []row{{0, 1, 1}, {2, 1, 3}, {5, 1, 6}}},
		"empty":      {"", []row{{0, 1, 1}, {1, 0, 0}}},
		"two- and three-byte runes over lines": {"café\n日本語", []row{
			{0, 1, 1}, {1, 1, 2}, {2, 1, 3}, {3, 1, 4}, {5, 1, 5}, {6, 2, 1}, {9, 2, 2}, {12, 2, 3}, {15, 2, 4},
		}},
		"one line of mixed widths": {"type 日本語 { name: café 🎉 }\n", []row{
			{0, 1, 1}, {5, 1, 6}, {8, 1, 7}, {11, 1, 8}, {14, 1, 9}, {26, 1, 21}, {29, 1, 23}, {33, 1, 24},
		}},
		"each rune boundary": {"aé中🔥\n", []row{{0, 1, 1}, {1, 1, 2}, {3, 1, 3}, {6, 1, 4}, {10, 1, 5}, {11, 2, 1}}},
		"CJK over lines": {"schema \"日本語\"\ntype 人 {\n  名前: String\n}\n", []row{
			{0, 1, 1}, {8, 1, 9}, {19, 2, 1}, {24, 2, 6}, {30, 3, 1}, {32, 3, 3}, {47, 4, 1}, {49, 5, 1},
		}},
		"inside a three-byte rune": {"日本語", []row{
			{0, 1, 1}, {1, 1, 1}, {2, 1, 1}, {3, 1, 2}, {4, 1, 2}, {5, 1, 2}, {6, 1, 3}, {7, 1, 3}, {8, 1, 3}, {9, 1, 4},
		}},
		"inside a two-byte rune":      {"café", []row{{0, 1, 1}, {1, 1, 2}, {2, 1, 3}, {3, 1, 4}, {4, 1, 4}, {5, 1, 5}}},
		"inside a four-byte rune":     {"a🔥b", []row{{0, 1, 1}, {1, 1, 2}, {2, 1, 2}, {3, 1, 2}, {4, 1, 2}, {5, 1, 3}, {6, 1, 4}}},
		"one- and three-byte runes":   {"a日b本c", []row{{0, 1, 1}, {1, 1, 2}, {4, 1, 3}, {5, 1, 4}, {8, 1, 5}, {9, 1, 6}}},
		"an invalid byte is one rune": {"a\xffb", []row{{1, 1, 2}, {2, 1, 3}, {3, 1, 4}}},
	} {
		text := source.NewText([]byte(tc.content))
		for _, r := range tc.rows {
			want := location.Position{}
			if r.line != 0 {
				want = location.Position{Line: r.line, Column: r.column, Offset: r.offset}
			}
			assert.Equal(t, want, text.Position(r.offset), "%s, offset %d", name, r.offset)
		}
	}
}

// Reading from the first byte is the rule without the index.
func TestText_AgreesWithAReadFromTheFirstByte(t *testing.T) {
	t.Parallel()
	pieces := []string{"a", "é", "€", "🎉", "\n", "\r", "\r\n", "\xff", "\xe2\x82", "\xf0\x9f\x8e", "\x80", strings.Repeat("x", 70), strings.Repeat("日", 30)}
	random := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // a seeded generator makes the draws repeatable
	for range 200 {
		var b strings.Builder
		for range random.IntN(60) {
			b.WriteString(pieces[random.IntN(len(pieces))])
		}
		content := b.String()
		text := source.NewText([]byte(content))

		line, column, lineStart := 1, 1, 0
		for start := 0; start <= len(content); {
			got, ok := text.LineStart(line)
			assert.True(t, ok, "%q, line %d", content, line)
			assert.Equal(t, lineStart, got, "%q, line %d", content, line)

			r, size := utf8.DecodeRuneInString(content[start:])
			for offset := start; offset < start+max(size, 1); offset++ {
				assert.Equal(t, start, text.RuneStart(offset), "%q, offset %d", content, offset)
				assert.Equal(t, location.Position{Line: line, Column: column, Offset: offset}, text.Position(offset), "%q", content)
			}
			start += max(size, 1)
			column++
			if r == '\n' || r == '\r' && !strings.HasPrefix(content[start:], "\n") {
				line, column, lineStart = line+1, 1, start
			}
		}
		_, ok := text.LineStart(line + 1)
		assert.False(t, ok, "%q, line %d", content, line+1)
	}
}

func TestText_LineStart(t *testing.T) {
	t.Parallel()
	for content, want := range map[string][]int{
		"":                {0},
		"hello":           {0},
		"a\nb":            {0, 2},
		"a\nb\nc":         {0, 2, 4},
		"a\n":             {0, 2},
		"a\r\nb":          {0, 3},
		"a\r\nb\r\nc":     {0, 3, 6},
		"a\nb\r\nc":       {0, 2, 5},
		"a\rb":            {0, 2},
		"\n\n":            {0, 1, 2},
		"\r\n\r\n":        {0, 2, 4},
		"hello\nworld\n!": {0, 6, 12},
	} {
		text := source.NewText([]byte(content))
		var got []int
		for line := 1; ; line++ {
			start, ok := text.LineStart(line)
			if !ok {
				break
			}
			got = append(got, start)
		}
		assert.Equal(t, want, got, "content %q", content)
		for _, line := range []int{0, -1} {
			_, ok := text.LineStart(line)
			assert.False(t, ok, "content %q, line %d", content, line)
		}
	}
}
