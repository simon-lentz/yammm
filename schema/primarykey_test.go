package schema

import "testing"

func TestIsPrimaryKeyAllowed(t *testing.T) {
	cases := []struct {
		name string
		c    Constraint
		want bool
	}{
		{"String", newStringConstraint(), true},
		{"UUID", newUUIDConstraint(), true},
		{"Date", newDateConstraint(), true},
		{"Timestamp", newTimestampConstraint(), true},
		{"Integer", newIntegerConstraint(), false},
		{"Float", newFloatConstraint(), false},
		{"Boolean", newBooleanConstraint(), false},
		{"Enum", parsedEnumConstraint([]string{"a", "b"}, 0), false},
		{"Pattern", PatternConstraint{}, false},
		{"Vector", newVectorConstraint(3), false},
		{"List", newListConstraint(newStringConstraint()), false},
		{"Alias->String", newAliasConstraint("X", newStringConstraint()), true},
		{"Alias->Integer", newAliasConstraint("X", newIntegerConstraint()), false},
		{"Alias-unresolved", newAliasConstraint("X", nil), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isPrimaryKeyAllowed(tc.c); got != tc.want {
				t.Errorf("isPrimaryKeyAllowed(%s) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}
