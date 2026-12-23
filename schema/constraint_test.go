package schema_test

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

const (
	minInt64 = "-9223372036854775808"
	maxInt64 = "9223372036854775807"
	tooBig   = "9223372036854775808"
	maxFloat = "1.7976931348623157e308"

	// constraintNames declares the datatypes the constraint tables name.
	constraintNames = `
type Name = String[1, 100]
type Title = String[1, 100]
type Age = Integer[0, 150]
type AdultAge = Integer[18, 150]
type Status = Enum["active", "inactive", "pending"]
type State = Enum["pending", "active", "inactive"]
type Zip = Pattern["^[0-9]{5}$"]
type Tags = List<String>
type Edge = String[0, _]
type Flag = Boolean
type At = Timestamp
type On = Date
type Key = UUID
`
	targetB = "type B {\n\tid String primary\n}\n"
)

const openTypeTAtP = "type T {\n\tid String primary\n\tp "

// constraintOf returns the constraint of a property declared as declared, which may name a datatype of
// constraintNames.
func constraintOf(t *testing.T, declared string) schema.Constraint {
	t.Helper()
	s := loadOK(t, "schema \"s\"\n"+constraintNames+openTypeTAtP+declared+"\n}\n")
	ty, _ := s.Type("T")
	p, ok := ty.Property("p")
	require.True(t, ok)
	return p.Constraint()
}

// redeclares declares a type that declares again the member its supertype declares.
func redeclares(parent, child string) string {
	return targetB + "abstract type P {\n\t" + parent + "\n}\n" +
		"type C extends P {\n\tid String primary\n\t" + child + "\n}\n"
}

// inherits declares a type that extends one supertype for each member, in order.
func inherits(members ...string) string {
	var b strings.Builder
	b.WriteString(targetB)
	names := make([]string, len(members))
	for i, m := range members {
		names[i] = fmt.Sprintf("M%d", i+1)
		fmt.Fprintf(&b, "abstract type %s {\n\t%s\n}\n", names[i], m)
	}
	return b.String() + extends(strings.Join(names, ", "))
}

func extends(supers string) string {
	return "type C extends " + supers + " {\n\tid String primary\n}\n"
}

// link declares a relation to B with the given edge properties.
func link(properties string) string { return "--> LINK (one) B { " + properties + " }" }

func linkW(constraint string) string { return link("w " + constraint) }

func TestConstraintKind_String(t *testing.T) {
	t.Parallel()
	for i, want := range []string{
		"ConstraintKind(0)", "String", "Integer", "Float", "Boolean", "Timestamp", "Date", "UUID", "Enum",
		"Pattern", "Vector", "List", "Alias", "ConstraintKind(13)",
	} {
		assert.Equal(t, want, schema.ConstraintKind(i).String())
	}
}

// Enum and pattern values hold the characters Go's %q writes as escapes no yammm literal accepts: a bell, a
// vertical tab, a tag character, a NUL.
func TestConstraint_PrintsSourceTheLoaderReadsBack(t *testing.T) {
	t.Parallel()
	const asDeclared = ""
	for _, tt := range []struct {
		declared string
		kind     schema.ConstraintKind
		printed  string
	}{
		{"String", schema.ConstraintString, asDeclared},
		{"String[1, 100]", schema.ConstraintString, asDeclared},
		{"String[1, _]", schema.ConstraintString, asDeclared},
		{"String[_, 100]", schema.ConstraintString, asDeclared},
		{"String[3, 3]", schema.ConstraintString, asDeclared},
		{"Integer", schema.ConstraintInteger, asDeclared},
		{"Integer[-5, 100]", schema.ConstraintInteger, asDeclared},
		{"Integer[0, _]", schema.ConstraintInteger, asDeclared},
		{"Integer[_, 0]", schema.ConstraintInteger, asDeclared},
		{"Integer[5, 5]", schema.ConstraintInteger, asDeclared},
		{"Float", schema.ConstraintFloat, asDeclared},
		{"Float[0.0, _]", schema.ConstraintFloat, "Float[0, _]"},
		{"Float[_, 100.5]", schema.ConstraintFloat, asDeclared},
		{"Float[1.5, 1.5]", schema.ConstraintFloat, asDeclared},
		{"Float[-10.25, 10.25]", schema.ConstraintFloat, asDeclared},
		{"Float[1.0e10, 1.0e15]", schema.ConstraintFloat, "Float[10000000000, 1000000000000000]"},
		{"Float[0.123456789, 0.987654321]", schema.ConstraintFloat, asDeclared},
		{"Boolean", schema.ConstraintBoolean, asDeclared},
		{"Timestamp", schema.ConstraintTimestamp, asDeclared},
		{"Date", schema.ConstraintDate, asDeclared},
		{"UUID", schema.ConstraintUUID, asDeclared},
		{`Enum["a", "b"]`, schema.ConstraintEnum, asDeclared},
		{`Enum["a\x07b", "c\x0bd", "e\xf3\xa0\x80\x81f", "q\"\\", "n\0l", "x\ny"]`, schema.ConstraintEnum, `Enum["a\u0007b", "c\u000Bd", "e\xF3\xA0\x80\x81f", "q\"\\", "n\0l", "x\ny"]`},
		{`Pattern["^hello"]`, schema.ConstraintPattern, asDeclared},
		{`Pattern[""]`, schema.ConstraintPattern, asDeclared},
		{`Pattern[" a "]`, schema.ConstraintPattern, asDeclared},
		{`Pattern["^\x07[a-z]\\d\x0b\xf3\xa0\x80\x81$"]`, schema.ConstraintPattern, `Pattern["^\u0007[a-z]\\d\u000B\xF3\xA0\x80\x81$"]`},
		{"Vector[1]", schema.ConstraintVector, asDeclared},
		{"Vector[65536]", schema.ConstraintVector, asDeclared},
		{"List<String>", schema.ConstraintList, asDeclared},
		{"List<String[_, 6]>[1, 5]", schema.ConstraintList, asDeclared},
		{"List<String>[2, 2]", schema.ConstraintList, asDeclared},
		{"List<List<String>[1, _]>[_, 5]", schema.ConstraintList, asDeclared},
		{"List<List<List<Integer[0, 9]>[1, 2]>>[1, 5]", schema.ConstraintList, asDeclared},
		{"List<Name>[1, 3]", schema.ConstraintList, asDeclared},
		{"Name", schema.ConstraintAlias, asDeclared},
	} {
		t.Run(tt.declared, func(t *testing.T) {
			t.Parallel()
			want := tt.printed
			if want == asDeclared {
				want = tt.declared
			}
			c := constraintOf(t, tt.declared)
			assert.Equal(t, tt.kind, c.Kind())
			assert.Equal(t, want, c.String())
			assert.Equal(t, c, constraintOf(t, c.String()))
			assert.NoError(t, schema.CheckConstraint(c))
		})
	}
}

