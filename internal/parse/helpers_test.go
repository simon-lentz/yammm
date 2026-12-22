package parse_test

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/expr"
	"github.com/simon-lentz/yammm/internal/gittree"
	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/internal/value"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
)

// parseString parses src as the source "s.yammm".
func parseString(src string) (*parse.File, []diagnostic.Issue) {
	return parse.Parse([]byte(src), yammmtest.Must(location.NewSourceID("s.yammm")))
}

// parseClean parses src, which must draw no issue.
func parseClean(t *testing.T, src string) *parse.File {
	t.Helper()
	file, issues := parseString(src)
	require.Empty(t, lines(src, issues), src)
	return file
}

// inType returns a schema whose type T holds an id on line 3 and members from line 4 on.
func inType(members string) string {
	return "schema \"s\"\ntype T {\n\tid String primary\n\t" + members + "\n}\n"
}

// invariant returns a schema whose type T holds an Integer n and, on line 5, one invariant of expression.
func invariant(expression string) string {
	return inType("n Integer\n\t! \"m\" " + expression)
}

// sites writes each issue as its code and the line and column it starts at.
func sites(issues []diagnostic.Issue) []string {
	var out []string
	for _, iss := range issues {
		out = append(out, fmt.Sprintf("%s@%d:%d", iss.Code(), iss.Span().Start.Line, iss.Span().Start.Column))
	}
	return out
}

// lines writes each issue as its site, the text it covers in brackets, and its message. The severity comes
// first when it is not error.
func lines(src string, issues []diagnostic.Issue) []string {
	out := sites(issues)
	for i, iss := range issues {
		out[i] += fmt.Sprintf(" [%s] %s", textAt(src, iss.Span()), iss.Message())
		if iss.Severity() != diagnostic.Error {
			out[i] = iss.Severity().String() + " " + out[i]
		}
	}
	return out
}

// valuelessLiterals returns the kind of each literal with no value in the one invariant of file's first type. Each
// must be a nil literal of the expression.
func valuelessLiterals(t *testing.T, file *parse.File) []parse.LiteralKind {
	t.Helper()
	require.Len(t, file.Types[0].Invariants, 1)
	inv := file.Types[0].Invariants[0]
	var kinds []parse.LiteralKind
	for _, nv := range inv.NoValue {
		assert.Nil(t, nv.Literal.Val)
		assert.True(t, slices.Contains(literalsOf(inv.Expr), nv.Literal), "the tree holds another literal")
		kinds = append(kinds, nv.Kind)
	}
	return kinds
}

func literalsOf(e expr.Expression) []*expr.Literal {
	switch ex := e.(type) {
	case *expr.Literal:
		return []*expr.Literal{ex}
	case expr.SExpr:
		var out []*expr.Literal
		for _, child := range ex.Children() {
			out = append(out, literalsOf(child)...)
		}
		return out
	}
	return nil
}

func messages(issues []diagnostic.Issue) []string {
	var out []string
	for _, iss := range issues {
		out = append(out, iss.Message())
	}
	return out
}

func textAt(src string, s location.Span) string {
	return src[s.Start.Offset:s.End.Offset]
}

// outline lists what the tree kept: each import, each datatype, each type with its extent and whether it lost a
// member, each member's name with its annotations', and each declaration recorded as lost.
func outline(file *parse.File) []string {
	var out []string
	for _, imp := range file.Imports {
		out = append(out, "import "+imp.Path)
	}
	for _, d := range file.DataTypes {
		out = append(out, "datatype "+d.Name)
	}
	for _, typ := range file.Types {
		s := fmt.Sprintf("type %s %d:%d-%d:%d", typ.Name,
			typ.Span.Start.Line, typ.Span.Start.Column, typ.Span.End.Line, typ.Span.End.Column)
		if typ.LostMember {
			s += " lost a member"
		}
		out = append(out, s)
		for _, a := range typ.Annotations {
			out = append(out, "@@"+a.Name)
		}
		for _, p := range typ.Properties {
			words := []string{p.Name}
			for _, a := range p.Annotations {
				words = append(words, "@"+a.Name)
			}
			out = append(out, strings.Join(words, " "))
		}
		for _, r := range typ.Relations {
			out = append(out, r.Name)
		}
		for _, inv := range typ.Invariants {
			if inv.MessageRefused {
				out = append(out, "! refused "+inv.MessageRaw)
				continue
			}
			out = append(out, "! "+inv.Message)
		}
	}
	for _, l := range file.Lost {
		kind := "type"
		if l.DataType {
			kind = "datatype"
		}
		out = append(out, "lost "+kind+" "+l.Name)
	}
	return out
}

// trackedFiles lists the module's files: git's index in a work tree, so an untracked fixture stays out.
func trackedFiles(t *testing.T) []string {
	t.Helper()
	files, err := gittree.Files(moduleRoot)
	require.NoError(t, err)
	return files
}

