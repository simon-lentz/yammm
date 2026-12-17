package schema

import (
	"iter"
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/annotation"
	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/location"
)

var vectorSimilarityText = strings.Join(slices.Collect(annotation.VectorSimilarity()), " or ")

// annotationValidators pairs each annotation in [annotation.All] with the check of one occurrence. A key
// absent here is an unknown annotation at that placement.
var annotationValidators = map[annotation.Key]func(c *completer, t Type, prop Property, a Annotation){
	{Placement: annotation.Property, Name: "index"}:     validateIndexProperty,
	{Placement: annotation.Type, Name: "index"}:         validateIndexType,
	{Placement: annotation.Property, Name: "vector"}:    validateVectorProperty,
	{Placement: annotation.Property, Name: "fulltext"}:  validateFulltextProperty,
	{Placement: annotation.Type, Name: "fulltext"}:      validateFulltextType,
	{Placement: annotation.Property, Name: "writeOnce"}: validateWriteOnceProperty,
}

// validateAnnotations checks own annotations, since an inherited one was checked at its declaring type. It
// reads the own sets, so inheritance dedup cannot mask an own-body duplicate.
func (c *completer) validateAnnotations() {
	for _, t := range c.schema.types {
		c.validateTypeAnnotations(t)
		for p := range t.Properties() {
			c.validatePropertyAnnotations(t, p)
		}
		c.validateInheritedHolderRules(t)
	}
}

// validateInheritedHolderRules applies the rule that depends on the holding type, @writeOnce on a part, to
// inherited properties. It reports at the part type, since the annotation is legal where it was declared.
func (c *completer) validateInheritedHolderRules(t Type) {
	if !t.IsPart() {
		return
	}
	own := make(map[Property]bool, len(t.properties))
	for p := range t.Properties() {
		own[p] = true
	}
	for p := range t.AllProperties() {
		if own[p.Origin()] {
			continue
		}
		if _, ok := p.Annotation("writeOnce"); !ok {
			continue
		}
		a, ok := c.writeOnceEntry(t, p.Name())
		if !ok {
			continue
		}
		c.errorfRelated(t.NameSpan(), diag.E_INVALID_ANNOTATION_TARGET,
			[]diag.RelatedInfo{{Span: a.Span(), Message: "@writeOnce declared here"}},
			"@writeOnce cannot annotate property %q inherited by part type %q; a part is replaced on every parent write",
			p.Name(), c.typeRef(t))
	}
}

// writeOnceEntry returns the @writeOnce that the first direct supertype of t that is not a part carries on
// property name. A part supertype draws its own issue, whose fix clears t.
func (c *completer) writeOnceEntry(t Type, name string) (Annotation, bool) {
	for _, s := range c.directSuperTypes(t) {
		if s.IsPart() {
			continue
		}
		if q, ok := s.Property(name); ok {
			if a, ok := q.Annotation("writeOnce"); ok {
				return a, true
			}
		}
	}
	return Annotation{}, false
}

func (c *completer) validatePropertyAnnotations(t Type, prop Property) {
	seen := make(map[string]Annotation)
	for _, a := range prop.annotations {
		// The annotation binds to the property above it, where a reader used to prefix decorators expects the
		// one below. Accepting it would carry the marker to the wrong property in the store DDL.
		validate, known := annotationValidators[annotation.Key{Placement: annotation.Property, Name: a.name}]
		if known && a.detachedFrom > 0 {
			const advice = "annotation @%s stands on a line below property %q declared on line %d, but attaches to it; " +
				"write it after that property on the line where the property ends"
			if _, typeLevel := annotationValidators[annotation.Key{Placement: annotation.Type, Name: a.name}]; typeLevel {
				c.annotationErrorf(a, a.Span(), diag.E_INVALID_ANNOTATION, advice+", or use @@%s for a type-level annotation",
					a.name, prop.Name(), a.detachedFrom, a.name)
			} else {
				c.annotationErrorf(a, a.Span(), diag.E_INVALID_ANNOTATION, advice, a.name, prop.Name(), a.detachedFrom)
			}
			continue
		}

		if first, dup := seen[a.name]; dup {
			c.duplicateAnnotation(a, first,
				"property %q declares annotation @%s more than once", prop.Name(), a.name)
			continue
		}
		seen[a.name] = a

		if !known {
			c.reportUnknownOrMisplaced(a, annotation.Property)
			continue
		}
		validate(c, t, prop, a)
	}
}

