package instance_test

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
)

func line(n string) object { return object{"n": n} }

func TestValidateOne_ACompositionIsAnArrayAtEveryMultiplicity(t *testing.T) {
	t.Parallel()
	v := instance.NewValidator(loadSchema(t, "documents"))
	book := object{"id": "b", "head": []any{line("h")}, "pages": []any{line("p")}}
	for _, c := range []struct {
		relation, field, typeName string
		props                     object
		many, required            bool
	}{
		{"COVER", "cover", "Doc", object{"id": "d"}, false, false},
		{"LINES", "lines", "Doc", object{"id": "d"}, true, false},
		{"HEAD", "head", "Book", book, false, true},
		{"PAGES", "pages", "Book", book, true, true},
	} {
		t.Run(c.relation, func(t *testing.T) {
			t.Parallel()
			accept := func(input any, want ...string) {
				t.Helper()
				inst, issues := outcome(t, v, c.typeName, with(c.props, object{c.field: input}))
				require.Empty(t, issues)
				assert.Equal(t, want, childrenOf(inst, c.relation))
			}
			refuse := func(input any, want string) {
				t.Helper()
				wantOutcome(t, v, c.typeName, with(c.props, object{c.field: input}), want)
			}
			pair := "relation=" + c.relation + ", json_field=" + c.field + "}"

			leftOut := with(c.props, nil)
			delete(leftOut, c.field)
			if c.required {
				absent := `E_UNRESOLVED_REQUIRED_COMPOSITION $: missing required composition "` + c.relation + `" {reason=absent, ` + pair
				wantOutcome(t, v, c.typeName, leftOut, absent)
				refuse(nil, absent)
				refuse([]any{}, "E_UNRESOLVED_REQUIRED_COMPOSITION $."+c.field+`: composition "`+c.relation+`": required composition cannot be empty {reason=empty, `+pair)
			} else {
				inst, issues := outcome(t, v, c.typeName, leftOut)
				require.Empty(t, issues)
				assert.Empty(t, childrenOf(inst, c.relation))
				accept(nil)
				accept([]any{})
			}
			accept([]any{line("a")}, `Line["a"]`)
			if c.many {
				accept([]any{line("c"), line("a"), line("b")}, `Line["c"]`, `Line["a"]`, `Line["b"]`)
			} else {
				refuse([]any{line("a"), line("b")},
					"E_DUPLICATE_COMPOSED_PK $."+c.field+`: composition "`+c.relation+`": (one) cardinality violated, got 2 children {expected=1 child, got=2 children, `+pair)
			}
			refuse(line("a"), "E_EDGE_SHAPE_MISMATCH $."+c.field+`: composition "`+c.relation+`": expected array, got object {expected=array, got=object, `+pair)
			refuse([]any{"x"}, "E_EDGE_SHAPE_MISMATCH $."+c.field+"[0]: composition child must be an object, got string {expected=object, got=string, "+pair)
		})
	}
}

func TestValidateOne_ACompositionReadsEveryContainerOfObjects(t *testing.T) {
	t.Parallel()
	v := instance.NewValidator(loadSchema(t, "documents"))
	for _, lines := range []any{
		[]object{line("a"), line("b")},
		[]map[string]string{{"n": "a"}, {"n": "b"}},
		immutable.WrapSlice([]any{line("a"), line("b")}),
		[]any{immutable.WrapProperties(line("a")), line("b")},
	} {
		inst, issues := outcome(t, v, "Doc", object{"id": "d", "lines": lines})
		require.Empty(t, issues, "%T", lines)
		assert.Equal(t, []string{`Line["a"]`, `Line["b"]`}, childrenOf(inst, "LINES"), "%T", lines)
	}
}

