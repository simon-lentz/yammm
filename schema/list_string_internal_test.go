package schema

import (
	"testing"

	"github.com/simon-lentz/yammm/internal/raceskip"
)

// nestedList returns a List nested depth deep around a String, with a length
// bound on every third level.
func nestedList(depth int) Constraint {
	var c Constraint = newStringConstraint()
	for i := range depth {
		if i%3 == 0 {
			c = listLenBetween(c, 1, int64(i+2))
		} else {
			c = newListConstraint(c)
		}
	}
	return c
}

// TestListConstraint_StringWritesEachLevelsBoundsAfterItsElement pins the
// rendering: a level's bounds follow its own closing ">".
func TestListConstraint_StringWritesEachLevelsBoundsAfterItsElement(t *testing.T) {
	t.Parallel()
	c := listMaxLen(listMinLen(newStringConstraint(), 1), 5)
	if got, want := c.String(), "List<List<String>[1, _]>[_, 5]"; got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
	if got, want := nestedList(4).String(), "List<List<List<List<String>[1, 2]>>>[1, 5]"; got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
}

// TestListConstraint_StringIsLinearInDepth holds the rendering of a nested List
// to one builder: doubling the depth adds a few of the builder's growth
// allocations, where a string per level adds one allocation per level.
func TestListConstraint_StringIsLinearInDepth(t *testing.T) {
	raceskip.Skip(t)
	shallow, deep := nestedList(400), nestedList(800)
	a := testing.AllocsPerRun(20, func() { _ = shallow.String() })
	b := testing.AllocsPerRun(20, func() { _ = deep.String() })
	if b > a+4 {
		t.Errorf("String() allocates %v times at depth 400 and %v at depth 800, want at most 4 more", a, b)
	}
}
