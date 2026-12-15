package cli

import (
	"strings"

	"github.com/spf13/cobra"

	"github.com/simon-lentz/yammm/diag"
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
}

// CypherConfig reads the label and constraint flags. It refuses an unrecognised edition or
// type-constraints value and leaves the labels to [cypher.Config.CheckIdentifiers].
func CypherConfig(cmd *cobra.Command) (cypher.Config, error) {
	separator, _ := cmd.Flags().GetString("separator")
	prefix, _ := cmd.Flags().GetString("prefix")
	edition, _ := cmd.Flags().GetString("edition")
	nodeKeys, _ := cmd.Flags().GetBool("node-keys")
	typeConstraints, _ := cmd.Flags().GetString("type-constraints")

	c := cypher.Config{LabelPrefix: prefix, LabelSeparator: separator, NodeKeys: nodeKeys}
	switch strings.ToLower(edition) {
	case "enterprise":
		c.Edition = cypher.Enterprise
	case "community":
		c.Edition = cypher.Community
	default:
		return cypher.Config{}, Usagef("invalid edition %q: must be %q or %q", edition, "enterprise", "community")
	}
	switch strings.ToLower(typeConstraints) {
	case "all":
		c.TypeConstraints = cypher.AllProperties
	case "required":
		c.TypeConstraints = cypher.RequiredProperties
	case "none":
		c.TypeConstraints = cypher.NoProperties
	default:
		return cypher.Config{}, Usagef("invalid type-constraints %q: must be %q, %q or %q", typeConstraints, "all", "required", "none")
	}
	return c, nil
}

// GenerateCypher runs both generators for s under c and returns their issues as one result. A constraint
// failure stops it before the indexes, so a break both generators judge is reported once.
func GenerateCypher(c cypher.Config, s schema.Schema) ([]cypher.Constraint, []cypher.Index, diag.Result) {
	collector := diag.NewCollector(diag.NoLimit)
	constraints, err := c.Constraints(s, cypher.WithWarnings(collector.Collect))
	if err != nil {
		collector.Merge(FailureIssues(err))
		return nil, nil, collector.Result()
	}
	indexes, err := c.Indexes(s)
	collector.Merge(FailureIssues(err))
	return constraints, indexes, collector.Result()
}