// Doubling the depth adds a few of the builder's growth allocations, where a string per level would add one
// allocation per level.
func TestListConstraint_StringIsLinearInDepth(t *testing.T) {
	raceskip.Skip(t)
	allocs := func(depth int) float64 {
		c := constraintOf(t, strings.Repeat("List<", depth)+"String"+strings.Repeat(">[1, 9]", depth))
		return testing.AllocsPerRun(20, func() { _ = c.String() })
	}
	assert.LessOrEqual(t, allocs(800), allocs(400)+4)
}

func TestConstraint_AnswersTheBoundsItsSourceStates(t *testing.T) {
	t.Parallel()
	type bounds struct {
		lo    any
		hasLo bool
		hi    any
		hasHi bool
	}
	const none = int64(0)
	for declared, want := range map[string]bounds{
		"String":                       {none, false, none, false},
		"String[5, 100]":               {int64(5), true, int64(100), true},
		"String[0, 10]":                {none, false, int64(10), true},
		"Integer":                      {none, false, none, false},
		"Integer[10, 100]":             {int64(10), true, int64(100), true},
		"Integer[" + minInt64 + ", 5]": {none, false, int64(5), true},
		"Float":                        {0.0, false, 0.0, false},
		"Float[1.5, 10.5]":             {1.5, true, 10.5, true},
		"Float[-" + maxFloat + ", " + maxFloat + "]": {0.0, false, 0.0, false},
		"List<String>":                      {none, false, none, false},
		"List<Age>[1, 3]":                   {int64(1), true, int64(3), true},
		"List<Age>[2, _]":                   {int64(2), true, none, false},
		"List<Age>[_, 4]":                   {none, false, int64(4), true},
		"List<String>[0, " + maxInt64 + "]": {none, false, none, false},
	} {
		t.Run(declared, func(t *testing.T) {
			t.Parallel()
			var got bounds
			switch c := constraintOf(t, declared).(type) {
			case schema.StringConstraint:
				got.lo, got.hasLo = c.MinLen()
				got.hi, got.hasHi = c.MaxLen()
			case schema.IntegerConstraint:
				got.lo, got.hasLo = c.Min()
				got.hi, got.hasHi = c.Max()
			case schema.FloatConstraint:
				got.lo, got.hasLo = c.Min()
				got.hi, got.hasHi = c.Max()
			case schema.ListConstraint:
				got.lo, got.hasLo = c.MinLen()
				got.hi, got.hasHi = c.MaxLen()
			}
			assert.Equal(t, want, got)
		})
	}
}

func TestConstraint_AnswersItsOtherArguments(t *testing.T) {
	t.Parallel()
	assert.Equal(t, 256, constraintOf(t, "Vector[256]").(schema.VectorConstraint).Dimension())

	length := constraintOf(t, "String[1, 100]")
	name := constraintOf(t, "Name").(schema.AliasConstraint)
	assert.Equal(t, "Name", name.DataTypeName())
	assert.Equal(t, length, name.Resolved())
	assert.Equal(t, length, schema.ResolveAlias(name))
	assert.Equal(t, length, schema.ResolveAlias(length))
	assert.Equal(t, length, constraintOf(t, "List<String[1, 100]>").(schema.ListConstraint).Element())
	assert.Equal(t, name, constraintOf(t, "List<Name>").(schema.ListConstraint).Element())
}

// Two options that differ only in case, or only in Unicode normalization, are two options.
func TestEnumConstraint_HoldsItsOptionsByTheirBytes(t *testing.T) {
	t.Parallel()
	options := []string{"a", "A", "\xc3\xa9", "e\xcc\x81"}
	enum := constraintOf(t, `Enum["`+strings.Join(options, `", "`)+`"]`).(schema.EnumConstraint)
	assert.Equal(t, options, enum.Values())
	enum.Values()[0] = "changed"
	assert.Equal(t, options, enum.Values())
}

