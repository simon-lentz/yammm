package cypher

import (
	"fmt"

	"github.com/simon-lentz/yammm/diagnostic"
)

// Config is the storage mapping from a schema to a Neo4j graph. Its zero value is the default. Pass one value
// to the DDL, the diff and the write path.
type Config struct {
	// LabelPrefix is prepended to every label.
	LabelPrefix string

	// LabelSeparator joins the schema name and the type name in a label. "" means "__", which gives labels
	// like "book_catalog__Publisher".
	LabelSeparator string

	Edition Edition
}

// Edition is a Neo4j edition. The zero value is [Enterprise].
type Edition uint8

const (
	// Enterprise holds a graph type beside uniqueness constraints and indexes.
	Enterprise Edition = iota
	// Community holds uniqueness constraints and indexes alone.
	Community
)

// String returns "enterprise" or "community", and Edition(n) for any other value.
func (e Edition) String() string {
	switch e {
	case Enterprise:
		return "enterprise"
	case Community:
		return "community"
	default:
		return fmt.Sprintf("Edition(%d)", uint8(e))
	}
}

// Check returns an error when c's Edition is none of its type's constants. [Config.CheckIdentifiers] judges the
// label settings.
func (c Config) Check() error {
	if c.Edition > Community {
		return fmt.Errorf("Config.Edition is %v: want Enterprise or Community", c.Edition)
	}
	return nil
}

// Option configures one call of this package. Only [Config.GraphType] takes one.
type Option func(*callConfig)

type callConfig struct {
	warnings func(diagnostic.Issue)
}

func newCallConfig(opts []Option) callConfig {
	var cfg callConfig
	for _, o := range opts {
		o(&cfg)
	}
	return cfg
}

// WithWarnings sets fn to receive every issue below failure severity that [Config.GraphType] draws:
// [W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED], then [W_NEO4J_EDITION_CONSTRAINT_OMITTED]. fn is called as each is
// found, on the goroutine that made the call and before it returns. No such issue is ever in the call's error.
// Without the option, and with a nil fn, such issues are discarded.
func WithWarnings(fn func(diagnostic.Issue)) Option {
	return func(c *callConfig) {
		c.warnings = fn
	}
}
