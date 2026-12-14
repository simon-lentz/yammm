package cypher

import (
	"errors"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/mapping"
	"github.com/simon-lentz/yammm/schema"
)

// Each constant renders as its word and any other value as its type and number.
func TestConfigEnums_RenderTheirWords(t *testing.T) {
	t.Parallel()
	for want, got := range map[string]string{
		"enterprise": Enterprise.String(), "community": Community.String(), "Edition(2)": Edition(2).String(),
		"all": AllProperties.String(), "required": RequiredProperties.String(), "none": NoProperties.String(), "TypeConstraints(3)": TypeConstraints(3).String(),
	} {
		if got != want {
			t.Errorf("String() = %q, want %q", got, want)
		}
	}
}

// A field outside its domain is a plain error, the edition's first and before any
// label. mapping.CheckConfig is the same check under another call's name.
func TestConfig_RefusesAFieldOutsideItsDomain(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), "schema \"s\"\n\ntype T {\n\tid String primary\n}\n", "s.yammm")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		config Config
		want   string
	}{
		{Config{Edition: 2}, "Config.Edition is Edition(2): want Enterprise or Community"},
		{Config{Edition: 255, TypeConstraints: 3}, "Config.Edition is Edition(255): want Enterprise or Community"},
		{Config{Edition: 9, LabelPrefix: "\xff"}, "Config.Edition is Edition(9): want Enterprise or Community"},
		{Config{TypeConstraints: 3}, "Config.TypeConstraints is TypeConstraints(3): want AllProperties, RequiredProperties or NoProperties"},
	} {
		_, constraints := c.config.Constraints(s)
		_, indexes := c.config.Indexes(s)
		for call, err := range map[string]error{
			"cypher.Config.Constraints": constraints,
			"cypher.Config.Indexes":     indexes,
			"other.Call":                mapping.CheckConfig("other.Call", c.config),
		} {
			if want := call + ": " + c.want; err == nil || err.Error() != want {
				t.Errorf("%s = %v, want %q", call, err, want)
			}
			if _, ok := errors.AsType[*diag.ResultError](err); ok {
				t.Errorf("%s = %#v; want an error with no diagnostics", call, err)
			}
		}
	}
	for _, e := range []Edition{Enterprise, Community} {
		for _, tc := range []TypeConstraints{AllProperties, RequiredProperties, NoProperties} {
			if err := mapping.CheckConfig("c", Config{Edition: e, TypeConstraints: tc}); err != nil {
				t.Errorf("%v, %v: %v", e, tc, err)
			}
		}
	}
}
