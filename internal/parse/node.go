package parse

import (
	"regexp"
	"strings"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/expr"
	"github.com/simon-lentz/yammm/internal/source"
	"github.com/simon-lentz/yammm/location"
)

// File is one parsed schema source.
type File struct {
	// Name is the schema name with its quotes removed, and NameRaw is the source spelling. Name is empty when
	// the literal could not be unquoted.
	Name     string
	NameRaw  string
	NameSpan location.Span

	// SchemaNameFailed reports that no usable schema name was produced: the header did not parse, its literal
	// did not unquote, or the name is not an identifier.
	SchemaNameFailed bool

	Doc  string
	Span location.Span // the schema header's extent, not the whole file

	// Unparsed holds, in position order, the E_SYNTAX issues of constructs that did not parse and of escapes
	// the language does not have, outside invariant expressions and annotation arguments. Beside any other
	// issue the token stream is whole and the tree keeps its shape, save an invariant whose message has no
	// value, which is left out, and a literal with no value, which a nil literal stands in for. A reader of
	// those two alone refuses a source on Unparsed and on no other diagnostic.
	Unparsed []diag.Issue

	// Expressions holds the extent of every invariant expression the grammar matched, in source order. It
	// holds the expression of an invariant that is not in the tree because its message has no value.
	Expressions []location.Span

	Imports   []*Import
	DataTypes []*DataTypeDecl
	Types     []*TypeDecl

	// Lost holds, in source order, each type or datatype declaration that did not parse after its name. The
	// name is declared: a reference to it is no unknown name, and another declaration of it is a duplicate.
	Lost []LostDecl
}

// LostDecl is a type or datatype declaration that did not parse after its name.
type LostDecl struct {
	Name     string
	DataType bool          // an "=" follows the name
	Span     location.Span // its words up to and including the name
}

// Import is one import declaration. Alias holds only an alias the source wrote. PathRefused reports that the
// path literal has no value, so Path is empty, and an alias it wrote is still declared. AliasRefused reports
// that an "as" clause did not parse, so the import declares no alias, written or derived from the path.
type Import struct {
	Path        string
	PathRefused bool
	PathRaw     string
	PathSpan    location.Span

	Alias        string
	HasAlias     bool
	AliasRefused bool
	AliasSpan    location.Span

	Span location.Span
}

// DeclaredAlias returns the alias the import declares: the one written, else one derived from the path by
// [DerivedAlias]. It reports false when the "as" clause was refused, and for an import with no alias written
// when its path was refused or the derived alias is reserved ([IsReserved]).
func (i *Import) DeclaredAlias() (string, bool) {
	switch {
	case i.HasAlias:
		return i.Alias, true
	case i.AliasRefused || source.CheckImportPath(i.Path) != nil:
		return "", false
	}
	if alias := DerivedAlias(i.Path); !IsReserved(alias) {
		return alias, true
	}
	return "", false
}

// DerivedAlias returns the alias of an import with none written: the path's last element less ".yammm", with
// each rune outside [A-Za-z0-9_] made "_" and "n" before a first rune that is no letter.
func DerivedAlias(path string) string {
	segment := path
	if _, after, ok := strings.CutLast(path, "/"); ok {
		segment = after
	}

	segment = strings.TrimSuffix(segment, ".yammm")

	var sanitized strings.Builder
	for _, r := range segment {
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			sanitized.WriteRune(r)
		} else {
			sanitized.WriteRune('_')
		}
	}
	segment = sanitized.String()

	if len(segment) == 0 {
		return "n"
	}
	// An identifier starts with a letter.
	first := segment[0]
	isLetter := (first >= 'a' && first <= 'z') || (first >= 'A' && first <= 'Z')
	if !isLetter {
		segment = "n" + segment
	}

	return segment
}

// DataTypeDecl is a named alias for a built-in constraint.
type DataTypeDecl struct {
	Name       string
	NameSpan   location.Span
	Constraint *Constraint
	Doc        string
	Span       location.Span
}

type TypeDecl struct {
	Name       string
	NameSpan   location.Span
	IsAbstract bool
	IsPart     bool

	Extends     []*TypeRef
	Properties  []*Property
	Relations   []*Relation
	Invariants  []*Invariant
	Annotations []*Annotation // the type-level '@@' members

	// LostMember reports that the body may lack a member its author wrote: it ends without its "}", or text
	// recovery skipped holds, outside parentheses that close, a token that can begin a member or an
	// upper-case word.
	LostMember bool

	Doc  string
	Span location.Span
}

// RelationKind distinguishes the two edge forms: an association points at an independent type, a composition
// owns its target.
type RelationKind uint8

const (
	RelationAssociation RelationKind = iota
	RelationComposition
)

// Relation is one association or composition. Optional and Many describe the forward direction. Only an
// association can carry Properties.
type Relation struct {
	Kind     RelationKind
	Name     string
	NameSpan location.Span
	Target   *TypeRef

	Optional bool
	Many     bool

	Properties []*Property
	Doc        string
	Span       location.Span
}

// Multiplicity returns the canonical spelling of a relation's forward multiplicity: "one", "one:many", "_" or
// "many".
func Multiplicity(optional, many bool) string {
	switch {
	case optional && many:
		return "many"
	case many:
		return "one:many"
	case optional:
		return "_"
	default:
		return "one"
	}
}

