package location_test

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
)

var testSource = yammmtest.Must(location.NewSourceID("test://unit"))

// at returns the span on one line from column c1 at offset o1 to column c2 at offset o2.
func at(line, c1, o1, c2, o2 int) location.Span {
	return location.Span{
		Source: testSource,
		Start:  location.Position{Line: line, Column: c1, Offset: o1},
		End:    location.Position{Line: line, Column: c2, Offset: o2},
	}
}

func TestSpan_IsZero(t *testing.T) {
	t.Parallel()
	assert.True(t, location.Span{}.IsZero())
	for name, s := range map[string]location.Span{
		"a source alone":   {Source: testSource},
		"a start alone":    {Start: location.Position{Line: 1, Column: 1}},
		"an offset alone":  {End: location.Position{Offset: 3}},
		"a complete point": at(1, 1, 0, 1, 0),
	} {
		assert.False(t, s.IsZero(), name)
	}
}

func TestSpan_String(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		span location.Span
		want string
	}{
		{"zero span", location.Span{}, "<no location>"},
		{"point span", at(10, 5, 40, 5, 40), "test://unit:10:5"},
		{"range span", at(10, 5, 40, 15, 50), "test://unit:10:5-10:15"},
		{"a range whose ends share a line and column", at(1, 1, 0, 1, 5), "test://unit:1:1-1:1"},
		{"range with an unknown end", location.Span{Source: testSource, Start: location.Position{Line: 10, Column: 5}}, "test://unit:10:5-<unknown>"},
		{"range with an unknown start", location.Span{Source: testSource, End: location.Position{Line: 10, Column: 15}}, "test://unit:<unknown>-10:15"},
	} {
		assert.Equal(t, tt.want, tt.span.String(), tt.name)
	}
}

func TestSpan_Contains(t *testing.T) {
	t.Parallel()
	s := at(5, 10, 100, 20, 110)
	for _, tt := range []struct {
		name string
		span location.Span
		pos  location.Position
		want bool
	}{
		{"before the range", s, location.Position{Line: 5, Column: 5, Offset: 95}, false},
		{"at the start", s, location.Position{Line: 5, Column: 10, Offset: 100}, true},
		{"in the middle", s, location.Position{Line: 5, Column: 15, Offset: 105}, true},
		{"at the end, which is exclusive", s, location.Position{Line: 5, Column: 20, Offset: 110}, false},
		{"after the range", s, location.Position{Line: 5, Column: 25, Offset: 115}, false},
		{"the offset decides over the column", s, location.Position{Line: 5, Column: 99, Offset: 105}, true},
		{"an unknown position", s, location.Position{}, false},
		{"an unknown position whose offset falls inside", s, location.Position{Offset: 105}, false},
		{"a point span's own position", at(5, 10, 100, 10, 100), location.Position{Line: 5, Column: 10, Offset: 100}, false},
		{"a span with an unknown start", location.Span{Source: testSource, End: s.End}, location.Position{Line: 5, Column: 1, Offset: 0}, false},
		{"a span with an unknown end", location.Span{Source: testSource, Start: location.Position{Line: 1, Column: 1}}, location.Position{Line: 5, Column: 1, Offset: 3}, false},
		{"a span whose unknown end holds an offset past the position", location.Span{Source: testSource, Start: location.Position{Line: 1, Column: 1}, End: location.Position{Offset: 50}}, location.Position{Line: 1, Column: 5, Offset: 10}, false},
		{"the first byte of a span that starts there", at(1, 1, 0, 4, 3), location.Position{Line: 1, Column: 1, Offset: 0}, true},
	} {
		assert.Equal(t, tt.want, tt.span.Contains(tt.pos), tt.name)
	}
}

func TestSpan_Compare_ZeroOnlyForEqualSpans(t *testing.T) {
	t.Parallel()

	file, err := location.SourceIDFromPath(filepath.Join(t.TempDir(), "a.yammm"))
	require.NoError(t, err)
	pointIn := func(src location.SourceID) location.Span {
		return location.Span{Source: src, Start: location.Position{Line: 1, Column: 1}, End: location.Position{Line: 1, Column: 1}}
	}
	for _, p := range []struct {
		name string
		a, b location.Span
	}{
		{"two start offsets", at(1, 1, 0, 1, 0), at(1, 1, 4, 1, 4)},
		{"two end offsets", at(1, 1, 0, 5, 4), at(1, 1, 0, 5, 9)},
		{"two start offsets before one end offset", at(1, 1, 0, 5, 9), at(1, 1, 2, 5, 9)},
		{"a synthetic and a file-backed source", pointIn(testSource), pointIn(file)},
		{"the zero source and a synthetic one", pointIn(location.SourceID{}), pointIn(testSource)},
	} {
		t.Run(p.name, func(t *testing.T) {
			t.Parallel()
			require.NotEqual(t, p.a, p.b, "the fixture's spans are equal")
			c := p.a.Compare(p.b)
			assert.NotZero(t, c)
			assert.Equal(t, -c, p.b.Compare(p.a), "Compare is not antisymmetric")
			assert.Zero(t, p.a.Compare(p.a)) //nolint:gocritic // a span compares equal to itself
		})
	}
}

func TestSpan_Compare(t *testing.T) {
	t.Parallel()
	in := func(src string, s location.Span) location.Span {
		s.Source = yammmtest.Must(location.NewSourceID(src))
		return s
	}
	for _, tt := range []struct {
		name string
		a    location.Span
		b    location.Span
		want int
	}{
		{"equal", at(5, 10, 40, 20, 50), at(5, 10, 40, 20, 50), 0},
		{"a before b (line)", at(4, 10, 40, 20, 50), at(5, 10, 40, 20, 50), -1},
		{"a after b (line)", at(6, 10, 40, 20, 50), at(5, 10, 40, 20, 50), 1},
		{"a before b (column)", at(5, 5, 40, 15, 50), at(5, 10, 40, 20, 50), -1},
		{"same start, different end", at(5, 10, 40, 15, 50), at(5, 10, 40, 20, 50), -1},
		{"different source (alphabetic)", in("aaa://", at(5, 10, 40, 20, 50)), in("bbb://", at(5, 10, 40, 20, 50)), -1},
		{"the source decides before the position", in("aaa://", at(9, 10, 90, 20, 99)), in("bbb://", at(1, 1, 0, 2, 1)), -1},
		{"end position decides before the start offset", at(1, 1, 9, 5, 20), at(1, 1, 0, 6, 20), -1},
		{"start offset decides before the end offset", at(1, 1, 0, 5, 9), at(1, 1, 2, 5, 4), -1},
		{"smaller start offset first", at(1, 1, 0, 5, 9), at(1, 1, 4, 5, 9), -1},
		{"smaller end offset first", at(1, 1, 0, 5, 4), at(1, 1, 0, 5, 9), -1},
		{"an unknown start before a known one", location.Span{Source: testSource}, at(1, 1, 0, 1, 0), -1},
	} {
		assert.Equal(t, tt.want, tt.a.Compare(tt.b), tt.name)
		assert.Equal(t, -tt.want, tt.b.Compare(tt.a), "%s, reversed", tt.name)
	}
}

func TestSpan_MapKey(t *testing.T) {
	t.Parallel()
	m := map[location.Span]int{at(5, 10, 40, 20, 50): 42}
	assert.Equal(t, 42, m[at(5, 10, 40, 20, 50)])
	_, ok := m[at(5, 10, 40, 21, 51)]
	assert.False(t, ok, "a different span found the key")
}
