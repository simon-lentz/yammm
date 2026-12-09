package schema

import (
	"fmt"
	"math"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/internal/source"
	"github.com/simon-lentz/yammm/location"
)

// schemaParser adapts the parser's node tree onto this package's decl model.
// Spans, constraint values and recovery are settled before a node arrives, so
// this layer re-parses no spelling; it owns only the loading decisions the
// parser leaves out, which is alias derivation and the reserved-word refusal.
type schemaParser struct {
	sourceID  location.SourceID
	collector *diag.Collector
}

// newParser creates a new schemaParser for the given source.
func newParser(sourceID location.SourceID, collector *diag.Collector) *schemaParser {
	return &schemaParser{sourceID: sourceID, collector: collector}
}

// Parse parses the source content and returns an AST model, collecting parse
// errors in the provided collector. It returns nil when no usable schema name
// was produced, which stops the loader before completion: a nameless model
// draws a cascade of diagnostics that all restate the one real defect.
func (p *schemaParser) Parse(source []byte) *model {
	file, issues := parse.Parse(source, p.sourceID)
	p.collector.CollectAll(issues)

	if file.SchemaNameFailed {
		return nil
	}

	m := &model{
		Name:          file.Name,
		Span:          file.Span,
		Documentation: file.Doc,
		Lost:          file.Lost,
	}
	for _, imp := range file.Imports {
		m.Imports = append(m.Imports, p.importDecl(imp))
	}
	for _, dt := range file.DataTypes {
		constraint, ref := p.constraint(dt.Constraint)
		m.DataTypes = append(m.DataTypes, &dataTypeDecl{
			Name:          dt.Name,
			Constraint:    constraint,
			Documentation: dt.Doc,
			Span:          dt.Span,
			Reference:     ref.Span(),
		})
	}
	for _, t := range file.Types {
		m.Types = append(m.Types, p.typeDecl(t))
	}
	return m
}

// importDecl resolves an import's alias. A path that derives a reserved one
// draws E_INVALID_ALIAS, and the import is kept for its path with no alias, as
// one whose written alias the parser refused is. The parser records only an
// alias the source wrote, so a derived alias's refusal belongs here.
func (p *schemaParser) importDecl(imp *parse.Import) *importDecl {
	alias := imp.Alias
	if imp.AliasRefused {
		return &importDecl{Path: imp.Path, PathRefused: imp.PathRefused, PathRaw: imp.PathRaw, Span: imp.Span}
	}
	if !imp.HasAlias {
		// A path with no value derives no alias, and nor does one the
		// import-path rule refuses: the loader refuses that path at its
		// declaration, and an alias derived from it would draw a duplicate the
		// source never wrote.
		if imp.PathRefused {
			return &importDecl{PathRefused: true, Span: imp.Span}
		}
		if source.CheckImportPath(imp.Path) != nil {
			decl := &importDecl{Path: imp.Path, PathRaw: imp.PathRaw, Span: imp.Span}
			if !source.NamesNoFile(imp.Path) {
				decl.RefusedAlias = deriveAliasFromPath(imp.Path)
			}
			return decl
		}
		alias = deriveAliasFromPath(imp.Path)
		if parse.IsReserved(alias) {
			p.collector.Collect(diag.NewIssue(diag.Error, diag.E_INVALID_ALIAS,
				fmt.Sprintf("import alias %q is a reserved keyword; use 'as <alias>' to choose another", alias)).
				WithSpan(imp.Span).Build())
			return &importDecl{Path: imp.Path, PathRaw: imp.PathRaw, Span: imp.Span}
		}
	}
	return &importDecl{Path: imp.Path, PathRefused: imp.PathRefused, PathRaw: imp.PathRaw, Alias: alias, Span: imp.Span}
}

func (p *schemaParser) typeDecl(t *parse.TypeDecl) *typeDecl {
	out := &typeDecl{
		Name:          t.Name,
		NameSpan:      t.NameSpan,
		IsAbstract:    t.IsAbstract,
		IsPart:        t.IsPart,
		LostMember:    t.LostMember,
		Documentation: t.Doc,
		Span:          t.Span,
	}
	for _, ref := range t.Extends {
		out.Inherits = append(out.Inherits, typeRef(ref))
	}
	for _, prop := range t.Properties {
		out.Properties = append(out.Properties, p.property(prop))
	}
	for _, rel := range t.Relations {
		out.Relations = append(out.Relations, p.relationDecl(rel))
	}
	for _, inv := range t.Invariants {
		// The decl layer calls the invariant's message string its name.
		out.Invariants = append(out.Invariants, &invariantDecl{
			Name:          inv.Message,
			Expr:          inv.Expr,
			Text:          inv.Text,
			NoValue:       inv.NoValue,
			Documentation: inv.Doc,
			Span:          inv.Span,
		})
	}
	for _, ann := range t.Annotations {
		out.Annotations = append(out.Annotations, annotationDeclOf(ann))
	}
	return out
}