// TypeRef names a type, optionally through an import alias.
type TypeRef struct {
	Qualifier string
	Name      string
	NameSpan  location.Span
	Span      location.Span
}

// Property is one type-body property. IsPrimaryKey and IsRequired are recorded as written, so a primary key
// does not imply IsRequired here.
type Property struct {
	Name         string
	NameSpan     location.Span
	Constraint   *Constraint
	IsPrimaryKey bool
	IsRequired   bool
	Annotations  []*Annotation
	Doc          string
	Span         location.Span
}

// Invariant is one '!' member. The extent of its expression alone is in [File.Expressions].
type Invariant struct {
	Message     string
	MessageRaw  string
	MessageSpan location.Span

	Expr expr.Expression // never nil: no Invariant is built without one
	// Text is the expression as written, with comments removed. A gap between two tokens is one line break
	// when it holds one, else one space.
	Text string
	// NoValue holds each literal in Expr that has no value: a nil literal the source did not write.
	NoValue []NoValueLiteral

	Doc  string
	Span location.Span
}

// NoValueLiteral is a nil literal that stands in an invariant expression for a literal with no value, and the
// kind of literal the source wrote there.
type NoValueLiteral struct {
	Literal *expr.Literal
	Kind    LiteralKind
}

type LiteralKind uint8

const (
	StringLiteral LiteralKind = iota + 1
	IntegerLiteral
	FloatLiteral
	RegexLiteral
)

// Annotation is one '@name(args)' or '@@name(args)' member. HasParens is true exactly when Args is non-empty,
// since an annotation whose argument list does not parse, "@name()" among them, is not in the tree. An
// annotation binds to the property before it even across a line break: DetachedFromLine is that property's
// line number for an annotation that begins a line and for every later one of the property, and zero for any
// other.
type Annotation struct {
	Name             string
	NameSpan         location.Span
	Args             []Arg
	HasParens        bool
	DetachedFromLine int

	Doc  string
	Span location.Span
}

type ArgKind uint8

const (
	// ArgIdentifier is a bare word: a reference to something named.
	ArgIdentifier ArgKind = iota

	// ArgLiteral is a bare number, boolean or regex, and also a quoted string that failed to unquote.
	ArgLiteral

	// ArgString is a quoted string that unquoted cleanly; Text holds the value and Raw the source spelling.
	ArgString
)

type Arg struct {
	Kind ArgKind
	Text string
	Raw  string // source spelling of a quoted string; empty for every other kind
	Span location.Span
}

type ConstraintKind uint8

// The datatype forms.
const (
	ConstraintInteger ConstraintKind = iota
	ConstraintFloat
	ConstraintBoolean
	ConstraintString
	ConstraintEnum
	ConstraintPattern
	ConstraintTimestamp
	ConstraintDate
	ConstraintUUID
	ConstraintVector
	ConstraintList
	ConstraintAlias
)

// Bound is one written bound. Text is "_" when that side is unbounded, and Neg records a leading minus sign,
// which Span covers.
type Bound struct {
	Text string
	Neg  bool
	Span location.Span
}

// Bounds is a written bound pair with the extent of the pair as a whole.
type Bounds struct {
	Min  Bound
	Max  Bound
	Span location.Span
}

// Literal is one written literal argument of a constraint. Kept reports whether the value survived into the
// constraint: one that failed to unquote, holds text the source rules refuse, was empty, duplicated an
// earlier value or failed to compile did not. Text is empty for a literal with no value.
type Literal struct {
	Raw   string
	Text  string
	Regex *regexp.Regexp // compiled form; Pattern constraints only
	Span  location.Span
	Kept  bool
}

type IntLit struct {
	Text string
	Span location.Span
}

// Constraint is a parsed datatype reference: the written arguments with their extents, the values computed
// from them, and the element or alias a compound form points at.
type Constraint struct {
	Kind ConstraintKind
	Span location.Span

	Bounds     *Bounds
	EnumLits   []Literal
	PatternLit *Literal // Pattern only
	DimsLit    *IntLit

	// MinRefused and MaxRefused report that the parser refused the bound the source wrote at that end: one
	// that does not parse or overflows. The value at that end is then absent, as it is
	// for an unbounded side. An inverted bound is kept as written.
	MinRefused, MaxRefused bool

	// Values, absent when the source omitted the bound or the parser refused the argument.
	IntMin, IntMax     *int64
	FloatMin, FloatMax *float64
	LenMin, LenMax     *int64
	VectorDims         *int

	Elem  *Constraint // List
	Alias *TypeRef
}

// EnumValues returns the enum values that survived into the constraint, in source order.
func (c *Constraint) EnumValues() []string {
	var out []string
	for _, lit := range c.EnumLits {
		if lit.Kept {
			out = append(out, lit.Text)
		}
	}
	return out
}

// PatternRegexp returns the compiled pattern when it survived into the constraint, and nil otherwise.
func (c *Constraint) PatternRegexp() *regexp.Regexp {
	if c.PatternLit == nil || !c.PatternLit.Kept {
		return nil
	}
	return c.PatternLit.Regex
}
