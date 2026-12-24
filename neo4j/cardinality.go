package neo4j

import (
	"fmt"
	"strings"

	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

// CardinalityQuery returns the statement that counts the nodes with more than one edge of a (one) association.
// It returns one row of label, type and sources, a zero included, for each non-abstract type of s's closure and
// each (one) association that the type has. CardinalityQuery returns "" when no type has one, refuses what
// [EdgeQueries] refuses of c, and panics on a zero s.
func CardinalityQuery(c cypher.Config, s schema.Schema) (string, error) {
	if s.IsZero() {
		panic("neo4j.CardinalityQuery: zero Schema")
	}
	if err := checkConfig("CardinalityQuery", c); err != nil {
		return "", err
	}
	if err := c.CheckIdentifiers(s); err != nil {
		return "", fmt.Errorf("label the schema's types: %w", err)
	}
	var counts []string
	for t, label := range c.Labels(s) {
		for rel := range t.AllAssociations() {
			if !rel.IsMany() {
				counts = append(counts, buildSourceCountQuery(label, rel.Name()))
			}
		}
	}
	return strings.Join(counts, "\nUNION ALL\n"), nil
}

// buildSourceCountQuery renders the count of one association. A label and a relation's name hold ASCII
// letters, digits and underscores alone, so each is its own string literal.
func buildSourceCountQuery(label, relType string) string {
	// The count comes before the RETURN: a constant beside it there is a grouping key, and no match gives no
	// row.
	return fmt.Sprintf("MATCH (s:%s) WHERE COUNT { (s)-[:%s]->() } > 1\n"+
		"WITH count(s) AS sources\n"+
		"RETURN '%s' AS label, '%s' AS type, sources",
		cypher.QuoteIdentifier(label), cypher.QuoteIdentifier(relType), label, relType)
}