// property maps a type-body property. A primary key is required by definition,
// which is why Optional reads both modifiers where the edge-property form below
// reads one.
func (p *schemaParser) property(prop *parse.Property) *propertyDecl {
	constraint, ref := p.constraint(prop.Constraint)
	out := &propertyDecl{
		Name:          prop.Name,
		Constraint:    constraint,
		DataTypeRef:   ref,
		Optional:      !prop.IsRequired && !prop.IsPrimaryKey,
		IsPrimaryKey:  prop.IsPrimaryKey,
		Documentation: prop.Doc,
		Span:          prop.Span,
	}
	for _, ann := range prop.Annotations {
		out.Annotations = append(out.Annotations, annotationDeclOf(ann))
	}
	return out
}

// edgeProperty maps a relation's edge property, which carries no annotations
// and never a primary key — the grammar admits neither in that position.
func (p *schemaParser) edgeProperty(prop *parse.Property) *propertyDecl {
	constraint, ref := p.constraint(prop.Constraint)
	return &propertyDecl{
		Name:          prop.Name,
		Constraint:    constraint,
		DataTypeRef:   ref,
		Optional:      !prop.IsRequired,
		Documentation: prop.Doc,
		Span:          prop.Span,
	}
}

func (p *schemaParser) relationDecl(rel *parse.Relation) *relationDecl {
	out := &relationDecl{
		Kind:          relationKind(rel.Kind),
		Name:          rel.Name,
		Target:        typeRef(rel.Target),
		Optional:      rel.Optional,
		Many:          rel.Many,
		Documentation: rel.Doc,
		Span:          rel.Span,
	}
	for _, prop := range rel.Properties {
		out.Properties = append(out.Properties, p.edgeProperty(prop))
	}
	return out
}

func relationKind(k parse.RelationKind) RelationKind {
	if k == parse.RelationComposition {
		return RelationComposition
	}
	return RelationAssociation
}

func typeRef(r *parse.TypeRef) *astTypeRef {
	if r == nil {
		return nil
	}
	return &astTypeRef{Qualifier: r.Qualifier, Name: r.Name, Span: r.Span}
}

func annotationDeclOf(a *parse.Annotation) *annotationDecl {
	out := &annotationDecl{
		Name:             a.Name,
		Documentation:    a.Doc,
		Span:             a.Span,
		DetachedFromLine: a.DetachedFromLine,
	}
	if len(a.Args) == 0 {
		return out
	}
	out.Args = make([]annotationArgDecl, 0, len(a.Args))
	for _, arg := range a.Args {
		out.Args = append(out.Args, annotationArgDecl{
			Text:  arg.Text,
			Token: annotationToken(arg.Kind),
			Span:  arg.Span,
			Raw:   arg.Raw,
		})
	}
	return out
}

func annotationToken(k parse.ArgKind) annotationTokenKind {
	//exhaustive:enforce
	switch k {
	case parse.ArgIdentifier:
		return tokenIdentifier
	case parse.ArgLiteral:
		return tokenLiteral
	case parse.ArgString:
		return tokenString
	}
	return tokenIdentifier // unreachable: ArgKind has exactly the three forms above
}

// constraint builds the decl layer's constraint from a parsed one, plus the
// data-type reference an alias carries for go-to-definition. A constraint whose
// argument the parser refused is built with its kind; nil means no constraint
// was parsed.
func (p *schemaParser) constraint(c *parse.Constraint) (Constraint, DataTypeRef) {
	if c == nil {
		return nil, DataTypeRef{}
	}
	//exhaustive:enforce
	switch c.Kind {
	case parse.ConstraintInteger:
		return integerConstraint(c), DataTypeRef{}
	case parse.ConstraintFloat:
		return floatConstraint(c), DataTypeRef{}
	case parse.ConstraintBoolean:
		return newBooleanConstraint(), DataTypeRef{}
	case parse.ConstraintString:
		return stringConstraint(c), DataTypeRef{}
	case parse.ConstraintEnum:
		values := c.EnumValues()
		return parsedEnumConstraint(values, len(c.EnumLits)-len(values)), DataTypeRef{}
	case parse.ConstraintPattern:
		return parsedPatternConstraint(c.PatternRegexp()), DataTypeRef{}
	case parse.ConstraintTimestamp:
		return newTimestampConstraint(), DataTypeRef{}
	case parse.ConstraintDate:
		return newDateConstraint(), DataTypeRef{}
	case parse.ConstraintUUID:
		return newUUIDConstraint(), DataTypeRef{}
	case parse.ConstraintVector:
		if c.VectorDims == nil {
			// The parser refused the dimension: the constraint keeps its kind,
			// and no rule reads the dimension.
			return VectorConstraint{refused: true}, DataTypeRef{}
		}
		return newVectorConstraint(*c.VectorDims), DataTypeRef{}
	case parse.ConstraintList:
		return p.listConstraint(c)
	case parse.ConstraintAlias:
		return aliasConstraint(c)
	}
	return nil, DataTypeRef{} // unreachable: ConstraintKind has exactly the twelve forms above
}

