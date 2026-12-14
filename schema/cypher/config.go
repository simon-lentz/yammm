package cypher

import (
	"fmt"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/mapping"
)

// Config is the storage mapping from a schema to a Neo4j graph. Its zero value
// is the default. Pass one value to the DDL, the diff and the write path.
type Config struct {
	// LabelPrefix is prepended to every label. Default: "" (no prefix).
	LabelPrefix string

	// LabelSeparator joins the schema name and the type name in a label. ""
	// means "__", which gives labels like "book_catalog__Publisher".
	LabelSeparator string

	// Edition is the target Neo4j edition. Default: Enterprise.
	Edition Edition

	// NodeKeys emits one NODE KEY in place of UNIQUE and NOT NULL for the
	// primary key of a type that is not a part, on Enterprise. Default: false.
	NodeKeys bool

	// TypeConstraints decides which properties get a property type constraint.
	// Default: AllProperties.
	TypeConstraints TypeConstraints
}

// Edition represents a Neo4j deployment edition.
type Edition uint8

const (
	// Enterprise supports all constraint types.
	Enterprise Edition = iota
	// Community supports UNIQUE constraints only.
	// EXISTS (NOT NULL), KEY, and PROPERTY_TYPE constraints are Enterprise-only.
	Community
)

// String returns "enterprise" or "community", and Edition(n) for any other
// value.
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

// TypeConstraints decides which properties, node and edge alike, get a property
// type constraint, REQUIRE n.`prop` IS :: T or REQUIRE r.`p` IS :: T. The
// package doc's Property Type Constraints section states what each value emits.
type TypeConstraints uint8

const (
	// AllProperties gives every scalar, List and Vector property a type
	// constraint.
	AllProperties TypeConstraints = iota
	// RequiredProperties gives a type constraint to required properties alone.
	RequiredProperties
	// NoProperties emits no type constraint.
	NoProperties
)

// String returns "all", "required" or "none", and TypeConstraints(n) for any
// other value.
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

func init() {
	mapping.CheckConfig = func(call string, config any) error {
		return config.(Config).check(call) //nolint:errcheck // the hook's contract names the type
	}
}

// check returns an error naming call and the first field that holds no constant
// of its type, or nil.
func (c Config) check(call string) error {
	if c.Edition > Community {
		return fmt.Errorf("%s: Config.Edition is %v: want Enterprise or Community", call, c.Edition)
	}
	if c.TypeConstraints > NoProperties {
		return fmt.Errorf("%s: Config.TypeConstraints is %v: want AllProperties, RequiredProperties or NoProperties", call, c.TypeConstraints)
	}
	return nil
}

// labels returns the label composition c configures.
func (c Config) labels() mapping.Labels {
	return mapping.Labels{Prefix: c.LabelPrefix, Separator: c.LabelSeparator}
}

// community reports whether c targets a Community server.
func (c Config) community() bool {
	return c.Edition == Community
}

// typeConstraintsFor reports whether a property whose requiredness is required
// gets a type constraint under c.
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

// Option configures one call of this package, where a [Config] is the setting
// every call shares. Only [Config.Constraints] takes an Option: a method that
// can draw no issue below failure severity takes none.
type Option func(*callConfig)

type callConfig struct {
	// warnings receives each issue below failure severity a call draws; nil
	// discards them.
	warnings func(diag.Issue)
}

func newCallConfig(opts []Option) callConfig {
	var cfg callConfig
	for _, o := range opts {
		o(&cfg)
	}
	return cfg
}

// WithWarnings sets fn to receive every issue below failure severity that
// [Config.Constraints] draws: [W_NEO4J_NODE_KEY_UNSUPPORTED],
// [W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED] and
// [W_NEO4J_EDITION_CONSTRAINT_OMITTED]. fn is called as each is found, in that
// order, on the goroutine that made the call and before it returns; no such
// issue is ever in the call's error. Without the option, and with a nil fn,
// such issues are discarded.
func WithWarnings(fn func(diag.Issue)) Option {
	return func(c *callConfig) {
		c.warnings = fn
	}
}