// A property declared again in a subtype loads only when its constraint narrows the inherited one. The child
// is required and the parent is not, so the two are never equal and the narrowing alone decides.
func TestConstraint_Narrows(t *testing.T) {
	t.Parallel()
	type row struct {
		parent, child string
		narrows       bool
	}
	rows := []row{
		{"String", "String", true},
		{"String", "String[5, 50]", true},
		{"String[1, 100]", "String[1, 100]", true},
		{"String[1, 100]", "String[5, 100]", true},
		{"String[1, 100]", "String[1, 50]", true},
		{"String[1, 100]", "String[5, 50]", true},
		{"String[1, _]", "String[1, 100]", true},
		{"String[5, 100]", "String[1, 100]", false},
		{"String[1, 100]", "String[1, 200]", false},
		{"String[1, 100]", "String[1, _]", false},
		{"String[1, 100]", "String", false},
		{"String", "Integer", false},

		{"Integer", "Integer", true},
		{"Integer", "Integer[0, 100]", true},
		{"Integer[0, 100]", "Integer[0, 100]", true},
		{"Integer[0, 100]", "Integer[10, 100]", true},
		{"Integer[0, 100]", "Integer[0, 50]", true},
		{"Integer[0, _]", "Integer[0, 100]", true},
		{"Integer[10, 100]", "Integer[0, 100]", false},
		{"Integer[0, 100]", "Integer[0, 200]", false},
		{"Integer[0, 100]", "Integer[_, 100]", false},
		{"Integer", "Float", false},

		{"Float", "Float", true},
		{"Float", "Float[0.0, 100.0]", true},
		{"Float[0.0, 100.0]", "Float[10.0, 100.0]", true},
		{"Float[0.0, 100.0]", "Float[0.0, 50.0]", true},
		{"Float[10.0, 100.0]", "Float[0.0, 100.0]", false},
		{"Float[0.0, 100.0]", "Float[0.0, 200.0]", false},
		{"Float", "Integer", false},

		{`Enum["a", "b", "c"]`, `Enum["c", "b", "a"]`, true},
		{`Enum["a", "b", "c"]`, `Enum["a", "c"]`, true},
		{`Enum["a", "b"]`, `Enum["a", "b", "c"]`, false},
		{`Enum["a", "b"]`, `Enum["x", "y"]`, false},
		{`Enum["a", "b"]`, "String", false},

		{`Pattern["^a"]`, `Pattern["^a"]`, true},
		{`Pattern["^a"]`, `Pattern["^b"]`, false},
		{"Vector[128]", "Vector[128]", true},
		{"Vector[128]", "Vector[256]", false},

		{"List<String>", "List<String>", true},
		{"List<String>", "List<String>[1, 10]", true},
		{"List<String>[0, 100]", "List<String>[1, 50]", true},
		{"List<String>[1, 10]", "List<String>[1, 5]", true},
		{"List<String>[1, 10]", "List<String>[2, 10]", true},
		{"List<String>[5, 10]", "List<String>[1, 10]", false},
		{"List<String>[1, 5]", "List<String>[1, 10]", false},
		{"List<String>[_, 10]", "List<String>", false},
		{"List<String>", "List<String[1, 50]>", true},
		{"List<String[1, 50]>", "List<String>", false},
		{"List<String>", "List<Integer>", false},
		{"List<String>", "String", false},
		{"List<String>", "Tags", true},

		{"Age", "Integer[18, 150]", true},
		{"AdultAge", "Integer[0, 150]", false},
		{"Integer[0, 150]", "AdultAge", true},
		{"Age", "AdultAge", true},
		{"AdultAge", "Age", false},
		{"Status", `Enum["active", "inactive"]`, true},
		{"Zip", `Pattern["^[0-9]{5}$"]`, true},
	}
	// A kind with no argument narrows to itself alone, named or not.
	kinds := [][2]string{{"Boolean", "Flag"}, {"Timestamp", "At"}, {"Date", "On"}, {"UUID", "Key"}}
	for _, a := range kinds {
		for _, b := range kinds {
			rows = append(rows, row{a[0], b[0], a == b}, row{a[0], b[1], a == b})
		}
	}
	for _, tt := range rows {
		t.Run(tt.parent+" to "+tt.child, func(t *testing.T) {
			t.Parallel()
			want := map[diagnostic.Code]int{}
			if !tt.narrows {
				want[schema.E_PROPERTY_CONFLICT] = 1
			}
			wantCounts(t, issuesOf(t, constraintNames+redeclares("x "+tt.parent, "x "+tt.child+" required")), want)
		})
	}
}

// An edge property does not narrow, so a relation declared again in a subtype collides unless the two are
// equal. An edge property of type List or Vector is refused as well.
func TestConstraint_Equal(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		a, b  string
		equal bool
	}{
		{"String[1, 100]", "String[1, 100]", true},
		{"String[1, 100]", "String[1, 200]", false},
		{"String", "Integer", false},
		{"Integer[10, 100]", "Integer[10, 100]", true},
		{"Integer[10, 100]", "Integer[20, 100]", false},
		{"Integer[10, 100]", "Integer[10, 200]", false},
		{"Float[1.5, 10.5]", "Float[1.5, 10.5]", true},
		{"Float[1.5, 10.5]", "Float[2.0, 10.5]", false},
		{"Boolean", "Boolean", true},
		{"Boolean", "String", false},
		{"Timestamp", "Timestamp", true},
		{"Date", "Date", true},
		{"Date", "Timestamp", false},
		{"UUID", "UUID", true},
		{"UUID", "String", false},
		{`Enum["a", "b", "c"]`, `Enum["c", "b", "a"]`, true},
		{`Enum["a", "b"]`, `Enum["a", "c"]`, false},
		{`Enum["a", "b", "c"]`, `Enum["a", "b"]`, false},
		{`Pattern["^a"]`, `Pattern["^a"]`, true},
		{`Pattern["^a"]`, `Pattern["^b"]`, false},
		{"Name", "String[1, 100]", true},
		{"Name", "Title", true},
		{"Name", "String", false},
		{"Status", "State", true},
		{"State", `Enum["active", "inactive", "pending"]`, true},
		{"Zip", `Pattern["^[0-9]{5}$"]`, true},
		{"Vector[3]", "Vector[3]", true},
		{"Vector[3]", "Vector[4]", false},
		{"List<String>", "List<String>", true},
		{"List<String>[1, 5]", "List<String>[1, 5]", true},
		{"List<String>[1, 5]", "List<String>[1, 10]", false},
		{"List<String>[1, 5]", "List<String>[2, 5]", false},
		{"List<String>", "List<Integer>", false},
		{"List<String>", "Tags", true},
	} {
		t.Run(tt.a+" and "+tt.b, func(t *testing.T) {
			t.Parallel()
			want := map[diagnostic.Code]int{}
			if !tt.equal {
				want[schema.E_RELATION_COLLISION] = 1
			}
			if strings.HasPrefix(tt.a, "List") || strings.HasPrefix(tt.a, "Vector") {
				want[schema.E_INVALID_EDGE_PROPERTY_TYPE] = 2
			}
			wantCounts(t, issuesOf(t, constraintNames+redeclares(linkW(tt.a), linkW(tt.b))), want)
			wantCounts(t, issuesOf(t, constraintNames+redeclares(linkW(tt.b), linkW(tt.a))), want)
		})
	}
}

