package cli

import (
	"github.com/spf13/cobra"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

// `gen --to cypher` and `neo4j diff` must configure one mapping, or the diff reports drift the operator never
// introduced.

// RegisterLabelFlags adds the flags that decide how a label is composed. usage prefixes each flag's help, so
// gen can name the target the flag applies to.
func RegisterLabelFlags(cmd *cobra.Command, usage string) {
	cmd.Flags().String("separator", "__", usage+"label separator between schema name and type name; an empty value means \"__\"")
	cmd.Flags().String("prefix", "", usage+"global label prefix, if the target graph was generated with one")
}

// RegisterEditionFlag adds the flag that decides what the generators produce, with usage prefixing its help.
func RegisterEditionFlag(cmd *cobra.Command, usage string) {
	cmd.Flags().String("edition", "enterprise", usage+"target Neo4j edition: enterprise, or community, which has no graph type")
	RegisterChoices(cmd, "edition", editions)
}

var editions = []Choice[cypher.Edition]{{Name: "enterprise", Value: cypher.Enterprise}, {Name: "community", Value: cypher.Community}}

// CypherConfig reads the label and edition flags. It refuses an unrecognised edition and leaves the labels to
// [cypher.Config.CheckIdentifiers].
func CypherConfig(cmd *cobra.Command) (cypher.Config, error) {
	separator, _ := cmd.Flags().GetString("separator")
	prefix, _ := cmd.Flags().GetString("prefix")
	name, _ := cmd.Flags().GetString("edition")
	edition, err := Choose("edition", name, editions)
	if err != nil {
		return cypher.Config{}, err
	}
	return cypher.Config{LabelPrefix: prefix, LabelSeparator: separator, Edition: edition}, nil
}

// GenerateCypher returns the statements that provision a new database for s under c, the graph type's first, and
// the issues of every generator. A refusal stops it, so a break that several generators judge is reported once.
func GenerateCypher(c cypher.Config, s schema.Schema) ([]string, diagnostic.Result) {
	collector := diagnostic.NewCollector(diagnostic.NoLimit)
	elements, err := c.GraphType(s, cypher.WithWarnings(collector.Collect))
	var constraints []cypher.Constraint
	if err == nil {
		constraints, err = c.Constraints(s)
	}
	var indexes []cypher.Index
	if err == nil {
		indexes, err = c.Indexes(s)
	}
	if err != nil {
		collector.Merge(FailureIssues(err))
		return nil, collector.Result()
	}
	var statements []string
	for _, e := range elements {
		statements = append(statements, e.Statement)
	}
	for _, con := range constraints {
		statements = append(statements, con.Statement)
	}
	for _, idx := range indexes {
		statements = append(statements, idx.Statement)
	}
	return statements, collector.Result()
}
