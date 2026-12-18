package graph

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/internal/yammmtest"

	"github.com/simon-lentz/yammm/instance"

	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/internal/snapparts"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

func orderingTypeID(t *testing.T, name string) schema.TypeID {
	t.Helper()
	return schematest.TypeID(t, "ordering.yammm", name)
}

// A rendered "name=value;" key could not tell these sets apart.
func TestCompareProps_SeparatorsDoNotCollide(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		a, b map[string]any
	}{
		{
			"a value carrying the pair separator",
			map[string]any{"note": "x;y=z"},
			map[string]any{"note": "x", "y": "z"},
		},
		{
			"a value carrying the field separator",
			map[string]any{"a": "b=c"},
			map[string]any{"a=b": "c"},
		},
		{
			"one value split across two fields",
			map[string]any{"k": "v;w"},
			map[string]any{"k": "v", "w": ""},
		},
		{
			"the same text at two types",
			map[string]any{"n": "1"},
			map[string]any{"n": int64(1)},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			a := immutable.WrapProperties(tc.a)
			b := immutable.WrapProperties(tc.b)
			if compareProps(a, b) == 0 {
				t.Errorf("two distinct property sets compare equal, so any ordering built on them is not total:\n  a = %v\n  b = %v", tc.a, tc.b)
			}
			if compareProps(a, b) != -compareProps(b, a) {
				t.Errorf("compareProps is not antisymmetric for %v vs %v", tc.a, tc.b)
			}
		})
	}
}

// The test above passes on a comparator that calls everything distinct.
func TestCompareProps_EqualSetsCompareEqual(t *testing.T) {
	t.Parallel()
	one := immutable.WrapProperties(map[string]any{"b": "2", "a": int64(1)})
	two := immutable.WrapProperties(map[string]any{"a": int64(1), "b": "2"})
	if c := compareProps(one, two); c != 0 {
		t.Errorf("two equal property sets compare %d, want 0 — the ordering is sensitive to map order", c)
	}
}

// Two equal values built apart tie, and never compare by where they were allocated.
func TestCompareProps_OrdersCompositeValuesByContent(t *testing.T) {
	t.Parallel()
	props := func(v any) immutable.Properties { return immutable.WrapProperties(map[string]any{"p": v}) }

	// A slice's own %v form cannot settle a slice that holds a map.
	equal := []struct {
		name string
		v    func() any
	}{
		{"a map holding a slice", func() any { return map[string]any{"x": int64(1), "y": []any{"a"}} }},
		{"a slice holding a map", func() any { return []any{map[string]any{"k": int64(1)}} }},
	}
	for _, e := range equal {
		for range 10 {
			if c := compareProps(props(e.v()), props(e.v())); c != 0 {
				t.Fatalf("%s: two equal values built apart compare %d, want 0", e.name, c)
			}
		}
	}
	// An order that merges two strings into one, merges nil with empty, or leads with a length ties or
	// reverses one.
	ordered := []struct {
		name   string
		lo, hi any
	}{
		{"maps", map[string]any{"b": int64(1)}, map[string]any{"b": int64(2)}},
		{"slices", []any{"a"}, []any{"b"}},
		{"slices of maps", []any{map[string]any{"b": int64(1)}}, []any{map[string]any{"b": int64(2)}}},
		{"a longer slice whose first element sorts first", []any{"a", "z"}, []any{"b"}},
		{"a larger map whose first key sorts first", map[string]any{"a": int64(1), "z": int64(1)}, map[string]any{"b": int64(1)}},
		{"two strings against one string holding a space", []any{"a", "b"}, []any{"a b"}},
		{"a nil map against an empty map", map[string]any(nil), map[string]any{}},
		{"a nil slice against an empty slice", []any(nil), []any{}},
	}
	for _, o := range ordered {
		lo, hi := props(o.lo), props(o.hi)
		if compareProps(lo, hi) >= 0 || compareProps(hi, lo) <= 0 {
			t.Errorf("%s: %#v and %#v do not order by content", o.name, o.lo, o.hi)
		}
	}
}