func (c *completer) validateTypeAnnotations(t Type) {
	seen := make(map[string]Annotation)
	for _, a := range t.annotations {
		validate, known := annotationValidators[annotation.Key{Placement: annotation.Type, Name: a.name}]

		id := a.identity()
		if first, dup := seen[id]; dup {
			c.duplicateAnnotation(a, first,
				"type %q declares %s more than once", t.Name(), annotationDisplay(a))
			continue
		}
		seen[id] = a

		if !known {
			c.reportUnknownOrMisplaced(a, annotation.Type)
			continue
		}
		validate(c, t, Property{}, a)
	}
}

// annotationErrorf reports an error against annotation a and records that a drew one, so
// [completer.flushShadowedAnnotations] does not advise re-stating it.
func (c *completer) annotationErrorf(a Annotation, span location.Span, code diag.Code, format string, args ...any) {
	c.diagnosedAnnotations[a] = true
	c.errorf(span, code, format, args...)
}

// annotationErrorWithRelated is [completer.annotationErrorf] with related information.
func (c *completer) annotationErrorWithRelated(a Annotation, span location.Span, code diag.Code, related []diag.RelatedInfo, format string, args ...any) {
	c.diagnosedAnnotations[a] = true
	c.errorfRelated(span, code, related, format, args...)
}

func (c *completer) reportUnknownOrMisplaced(a Annotation, place annotation.Placement) {
	other := annotation.Type
	if place == annotation.Type {
		other = annotation.Property
	}
	if _, exists := annotationValidators[annotation.Key{Placement: other, Name: a.name}]; exists {
		c.annotationErrorf(a, a.Span(), diag.E_INVALID_ANNOTATION,
			"%s%s is a %s-level annotation; write it as %s%s",
			place, a.name, other.Word(), other, a.name)
		return
	}
	c.annotationErrorf(a, a.Span(), diag.E_UNKNOWN_ANNOTATION, "unknown annotation %s%s", place, a.name)
}

func (c *completer) duplicateAnnotation(dup, first Annotation, format string, args ...any) {
	c.annotationErrorWithRelated(dup, dup.Span(), diag.E_INVALID_ANNOTATION,
		[]diag.RelatedInfo{{Span: first.Span(), Message: "first declared here"}},
		format, args...)
}

func validateIndexProperty(c *completer, t Type, prop Property, a Annotation) {
	if a.argCount() > 0 {
		c.annotationErrorf(a, a.Span(), diag.E_INVALID_ANNOTATION,
			"@index takes no arguments; for a composite index use @@index(...) at the type level")
		return
	}
	if constraintKindUnknown(prop.Constraint()) {
		return // the target's type is already diagnosed
	}
	if !isIndexableScalar(prop.Constraint()) {
		c.annotationErrorf(a, prop.Span(), diag.E_INVALID_ANNOTATION_TARGET,
			"@index requires a scalar property; property %q is %s",
			prop.Name(), ResolveAlias(prop.Constraint()).Kind())
		return
	}
	if !prop.IsPrimaryKey() {
		return
	}
	if emitter, redundant := c.indexOnKeyIsRedundant(t, []string{prop.Name()}); redundant {
		c.reportIndexRedundancy(a, prop.Span(), t, emitter,
			"@index on primary-key property %q is redundant: %q keys on it alone, so the uniqueness constraint it emits already backs an index",
			prop.Name(), emitter.Name())
	}
}

