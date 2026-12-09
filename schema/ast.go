package schema

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/simon-lentz/yammm/internal/expr"
	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/location"
)

// model is the syntax-level representation of a YAMMM schema file. It carries
// only the information produced by parsing; semantic completion happens in
// internal/complete.
type model struct {
	Name          string
	Imports       []*importDecl
	Types         []*typeDecl
	DataTypes     []*dataTypeDecl
	Documentation string
	Span          location.Span
	Lost          []parse.LostDecl // the declarations that did not parse after their name
}

// importDecl represents an import statement in a schema file.
type importDecl struct {
	Path  string        // Raw path string (unescaped)
	Alias string        // Written or derived alias; empty when unnamed
	Span  location.Span // Source location for diagnostics

	// PathRefused reports that the source's path literal has no value and is
	// already reported. An alias the source wrote is declared and names no
	// file: the loader looks nothing up for it and binds the alias as failed.
	// With no alias written, Alias is empty; see [importDecl.unnamed].
	PathRefused bool
	// PathRaw is the path literal as the source wrote it, quotes included; a
	// path with no value and no alias has none. It is what a message shows for
	// a path that has no value.
	PathRaw string
	// RefusedAlias is the alias a path the import-path rule refuses would
	// derive, with no alias written. It binds nothing, but a reference through
	// it defers to the refusal, as one through a failed import does.
	RefusedAlias string
}

// shownPath returns the path as a message shows it: the value quoted, or, for
// a path with no value, the literal as the source wrote it. A byte or a
// character of the literal that a message cannot carry, such as the NUL the
// path was refused for, is written as the escape %q gives it.
func (d *importDecl) shownPath() string {
	if !d.PathRefused {
		return strconv.Quote(d.Path)
	}
	var b strings.Builder
	for i := 0; i < len(d.PathRaw); {
		r, size := utf8.DecodeRuneInString(d.PathRaw[i:])
		if r == utf8.RuneError || !strconv.IsPrint(r) {
			quoted := strconv.Quote(d.PathRaw[i : i+size])
			b.WriteString(quoted[1 : len(quoted)-1])
		} else {
			b.WriteString(d.PathRaw[i : i+size])
		}
		i += size
	}
	return b.String()
}

// unnamed reports that the declaration has no alias: its "as" clause did not
// parse, or the source wrote none and its path has no value, is one the
// import-path rule refuses ([source.CheckImportPath]) or derives a reserved
// word. It is still an import declaration, which a context
// that takes no import refuses and counts, and a file its path names is loaded
// and judged. Nothing can refer to it, so no alias rule applies to it.
func (d *importDecl) unnamed() bool {
	return d.Alias == ""
}

// astTypeRef represents a reference to a type, possibly qualified by an import alias.
type astTypeRef struct {
	Qualifier string        // Empty for local types; import alias otherwise
	Name      string        // Type name (UC_WORD)
	Span      location.Span // Source location for diagnostics
}

// String returns the fully qualified name (e.g., "parts.Wheel" or "Wheel").
func (r astTypeRef) String() string {
	if r.Qualifier != "" {
		return r.Qualifier + "." + r.Name
	}
	return r.Name
}

// typeDecl represents the raw declaration of a type in the DSL.
// Note: PluralName is not supported in v2.
type typeDecl struct {
	Name          string
	NameSpan      location.Span // Precise span of just the type name token
	Inherits      []*astTypeRef
	Properties    []*propertyDecl
	Relations     []*relationDecl
	Invariants    []*invariantDecl
	Annotations   []*annotationDecl // Type-level @@name(args) members
	IsPart        bool
	IsAbstract    bool
	LostMember    bool // the body may lack a member its author wrote
	Documentation string
	Span          location.Span // Span of the entire type declaration
}

// dataTypeDecl represents a named data type alias declaration in the DSL.
type dataTypeDecl struct {
	Name          string
	Constraint    Constraint // Typed constraint (not []string)
	Documentation string
	Span          location.Span
	// Reference is the span of the datatype name the constraint reads, itself
	// or as a List element, when it reads one.
	Reference location.Span
}

// propertyDecl mirrors the parsed property syntax before semantic validation.
type propertyDecl struct {
	Name          string
	Constraint    Constraint  // Typed constraint (not []string)
	DataTypeRef   DataTypeRef // Reference to DataType (for alias constraints)
	Optional      bool
	IsPrimaryKey  bool
	Documentation string
	Annotations   []*annotationDecl // Property-trailing @name(args) decorators
	Span          location.Span
}

// relationDecl captures association and composition declarations. Associations
// may embed additional edge properties; compositions do not.
// Note: Where clause is not supported in v2 (use edge properties instead).
type relationDecl struct {
	Kind          RelationKind
	Name          string
	Target        *astTypeRef
	Optional      bool
	Many          bool
	Properties    []*propertyDecl // Edge properties (associations only)
	Documentation string
	Span          location.Span
}

// invariantDecl wraps the parsed expression for an invariant attached to a
// type. The expression is kept in compiled form so the instance layer can
// evaluate it without re-parsing.
type invariantDecl struct {
	Name string
	Expr expr.Expression // Compiled expression
	Text string          // the expression as [Invariant.Expression] returns it
	// NoValue holds each literal in Expr that stands in for one with no
	// value, with the kind of literal the source wrote.
	NoValue       []parse.NoValueLiteral
	Documentation string
	Span          location.Span
}

// annotationDecl is the parsed form of a @name / @@name annotation, before
// semantic validation. Documentation is only populated for type-level (@@)
// annotations, which may carry a leading doc comment.
type annotationDecl struct {
	Name          string
	Args          []annotationArgDecl
	Documentation string
	Span          location.Span

	// DetachedFromLine is the source line of the property this annotation was
	// parsed as trailing, set when the annotation or an earlier one of the
	// property begins a line — the shape where what the author wrote and what
	// the grammar binds can disagree. Zero for any other annotation and for
	// every type-level one.
	DetachedFromLine int
}

// annotationArgDecl is one parsed annotation argument. Token records whether
// the argument was an identifier or a literal so completion can distinguish
// "expected a reference, got a literal" from a bad identifier.
type annotationArgDecl struct {
	Text  string
	Token annotationTokenKind
	Span  location.Span

	// Raw is the source spelling of a quoted string, whose Text holds the
	// unquoted value; empty for every other kind.
	Raw string
}
