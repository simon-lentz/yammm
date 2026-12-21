package schema

import (
	"regexp"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
)

// parsed parses src and returns the parser's tree and an adapter for it.
func parsed(t *testing.T, src string) (*parse.File, *schemaParser) {
	t.Helper()
	id := yammmtest.Must(location.NewSourceID("test://s.yammm"))
	file, issues := parse.Parse([]byte(src), id)
	require.Empty(t, issues)
	return file, newParser(id, diagnostic.NewCollector(0))
}

// The loader builds the Enum without a second judgement: beside reading the values it allocates only the
// constraint it returns.
func TestSchemaParser_TakesTheParsersEnumValues(t *testing.T) {
	file, p := parsed(t, "schema \"s\"\n\ntype Kind = Enum[\"a\", \"b\", \"c\", \"d\", \"e\", \"f\", \"g\", \"h\", \"i\"]\n")
	node := file.DataTypes[0].Constraint
	c, _ := p.constraint(node)
	held, ok := c.(EnumConstraint)
	require.True(t, ok && slices.Equal(held.values, node.EnumValues()), "constraint = %#v; want the parser's nine values", c)
	_, found := constraintFault(c)
	assert.False(t, found, "the judge refuses an Enum the parser kept")

	raceskip.Skip(t)
	var values []string
	var built Constraint
	reading := testing.AllocsPerRun(100, func() { values = node.EnumValues() })
	building := testing.AllocsPerRun(100, func() { built, _ = p.constraint(node) })
	assert.Equal(t, reading+1, building, "building an Enum allocates the constraint beside reading its values")
	_, _ = values, built
}

// The Pattern holds the same regexp object, so a source's pattern is compiled once a load.
func TestSchemaParser_KeepsTheParsersRegexp(t *testing.T) {
	file, p := parsed(t, "schema \"s\"\n\ntype Zip = Pattern[\"^[0-9]{5}$\"]\n\ntype T {\n\tid String primary\n\tone Pattern[\"^a\"]\n\tzips List<Pattern[\"^z\"]>\n}\n")
	nodes := []*parse.Constraint{
		file.DataTypes[0].Constraint,
		file.Types[0].Properties[1].Constraint,
		file.Types[0].Properties[2].Constraint.Elem,
	}
	for _, node := range nodes {
		c, _ := p.constraint(node)
		held, ok := c.(PatternConstraint)
		require.True(t, ok, "constraint = %T; want a PatternConstraint", c)
		want := node.PatternRegexp()
		require.NotNil(t, want)
		assert.Same(t, want, held.compiled)
		assert.Equal(t, want.String(), held.pattern)
	}

	raceskip.Skip(t)
	node := nodes[1]
	var compiled *regexp.Regexp
	var built Constraint
	assert.Zero(t, testing.AllocsPerRun(100, func() { compiled = node.PatternRegexp() }))
	assert.Equal(t, 1.0, testing.AllocsPerRun(100, func() { built, _ = p.constraint(node) }), "building the Pattern allocates the constraint alone")
	_, _ = compiled, built
}

func TestSchemaParser_BuildsATimestampWithoutAllocating(t *testing.T) {
	file, p := parsed(t, "schema \"s\"\n\ntype At = Timestamp\n")
	node := file.DataTypes[0].Constraint
	c, _ := p.constraint(node)
	assert.Equal(t, TimestampConstraint{}, c)

	raceskip.Skip(t)
	var built Constraint
	assert.Zero(t, testing.AllocsPerRun(100, func() { built, _ = p.constraint(node) }))
	_ = built
}
