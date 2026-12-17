package anchor

import "testing"

func TestSlug(t *testing.T) {
	t.Parallel()

	tests := []struct {
		heading string
		want    string
	}{
		{"Person", "person"},
		{"common.Region", "commonregion"},
		{"Fuel_Type", "fuel_type"},
		{"Schema Common (imported as common)", "schema-common-imported-as-common"},
		{"Class Diagram", "class-diagram"},
		{"Data Types", "data-types"},
		{"Cafe\u0301 decomposed", "cafe\u0301-decomposed"},
		{"\u0928\u092e\u0938\u094d\u0924\u0947", "\u0928\u092e\u0938\u094d\u0924\u0947"},
		{"\u0130stanbul", "i\u0307stanbul"},
		{"\u24b6 circled", "\u24d0-circled"},
		{"\u16ee rune", "\u16ee-rune"},
		{"a\u203fb", "a\u203fb"},
		{"x\u00b2 squared", "x-squared"},
		{"a\u200cb\u200dc", "a\u200cb\u200dc"},
		{"a\u200bb\u2060c", "abc"},
		{"a (b) c.d!?", "a-b-cd"},
		{"a-b c", "a-b-c"},
		{"B-", "b-"},
	}
	for _, tt := range tests {
		t.Run(tt.heading, func(t *testing.T) {
			t.Parallel()
			if got := slug(tt.heading); got != tt.want {
				t.Errorf("slug(%q) = %q, want %q", tt.heading, got, tt.want)
			}
		})
	}
}

func TestAllocator(t *testing.T) {
	t.Parallel()

	var a Allocator
	for i, tt := range []struct{ heading, want string }{
		{"X", "x"},
		{"X 1", "x-1"},
		{"X", "x-2"},
		{"X", "x-3"},
		{"Y", "y"},
	} {
		if got := a.Allocate(tt.heading); got != tt.want {
			t.Errorf("allocation %d of %q = %q, want %q", i, tt.heading, got, tt.want)
		}
	}
}
