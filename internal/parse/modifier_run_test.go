package parse

import (
	"fmt"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/yammmtest/sourcetest"
)

// TestParse_ARunOfModifiersCostsItsLengthOnce holds recovery over a long run
// of "abstract" or "part" to one diagnostic. Recovery asks at every word of the
// run where the run ends, so a scan per question costs the square of the run's
// length, which at this size outlasts the test's timeout.
func TestParse_ARunOfModifiersCostsItsLengthOnce(t *testing.T) {
	t.Parallel()
	const n = 100_000
	rows := map[string]struct{ src, want string }{
		"between declarations": {
			"schema \"s\"\n" + strings.Repeat("abstract ", n) + "\n",
			`E_SYNTAX@2:10 unexpected token "abstract" in a declaration`,
		},
		"before a declaration": {
			"schema \"s\"\n" + strings.Repeat("part ", n) + "type B {\n\tid String primary\n}\n",
			`E_SYNTAX@2:6 unexpected token "part" in a declaration`,
		},
		"inside a body": {
			"schema \"s\"\ntype A {\n\tid String primary\n\t" + strings.Repeat("abstract ", n) + "\n}\n",
			`E_SYNTAX@4:11 unexpected token "abstract" in a type body`,
		},
	}
	for name, row := range rows {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, issues := Parse([]byte(row.src), sourcetest.ID("s.yammm"))
			var got []string
			for _, iss := range issues {
				p := iss.Span().Start
				got = append(got, fmt.Sprintf("%s@%d:%d %s", iss.Code(), p.Line, p.Column, iss.Message()))
			}
			if len(got) != 1 || got[0] != row.want {
				t.Errorf("issues %q, want [%q]", got, row.want)
			}
		})
	}
}