// moduleRoot is the module's root from this package's directory.
const moduleRoot = "../.."

// The projection is syntax-level, with no semantic resolution and no unquoting, so a golden diff is a fact
// about this parser and never about a later phase.

// projSpan is a byte range, start inclusive, end exclusive. The zero value stands for no position.
type projSpan struct {
	Start int `json:"s"`
	End   int `json:"e"`
}

type projSchema struct {
	Name      string         `json:"name"` // raw STRING spelling, quotes included
	Doc       string         `json:"doc,omitempty"`
	Span      projSpan       `json:"span"`
	Imports   []projImport   `json:"imports,omitempty"`
	DataTypes []projDataType `json:"datatypes,omitempty"`
	Types     []projType     `json:"types,omitempty"`
	// Expressions is the extent of each invariant's expression.
	Expressions []projSpan `json:"expressions,omitempty"`
	Diags       []projDiag `json:"diags,omitempty"`
}

type projImport struct {
	Path         string   `json:"path"`
	Alias        string   `json:"alias,omitempty"` // empty when derived; derivation is loader semantics, not syntax
	AliasRefused bool     `json:"alias_refused,omitempty"`
	Span         projSpan `json:"span"`
}

type projDataType struct {
	Name       string         `json:"name"`
	Doc        string         `json:"doc,omitempty"`
	Constraint projConstraint `json:"constraint"`
	Span       projSpan       `json:"span"`
}

type projType struct {
	Name       string        `json:"name"`
	NameSpan   projSpan      `json:"name_span"`
	Abstract   bool          `json:"abstract,omitempty"`
	Part       bool          `json:"part,omitempty"`
	Doc        string        `json:"doc,omitempty"`
	Extends    []projTypeRef `json:"extends,omitempty"`
	Props      []projProp    `json:"props,omitempty"`
	Rels       []projRel     `json:"rels,omitempty"`
	TypeAnns   []projAnn     `json:"type_anns,omitempty"`
	Invariants []projInv     `json:"invariants,omitempty"`
	Span       projSpan      `json:"span"`
}

// projRel is one association or composition. An omitted multiplicity is optional and single.
type projRel struct {
	Kind     string      `json:"kind"` // "assoc" | "comp"
	Name     string      `json:"name"`
	NameSpan projSpan    `json:"name_span"`
	Doc      string      `json:"doc,omitempty"`
	Target   projTypeRef `json:"target"`
	Optional bool        `json:"optional,omitempty"`
	Many     bool        `json:"many,omitempty"`
	Props    []projProp  `json:"props,omitempty"` // edge properties; a composition can carry none
	Span     projSpan    `json:"span"`
}

type projTypeRef struct {
	Qualifier string   `json:"qualifier,omitempty"`
	Name      string   `json:"name"`
	Span      projSpan `json:"span"`
}

type projProp struct {
	Name       string         `json:"name"`
	Doc        string         `json:"doc,omitempty"`
	Constraint projConstraint `json:"constraint"`
	Primary    bool           `json:"primary,omitempty"`
	Required   bool           `json:"required,omitempty"` // as written; primary implies required at the semantic layer, not here
	Anns       []projAnn      `json:"anns,omitempty"`
	Span       projSpan       `json:"span"`
}

type projAnn struct {
	Name             string    `json:"name"`
	Args             []projArg `json:"args,omitempty"`
	HasParens        bool      `json:"has_parens,omitempty"`
	Doc              string    `json:"doc,omitempty"`
	DetachedFromLine int       `json:"detached_from_line,omitempty"`
	Span             projSpan  `json:"span"`
}

type projArg struct {
	Kind string   `json:"kind"` // "ident" | "literal"
	Text string   `json:"text"` // raw source spelling
	Span projSpan `json:"span"`
}

type projInv struct {
	Msg  string   `json:"msg"` // raw STRING spelling
	Doc  string   `json:"doc,omitempty"`
	Expr string   `json:"expr"` // canonical S-expression rendering
	Span projSpan `json:"span"`
}

type projConstraint struct {
	Kind string          `json:"kind"`
	Args []string        `json:"args,omitempty"`
	Elem *projConstraint `json:"elem,omitempty"`
	Span projSpan        `json:"span"`
}

// projDiag is one diagnostic. Severity is recorded because a code alone cannot tell a rejection from a note:
// the minus before '_' is a Warning under a code that also carries Errors.
type projDiag struct {
	Code     string   `json:"code"`
	Severity string   `json:"severity,omitempty"`
	Msg      string   `json:"msg"`
	Span     projSpan `json:"span"`
	Line     int      `json:"line,omitempty"` // 1-based start line
	EndLine  int      `json:"end_line,omitempty"`
}

