package source_test

import (
	"fmt"
	"strconv"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/source"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
)

func registered(t *testing.T, content string) (*source.Registry, location.SourceID) {
	t.Helper()
	reg := source.NewRegistry()
	id := yammmtest.Must(location.NewSourceID("test://test.yammm"))
	require.NoError(t, reg.Register(id, []byte(content)))
	return reg, id
}

func keyStrings(keys []location.SourceID) []string {
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k.String())
	}
	return out
}

func TestNewRegistry_IsEmpty(t *testing.T) {
	t.Parallel()
	reg := source.NewRegistry()
	require.NotNil(t, reg)
	assert.Empty(t, reg.Keys())
	assert.False(t, reg.Has(yammmtest.Must(location.NewSourceID("test://test.yammm"))))
}

func TestRegistry_ContentBySource(t *testing.T) {
	t.Parallel()
	reg, id := registered(t, "type Person {\n  name: string\n}\n")
	unknown := yammmtest.Must(location.NewSourceID("test://unknown.yammm"))

	got, ok := reg.ContentBySource(id)
	require.True(t, ok)
	assert.Equal(t, "type Person {\n  name: string\n}\n", string(got))

	got, ok = reg.Content(location.Span{Source: id, Start: location.Position{Line: 1, Column: 1}, End: location.Position{Line: 1, Column: 1}})
	require.True(t, ok)
	assert.Equal(t, "type Person {\n  name: string\n}\n", string(got))

	assert.True(t, reg.Has(id))
	assert.False(t, reg.Has(unknown))
	_, ok = reg.ContentBySource(unknown)
	assert.False(t, ok)
	_, ok = reg.Content(location.Span{Source: unknown})
	assert.False(t, ok)

	reg, id = registered(t, "")
	got, ok = reg.ContentBySource(id)
	require.True(t, ok)
	assert.Empty(t, got)
}

func TestRegistry_KeepsItsOwnCopy(t *testing.T) {
	t.Parallel()
	reg := source.NewRegistry()
	id := yammmtest.Must(location.NewSourceID("test://test.yammm"))
	content := []byte("original content")
	require.NoError(t, reg.Register(id, content))

	content[0] = 'X'
	got, ok := reg.ContentBySource(id)
	require.True(t, ok)
	assert.Equal(t, "original content", string(got))

	got[0] = 'X'
	got, ok = reg.ContentBySource(id)
	require.True(t, ok)
	assert.Equal(t, "original content", string(got))
}

func TestRegistry_Register_SameContentIsIdempotentAndOtherContentCollides(t *testing.T) {
	t.Parallel()
	reg, id := registered(t, "type Person {}")

	require.NoError(t, reg.Register(id, []byte("type Person {}")))
	assert.Len(t, reg.Keys(), 1)

	err := reg.Register(id, []byte("type Vehicle {}"))
	var collision *source.KeyCollisionError
	require.ErrorAs(t, err, &collision)
	assert.Equal(t, id, collision.SourceID)
	assert.Contains(t, collision.Error(), strconv.Quote(id.String()))

	got, ok := reg.ContentBySource(id)
	require.True(t, ok)
	assert.Equal(t, "type Person {}", string(got))
}

func TestRegistry_Keys_SortedAndCopied(t *testing.T) {
	t.Parallel()
	reg := source.NewRegistry()
	for _, s := range []string{"test://c.yammm", "test://a.yammm", "test://b.yammm"} {
		require.NoError(t, reg.Register(yammmtest.Must(location.NewSourceID(s)), []byte("content")))
	}
	want := []string{"test://a.yammm", "test://b.yammm", "test://c.yammm"}

	keys := reg.Keys()
	assert.Equal(t, want, keyStrings(keys))

	keys[0] = yammmtest.Must(location.NewSourceID("test://modified.yammm"))
	assert.Equal(t, want, keyStrings(reg.Keys()))
}

