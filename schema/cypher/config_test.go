package cypher_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/mapping"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

func TestConfig_TheZeroValueIsTheDefaultMapping(t *testing.T) {
	t.Parallel()
	assert.Equal(t, cypher.Config{Edition: cypher.Enterprise, TypeConstraints: cypher.AllProperties}, cypher.Config{})
}

func TestConfigEnums_RenderTheirWords(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "enterprise", cypher.Enterprise.String())
	assert.Equal(t, "community", cypher.Community.String())
	assert.Equal(t, "Edition(2)", cypher.Edition(2).String())
	assert.Equal(t, "all", cypher.AllProperties.String())
	assert.Equal(t, "required", cypher.RequiredProperties.String())
	assert.Equal(t, "none", cypher.NoProperties.String())
	assert.Equal(t, "TypeConstraints(3)", cypher.TypeConstraints(3).String())
}

// The edition's refusal comes first, and before any label's. mapping.CheckConfig is the same check under
// another call's name.
func TestConfig_RefusesAFieldOutsideItsDomain(t *testing.T) {
	t.Parallel()
	s := loadFixture(t, "basic")
	for _, tc := range []struct {
		config cypher.Config
		want   string
	}{
		{cypher.Config{Edition: 2}, "Config.Edition is Edition(2): want Enterprise or Community"},
		{cypher.Config{Edition: 255, TypeConstraints: 3}, "Config.Edition is Edition(255): want Enterprise or Community"},
		{cypher.Config{Edition: 9, LabelPrefix: "\xff"}, "Config.Edition is Edition(9): want Enterprise or Community"},
		{cypher.Config{TypeConstraints: 3}, "Config.TypeConstraints is TypeConstraints(3): want AllProperties, RequiredProperties or NoProperties"},
	} {
		_, constraints := tc.config.Constraints(s)
		_, indexes := tc.config.Indexes(s)
		for call, err := range map[string]error{
			"cypher.Config.Constraints": constraints,
			"cypher.Config.Indexes":     indexes,
			"other.Call":                mapping.CheckConfig("other.Call", tc.config),
		} {
			require.EqualError(t, err, call+": "+tc.want)
			var re *diag.ResultError
			assert.NotErrorAs(t, err, &re, "a refused setting holds no diagnostics")
		}
	}
	for _, e := range []cypher.Edition{cypher.Enterprise, cypher.Community} {
		for _, tc := range []cypher.TypeConstraints{cypher.AllProperties, cypher.RequiredProperties, cypher.NoProperties} {
			assert.NoError(t, mapping.CheckConfig("c", cypher.Config{Edition: e, TypeConstraints: tc}), "%v, %v", e, tc)
		}
	}
}

// The zero schema panics before a setting that breaks the identifier rule is judged.
func TestConfig_PanicsOnAZeroSchema(t *testing.T) {
	t.Parallel()
	c := cypher.Config{LabelPrefix: "9"}
	for want, call := range map[string]func(){
		"cypher.Config.Constraints: zero Schema":      func() { _, _ = c.Constraints(schema.Schema{}) },
		"cypher.Config.Indexes: zero Schema":          func() { _, _ = c.Indexes(schema.Schema{}) },
		"cypher.Config.CheckIdentifiers: zero Schema": func() { _ = c.CheckIdentifiers(schema.Schema{}) },
		"cypher.Config.Ownership: zero Schema":        func() { _ = c.Ownership(schema.Schema{}) },
	} {
		assert.PanicsWithValue(t, want, call)
	}
}