// project parses one source and projects the result, adding no diagnostic of its own.
func project(name, src string) (*projSchema, []diagnostic.Issue) {
	file, issues := parse.Parse([]byte(src), yammmtest.Must(location.NewSourceID(name)))

	p := projector{src: src}
	out := &projSchema{
		Name: file.NameRaw,
		Doc:  file.Doc,
		Span: p.span(file.Span),
	}
	for _, imp := range file.Imports {
		n := projImport{Path: imp.PathRaw, AliasRefused: imp.AliasRefused, Span: p.span(imp.Span)}
		if imp.HasAlias {
			n.Alias = imp.Alias
		}
		out.Imports = append(out.Imports, n)
	}
	for _, dt := range file.DataTypes {
		out.DataTypes = append(out.DataTypes, projDataType{
			Name:       dt.Name,
			Doc:        dt.Doc,
			Constraint: p.constraint(dt.Constraint),
			Span:       p.span(dt.Span),
		})
	}
	for _, ty := range file.Types {
		out.Types = append(out.Types, p.typeDecl(ty))
		for _, inv := range ty.Invariants {
			out.Expressions = append(out.Expressions, p.span(inv.ExprSpan))
		}
	}
	for _, iss := range issues {
		out.Diags = append(out.Diags, p.diag(iss))
	}
	sortDiags(out.Diags)
	return out, issues
}

type projector struct{ src string }

func (p projector) typeDecl(ty *parse.TypeDecl) projType {
	nt := projType{
		Name:     ty.Name,
		NameSpan: p.span(ty.NameSpan),
		Abstract: ty.IsAbstract,
		Part:     ty.IsPart,
		Doc:      ty.Doc,
		Span:     p.span(ty.Span),
	}
	for _, ext := range ty.Extends {
		nt.Extends = append(nt.Extends, p.typeRef(ext))
	}
	for _, prop := range ty.Properties {
		nt.Props = append(nt.Props, p.prop(prop))
	}
	for _, rel := range ty.Relations {
		nt.Rels = append(nt.Rels, p.rel(rel))
	}
	for _, ann := range ty.Annotations {
		nt.TypeAnns = append(nt.TypeAnns, p.ann(ann))
	}
	for _, inv := range ty.Invariants {
		nt.Invariants = append(nt.Invariants, projInv{
			Msg:  inv.MessageRaw,
			Doc:  inv.Doc,
			Expr: renderExpr(inv.Expr),
			Span: p.span(inv.Span),
		})
	}
	return nt
}

func (p projector) rel(r *parse.Relation) projRel {
	kind := "assoc"
	if r.Kind == parse.RelationComposition {
		kind = "comp"
	}
	nr := projRel{
		Kind:     kind,
		Name:     r.Name,
		NameSpan: p.span(r.NameSpan),
		Doc:      r.Doc,
		Optional: r.Optional,
		Many:     r.Many,
		Target:   p.typeRef(r.Target),
		Span:     p.span(r.Span),
	}
	for _, ep := range r.Properties {
		nr.Props = append(nr.Props, p.prop(ep))
	}
	return nr
}

func (p projector) prop(pr *parse.Property) projProp {
	np := projProp{
		Name:       pr.Name,
		Doc:        pr.Doc,
		Constraint: p.constraint(pr.Constraint),
		Primary:    pr.IsPrimaryKey,
		Required:   pr.IsRequired,
		Span:       p.span(pr.Span),
	}
	for _, a := range pr.Annotations {
		np.Anns = append(np.Anns, p.ann(a))
	}
	return np
}

func (p projector) ann(a *parse.Annotation) projAnn {
	na := projAnn{
		Name:             a.Name,
		HasParens:        a.HasParens,
		Doc:              a.Doc,
		DetachedFromLine: a.DetachedFromLine,
		Span:             p.span(a.Span),
	}
	for _, arg := range a.Args {
		na.Args = append(na.Args, projArg{
			Kind: argKind(arg.Kind),
			Text: argText(arg),
			Span: p.span(arg.Span),
		})
	}
	return na
}

func argKind(k parse.ArgKind) string {
	if k == parse.ArgIdentifier {
		return "ident"
	}
	return "literal"
}

// argText returns the source spelling, which only a quoted string that unquoted cleanly keeps in Raw.
func argText(a parse.Arg) string {
	if a.Kind == parse.ArgString {
		return a.Raw
	}
	return a.Text
}

func (p projector) typeRef(r *parse.TypeRef) projTypeRef {
	return projTypeRef{
		Qualifier: r.Qualifier,
		Name:      r.Name,
		Span:      p.span(r.Span),
	}
}

