package gogen_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/instance"
)

// These declarations mirror named.go.golden, since only the temporal fixture is compiled into this module.
// [TestNamedTypes_MirrorTheGeneratedCarriers] keeps the mirror honest.
type (
	fipsCode     string // DataType over a bounded String
	tier         string // DataType over an Enum
	countyStatus string // inline enum on the property
)

func TestNamedTypes_GeneratedCarriersValidate(t *testing.T) {
	s := loadSchema(t, "named")
	v := instance.NewValidator(s)

	for _, tc := range []struct {
		name  string
		props map[string]any
	}{
		{
			"named carriers throughout",
			map[string]any{
				"fips":   fipsCode("12345"),
				"tier":   tier("gold"),
				"status": countyStatus("active"),
				"codes":  []any{fipsCode("54321"), fipsCode("11111")},
			},
		},
		{
			"plain strings, the shape that always worked",
			map[string]any{
				"fips":   "12345",
				"tier":   "gold",
				"status": "active",
				"codes":  []any{"54321"},
			},
		},
		{
			"mixed, because a caller assembles both",
			map[string]any{
				"fips":   fipsCode("12345"),
				"tier":   "silver",
				"status": countyStatus("merged"),
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := v.ValidateOne(t.Context(), "County", instance.RawInstance{Properties: tc.props})
			if err != nil {
				t.Errorf("a generated carrier did not validate: %s", err)
			}
		})
	}
}

// A carrier stored uncanonicalised would persist a Go type that the writers and the snapshot rebuild never
// see, and key identity follows the stored value.
func TestNamedTypes_AreStoredAsTheirBaseType(t *testing.T) {
	s := loadSchema(t, "named")
	inst, err := instance.NewValidator(s).ValidateOne(t.Context(), "County",
		instance.RawInstance{Properties: map[string]any{
			"fips":   fipsCode("12345"),
			"tier":   tier("gold"),
			"status": countyStatus("active"),
			"codes":  []any{fipsCode("54321")},
		}})
	if err != nil {
		t.Fatalf("validate: %s", err)
	}
	for _, name := range []string{"fips", "tier", "status"} {
		v, ok := inst.Properties().Get(name)
		if !ok {
			t.Fatalf("property %q missing from the validated instance", name)
		}
		if got, isString := v.Any().(string); !isString {
			t.Errorf("property %q stored as %T, want string", name, v.Any())
		} else if got == "" {
			t.Errorf("property %q stored empty", name)
		}
	}
}

func TestNamedTypes_StillCheckedAgainstTheirConstraint(t *testing.T) {
	s := loadSchema(t, "named")
	v := instance.NewValidator(s)

	for _, tc := range []struct {
		name  string
		props map[string]any
	}{
		{"enum value outside the set", map[string]any{
			"fips": fipsCode("12345"), "tier": tier("bronze"), "status": countyStatus("active"),
		}},
		{"string outside its bounds", map[string]any{
			"fips": fipsCode("1"), "tier": tier("gold"), "status": countyStatus("active"),
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := v.ValidateOne(t.Context(), "County", instance.RawInstance{Properties: tc.props}); err == nil {
				t.Error("a named carrier escaped its constraint")
			}
		})
	}
}

func TestNamedTypes_MirrorTheGeneratedCarriers(t *testing.T) {
	golden, err := os.ReadFile(filepath.Clean(filepath.Join("testdata", "named.go.golden")))
	if err != nil {
		t.Fatalf("read golden: %v", err)
	}
	for _, decl := range []string{
		"type FipsCode string",
		"type Tier string",
		"type CountyStatus string",
	} {
		if !strings.Contains(string(golden), decl) {
			t.Errorf("named.go.golden no longer emits %q; the mirror above is stale", decl)
		}
	}
}