// reportIndexRedundancy names the emitter that made the index redundant, which can be a descendant of the
// annotated type t.
func (c *completer) reportIndexRedundancy(a Annotation, span location.Span, t, emitter Type, format string, args ...any) {
	var related []diag.RelatedInfo
	if emitter != t {
		related = []diag.RelatedInfo{{
			Span:    emitter.Span(),
			Message: "primary key emitted here",
		}}
	}
	c.annotationErrorWithRelated(a, span, diag.E_INVALID_ANNOTATION_TARGET, related, format, args...)
}

// indexOnKeyIsRedundant reports whether every type that emits a constraint over t's primary key keys on refs,
// in refs' order, and returns the first. When emitters disagree it reports false, since no edit satisfies both.
func (c *completer) indexOnKeyIsRedundant(t Type, refs []string) (Type, bool) {
	var first Type
	for e := range c.concreteEmitters(t) {
		if c.keyShapeUnsettled(e) {
			return Type{}, false
		}
		// A part is keyed on its composed path, so no constraint over its declared key backs an index.
		if e.IsPart() || !keysOn(e, refs) {
			return Type{}, false
		}
		if first.IsZero() {
			first = e
		}
	}
	return first, !first.IsZero()
}

// keysOn reports whether t's primary key is refs, in refs' order.
func keysOn(t Type, refs []string) bool {
	if t.primaryKeyCount() != len(refs) {
		return false
	}
	i := 0
	for p := range t.PrimaryKeys() {
		if p.Name() != refs[i] {
			return false
		}
		i++
	}
	return true
}

// keyShapeUnsettled reports whether t's key may be sole or composite, for a cause already reported: a member
// its merged view may lack, or a rejected primary.
func (c *completer) keyShapeUnsettled(t Type) bool {
	return c.chainIncomplete(t) || t.hasRejectedPrimary()
}

// concreteEmitters yields the types that emit store constraints covering t's members: t and its descendants
// in this schema, less the abstract ones.
func (c *completer) concreteEmitters(t Type) iter.Seq[Type] {
	return func(yield func(Type) bool) {
		if !t.IsAbstract() && !yield(t) {
			return
		}
		for id := range t.SubTypes() {
			sub := c.resolveTypeID(id)
			if sub.IsAbstract() {
				continue
			}
			if !yield(sub) {
				return
			}
		}
	}
}

func validateVectorProperty(c *completer, _ Type, prop Property, a Annotation) {
	if len(a.args) != 1 {
		c.annotationErrorf(a, a.Span(), diag.E_INVALID_ANNOTATION,
			"@vector takes exactly one similarity keyword: %s", vectorSimilarityText)
		return
	}
	// Un-quoting is advised only when the unquoted value is a valid keyword, or the advice would draw a
	// second error.
	if a.args[0].isLiteral() {
		if annotation.IsVectorSimilarity(a.args[0].text) {
			c.annotationErrorf(a, a.args[0].span, diag.E_INVALID_ANNOTATION,
				"@vector similarity must be a bare keyword, not a quoted string; write @vector(%s)", a.args[0].text)
		} else {
			c.annotationErrorf(a, a.args[0].span, diag.E_INVALID_ANNOTATION,
				"@vector similarity must be a bare keyword %s, not a literal", vectorSimilarityText)
		}
		return
	}
	if !annotation.IsVectorSimilarity(a.args[0].text) {
		c.annotationErrorf(a, a.args[0].span, diag.E_INVALID_ANNOTATION,
			"unknown @vector similarity %q: must be %s", a.args[0].text, vectorSimilarityText)
		return
	}
	if constraintKindUnknown(prop.Constraint()) {
		return
	}
	if !isVectorConstraint(prop.Constraint()) {
		c.annotationErrorf(a, prop.Span(), diag.E_INVALID_ANNOTATION_TARGET,
			"@vector requires a Vector property; property %q is %s",
			prop.Name(), ResolveAlias(prop.Constraint()).Kind())
		return
	}
	if v, ok := ResolveAlias(prop.Constraint()).(VectorConstraint); ok && v.Dimension() > parse.MaxIndexedVectorDimensions {
		c.annotationErrorf(a, prop.Span(), diag.E_INVALID_ANNOTATION_TARGET,
			"@vector indexes a Vector of at most %d dimensions; property %q has %d",
			parse.MaxIndexedVectorDimensions, prop.Name(), v.Dimension())
		return
	}
	a.setArgKind(0, ArgKeyword)
}