func TestRegistry_PositionAt(t *testing.T) {
	t.Parallel()
	type row struct{ offset, line, column int }
	for _, tc := range []struct {
		name, content string
		rows          []row
	}{
		{"LF", "hello\nworld\n!\n", []row{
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
		{"three short lines", "a\nb\nc", []row{{0, 1, 1}, {1, 1, 2}, {2, 2, 1}, {3, 2, 2}, {4, 3, 1}, {5, 3, 2}}},
		{"CR LF", "ab\r\ncd\r\ne", []row{
			{0, 1, 1}, {1, 1, 2}, {2, 1, 3}, {3, 1, 4}, {4, 2, 1}, {6, 2, 3}, {8, 3, 1}, {9, 3, 2},
		}},
		{"bare CR", "a\rb", []row{{1, 1, 2}, {2, 2, 1}, {3, 2, 2}}},
		{"no newline", "hello", []row{{0, 1, 1}, {2, 1, 3}, {5, 1, 6}}},
		{"empty", "", []row{{0, 1, 1}, {1, 0, 0}}},
		{"two- and three-byte runes over lines", "café\n日本語", []row{
			{0, 1, 1}, {1, 1, 2}, {2, 1, 3}, {3, 1, 4}, {5, 1, 5}, {6, 2, 1}, {9, 2, 2}, {12, 2, 3}, {15, 2, 4},
		}},
		{"one line of mixed widths", "type 日本語 { name: café 🎉 }\n", []row{
			{0, 1, 1}, {5, 1, 6}, {8, 1, 7}, {11, 1, 8}, {14, 1, 9}, {26, 1, 21}, {29, 1, 23}, {33, 1, 24},
		}},
		{"each rune boundary", "aé中🔥\n", []row{{0, 1, 1}, {1, 1, 2}, {3, 1, 3}, {6, 1, 4}, {10, 1, 5}, {11, 2, 1}}},
		{"CJK over lines", "schema \"日本語\"\ntype 人 {\n  名前: String\n}\n", []row{
			{0, 1, 1}, {8, 1, 9}, {19, 2, 1}, {24, 2, 6}, {30, 3, 1}, {32, 3, 3}, {47, 4, 1}, {49, 5, 1},
		}},
		{"inside a three-byte rune", "日本語", []row{
			{0, 1, 1}, {1, 1, 1}, {2, 1, 1}, {3, 1, 2}, {4, 1, 2}, {5, 1, 2}, {6, 1, 3}, {7, 1, 3}, {8, 1, 3}, {9, 1, 4},
		}},
		{"inside a two-byte rune", "café", []row{{0, 1, 1}, {1, 1, 2}, {2, 1, 3}, {3, 1, 4}, {4, 1, 4}, {5, 1, 5}}},
		{"inside a four-byte rune", "a🔥b", []row{{0, 1, 1}, {1, 1, 2}, {2, 1, 2}, {3, 1, 2}, {4, 1, 2}, {5, 1, 3}, {6, 1, 4}}},
		{"one- and three-byte runes", "a日b本c", []row{{0, 1, 1}, {1, 1, 2}, {4, 1, 3}, {5, 1, 4}, {8, 1, 5}, {9, 1, 6}}},
		{"an invalid byte is one rune", "a\xffb", []row{{1, 1, 2}, {2, 1, 3}, {3, 1, 4}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			reg, id := registered(t, tc.content)
			for _, r := range tc.rows {
				want := location.Position{}
				if r.line != 0 {
					want = location.Position{Line: r.line, Column: r.column, Offset: r.offset}
				}
				assert.Equal(t, want, reg.PositionAt(id, r.offset), "offset %d", r.offset)
			}
		})
	}

	unknown := yammmtest.Must(location.NewSourceID("test://unknown.yammm"))
	assert.Equal(t, location.Position{}, source.NewRegistry().PositionAt(unknown, 0))
}

func TestRegistry_LineStartByte(t *testing.T) {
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
		reg, id := registered(t, content)
		var got []int
		for line := 1; line <= len(content)+2; line++ {
			start, ok := reg.LineStartByte(id, line)
			if !ok {
				break
			}
			got = append(got, start)
		}
		assert.Equal(t, want, got, "content %q", content)
		for _, line := range []int{0, -1} {
			_, ok := reg.LineStartByte(id, line)
			assert.False(t, ok, "content %q, line %d", content, line)
		}
	}

	unknown := yammmtest.Must(location.NewSourceID("test://unknown.yammm"))
	_, ok := source.NewRegistry().LineStartByte(unknown, 1)
	assert.False(t, ok)
}

func TestRegistry_IsSafeForConcurrentUse(t *testing.T) {
	t.Parallel()
	reg := source.NewRegistry()
	shared := yammmtest.Must(location.NewSourceID("test://shared.yammm"))
	ids := make([]location.SourceID, 10)
	for i := range ids {
		ids[i] = yammmtest.Must(location.NewSourceID(fmt.Sprintf("test://source%d.yammm", i)))
	}

	const writers = 100
	sharedErrs := make([]error, writers)
	ownErrs := make([]error, len(ids))
	var wg sync.WaitGroup
	for i := range writers {
		wg.Go(func() {
			sharedErrs[i] = reg.Register(shared, []byte("hello\nworld\n日本語\n"))
			if i < len(ids) {
				ownErrs[i] = reg.Register(ids[i], fmt.Appendf(nil, "content for source %d", i))
			}
		})
	}
	for range 50 {
		wg.Go(func() {
			// A source may not be registered yet.
			for _, id := range append([]location.SourceID{shared}, ids...) {
				_, _ = reg.ContentBySource(id)
				_, _ = reg.Content(location.Span{Source: id})
				_ = reg.PositionAt(id, 5)
				_, _ = reg.LineStartByte(id, 2)
				_ = reg.Has(id)
			}
			_ = reg.Keys()
		})
	}
	wg.Wait()

	for _, err := range append(sharedErrs, ownErrs...) {
		require.NoError(t, err)
	}
	content, ok := reg.ContentBySource(shared)
	require.True(t, ok)
	assert.Equal(t, "hello\nworld\n日本語\n", string(content))
	assert.Len(t, reg.Keys(), len(ids)+1)
}
