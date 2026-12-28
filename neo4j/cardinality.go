package neo4j

import (
	"fmt"
	"strings"

	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

// CardinalityQuery returns the statement that counts the nodes with more than one edge of a (one) association.
// It returns one row of label, type and sources, a zero included, for each non-abstract type of s's closure and
// each (one) association that the type has. For each row the server reads every outgoing relationship of the
// label's nodes. CardinalityQuery returns "" when no type has a (one) association, refuses what [EdgeQueries]
// refuses of c, and panics on a zero s.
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
	var parts []string
	for t, label := range c.Labels(s) {
		for rel := range t.AllAssociations() {
			if !rel.IsMany() {
				// Both hold ASCII letters, digits and underscores alone, so each is its own string literal.
				parts = append(parts, fmt.Sprintf("  ['%s', '%s']", label, rel.Name()))
			}
		}
	}
	if len(parts) == 0 {
		return "", nil
	}
	// A UNION of about a thousand parts takes the server down.
	return "UNWIND [\n" + strings.Join(parts, ",\n") + "\n] AS part\n" +
		"CALL (part) {\n" +
		"  MATCH (s:$(part[0])) WHERE COUNT { (s)-[:$(part[1])]->() } > 1\n" +
		"  RETURN count(s) AS sources\n" +
		"}\n" +
		"RETURN part[0] AS label, part[1] AS type, sources", nil
}