// aliasConstraint is the one form yielding two outputs from one node: the
// constraint resolved during completion, and the reference the LSP navigates
// from. The span covers the whole reference, qualifier included, so
// go-to-definition selects what the author wrote.
func aliasConstraint(c *parse.Constraint) (Constraint, DataTypeRef) {
	ref := c.Alias
	if ref == nil {
		return nil, DataTypeRef{}
	}
	fullName := ref.Name
	if ref.Qualifier != "" {
		fullName = ref.Qualifier + "." + ref.Name
	}
	return newAliasConstraint(fullName, nil), DataTypeRef{qualifier: ref.Qualifier, name: ref.Name, span: ref.Span}
}

// within returns bound, or nil when it equals edge: a bound at its domain's
// edge admits every value of the domain, so a constraint that holds it is the
// unbounded one, and keeping it would give one set two values that print, hash
// and narrow apart. [completer.resolveConstraint] keeps the bounds of a List
// these functions built, so it needs no rule of its own.
func within[T comparable](bound *T, edge T) *T {
	if bound != nil && *bound == edge {
		return nil
	}
	return bound
}

func integerConstraint(c *parse.Constraint) Constraint {
	lo, hi := within(c.IntMin, math.MinInt64), within(c.IntMax, math.MaxInt64)
	out := newIntegerConstraint()
	switch {
	case lo != nil && hi != nil:
		out = integerBetween(*lo, *hi)
	case lo != nil:
		out = integerMin(*lo)
	case hi != nil:
		out = integerMax(*hi)
	}
	out.refusal = refusalOf(c)
	return out
}

// refusalOf returns the bounds of c the parser refused. A bound the load drops
// at its domain's edge is no bound, and not refused.
func refusalOf(c *parse.Constraint) refusal {
	return refusal{minRefused: c.MinRefused, maxRefused: c.MaxRefused}
}

// floatConstraint drops a bound of ±MaxFloat64: a Float value is finite, so
// those are its domain's edges.
func floatConstraint(c *parse.Constraint) Constraint {
	lo, hi := unsignedZero(within(c.FloatMin, -math.MaxFloat64)), unsignedZero(within(c.FloatMax, math.MaxFloat64))
	out := newFloatConstraint()
	switch {
	case lo != nil && hi != nil:
		out = floatBetween(*lo, *hi)
	case lo != nil:
		out = floatMin(*lo)
	case hi != nil:
		out = floatMax(*hi)
	}
	out.refusal = refusalOf(c)
	return out
}

// unsignedZero returns bound with -0 read as 0: the two admit one set, so a
// constraint holds one value for it and prints it one way.
func unsignedZero(bound *float64) *float64 {
	if bound != nil && *bound == 0 {
		return new(0.0)
	}
	return bound
}

func stringConstraint(c *parse.Constraint) Constraint {
	lo, hi := lengthBounds(c)
	out := newStringConstraint()
	switch {
	case lo != nil && hi != nil:
		out = stringLenBetween(*lo, *hi)
	case lo != nil:
		out = stringMinLen(*lo)
	case hi != nil:
		out = stringMaxLen(*hi)
	}
	out.refusal = refusalOf(c)
	return out
}

// lengthBounds returns a String's or a List's length bounds, less a bound at
// the edge of a length's domain, 0 and MaxInt64.
func lengthBounds(c *parse.Constraint) (lo, hi *int64) {
	return within(c.LenMin, 0), within(c.LenMax, math.MaxInt64)
}

// listConstraint returns nil when the element type is unusable, because a list
// of nothing is not a datatype the layer above can validate against. The
// element's data-type reference passes through: List<Alias> is a property whose
// declared type names that alias, and go-to-definition on it must land there.
func (p *schemaParser) listConstraint(c *parse.Constraint) (Constraint, DataTypeRef) {
	elem, ref := p.constraint(c.Elem)
	if elem == nil {
		return nil, DataTypeRef{}
	}
	lo, hi := lengthBounds(c)
	out := newListConstraint(elem)
	switch {
	case lo != nil && hi != nil:
		out = listLenBetween(elem, *lo, *hi)
	case lo != nil:
		out = listMinLen(elem, *lo)
	case hi != nil:
		out = listMaxLen(elem, *hi)
	}
	out.refusal = refusalOf(c)
	return out, ref
}