// A bound equal to its domain's edge admits every value the unbounded constraint admits, so the two are one
// constraint.
func TestLoad_ABoundAtItsDomainsEdgeIsNoBound(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ edge, plain, printed string }{
		{"String[0, _]", "String", "String"},
		{"String[_, " + maxInt64 + "]", "String", "String"},
		{"String[0, 10]", "String[_, 10]", "String[_, 10]"},
		{"Integer[" + minInt64 + ", _]", "Integer", "Integer"},
		{"Integer[_, " + maxInt64 + "]", "Integer", "Integer"},
		{"Integer[" + minInt64 + ", " + maxInt64 + "]", "Integer", "Integer"},
		{"Float[-" + maxFloat + ", _]", "Float", "Float"},
		{"Float[_, " + maxFloat + "]", "Float", "Float"},
		{"List<String>[0, _]", "List<String>", "List<String>"},
		{"List<String>[_, " + maxInt64 + "]", "List<String>", "List<String>"},
		{"List<List<String>[0, 3]>", "List<List<String>[_, 3]>", "List<List<String>[_, 3]>"},
		{"Edge", "String", "Edge"},
		{"Float[-0.0, 5.0]", "Float[0.0, 5.0]", "Float[0, 5]"},
	} {
		t.Run(tt.edge, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.printed, constraintOf(t, tt.edge).String())
			wantCounts(t, issuesOf(t, constraintNames+redeclares("x "+tt.edge, "x "+tt.plain)), nil)
			wantCounts(t, issuesOf(t, constraintNames+redeclares("x "+tt.plain, "x "+tt.edge)), nil)
			hash := func(c string) string {
				return schema.StructuralHash(loadOK(t, "schema \"s\"\ntype Edge = String[0, _]\ntype C {\n\tid String primary\n\tx "+c+"\n}\n"))
			}
			assert.Equal(t, hash(tt.plain), hash(tt.edge))
		})
	}
}

// The argument next to each refused one loads in [TestConstraint_PrintsSourceTheLoaderReadsBack].
func TestLoad_RefusesAnArgumentOutOfRange(t *testing.T) {
	t.Parallel()
	for declared, want := range map[string]string{
		"Vector[0]":     "vector dimensions must be at least 1 (got 0)",
		"Vector[65537]": "vector dimensions exceed maximum of 65536 (got 65537)",
		`Enum["a"]`:     "enum must have at least two values (got 1)",
		"Integer[5, 1]": "integer bounds inverted: min 5 > max 1",
	} {
		for _, body := range []string{
			openTypeTAtP + declared + "\n}\n",
			"type D = " + declared + "\ntype T {\n\tid String primary\n\tp D\n}\n",
			"type D = " + declared + "\ntype T {\n\tid String primary\n\tp List<D>\n}\n",
		} {
			res := issuesOf(t, body)
			wantCounts(t, res, map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1})
			for issue := range res.Issues() {
				assert.Equal(t, want, issue.Message(), body)
			}
		}
	}
}

func TestLoad_RefusesADatatypeThatNamesNoConstraint(t *testing.T) {
	t.Parallel()
	wantCounts(t, issuesOf(t, "type Wides = List<Nope>\n"+targetB), map[diagnostic.Code]int{schema.E_UNKNOWN_TYPE: 1})
	require.Error(t, diagnostictest.Err(issuesOf(t, "type A = Integer\ntype D = A\n"+targetB)), "a datatype declared as another alone")
}

// The E_SYNTAX is the one diagnostic, since no later check reads what the parser drops with the bracket.
func TestLoad_TimestampTakesNoFormat(t *testing.T) {
	t.Parallel()
	for _, body := range []string{
		"type T {\n\tid String primary\n\tt Timestamp[\"2006-01-02\"]\n}\n",
		"type T {\n\tid String primary\n\tt Timestamp[\"2006-01-02T15:04:05Z07:00\"]\n}\n",
		"type D = Timestamp[\"2006-01-02\"]\n" + targetB,
		"type T {\n\tid String primary\n\tl List<Timestamp[\"2006-01-02\"]>\n}\n",
		targetB + openTypeT + linkW("Timestamp[\"2006-01-02\"]") + "\n}\n",
	} {
		res := issuesOf(t, body)
		wantCounts(t, res, map[diagnostic.Code]int{schema.E_SYNTAX: 1})
		for issue := range res.Issues() {
			assert.True(t, strings.HasPrefix(issue.Message(), `unexpected token "["`), "%s\n%s", issue.Message(), body)
		}
	}
}

// The zero values are the constraints a caller can build.
func TestCheckConstraint_RefusesWhatNoSchemaHolds(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		c    schema.Constraint
		want string
	}{
		{nil, "schema: no constraint"},
		{schema.EnumConstraint{}, "schema: enum must have at least two values (got 0)"},
		{schema.PatternConstraint{}, "schema: pattern constraint needs a pattern"},
		{schema.VectorConstraint{}, "schema: vector dimensions must be between 1 and 65536 (got 0)"},
		{schema.ListConstraint{}, "schema: list has no element constraint"},
		{schema.AliasConstraint{}, `schema: datatype reference "" is not one a .yammm source can write; a reference is a datatype name, or an import alias, a dot and a datatype name`},
		{&schema.StringConstraint{}, "schema: a constraint of Go type *schema.StringConstraint is none this package constructs"},
	} {
		require.EqualError(t, schema.CheckConstraint(tt.c), tt.want)
	}
	for _, c := range []schema.Constraint{
		schema.StringConstraint{},
		schema.IntegerConstraint{},
		schema.FloatConstraint{},
		schema.BooleanConstraint{},
		schema.TimestampConstraint{},
		schema.DateConstraint{},
		schema.UUIDConstraint{},
	} {
		require.NoError(t, schema.CheckConstraint(c))
		assert.Equal(t, constraintOf(t, c.String()), c)
	}
	assert.Equal(t, "Pattern[]", schema.PatternConstraint{}.String())
	assert.Empty(t, schema.PatternConstraint{}.Pattern())
	assert.False(t, schema.PatternConstraint{}.MatchString(""))
	assert.Equal(t, "List<>", schema.ListConstraint{}.String())
}

