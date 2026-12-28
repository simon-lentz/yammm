package cypher_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/schema/cypher"
)

func TestDropStatements_QuoteTheNameAsGiven(t *testing.T) {
	t.Parallel()
	for name, quoted := range map[string]string{
		"app__Person_id_unique":           "`app__Person_id_unique`",
		"legacy-constraint":               "`legacy-constraint`",
		"MATCH":                           "`MATCH`",
		"my constraint":                   "`my constraint`",
		" x ":                             "` x `",
		"1st_index":                       "`1st_index`",
		"":                                "``",
		"we`ird":                          "`we``ird`",
		"x` IF EXISTS; DROP CONSTRAINT y": "`x`` IF EXISTS; DROP CONSTRAINT y`",
	} {
		assert.Equal(t, "DROP CONSTRAINT "+quoted+" IF EXISTS", cypher.DropConstraintStatement(name))
		assert.Equal(t, "DROP INDEX "+quoted+" IF EXISTS", cypher.DropIndexStatement(name))
	}
}