// Two rejections of one key differ only in the rejected instance's properties.
func TestCompareDuplicates_PropertiesDiscriminate(t *testing.T) {
	t.Parallel()

	withName := func(name string) Instance {
		return rebuildInstance(tagForms(schema.Schema{}), snapparts.Instance{
			TypeID:     orderingTypeID(t, "Person"),
			PrimaryKey: immutable.WrapKey([]any{"p1"}),
			Properties: immutable.WrapProperties(map[string]any{"id": "p1", "name": name}),
		})
	}
	conflict := withName("first")

	a := newDuplicate(withName("alice"), conflict)
	b := newDuplicate(withName("bob"), conflict)

	if compareDuplicates(nil, a, b) == 0 {
		t.Error("two rejections differing only in the instance payload compare equal, so their order on the wire is the input order")
	}
	if compareDuplicates(nil, a, b) != -compareDuplicates(nil, b, a) {
		t.Error("compareDuplicates is not antisymmetric across the properties arm")
	}
	if c := compareDuplicates(nil, a, a); c != 0 {
		t.Errorf("compareDuplicates(nil, a, a) = %d, want 0", c)
	}
}

// One set is a prefix of the other.
func TestCompareProps_LengthArm(t *testing.T) {
	t.Parallel()

	short := immutable.WrapProperties(map[string]any{"a": "1"})
	long := immutable.WrapProperties(map[string]any{"a": "1", "b": "2"})

	if c := compareProps(short, long); c >= 0 {
		t.Errorf("compareProps(short, long) = %d, want < 0", c)
	}
	if c := compareProps(long, short); c <= 0 {
		t.Errorf("compareProps(long, short) = %d, want > 0", c)
	}
	if c := compareProps(short, short); c != 0 {
		t.Errorf("compareProps(x, x) = %d, want 0", c)
	}
}

// Two rows of one file collide with one instance and differ only in where they came from.
func TestCompareDuplicates_ProvenanceDiscriminates(t *testing.T) {
	t.Parallel()

	at := func(line int) Instance {
		return newInstance("Person", orderingTypeID(t, "Person"),
			immutable.WrapKey([]any{"p1"}),
			immutable.WrapProperties(map[string]any{"id": "p1"}),
			instance.NewProvenance("people.json", path.Root.Index(line),
				location.Span{Start: location.Position{Line: line, Column: 1}}),
			false)
	}
	conflict := at(1)

	a := newDuplicate(at(7), conflict)
	b := newDuplicate(at(9), conflict)

	if compareDuplicates(nil, a, b) == 0 {
		t.Error("two rejections differing only in source position compare equal, so their order on the wire is the input order")
	}
	if compareDuplicates(nil, a, b) != -compareDuplicates(nil, b, a) {
		t.Error("compareDuplicates is not antisymmetric across the provenance arm")
	}
	if c := compareDuplicates(nil, a, a); c != 0 {
		t.Errorf("compareDuplicates(nil, a, a) = %d, want 0", c)
	}
}

// A rendering of the Go type first would put every float below every int64.
func TestCompareProps_NumbersOrderByValue(t *testing.T) {
	t.Parallel()
	props := func(v any) immutable.Properties { return immutable.WrapProperties(map[string]any{"n": v}) }
	lo, hi := props(int64(2)), props(float64(10))
	if compareProps(lo, hi) >= 0 || compareProps(hi, lo) <= 0 {
		t.Errorf("int64 2 and float64 10 do not order by value: compareProps = %d, %d", compareProps(lo, hi), compareProps(hi, lo))
	}
}

// A nil list or map is written as null, as nil is.
func TestCompareProps_ANilContainerTiesWithNil(t *testing.T) {
	t.Parallel()
	props := func(v any) immutable.Properties { return immutable.WrapProperties(map[string]any{"p": v}) }
	for name, v := range map[string]any{
		"a nil Slice":      immutable.WrapSlice(nil),
		"a nil Properties": immutable.WrapProperties(nil),
	} {
		if c := compareProps(props(v), props(nil)); c != 0 {
			t.Errorf("%s against nil compares %d, want 0", name, c)
		}
		if c := compareProps(props(v), props([]any{})); c >= 0 {
			t.Errorf("%s against an empty list compares %d, want negative", name, c)
		}
	}
}