// constraint projects the written arguments, never the computed values, so a golden cannot turn on how a
// number is parsed.
func (p projector) constraint(c *parse.Constraint) projConstraint {
	n := projConstraint{Kind: projConstraintKinds[c.Kind], Span: p.span(c.Span)}
	switch c.Kind {
	case parse.ConstraintInteger, parse.ConstraintFloat:
		if c.Bounds != nil {
			n.Args = []string{boundText(c.Bounds.Min), boundText(c.Bounds.Max)}
		}
	case parse.ConstraintString:
		if c.Bounds != nil {
			n.Args = []string{c.Bounds.Min.Text, c.Bounds.Max.Text}
		}
	case parse.ConstraintList:
		elem := p.constraint(c.Elem)
		n.Elem = &elem
		if c.Bounds != nil {
			n.Args = []string{c.Bounds.Min.Text, c.Bounds.Max.Text}
		}
	case parse.ConstraintEnum:
		n.Args = rawLits(c.EnumLits)
	case parse.ConstraintPattern:
		n.Args = []string{c.PatternLit.Raw}
	case parse.ConstraintVector:
		n.Args = []string{c.DimsLit.Text}
	case parse.ConstraintAlias:
		name := c.Alias.Name
		if c.Alias.Qualifier != "" {
			name = c.Alias.Qualifier + "." + name
		}
		n.Args = []string{name}
	case parse.ConstraintBoolean, parse.ConstraintTimestamp, parse.ConstraintDate, parse.ConstraintUUID:
	}
	return n
}

var projConstraintKinds = map[parse.ConstraintKind]string{
	parse.ConstraintInteger:   "Integer",
	parse.ConstraintFloat:     "Float",
	parse.ConstraintBoolean:   "Boolean",
	parse.ConstraintString:    "String",
	parse.ConstraintEnum:      "Enum",
	parse.ConstraintPattern:   "Pattern",
	parse.ConstraintTimestamp: "Timestamp",
	parse.ConstraintDate:      "Date",
	parse.ConstraintUUID:      "UUID",
	parse.ConstraintVector:    "Vector",
	parse.ConstraintList:      "List",
	parse.ConstraintAlias:     "Alias",
}

func boundText(b parse.Bound) string {
	if b.Neg {
		return "-" + b.Text
	}
	return b.Text
}

func rawLits(lits []parse.Literal) []string {
	var out []string
	for _, lit := range lits {
		out = append(out, lit.Raw)
	}
	return out
}

func (p projector) diag(iss diagnostic.Issue) projDiag {
	sp := iss.Span()
	return projDiag{
		Code:     iss.Code().String(),
		Severity: iss.Severity().String(),
		Msg:      iss.Message(),
		Span:     projSpan{Start: sp.Start.Offset, End: sp.End.Offset},
		Line:     lineOf(p.src, sp.Start.Offset),
		EndLine:  lineOf(p.src, sp.End.Offset),
	}
}

func (p projector) span(s location.Span) projSpan {
	return projSpan{Start: s.Start.Offset, End: s.End.Offset}
}

func lineOf(src string, offset int) int {
	return 1 + strings.Count(src[:offset], "\n")
}

// sortDiags orders diagnostics by position and code, so a golden records a set rather than an emission order.
func sortDiags(ds []projDiag) {
	slices.SortStableFunc(ds, func(a, b projDiag) int {
		return cmp.Or(cmp.Compare(a.Span.Start, b.Span.Start), cmp.Compare(a.Span.End, b.Span.End), cmp.Compare(a.Code, b.Code))
	})
}

// renderExpr writes an expression's tree: an operator and its operands in parentheses, a call's arguments and
// parameters as (args …) and (params …), and <nil> for a call with no body.
func renderExpr(e expr.Expression) string {
	switch v := e.(type) {
	case nil:
		return "<nil>"
	case expr.SExpr:
		return "(" + strings.Join(append([]string{v.Op()}, renderAll(v.Children())...), " ") + ")"
	case *expr.Literal:
		return renderLiteral(v.Val)
	default:
		return fmt.Sprintf("<%T>", v)
	}
}

func renderAll(list []expr.Expression) []string {
	out := make([]string, len(list))
	for i, e := range list {
		out[i] = renderExpr(e)
	}
	return out
}

// renderLiteral writes a float with a point or an exponent, so 5.0 is not the integer 5.
func renderLiteral(val any) string {
	switch v := val.(type) {
	case nil:
		return "nil"
	case string:
		return strconv.Quote(v)
	case int64:
		return strconv.FormatInt(v, 10)
	case float64:
		return string(value.AppendWrittenFloat(nil, v))
	case bool:
		return strconv.FormatBool(v)
	case *regexp.Regexp:
		return "/" + v.String() + "/"
	case []expr.Expression:
		return "(args " + strings.Join(renderAll(v), " ") + ")"
	case []string:
		return "(params " + strings.Join(v, " ") + ")"
	default:
		return fmt.Sprintf("<?%T>", val)
	}
}