func TestCheckConstraint_AcceptingAllocatesNothing(t *testing.T) {
	raceskip.Skip(t)
	options := make([]string, 40)
	for i := range options {
		options[i] = fmt.Sprintf("%q", fmt.Sprintf("option-%02d", i))
	}
	wide := "Enum[" + strings.Join(options, ", ") + "]"
	for _, declared := range []string{
		wide, "List<" + wide + ">", "Status", "List<Status>", "String[1, 64]", "Float[0.5, 2.5]", "Timestamp",
		"List<List<Integer[1, 5]>>",
	} {
		c := constraintOf(t, declared)
		assert.Zero(t, testing.AllocsPerRun(100, func() { _ = schema.CheckConstraint(c) }), declared)
	}
}

const patternLoadSource = `schema "patterns"

type Zip = Pattern["^[0-9]{5}$"]
type Zips = List<Zip>[1, 3]

type Site {
	id String primary
	code Pattern["^[A-Z]{2}-[0-9]+$"]
	search Pattern["b"]
	first Pattern["a|ab"]
	fold Pattern["(?i)hello"]
	class Pattern["^[\\p{Greek}\\d]+$"]
	escaped Pattern["^\\x{1F600}\\Q.*\\E$"]
	lazy Pattern["a+?"]
	zip Zip
	zips Zips
	nested List<List<Pattern["^x"]>>
	--> NEAR (many) Site {
		note Pattern["^n"]
	}
}
`

var patternLoadValues = []string{"", "a", "ab", "aab", "b", "NY-12", "ny-12", "HeLLo", "αβγ9", "😀.*", "12345", "123456", "xab", "n"}

func patternOf(t *testing.T, c schema.Constraint) schema.PatternConstraint {
	t.Helper()
	for {
		switch held := schema.ResolveAlias(c).(type) {
		case schema.PatternConstraint:
			return held
		case schema.ListConstraint:
			c = held.Element()
		default:
			require.FailNow(t, "no Pattern", "%s", c)
		}
	}
}

func TestLoad_HoldsThePatternItsSourceStates(t *testing.T) {
	s, err := schema.LoadString(t.Context(), patternLoadSource, "patterns.yammm")
	require.NoError(t, err)
	site, _ := s.Type("Site")
	near, _ := site.Relation("NEAR")
	note, _ := near.Property("note")

	var b strings.Builder
	record := func(name string, c schema.Constraint) {
		p := patternOf(t, c)
		fmt.Fprintf(&b, "%s: %s as %s\n", name, c, p)
		fmt.Fprintf(&b, "\tCheckConstraint: %v\n", schema.CheckConstraint(c))
		re := regexp.MustCompile(p.Pattern())
		var answers []string
		for _, v := range patternLoadValues {
			answers = append(answers, fmt.Sprintf("%t:%q", p.MatchString(v), re.FindString(v)))
		}
		fmt.Fprintf(&b, "\t%q: %s\n", re, strings.Join(answers, " "))
	}
	for p := range site.AllProperties() {
		if p.Name() != "id" {
			record(p.Name(), p.Constraint())
		}
	}
	record("NEAR.note", note.Constraint())
	for dt := range s.DataTypes() {
		record("type "+dt.Name(), dt.Constraint())
	}
	fmt.Fprintf(&b, "structural hash: %s\n", schema.StructuralHash(s))
	yammmtest.Golden(t, "pattern_load", []byte(b.String()))
}