// An index is the child's place in the caller's array, whatever came before it.
func TestValidateOne_TwoChildrenUnderOneKeyAreRefused(t *testing.T) {
	t.Parallel()
	v := instance.NewValidator(loadSchema(t, "documents"))
	cell := object{"row": "1", "col": "a"}
	for name, c := range map[string]struct {
		props object
		want  []string
	}{
		"one key property": {
			object{"lines": []any{line("a"), line("b"), line("a"), line("a")}},
			[]string{
				`E_DUPLICATE_COMPOSED_PK $.lines[2]: duplicate primary key in composed children at indices 0 and 2 {relation=LINES, json_field=lines, pk=["a"]}`,
				`E_DUPLICATE_COMPOSED_PK $.lines[3]: duplicate primary key in composed children at indices 0 and 3 {relation=LINES, json_field=lines, pk=["a"]}`,
			},
		},
		"two key properties": {
			object{"cells": []any{cell, object{"row": "1", "col": "b"}, cell}},
			[]string{`E_DUPLICATE_COMPOSED_PK $.cells[2]: duplicate primary key in composed children at indices 0 and 2 {relation=CELLS, json_field=cells, pk=["1","a"]}`},
		},
		"two spellings of one instant": {
			object{"stamps": []any{object{"at": "2024-01-01T00:00:00Z"}, object{"at": "2024-01-01T00:00:00.000Z"}}},
			[]string{`E_DUPLICATE_COMPOSED_PK $.stamps[1]: duplicate primary key in composed children at indices 0 and 1 {relation=STAMPS, json_field=stamps, pk=["2024-01-01T00:00:00Z"]}`},
		},
		"past a child that is no object": {
			object{"lines": []any{line("a"), 5, line("a")}},
			[]string{
				"E_EDGE_SHAPE_MISMATCH $.lines[1]: composition child must be an object, got number {expected=object, got=number, relation=LINES, json_field=lines}",
				`E_DUPLICATE_COMPOSED_PK $.lines[2]: duplicate primary key in composed children at indices 0 and 2 {relation=LINES, json_field=lines, pk=["a"]}`,
			},
		},
		// A refused child has no key to compare.
		"two refused children": {
			object{"lines": []any{object{"n": "a", "qty": "x"}, object{"n": "a", "qty": "x"}}},
			[]string{
				`E_TYPE_MISMATCH $.lines[0].qty: property "qty": expected integer, got string {type=Line, property=qty, relation=LINES, json_field=lines}`,
				`E_TYPE_MISMATCH $.lines[1].qty: property "qty": expected integer, got string {type=Line, property=qty, relation=LINES, json_field=lines}`,
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			wantOutcome(t, v, "Doc", with(object{"id": "d"}, c.props), c.want...)
		})
	}

	inst, issues := outcome(t, v, "Doc", object{"id": "d", "notes": []any{object{"text": "x"}, object{"text": "x"}}})
	require.Empty(t, issues, "two children of a type with no key are told apart by their index")
	assert.Equal(t, []string{"Note[]", "Note[]"}, childrenOf(inst, "NOTES"))
}

// The relation in the details is the innermost one, stated once.
func TestValidateOne_AChildsIssueIsPlacedAtTheChild(t *testing.T) {
	t.Parallel()
	v := instance.NewValidator(loadSchema(t, "documents"))
	for name, c := range map[string]struct {
		props object
		want  []string
	}{
		"a child's property": {
			object{"lines": []any{line("a"), object{"n": 5}}},
			[]string{`E_TYPE_MISMATCH $.lines[1].n: property "n": expected string, got int {type=Line, property=n, relation=LINES, json_field=lines}`},
		},
		"a property the child leaves out": {
			object{"lines": []any{object{"qty": 1}}},
			[]string{`E_MISSING_REQUIRED $.lines[0]: missing required property "n" {type=Line, property=n, relation=LINES, json_field=lines}`},
		},
		"a child's invariant": {
			object{"parcels": []any{object{"id": "a", "grams": 1}, object{"id": "b", "grams": -1}, object{"id": "c"}}},
			[]string{
				"E_INVARIANT_FAIL $.parcels[1]: next {type=Parcel, invariant=next, relation=PARCELS, json_field=parcels}",
				`E_EVAL_ERROR $.parcels[2]: invariant "next": + takes two numbers, two strings or two lists, and its operands are nil and an integer {type=Parcel, invariant=next, relation=PARCELS, json_field=parcels}`,
			},
		},
		"a grandchild's field": {
			object{"lines": []any{object{"n": "a", "item": []any{object{"id": "i", "bogus": 1}}}}},
			[]string{`E_UNKNOWN_FIELD $.lines[0].item[0].bogus: unknown field "bogus" {type=Item, field=bogus, relation=ITEM, json_field=item}`},
		},
		"a child's composition of the wrong shape": {
			object{"lines": []any{object{"n": "a", "item": 5}}},
			[]string{`E_EDGE_SHAPE_MISMATCH $.lines[0].item: composition "ITEM": expected array, got number {expected=array, got=number, relation=ITEM, json_field=item}`},
		},
		"two children of a child's (one) composition": {
			object{"lines": []any{object{"n": "a", "item": []any{object{"id": "i"}, object{"id": "j"}}}}},
			[]string{`E_DUPLICATE_COMPOSED_PK $.lines[0].item: composition "ITEM": (one) cardinality violated, got 2 children {expected=1 child, got=2 children, relation=ITEM, json_field=item}`},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			wantOutcome(t, v, "Doc", with(object{"id": "d"}, c.props), c.want...)
		})
	}
}

func TestValidateOne_AnAbsentRequiredCompositionIsReportedBesideItsSiblingsIssue(t *testing.T) {
	t.Parallel()
	v := instance.NewValidator(loadSchema(t, "documents"))
	wantOutcome(t, v, "Book", object{"id": "b", "head": []any{object{"n": 5}}},
		`E_UNRESOLVED_REQUIRED_COMPOSITION $: missing required composition "PAGES" {reason=absent, relation=PAGES, json_field=pages}`,
		`E_TYPE_MISMATCH $.head[0].n: property "n": expected string, got int {type=Line, property=n, relation=HEAD, json_field=head}`)
}

