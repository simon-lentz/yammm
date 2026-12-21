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

// RegisterConstraintFlags adds the flags that decide which constraints the generator produces, with usage
// prefixing each flag's help.
func RegisterConstraintFlags(cmd *cobra.Command, usage string) {
	cmd.Flags().String("edition", "enterprise", usage+"target Neo4j edition: enterprise or community")
	cmd.Flags().Bool("node-keys", false, usage+"emit NODE KEY instead of UNIQUE + NOT NULL for primary keys (Enterprise; UNIQUE alone on --edition community)")
	cmd.Flags().String("type-constraints", "all", usage+"properties that get an IS :: <TYPE> constraint: all, required or none")
	RegisterChoices(cmd, "edition", editions)
	RegisterChoices(cmd, "type-constraints", typeConstraints)
}

var editions = []Choice[cypher.Edition]{{Name: "enterprise", Value: cypher.Enterprise}, {Name: "community", Value: cypher.Community}}

var typeConstraints = []Choice[cypher.TypeConstraints]{
	{Name: "all", Value: cypher.AllProperties},
	{Name: "required", Value: cypher.RequiredProperties},
	{Name: "none", Value: cypher.NoProperties},
}

// CypherConfig reads the label and constraint flags. It refuses an unrecognised edition or
// type-constraints value and leaves the labels to [cypher.Config.CheckIdentifiers].
func CypherConfig(cmd *cobra.Command) (cypher.Config, error) {
	separator, _ := cmd.Flags().GetString("separator")
	prefix, _ := cmd.Flags().GetString("prefix")
	edition, _ := cmd.Flags().GetString("edition")
	nodeKeys, _ := cmd.Flags().GetBool("node-keys")
	constrained, _ := cmd.Flags().GetString("type-constraints")

	c := cypher.Config{LabelPrefix: prefix, LabelSeparator: separator, NodeKeys: nodeKeys}
	var err error
	if c.Edition, err = Choose("edition", edition, editions); err != nil {
		return cypher.Config{}, err
	}
	if c.TypeConstraints, err = Choose("type-constraints", constrained, typeConstraints); err != nil {
		return cypher.Config{}, err
	}
	return c, nil
}

// GenerateCypher runs both generators for s under c and returns their issues as one result. A constraint
// failure stops it before the indexes, so a break both generators judge is reported once.
func GenerateCypher(c cypher.Config, s schema.Schema) ([]cypher.Constraint, []cypher.Index, diagnostic.Result) {
	collector := diagnostic.NewCollector(diagnostic.NoLimit)
	constraints, err := c.Constraints(s, cypher.WithWarnings(collector.Collect))
	if err != nil {
		collector.Merge(FailureIssues(err))
		return nil, nil, collector.Result()
	}
	indexes, err := c.Indexes(s)
	collector.Merge(FailureIssues(err))
	return constraints, indexes, collector.Result()
}