func validateWriteOnceProperty(c *completer, t Type, prop Property, a Annotation) {
	if t.IsPart() {
		c.annotationErrorf(a, prop.Span(), diag.E_INVALID_ANNOTATION_TARGET,
			"@writeOnce cannot annotate property %q of part type %q; a part is replaced on every parent write", prop.Name(), c.typeRef(t))
		return
	}
	if a.argCount() > 0 {
		c.annotationErrorf(a, a.Span(), diag.E_INVALID_ANNOTATION, "@writeOnce takes no arguments")
		return
	}
	if prop.IsPrimaryKey() {
		c.annotationErrorf(a, prop.Span(), diag.E_INVALID_ANNOTATION_TARGET,
			"@writeOnce cannot annotate primary-key property %q; a merge match key is immutable on match by construction",
			prop.Name())
	}
}

func validateFulltextProperty(c *completer, _ Type, prop Property, a Annotation) {
	if a.argCount() > 0 {
		c.annotationErrorf(a, a.Span(), diag.E_INVALID_ANNOTATION,
			"@fulltext takes no arguments; for a multi-property fulltext index use @@fulltext(...) at the type level")
		return
	}
	if constraintKindUnknown(prop.Constraint()) {
		return // the target's type is already diagnosed
	}
	if !isFulltextEligible(prop.Constraint()) {
		c.annotationErrorf(a, prop.Span(), diag.E_INVALID_ANNOTATION_TARGET,
			"@fulltext requires a text property (String, Pattern, or Enum); property %q is %s",
			prop.Name(), ResolveAlias(prop.Constraint()).Kind())
	}
}

// validateFulltextType refuses a literal argument, which reserves a trailing string literal for an analyzer
// option.
func validateFulltextType(c *completer, t Type, _ Property, a Annotation) {
	if a.argCount() == 0 {
		c.annotationErrorf(a, a.Span(), diag.E_INVALID_ANNOTATION, "@@fulltext requires at least one property reference")
		return
	}
	deferUnknown := c.chainIncomplete(t)
	seenRef := make(map[string]bool)
	for i := range a.args {
		arg := a.args[i]
		if arg.isLiteral() {
			c.annotationErrorf(a, arg.span, diag.E_INVALID_ANNOTATION,
				"@@fulltext arguments must be property references, not literals")
			continue
		}
		if seenRef[arg.text] {
			c.annotationErrorf(a, arg.span, diag.E_INVALID_ANNOTATION,
				"@@fulltext references property %q more than once", arg.text)
			continue
		}
		seenRef[arg.text] = true

		ref, ok := t.Property(arg.text)
		if !ok {
			if !deferUnknown {
				c.annotationErrorf(a, arg.span, diag.E_UNKNOWN_ANNOTATION_TARGET,
					"@@fulltext references unknown property %q of type %q", arg.text, c.typeRef(t))
			}
			continue
		}
		if constraintKindUnknown(ref.Constraint()) {
			continue
		}
		if !isFulltextEligible(ref.Constraint()) {
			c.annotationErrorf(a, arg.span, diag.E_INVALID_ANNOTATION_TARGET,
				"@@fulltext member %q must be a text property (String, Pattern, or Enum); it is %s",
				arg.text, ResolveAlias(ref.Constraint()).Kind())
			continue
		}
		a.setArgKind(i, ArgPropertyRef)
	}
}

