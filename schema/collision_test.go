package schema_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/diag"
)

func TestLoad_APropertyCollidesWithTheFieldOfARelationOfEitherKind(t *testing.T) {
	t.Parallel()
	const part = "part type K {\n\tk String primary\n}\n"
	for _, relation := range []string{"--> ITEMS (many) T", "*-> ITEMS (many) K"} {
		res := issuesOf(t, part+"type T {\n\tid String primary\n\titems String\n\t"+relation+"\n}\n")
		wantCounts(t, res, map[diag.Code]int{diag.E_PROPERTY_RELATION_COLLISION: 1})
	}
	res := issuesOf(t, part+"type T {\n\tid String primary\n\titem String\n\t*-> ITEMS (many) K\n}\n")
	assert.Empty(t, issueLines(res))
}

func TestLoad_TwoEdgePropertiesThatDifferInCaseAloneCollide(t *testing.T) {
	t.Parallel()
	load := func(second string) []string {
		return issueLines(issuesOf(t, "type T {\n\tid String primary\n\t--> R (one) T {\n\t\tstartDate Timestamp\n\t\t"+second+" String\n\t}\n}\n"))
	}
	assert.Empty(t, load("title"))
	assert.Equal(t, []string{`E_CASE_COLLISION@6:3 edge property "startdate" on relation "R" in type "T" collides with "startDate" (case-insensitive); collides with this declaration@5:3`}, load("startdate"))
}
