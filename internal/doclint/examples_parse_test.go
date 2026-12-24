package doclint_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/doclint"
)

func TestExampleParseErrors_HoldsEveryErrorTheParserReports(t *testing.T) {
	t.Parallel()
	member := func(decl string) string {
		return "schema \"s\"\ntype T {\n\tid String primary\n\t" + decl + "\n}\n"
	}
	tests := []struct {
		source string
		want   int
	}{
		{member("self String"), 0},
		{member("--> HAS (one) T {\n\t\ttags List<String>\n\t}"), 0},
		{member("n Integer[-_, 5]"), 0},
		{member("n Integer[5, 1]"), 1},
		{member("s String[3, 2]"), 1},
		{member(`e Enum["a", "a"]`), 1},
		{member("v Vector[0]"), 1},
		{member(`e Enum["a"]`), 1},
		{member("--> works_at T"), 1},
		{"schema \"Vehicle Management\"\n", 1},
	}
	for _, tc := range tests {
		assert.Len(t, doclint.ExampleParseErrors(tc.source), tc.want, "%q", tc.source)
	}
}

func TestExampleParseErrors_ReportsInPositionOrder(t *testing.T) {
	t.Parallel()
	// The syntax error at column 1 comes before the Enum's at column 3.
	got := doclint.ExampleParseErrors("schema \"s\"\ntype T {\n\tid String primary primary\n\te Enum[\"a\"]\n}\n")
	if assert.Len(t, got, 2) {
		assert.Regexp(t, "^line 4:1 ", got[0])
		assert.Regexp(t, "^line 4:3 ", got[1])
	}
}