func validateIndexType(c *completer, t Type, _ Property, a Annotation) {
	if a.argCount() == 0 {
		c.annotationErrorf(a, a.Span(), diag.E_INVALID_ANNOTATION, "@@index requires at least one property reference")
		return
	}
	deferUnknown := c.chainIncomplete(t)
	seenRef := make(map[string]bool)
	refs := make([]string, 0, len(a.args))
	for i := range a.args {
		arg := a.args[i]
		if arg.isLiteral() {
			c.annotationErrorf(a, arg.span, diag.E_INVALID_ANNOTATION,
				"@@index arguments must be property references, not literals")
			continue
		}
		if seenRef[arg.text] {
			c.annotationErrorf(a, arg.span, diag.E_INVALID_ANNOTATION,
				"@@index references property %q more than once", arg.text)
			continue
		}
		seenRef[arg.text] = true

		ref, ok := t.Property(arg.text)
		if !ok {
			if !deferUnknown {
				c.annotationErrorf(a, arg.span, diag.E_UNKNOWN_ANNOTATION_TARGET,
					"@@index references unknown property %q of type %q", arg.text, c.typeRef(t))
			}
			continue
		}
		if constraintKindUnknown(ref.Constraint()) {
			continue
		}
		if !isIndexableScalar(ref.Constraint()) {
			c.annotationErrorf(a, arg.span, diag.E_INVALID_ANNOTATION_TARGET,
				"@@index member %q must be a scalar property; it is %s",
				arg.text, ResolveAlias(ref.Constraint()).Kind())
			continue
		}
		// A one-member @@index over a primary key is the index @index on that key declares.
		if a.argCount() == 1 && ref.IsPrimaryKey() {
			if emitter, redundant := c.indexOnKeyIsRedundant(t, []string{arg.text}); redundant {
				c.reportIndexRedundancy(a, arg.span, t, emitter,
					"@@index over primary-key property %q alone is redundant: %q keys on it alone, so the uniqueness constraint it emits already backs an index",
					arg.text, emitter.Name())
				continue
			}
		}
		a.setArgKind(i, ArgPropertyRef)
		refs = append(refs, arg.text)
	}
	if len(refs) < 2 || len(refs) != a.argCount() {
		return
	}
	if emitter, redundant := c.indexOnKeyIsRedundant(t, refs); redundant {
		c.reportIndexRedundancy(a, a.Span(), t, emitter,
			"@@index over the primary key (%s) in key order is redundant: %q keys on it, so the uniqueness constraint it emits already backs an index",
			strings.Join(refs, ", "), emitter.Name())
	}
}

func isIndexableScalar(constraint Constraint) bool {
	//exhaustive:enforce
	switch ResolveAlias(constraint).Kind() {
	case KindString, KindUUID, KindEnum, KindPattern, KindInteger,
		KindFloat, KindBoolean, KindDate, KindTimestamp:
		return true
	case KindVector, KindList, KindAlias:
		return false
	default:
		return false
	}
}

func isFulltextEligible(constraint Constraint) bool {
	//exhaustive:enforce
	switch ResolveAlias(constraint).Kind() {
	case KindString, KindPattern, KindEnum:
		return true
	case KindUUID, KindInteger, KindFloat, KindBoolean, KindDate,
		KindTimestamp, KindVector, KindList, KindAlias:
		return false
	default:
		return false
	}
}

// annotationDisplay renders a type-level annotation as the source writes it. "@@name()" is a syntax error, so
// an annotation with no argument takes no parentheses.
func annotationDisplay(a Annotation) string {
	if len(a.args) == 0 {
		return annotation.Type.String() + a.name
	}
	texts := make([]string, 0, len(a.args))
	for _, arg := range a.args {
		texts = append(texts, arg.displayText())
	}
	return annotation.Type.String() + a.name + "(" + strings.Join(texts, ", ") + ")"
}