// A document writes -0 and 0 apart, and an integer and a float of one value.
func TestCompareProps_SeparatesNumbersASnapshotWritesApart(t *testing.T) {
	t.Parallel()
	props := func(v any) immutable.Properties { return immutable.WrapProperties(map[string]any{"n": v}) }
	negZero := math.Copysign(0, -1)
	for name, pair := range map[string][2]any{
		"-0 and 0":                 {negZero, 0.0},
		"an integer and a float":   {int64(1), 1.0},
		"-0 and 0 inside a list":   {[]any{negZero}, []any{0.0}},
		"an integer inside a list": {[]any{int64(1)}, []any{1.0}},
	} {
		lo, hi := props(pair[0]), props(pair[1])
		if c := compareProps(lo, hi); c >= 0 {
			t.Errorf("%s: compareProps(lo, hi) = %d, want negative", name, c)
		}
		if c := compareProps(hi, lo); c <= 0 {
			t.Errorf("%s: compareProps(hi, lo) = %d, want positive", name, c)
		}
	}
	if c := compareProps(props(int64(1)), props(json.Number("1"))); c != 0 {
		t.Errorf("an int64 and a number literal of one value compare %d, want 0: both are written as 1", c)
	}
}

// A document writes a zero set as null, and an empty one as an empty object.
func TestCompareProps_RanksAZeroSetBeforeAnEmptyOne(t *testing.T) {
	t.Parallel()
	var zero immutable.Properties
	empty := immutable.WrapProperties(map[string]any{})
	if c := compareProps(zero, empty); c >= 0 {
		t.Errorf("a zero set against an empty one compares %d, want negative", c)
	}
	if c := compareProps(empty, zero); c <= 0 {
		t.Errorf("an empty set against a zero one compares %d, want positive", c)
	}
	if c := compareProps(zero, immutable.Properties{}); c != 0 {
		t.Errorf("two zero sets compare %d, want 0", c)
	}
	if c := compareProps(zero, immutable.WrapProperties(map[string]any{"a": "x"})); c >= 0 {
		t.Errorf("a zero set against a set with a member compares %d, want negative", c)
	}
}

// A load's spans are zero.
func TestCompareDuplicates_ProvenanceOrdersByWhatADocumentWrites(t *testing.T) {
	t.Parallel()
	dup := func(prov instance.Provenance) Duplicate {
		inst := func(p instance.Provenance) Instance {
			return newInstance("Person", orderingTypeID(t, "Person"),
				immutable.WrapKey([]any{"p1"}),
				immutable.WrapProperties(map[string]any{"id": "p1"}), p, false)
		}
		return newDuplicate(inst(prov), inst(instance.Provenance{}))
	}
	at := func(line int) location.Span { return location.Span{Start: location.Position{Line: line}} }
	root := path.Root
	for _, c := range []struct {
		name          string
		before, after instance.Provenance
	}{
		{"no provenance before one", instance.Provenance{}, instance.NewProvenance("", root, location.Span{})},
		{"source name before path", instance.NewProvenance("a", root.Index(2), at(0)), instance.NewProvenance("b", root.Index(1), at(0))},
		{"path before span", instance.NewProvenance("a", root.Index(1), at(9)), instance.NewProvenance("a", root.Index(2), at(1))},
		{"a path as written", instance.NewProvenance("a", "x", at(0)), instance.NewProvenance("a", "y", at(0))},
		{"span start", instance.NewProvenance("a", root, at(1)), instance.NewProvenance("a", root, at(2))},
		{"span end", instance.NewProvenance("a", root, location.Span{End: location.Position{Column: 1}}), instance.NewProvenance("a", root, location.Span{End: location.Position{Column: 2}})},
		{"span start byte", instance.NewProvenance("a", root, location.Span{Start: location.Position{Offset: 1}}), instance.NewProvenance("a", root, location.Span{Start: location.Position{Offset: 2}})},
		{"span source", instance.NewProvenance("a", root, location.Span{Source: yammmtest.Must(location.NewSourceID("test://a"))}), instance.NewProvenance("a", root, location.Span{Source: yammmtest.Must(location.NewSourceID("test://b"))})},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := compareDuplicates(nil, dup(c.before), dup(c.after)); got >= 0 {
				t.Errorf("compareDuplicates(nil, before, after) = %d, want negative", got)
			}
			if got := compareDuplicates(nil, dup(c.after), dup(c.before)); got <= 0 {
				t.Errorf("compareDuplicates(nil, after, before) = %d, want positive", got)
			}
		})
	}
}
