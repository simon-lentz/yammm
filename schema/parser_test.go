package schema_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoad_AnEdgePropertyKeepsItsDocumentation(t *testing.T) {
	t.Parallel()
	s := loadOK(t, `schema "s"
type Target {
	id String primary
}
type Source {
	id String primary
	--> TARGET (one) Target {
		/* how strong the link is */
		weight Float
		label String
	}
}
`)
	src, ok := s.Type("Source")
	require.True(t, ok)
	rel, ok := src.Relation("TARGET")
	require.True(t, ok)
	var docs []string
	for p := range rel.Properties() {
		docs = append(docs, p.Name()+": "+p.Documentation())
	}
	assert.Equal(t, []string{"weight: how strong the link is", "label: "}, docs)
}

func TestLoad_AnAnnotationsArgumentsMayEndWithAComma(t *testing.T) {
	t.Parallel()
	s := loadOK(t, `schema "s"
type Document {
	hash String primary
	state String
	@@index(state, hash,)
}
`)
	doc, ok := s.Type("Document")
	require.True(t, ok)
	var got []string
	for a := range doc.Annotations() {
		for _, arg := range a.Args() {
			got = append(got, a.Name()+" "+arg.Text())
		}
	}
	assert.Equal(t, []string{"index state", "index hash"}, got)
}

func TestLoad_AnImportWhoseDerivedAliasIsReservedNamesTheWayOut(t *testing.T) {
	t.Parallel()
	assert.Equal(t, []string{
		"E_IMPORT_NOT_ALLOWED@2:1 import declarations are not allowed in this context",
		"E_INVALID_ALIAS@2:1 import alias \"type\" is a reserved keyword; use 'as <alias>' to choose another",
	}, issueLines(issuesOf(t, "import \"type.yammm\"\n")))
}