// The verdict against a definition of the same kind is withheld when the argument its author wrote could make
// the two agree. Every other verdict is judged by the kind and the arguments it kept.
func TestLoad_ARefusedArgumentWithholdsOnlyTheVerdictItDecides(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		body string
		want map[diagnostic.Code]int
	}{
		"a Float max past the range": {
			redeclares("x Float[0.0, 5.0]", "x Float[1.0, 1.0e999]"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1},
		},
		"a Float maximum at the domain's edge beside a refused minimum": {
			redeclares("x Float[0.0, 1.0]", "x Float[-1.0e999, 1.7976931348623157e308]"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"a Float min past the range": {
			redeclares("x Float[0.0, 5.0]", "x Float[1.0e999, 3.0]"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1},
		},
		"a List element's maximum left unbounded beside a refused minimum": {
			redeclares("x List<Integer[0, 5]>", "x List<Integer["+tooBig+", _]>"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"a List length max past the range": {
			redeclares("x List<String>[1, 5]", "x List<String>[2, "+tooBig+"]"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1},
		},
		"a List length maximum left unbounded beside a refused minimum": {
			redeclares("x List<Integer>[1, 3]", "x List<Integer>["+tooBig+", _]"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"a List of Vectors with a length refused, against a List of another dimension": {
			redeclares("x List<Vector[4]>", "x List<Vector[3]>["+tooBig+", 5]"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"a List of a Vector whose dimension is out of range, against a List of another element": {
			inherits("x List<Integer>[10, _]", "x List<Vector[0]>[1, 5]"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"a List of a Vector whose dimension is out of range, against another kind": {
			redeclares("x Integer", "x List<Vector[0]>"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"a List of unknown element whose lengths the subtype's refused minimum could meet": {
			redeclares("x List<Nope>[2, 5]", "x List<String>["+tooBig+", 5]"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_UNKNOWN_TYPE: 1},
		},
		"a List whose element lost a bound, apart from the other parent's element by the bound it kept": {
			inherits("x List<Integer["+tooBig+", 5]>", "x List<Integer[10, 20]>"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"a List whose element lost a bound, on the subtype": {
			redeclares("x List<Integer>", "x List<Integer["+tooBig+", 3]>"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1},
		},
		"a List whose element lost a bound, sharing values with the other parent's element by the bound it kept": {
			inherits("x List<Integer["+tooBig+", 15]>", "x List<Integer[10, 20]>"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1},
		},
		"a List whose kept length max lies beyond the supertype's": {
			redeclares("x List<Integer>[1, 3]", "x List<Integer>["+tooBig+", 10]"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"a String length max past the range": {
			redeclares("x String[1, 5]", "x String[2, "+tooBig+"]"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1},
		},
		"a String length min past the range": {
			redeclares("x String[1, 5]", "x String["+tooBig+", 3]"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1},
		},
		"a String whose kept length lies beyond the supertype's": {
			redeclares("x String[1, 5]", "x String["+tooBig+", 8]"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"a Vector dimension out of range, against a Vector": {
			redeclares("x Vector[3]", "x Vector[0]"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1},
		},
		"a Vector dimension out of range, against another kind": {
			redeclares("x Integer", "x Vector[0]"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"a Vector dimension past the maximum, in the first of two parents": {
			inherits("x Vector[65537]", "x Vector[3]"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1},
		},
		"a Vector dimension that does not parse, against a Vector": {
			redeclares("x Vector[3]", "x Vector["+tooBig+"]"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1},
		},
		"a kept max beyond the supertype's, on the subtype": {
			redeclares("x Integer[0, 5]", "x Integer["+tooBig+", 10]"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"a kept min below the supertype's, on the subtype": {
			redeclares("x Float[1.0, 5.0]", "x Float[0.5, 1.0e999]"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"a maximum at the domain's edge beside a refused minimum, against a bounded supertype": {
			redeclares("x Integer[0, 5]", "x Integer["+tooBig+", 9223372036854775807]"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"a maximum left unbounded beside a refused minimum, against a bounded supertype": {
			redeclares("x Integer[0, 5]", "x Integer["+tooBig+", _]"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"a minimum left unbounded beside a refused maximum, against a bounded supertype": {
			redeclares("x Integer[0, 5]", "x Integer[_, "+tooBig+"]"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"a pattern that does not compile, in the first of two parents": {
			inherits(`x Pattern["("]`, `x Pattern["a"]`),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1},
		},
		"a pattern that does not compile, in the second of two parents": {
			inherits(`x Pattern["a"]`, `x Pattern["("]`),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1},
		},
		"a pattern that does not compile, on the subtype": {
			redeclares(`x Pattern["a"]`, `x Pattern["("]`),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1},
		},
		"a refused List element against an element of another kind": {
			redeclares("x List<String>", "x List<Integer["+tooBig+", 3]>"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"a refused bound against another kind": {
			redeclares("x String", "x Integer["+tooBig+", 3]"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"a refused bound against another kind, in two parents": {
			inherits("x Integer["+tooBig+", 3]", "x String"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"a refused bound in one parent's key, the other parent's property no key": {
			inherits("x String[1, "+tooBig+"] primary", "x String[1, 5]"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"a refused bound that widens a required property to an optional one": {
			redeclares("x Integer[0, 5] required", "x Integer["+tooBig+", 3]"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"a refused minimum beside a kept maximum inside the supertype's": {
			redeclares("x Integer[0, 5]", "x Integer["+tooBig+", 3]"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1},
		},
		"a supertype's kept max below the subtype's": {
			redeclares("x Integer["+tooBig+", 3]", "x Integer[1, 10]"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"an Integer bound past the range, on the subtype": {
			redeclares("x Integer[0, 5]", "x Integer["+tooBig+", 3]"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1},
		},
		"an Integer bound past the range, on the supertype": {
			redeclares("x Integer[0, "+tooBig+"]", "x Integer[0, 5]"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1},
		},
		"an Integer max past the range": {
			redeclares("x Integer[0, 5]", "x Integer[1, "+tooBig+"]"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1},
		},
		"an edge Enum wider by more values than the other lost, the wider one inherited": {
			redeclares(linkW(`Enum["a", "b", "c", "d"]`), linkW(`Enum["a", "b", ""]`)),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_RELATION_COLLISION: 1},
		},
		"an edge Enum with a value lost, apart by two kept values": {
			redeclares(linkW(`Enum["a", "b"]`), linkW(`Enum["c", "d", ""]`)),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_RELATION_COLLISION: 1},
		},
		"an edge Enum with a value lost, inside a wider one by more values than it lost": {
			redeclares(linkW(`Enum["a", "b", ""]`), linkW(`Enum["a", "b", "c", "d"]`)),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_RELATION_COLLISION: 1},
		},
		"an edge property that lost a bound": {
			redeclares(linkW("Integer[0, 5]"), linkW("Integer[0, "+tooBig+"]")),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1},
		},
		"an edge property that lost a bound, against another kind": {
			redeclares(linkW("String"), linkW("Integer[0, "+tooBig+"]")),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_RELATION_COLLISION: 1},
		},
		"an edge property whose kept bound differs": {
			redeclares(linkW("Integer[0, 5]"), linkW("Integer["+tooBig+", 3]")),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_RELATION_COLLISION: 1},
		},
		"an edge property whose kept minimum differs": {
			redeclares(linkW("Integer[0, 5]"), linkW("Integer[2, "+tooBig+"]")),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_RELATION_COLLISION: 1},
		},
		"an edge property whose maximum is left unbounded beside a refused minimum": {
			redeclares(linkW("Integer[0, 3]"), linkW("Integer["+tooBig+", _]")),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_RELATION_COLLISION: 1},
		},
		"an edge property whose minimum is left unbounded beside a refused maximum": {
			redeclares(linkW("Integer[0, 5]"), linkW("Integer[_, "+tooBig+"]")),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_RELATION_COLLISION: 1},
		},
		"an empty enum value in the supertype, which cannot hold the subtype's two values outside it": {
			redeclares(`x Enum["a", "b", ""]`, `x Enum["c", "d"]`),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"an empty enum value in the supertype, which could hold the subtype's one value outside it": {
			redeclares(`x Enum["a", "b", ""]`, `x Enum["a", "c"]`),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1},
		},
		"an empty enum value, beside a kept value the supertype does not hold": {
			redeclares(`x Enum["a", "b"]`, `x Enum["a", "c", ""]`),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"an enum of one value, which is built and judged": {
			redeclares(`x Enum["a", "b"]`, `x Enum["c"]`),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"an enum value written twice, beside a kept value the supertype does not hold": {
			redeclares(`x Enum["a", "b"]`, `x Enum["a", "c", "c"]`),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"an inverted edge range decides nothing beside a refused bound": {
			redeclares(linkW("Integer[5, 1]"), linkW("Integer["+tooBig+", 2]")),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 2},
		},
		"an inverted kept range decides nothing beside a refused bound": {
			redeclares("x List<Integer[0, 3]>", "x List<Integer[-5, -10]>["+tooBig+", 3]"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 2},
		},
		"an own declaration that lost a bound keeps the annotation it drops": {
			redeclares("x Integer[0, 3] @index", "x Integer["+tooBig+", 2]"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.W_ANNOTATION_SHADOWED: 1},
		},
		"inverted Integer bounds, on the supertype": {
			redeclares("x Integer[5, 1]", "x Integer[2, 3]"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"inverted bounds, on the supertype": {
			redeclares("x Float[5.5, 1.5]", "x Float[0, 5]"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"two edge Enums that each lost a value, the later wider by more values than the first lost": {
			redeclares(linkW(`Enum["a", "b", ""]`), linkW(`Enum["a", "b", "c", "d", ""]`)),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 2, schema.E_RELATION_COLLISION: 1},
		},
		"two supertypes' Enums, one with a value lost that could join them": {
			inherits(`x Enum["a", "b"]`, `x Enum["a", ""]`),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1},
		},
		"two supertypes' Enums, one with a value lost, apart by two kept values": {
			inherits(`x Enum["a", "b"]`, `x Enum["c", "d", ""]`),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"two supertypes' Lists of Vectors of two dimensions, one with a length refused": {
			inherits("x List<Vector[3]>["+tooBig+", 5]", "x List<Vector[4]>"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"a List whose element lost a bound, as an edge property": {
			targetB + "type C {\n\tid String primary\n\t" + linkW("List<Integer["+tooBig+", 3]>") + "\n}\n",
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_INVALID_EDGE_PROPERTY_TYPE: 1},
		},
		"a Vector dimension out of range, as a primary key": {
			"type C {\n\tv Vector[0] primary\n}\n",
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_INVALID_PRIMARY_KEY_TYPE: 1},
		},
		"a pattern that does not compile, as a primary key": {
			"type C {\n\ts Pattern[\"(\"] primary\n}\n",
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_INVALID_PRIMARY_KEY_TYPE: 1},
		},
		"a datatype that lost a bound, named by the subtype": {
			"type Big = Integer[0, " + tooBig + "]\n" + redeclares("x Integer[0, 5]", "x Big"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1},
		},
		"a datatype that lost a bound, as a List element": {
			"type Big = Integer[0, " + tooBig + "]\n" + redeclares("x List<Integer[0, 5]>", "x List<Big>"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1},
		},
		"two parents that conflict, beside a third that lost a pattern": {
			inherits(`x Pattern["("]`, `x Pattern["a"]`, `x Pattern["b"]`),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"two parents that conflict, beside a third that lost a bound": {
			inherits("x Integer[0, 5]", "x Integer[10, 20]", "x Integer["+tooBig+", _]"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"a refused pattern beside the empty one, over a conflict already reported": {
			"abstract type A {\n\tx Pattern[\"a\"]\n}\nabstract type S extends A {\n\tx Pattern[\"(\"]\n}\n" +
				"abstract type M {\n\tx Pattern[\"\"]\n}\n" + extends("S, M"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_PROPERTY_CONFLICT: 1},
		},
		"two parents that agree, beside a third that lost a bound": {
			inherits("x Integer[0, 5]", "x Integer[1, 3]", "x Integer["+tooBig+", _]"),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1},
		},
		"edge patterns from three parents, one that does not compile": {
			inherits(linkW(`Pattern["("]`), linkW(`Pattern["a"]`), linkW(`Pattern["b"]`)),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_RELATION_COLLISION: 1},
		},
		"a required edge property and an optional one that lost a bound": {
			inherits(linkW("Integer[0, 5] required"), linkW("Integer["+tooBig+", 5]")),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_RELATION_COLLISION: 1},
		},
		"edge definitions that each lost an argument, two apart where none was lost": {
			inherits(link("w Integer["+tooBig+", "+tooBig+"]  v Integer[0, 3]"),
				link("w Integer[0, 3]  v Integer["+tooBig+", 3]"), link("w Integer[0, 5]  v Integer["+tooBig+", 3]")),
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 4, schema.E_RELATION_COLLISION: 1},
		},
		"two own relations under one field, the refused one first": {
			targetB + "type C {\n\tid String primary\n\t--> WORKS_AT B { w Integer[0, " + tooBig + "] }\n\t--> Works_At B\n}\n",
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_INVALID_NAME: 1, schema.E_DUPLICATE_RELATION: 1},
		},
		"two own relations under one field, the refused one second": {
			targetB + "type C {\n\tid String primary\n\t--> Works_At B\n\t--> WORKS_AT B { w Integer[0, " + tooBig + "] }\n}\n",
			map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_INVALID_NAME: 1, schema.E_DUPLICATE_RELATION: 1},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			wantCounts(t, issuesOf(t, tt.body), tt.want)
		})
	}
}

// M1 and M2 are of two kinds, and M3 could equal M1 alone.
var refusedKinds = targetB +
	"abstract type M1 {\n\t" + linkW("Integer[0, 3]") + "\n}\n" +
	"abstract type M2 {\n\t" + linkW("String") + "\n}\n" +
	"abstract type M3 {\n\t" + linkW("Integer["+tooBig+", 3]") + "\n}\n"

// M5 could equal M6 and M7, which are apart, and N2 could equal N1 and N3, which differ in v. M1 and Q could
// equal none of the others.
var refusedRivals = targetB +
	"abstract type M1 {\n\t" + linkW("Integer[0, 3]") + "\n}\n" +
	"abstract type M5 {\n\t" + linkW("String["+tooBig+", "+tooBig+"]") + "\n}\n" +
	"abstract type M6 {\n\t" + linkW("String[1, 2]") + "\n}\n" +
	"abstract type M7 {\n\t" + linkW("String[3, 4]") + "\n}\n" +
	"abstract type N1 {\n\t" + link("w String["+tooBig+", 2]  v Integer[0, 3]  z Integer[0, 1]") + "\n}\n" +
	"abstract type N2 {\n\t" + link("w String["+tooBig+", 2]  v Integer["+tooBig+", "+tooBig+"]  z Integer[0, 1]") + "\n}\n" +
	"abstract type N3 {\n\t" + link("w String[1, 2]  v Integer[0, 5]  z Integer["+tooBig+", 1]") + "\n}\n" +
	"abstract type Q {\n\t" + link("w Integer["+tooBig+", 1]  v Integer[0, 3]  z Integer[0, 1]") + "\n}\n"

func TestLoad_RefusedEdgeDefinitionsCollideAlikeInAnyOrder(t *testing.T) {
	t.Parallel()
	for body, orders := range map[string][]string{
		refusedKinds: {"M1, M2, M3", "M2, M1, M3", "M2, M3, M1", "M3, M2, M1"},
		refusedRivals: {
			"M1, M5, M6, M7", "M1, M6, M7, M5", "M1, M7, M5, M6",
			"M1, N1, N2, N3", "M1, N2, N1, N3", "M1, N3, N2, N1",
			"Q, N1, N2, N3", "N2, Q, N1, N3", "N3, N1, Q, N2",
		},
	} {
		want := map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 8, schema.E_RELATION_COLLISION: 2}
		if body == refusedKinds {
			want = map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 1, schema.E_RELATION_COLLISION: 1}
		}
		for _, order := range orders {
			t.Run(order, func(t *testing.T) {
				t.Parallel()
				wantCounts(t, issuesOf(t, body+extends(order)), want)
			})
		}
	}
}

// relatedByDeclaration returns, for each relation collision of body, its related messages keyed by the source
// line each names.
func relatedByDeclaration(t *testing.T, body string) []map[string]string {
	t.Helper()
	var out []map[string]string
	for issue := range issuesOf(t, body).Issues() {
		if issue.Code() != schema.E_RELATION_COLLISION {
			continue
		}
		related := map[string]string{}
		for _, r := range issue.Related() {
			related[strings.TrimSpace(lineOf("schema \"s\"\n"+body, r.Span.Start.Line))] = r.Message
		}
		assert.Len(t, related, len(issue.Related()), "a definition is named once")
		out = append(out, related)
	}
	return out
}

// The reference is the first definition that refused nothing, which is the kept one only when it came first.
func TestLoad_ACollisionBesideARefusedEdgeNamesItsReference(t *testing.T) {
	t.Parallel()
	for order, reference := range map[string]string{
		"M2, M3, M1": "surviving definition declared here",
		"M3, M2, M1": "definition declared here",
	} {
		assert.Equal(t, []map[string]string{{
			linkW("String"):                     reference,
			linkW("Integer[0, 3]"):              "conflicting definition declared here",
			linkW("Integer[" + tooBig + ", 3]"): "conflicting definition declared here",
		}}, relatedByDeclaration(t, refusedKinds+extends(order)), order)
	}
}

// Each collision names the rival, in any order of the extends clause.
func TestLoad_ARefusedRivalJoinsEachGroupItCouldEqual(t *testing.T) {
	t.Parallel()
	for _, order := range []string{"M1, M5, M6, M7", "M1, M6, M7, M5", "M1, M7, M5, M6"} {
		var got [][]string
		for _, related := range relatedByDeclaration(t, refusedRivals+extends(order)) {
			got = append(got, slices.Sorted(maps.Keys(related)))
		}
		rival := linkW("String[" + tooBig + ", " + tooBig + "]")
		assert.ElementsMatch(t, [][]string{
			{linkW("Integer[0, 3]"), linkW("String[1, 2]"), rival},
			{linkW("Integer[0, 3]"), linkW("String[3, 4]"), rival},
		}, got, order)
	}
}

// Every definition lost an edge argument, and each could equal the first declared. The pair is the first
// declared that could not be equal.
func TestLoad_ACollisionAmongRefusedDefinitionsNamesTheFirstDeclaredPair(t *testing.T) {
	t.Parallel()
	mixins := targetB +
		"abstract type F1 {\n\t" + link("w String["+tooBig+", "+tooBig+"]  v Integer["+tooBig+", 3]  z Integer[0, 1]") + "\n}\n" +
		"abstract type F2 {\n\t" + link("w String[1, 2]  v Integer[0, 3]  z Integer["+tooBig+", 1]") + "\n}\n" +
		"abstract type F3 {\n\t" + link("w String[3, 4]  v Integer[0, 3]  z Integer["+tooBig+", 1]") + "\n}\n"
	for _, order := range []string{"F1, F2, F3", "F3, F2, F1", "F2, F3, F1"} {
		res := issuesOf(t, mixins+extends(order))
		wantCounts(t, res, map[diagnostic.Code]int{schema.E_INVALID_CONSTRAINT: 5, schema.E_RELATION_COLLISION: 1})
		for issue := range res.Issues() {
			if issue.Code() == schema.E_RELATION_COLLISION {
				assert.Contains(t, issue.Message(), "from F2 and F3", order)
			}
		}
	}
}
