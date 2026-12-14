package diag

import (
	"slices"
	"testing"
)

// An issue holds one value per key: a key set again keeps its place and takes
// the last value, whichever call sets it.
func TestIssueBuilder_ADetailKeySetAgainIsReplaced(t *testing.T) {
	t.Parallel()
	first := NewIssue(Error, E_SYNTAX, "m").WithDetail("a", "1").WithDetail("b", "2").Build()
	for name, got := range map[string]Issue{
		"WithDetail":                     NewIssue(Error, E_SYNTAX, "m").WithDetail("a", "1").WithDetail("b", "2").WithDetail("a", "3").Build(),
		"WithDetails":                    NewIssue(Error, E_SYNTAX, "m").WithDetail("a", "1").WithDetails(Detail{"b", "2"}, Detail{"a", "3"}).Build(),
		"one WithDetails call":           NewIssue(Error, E_SYNTAX, "m").WithDetails(Detail{"a", "1"}, Detail{"b", "2"}, Detail{"a", "3"}).Build(),
		"FromIssue":                      FromIssue(first).WithDetail("a", "3").Build(),
		"a value that is not valid text": NewIssue(Error, E_SYNTAX, "m").WithDetail("a", "\xff").WithDetail("b", "2").WithDetail("a", "3").Build(),
	} {
		if want := []Detail{{"a", "3"}, {"b", "2"}}; !slices.Equal(got.Details(), want) {
			t.Errorf("%s: details = %v, want %v", name, got.Details(), want)
		}
	}
	if want := []Detail{{"a", "1"}, {"b", "2"}}; !slices.Equal(first.Details(), want) {
		t.Errorf("an issue changed after it was built: details = %v, want %v", first.Details(), want)
	}
}

// A replacing value is held to valid UTF-8 as a first one is.
func TestIssueBuilder_AReplacingValueIsHeldToValidUTF8(t *testing.T) {
	t.Parallel()
	want := []Detail{{"a", `"\xff"`}}
	for name, got := range map[string]Issue{
		"WithDetail":  NewIssue(Error, E_SYNTAX, "m").WithDetail("a", "1").WithDetail("a", "\xff").Build(),
		"WithDetails": NewIssue(Error, E_SYNTAX, "m").WithDetail("a", "1").WithDetails(Detail{"a", "\xff"}).Build(),
	} {
		if !slices.Equal(got.Details(), want) {
			t.Errorf("%s: details = %q, want %q", name, got.Details(), want)
		}
	}
}

// A builder that has built an issue can build another: the second holds the
// replaced value, and the first keeps its own.
func TestIssueBuilder_ABuiltIssueKeepsItsDetails(t *testing.T) {
	t.Parallel()
	b := NewIssue(Error, E_SYNTAX, "m").WithDetail("a", "1").WithDetail("b", "2")
	first := b.Build()
	second := b.WithDetail("a", "3").Build()
	for name, c := range map[string]struct {
		got  Issue
		want []Detail
	}{
		"the first":  {first, []Detail{{"a", "1"}, {"b", "2"}}},
		"the second": {second, []Detail{{"a", "3"}, {"b", "2"}}},
	} {
		if !slices.Equal(c.got.Details(), c.want) {
			t.Errorf("%s: details = %v, want %v", name, c.got.Details(), c.want)
		}
	}
}
