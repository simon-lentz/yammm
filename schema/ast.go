package schema

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/simon-lentz/yammm/internal/expr"
	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/location"
)

type model struct {
	Name          string
	Imports       []*importDecl
	Types         []*typeDecl
	DataTypes     []*dataTypeDecl
	Documentation string
	Span          location.Span
	Lost          []parse.LostDecl // the declarations that did not parse after their name
}

type importDecl struct {
	Path  string
	Alias string // empty when unnamed
	Span  location.Span

	// PathRefused reports that the path literal has no value and is already reported. The loader binds a
	// written alias as failed.
	PathRefused bool
	// PathRaw is the path literal as the source wrote it, quotes included.
	PathRaw string
	// RefusedAlias is the alias a path refused on its text would derive. It binds nothing, and a reference
	// through it defers to the refusal.
	RefusedAlias string
}

// shownPath returns the path as a message shows it: the value quoted, or, for a path with no value, the
// source literal with each unprintable character escaped.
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

// unnamed reports whether the declaration has no alias. Its file is still loaded and judged, and no alias
// rule applies to it.
func (d *importDecl) unnamed() bool {
	return d.Alias == ""
}

type astTypeRef struct {
	Qualifier string // empty for a local type
	Name      string
	Span      location.Span
}

func (r astTypeRef) String() string {
	if r.Qualifier != "" {
		return r.Qualifier + "." + r.Name
	}
	return r.Name
}

type typeDecl struct {
	Name          string
	NameSpan      location.Span
	Inherits      []*astTypeRef
	Properties    []*propertyDecl
	Relations     []*relationDecl
	Invariants    []*invariantDecl
	Annotations   []*annotationDecl
	IsPart        bool
	IsAbstract    bool
	LostMember    bool // the body may lack a member its author wrote
	Documentation string
	Span          location.Span
}

type dataTypeDecl struct {
	Name          string
	Constraint    Constraint
	Documentation string
	Span          location.Span
	// Reference is the span of the datatype name the constraint reads, itself or as a List element.
	Reference location.Span
}

type propertyDecl struct {
	Name          string
	Constraint    Constraint
	DataTypeRef   DataTypeRef
	Optional      bool
	IsPrimaryKey  bool
	Documentation string
	Annotations   []*annotationDecl
	Span          location.Span
}

type relationDecl struct {
	Kind          RelationKind
	Name          string
	Target        *astTypeRef
	Optional      bool
	Many          bool
	Properties    []*propertyDecl // associations only
	Documentation string
	Span          location.Span
}

type invariantDecl struct {
	Name string
	Expr expr.Expression
	Text string // the expression as [Invariant.Expression] returns it
	// NoValue holds each literal in Expr that stands in for one with no value.
	NoValue       []parse.NoValueLiteral
	Documentation string
	Span          location.Span
}

type annotationDecl struct {
	Name          string
	Args          []annotationArgDecl
	Documentation string
	Span          location.Span

	// DetachedFromLine is the line of the property this annotation trails, set when it or an earlier
	// annotation of the property begins a line.
	DetachedFromLine int
}

type annotationArgDecl struct {
	Text  string
	Token annotationTokenKind
	Span  location.Span

	// Raw is the source spelling of a quoted string, whose Text is unquoted. It is empty for every other
	// kind.
	Raw string
}
