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

	// NodeKeys emits one NODE KEY in place of UNIQUE and NOT NULL for the primary key of a type that is not a
	// part, on Enterprise.
	NodeKeys bool

	TypeConstraints TypeConstraints
}

// Edition is a Neo4j edition. The zero value is [Enterprise].
type Edition uint8

const (
	// Enterprise supports all constraint types.
	Enterprise Edition = iota
	// Community supports UNIQUE constraints only.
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

// CanHold reports whether a database of the edition can hold a constraint of kind k. It is false for a value
// that names no edition or no kind.
func (e Edition) CanHold(k ConstraintKind) bool {
	//exhaustive:enforce
	switch k {
	case ConstraintUnique:
		return e == Enterprise || e == Community
	case ConstraintNotNull, ConstraintType, ConstraintNodeKey, ConstraintRelationshipNotNull, ConstraintRelationshipType:
		return e == Enterprise
	default:
		return false
	}
}

// TypeConstraints decides which properties, node and edge alike, get a property type constraint. The zero
// value is [AllProperties].
type TypeConstraints uint8

const (
	// AllProperties gives every scalar, List and Vector property a type constraint.
	AllProperties TypeConstraints = iota
	// RequiredProperties gives a type constraint to required properties alone.
	RequiredProperties
	// NoProperties emits no type constraint.
	NoProperties
)

// String returns "all", "required" or "none", and TypeConstraints(n) for any other value.
func (t TypeConstraints) String() string {
	switch t {
	case AllProperties:
		return "all"
	case RequiredProperties:
		return "required"
	case NoProperties:
		return "none"
	default:
		return fmt.Sprintf("TypeConstraints(%d)", uint8(t))
	}
}

// Check returns an error that names the first field of c that holds none of its type's constants, or nil.
// [Config.CheckIdentifiers] judges the label settings.
func (c Config) Check() error {
	if c.Edition > Community {
		return fmt.Errorf("Config.Edition is %v: want Enterprise or Community", c.Edition)
	}
	if c.TypeConstraints > NoProperties {
		return fmt.Errorf("Config.TypeConstraints is %v: want AllProperties, RequiredProperties or NoProperties", c.TypeConstraints)
	}
	return nil
}

func (c Config) typeConstraintsFor(required bool) bool {
	switch c.TypeConstraints {
	case AllProperties:
		return true
	case RequiredProperties:
		return required
	default:
		return false
	}
}

// Option configures one call of this package. Only [Config.Constraints] takes one.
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

// WithWarnings sets fn to receive every issue below failure severity that [Config.Constraints] draws:
// [W_NEO4J_NODE_KEY_UNSUPPORTED], [W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED] and
// [W_NEO4J_EDITION_CONSTRAINT_OMITTED]. fn is called as each is found, in that order, on the goroutine that
// made the call and before it returns. No such issue is ever in the call's error. Without the option, and
// with a nil fn, such issues are discarded.
func WithWarnings(fn func(diagnostic.Issue)) Option {
	return func(c *callConfig) {
		c.warnings = fn
	}
}
