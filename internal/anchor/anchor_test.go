package anchor_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/anchor"
)

// A heading's first anchor is its slug.
func TestAllocate_SlugsAHeadingAsGitHubDoes(t *testing.T) {
	t.Parallel()
	for heading, want := range map[string]string{
		"Person":                               "person",
		"common.Region":                        "commonregion",
		"Fuel_Type":                            "fuel_type",
		"Schema Common (imported as common)":   "schema-common-imported-as-common",
		"Class Diagram":                        "class-diagram",
		"Data Types":                           "data-types",
		"Cafe\u0301 decomposed":                "cafe\u0301-decomposed",
		"\u0928\u092e\u0938\u094d\u0924\u0947": "\u0928\u092e\u0938\u094d\u0924\u0947",
		"\u0130stanbul":                        "i\u0307stanbul",
		"\u24b6 circled":                       "\u24d0-circled",
		"\u16ee rune":                          "\u16ee-rune",
		"a\u203fb":                             "a\u203fb",
		"x\u00b2 squared":                      "x-squared",
		"a\u200cb\u200dc":                      "a\u200cb\u200dc",
		"a\u200bb\u2060c":                      "abc",
		"a (b) c.d!?":                          "a-b-cd",
		"a-b c":                                "a-b-c",
		"B-":                                   "b-",
	} {
		var a anchor.Allocator
		assert.Equal(t, want, a.Allocate(heading), "%q", heading)
	}
}

func TestAllocate_SuffixesARepeatPastTheSuffixesTaken(t *testing.T) {
	t.Parallel()
	var a anchor.Allocator
	var got []string
	for _, heading := range []string{"X", "X 1", "X", "X", "Y"} {
		got = append(got, a.Allocate(heading))
	}
	assert.Equal(t, []string{"x", "x-1", "x-2", "x-3", "y"}, got)
}