// The .ys reader refuses a document nested past the same bound.
func TestValidateOne_ACompositionPastTheDepthLimitIsRefused(t *testing.T) {
	t.Parallel()
	require.Equal(t, 32, instance.MaxComposedDepth)
	v := instance.NewValidator(loadSchema(t, "documents"))
	// tree nests depth levels of children under a root.
	tree := func(depth int) object {
		kids := []any{}
		for d := depth; d >= 1; d-- {
			kids = []any{object{"n": strconv.Itoa(d), "kids": kids}}
		}
		return object{"id": "t", "kids": kids}
	}
	inst, issues := outcome(t, v, "Tree", tree(32))
	require.Empty(t, issues)
	depth, kids := 0, slices.Collect(inst.Composed("KIDS"))
	for len(kids) > 0 {
		depth++
		kids = slices.Collect(kids[0].Composed("KIDS"))
	}
	assert.Equal(t, 32, depth)

	wantOutcome(t, v, "Tree", tree(33), "E_COMPOSITION_DEPTH_EXCEEDED $."+strings.Repeat("kids[0].", 32)+
		`kids: composition "KIDS": composed nesting depth 33 exceeds limit 32 {depth=33, relation=KIDS, json_field=kids}`)
}

// A child's path is its parent's, extended by the field and the index.
func TestValidateOne_AChildsProvenanceFollowsItsParents(t *testing.T) {
	t.Parallel()
	v := instance.NewValidator(loadSchema(t, "documents"))
	props := object{"id": "d", "lines": []any{line("a"), object{"n": "b", "item": []any{object{"id": "i"}}}}}
	span := location.Span{
		Source: yammmtest.Must(location.NewSourceID("data.json")),
		Start:  location.Position{Line: 3, Column: 5, Offset: 20},
		End:    location.Position{Line: 3, Column: 9, Offset: 24},
	}
	for _, c := range []struct {
		parent         instance.Provenance
		source         string
		child, nested  path.Path
		span           location.Span
		withProvenance bool
	}{
		{instance.Provenance{}, "", path.Root, path.Root, location.Span{}, false},
		{
			instance.NewProvenance("data.json", path.Root.Key("Doc").Index(4), span), "data.json",
			path.Root.Key("Doc").Index(4).Key("lines").Index(1), path.Root.Key("Doc").Index(4).Key("lines").Index(1).Key("item").Index(0), span, true,
		},
	} {
		inst, issues := outcomeRaw(t, v, "Doc", instance.RawInstance{Properties: props, Provenance: c.parent})
		require.Empty(t, issues)
		lines := slices.Collect(inst.Composed("LINES"))
		require.Len(t, lines, 2)
		items := slices.Collect(lines[1].Composed("ITEM"))
		require.Len(t, items, 1)
		for child, want := range map[instance.ValidInstance]path.Path{lines[1]: c.child, items[0]: c.nested} {
			at := child.Provenance()
			assert.Equal(t, c.withProvenance, !at.IsZero())
			assert.Equal(t, c.source, at.SourceName())
			assert.Equal(t, want, at.Path())
			assert.Equal(t, c.span, at.Span())
		}
	}
}

// A composition's target is the type its declaring schema names, and a child's type name is the entry
// schema's tag for that type. The entry has no alias for base, and declares an Item of its own with no key.
func TestValidateOne_AChildsTypeIsResolvedWhereItIsDeclared(t *testing.T) {
	t.Parallel()
	v := instance.NewValidator(loadGeo(t))

	inst, issues := outcome(t, v, "common.Region", object{"id": "r", "name": "n", "cells": []any{object{"id": "c1"}}})
	require.Empty(t, issues)
	assert.Equal(t, []string{`base#Cell["c1"]`}, childrenOf(inst, "CELLS"))

	for typeName, props := range map[string]object{"City": {"code": "c"}, "common.Box": {"id": "b"}} {
		inst, issues := outcome(t, v, typeName, with(props, object{"holds": []any{object{"sku": "s1"}, object{"sku": "s2"}}}))
		require.Empty(t, issues)
		assert.Equal(t, []string{`common.Item["s1"]`, `common.Item["s2"]`}, childrenOf(inst, "HOLDS"), typeName)
		wantOutcome(t, v, typeName, with(props, object{"holds": []any{object{"sku": "s1"}, object{"sku": "s1"}}}),
			`E_DUPLICATE_COMPOSED_PK $.holds[1]: duplicate primary key in composed children at indices 0 and 1 {relation=HOLDS, json_field=holds, pk=["s1"]}`)
	}
}
