package schema

import (
	"testing"

	"golang.org/x/text/cases"
)

// caselessKey matches two names exactly when Unicode's canonical caseless
// match (D145) does, for names that mix letters and combining marks too.
func TestCaselessKey_MatchesAsTheCanonicalCaselessMatchDoes(t *testing.T) {
	t.Parallel()
	fold := cases.Fold()
	for _, tt := range []struct {
		a, b  string
		match bool
	}{
		{"Ί", "ί", true},
		{"ί", "́ι", false},
		{"Ί́", "́Ί", false},
		{"ᾳ", "ᾳ", true},
		{"ᾳ", "αι", true},
		{"ι", "ι", true},
		{"SS", "ß", true},
		{"K", "k", true},
		{"Ꭰ", "ꭰ", true},
		{"café", "CAFÉ", true},
		{"ạ́", "ạ́", true},
	} {
		if got := caselessKey(fold, tt.a) == caselessKey(fold, tt.b); got != tt.match {
			t.Errorf("caselessKey(%+q) == caselessKey(%+q) is %t, want %t", tt.a, tt.b, got, tt.match)
		}
	}
}
