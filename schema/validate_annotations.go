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

// vectorSimilarityText names the keywords @vector accepts in a refusal's
// message.
var vectorSimilarityText = strings.Join(slices.Collect(annotation.VectorSimilarity()), " or ")

// annotationValidators pairs each annotation in the built-in catalogue
// ([annotation.All]) with the check of one occurrence, which stamps validated
// argument kinds and reports through the completer's collector. A key absent
// here is an unknown annotation at that placement.
var annotationValidators = map[annotation.Key]func(c *completer, t Type, prop Property, a Annotation){
	{Placement: annotation.Property, Name: "index"}:     validateIndexProperty,
	{Placement: annotation.Type, Name: "index"}:         validateIndexType,
	{Placement: annotation.Property, Name: "vector"}:    validateVectorProperty,
	{Placement: annotation.Property, Name: "fulltext"}:  validateFulltextProperty,
	{Placement: annotation.Type, Name: "fulltext"}:      validateFulltextType,
	{Placement: annotation.Property, Name: "writeOnce"}: validateWriteOnceProperty,
}

// validateAnnotations validates every OWN annotation on every type: known name
// and placement, arity and argument kinds per the annotation's validator, property-ref
// resolution against the linearized property set, target eligibility, and
// duplicate rules. Inherited annotations were validated when their declaring
// type completed, so only own declarations are checked here (the declaring-site
// pattern shared with primary-key type validation) — except for the rules that
// depend on the holding type, which [completer.validateInheritedHolderRules]
// applies to inherited members. Own sets are read raw —
// Type.Annotations and each own property's annotations — never the linearized
// AllAnnotations/AllProperties, so an own-body duplicate cannot be masked by
// inheritance dedup. Validated argument kinds are stamped on success, before
// the type is sealed.
func (c *completer) validateAnnotations() {
	for _, t := range c.schema.types {
		c.validateTypeAnnotations(t)
		for p := range t.Properties() {
			c.validatePropertyAnnotations(t, p)
		}
		c.validateInheritedHolderRules(t)
	}
}

// validateInheritedHolderRules applies the annotation rules that depend on the
// HOLDING type to the properties a type inherits. The own-body walk validates a
// declaration at its declaring type, which settles every rule that is a
// property of the property. A rule that is a property of the holder — @writeOnce
// is rejected on a part type — is visible only from the holder, and an inherited
// property is a member of the holder without being declared there, so the
// own-body walk never sees the pair. This walk reads the merged view, where an
// annotation a subtype shadowed is already absent.
//
// The diagnostic anchors at the part type's name, not at the ancestor's
// declaration: the annotation is legal where it was declared, and the fix is on
// the part type (re-declare the property without it, or stop extending). It is
// reported at each part type it enters through a direct supertype that is not a
// part ([completer.writeOnceEntry]): a part type that inherits it from a direct
// part supertype alone draws nothing, since the fix there clears it below. The
// ancestor's annotation is not marked in diagnosedAnnotations for the same
// reason reportAnnotationDisagreement does not mark — it was not rejected at
// its declaration, and a shadow warning about it elsewhere stays legitimate.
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

// writeOnceEntry returns the @writeOnce that the first direct supertype of t
// that is not a part carries on property name, and whether one does. The
// annotation enters t through that supertype, whichever record t's merged view
// keeps. A supertype another direct supertype extends is not one
// ([completer.directSuperTypes]): t reaches it through that one, whose fix
// clears it.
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

// validatePropertyAnnotations validates the property-trailing annotations on
// one own property, rejecting a repeated annotation name on the property.
func (c *completer) validatePropertyAnnotations(t Type, prop Property) {
	seen := make(map[string]Annotation)
	for _, a := range prop.annotations {
		// An annotation that begins a line binds to the property ABOVE it,
		// because the grammar's property-trailing annotation* does not care
		// about line breaks. A reader used to prefix decorators writes it
		// expecting the property BELOW, and nothing else in the load
		// distinguishes the two readings: the schema is accepted and the wrong
		// property carries the marker into the emitted store DDL. Refuse to
		// pick between the readings instead. A name the property placement does
		// not accept is reported below as unknown or misplaced, wherever it stands.
		validate, known := annotationValidators[annotation.Key{Placement: annotation.Property, Name: a.name}]
		if known && a.detachedFrom > 0 {
			const advice = "annotation @%s stands on a line below property %q declared on line %d, but attaches to it; " +
				"write it after that property on the line where the property ends"
			// The type-level spelling is advised only where the loader accepts it.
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

// validateTypeAnnotations validates the type-level @@ members of one type,
// rejecting an exact-duplicate member (name plus ordered argument texts).
func (c *completer) validateTypeAnnotations(t Type) {
	seen := make(map[string]Annotation)
	for _, a := range t.annotations {
		validate, known := annotationValidators[annotation.Key{Placement: annotation.Type, Name: a.name}]

		// identity() is computed once and reused for the insert: it builds a
		// string, and the probe and the insert always agree by construction.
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

// annotationErrorf reports a diagnostic against annotation a and records that a
// drew one, so [completer.flushShadowedAnnotations] does not later advise a user
// to re-state an annotation this load rejected.
//
// Every annotation-blaming error must record the annotation, or the shadow
// warning will read it as usable. Two helpers do the recording: this one for a
// single-span error, and [completer.annotationErrorWithRelated] for one that
// also carries a related span (which completer.errorf cannot). Those two are the
// complete set — an annotation-blaming error reported by any other route is a
// bug. ([completer.reportAnnotationDisagreement] deliberately does NOT record:
// the annotation it blames is valid and re-statable, see its doc.)
//
// span is separate from a because a target-eligibility error is anchored at the
// offending property, not at the annotation.
func (c *completer) annotationErrorf(a Annotation, span location.Span, code diag.Code, format string, args ...any) {
	c.diagnosedAnnotations[a] = true
	c.errorf(span, code, format, args...)
}

// annotationErrorWithRelated reports an annotation-blaming error that carries a
// related span, recording the annotation exactly as [completer.annotationErrorf]
// does. Used where completer.errorf's single span is not enough: a duplicate
// (pointing at the first occurrence) and a redundancy (pointing at the emitter).
func (c *completer) annotationErrorWithRelated(a Annotation, span location.Span, code diag.Code, related []diag.RelatedInfo, format string, args ...any) {
	c.diagnosedAnnotations[a] = true
	c.errorfRelated(span, code, related, format, args...)
}

// reportUnknownOrMisplaced reports a placement mismatch when the name has a
// validator at the other placement, and an unknown annotation otherwise. Its
// caller reaches it on a miss in annotationValidators at (placement, name).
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

// duplicateAnnotation reports E_INVALID_ANNOTATION at the second occurrence with
// a related span at the first, matching the duplicate-property diagnostic shape.
func (c *completer) duplicateAnnotation(dup, first Annotation, format string, args ...any) {
	c.annotationErrorWithRelated(dup, dup.Span(), diag.E_INVALID_ANNOTATION,
		[]diag.RelatedInfo{{Span: first.Span(), Message: "first declared here"}},
		format, args...)
}

// validateIndexProperty checks @index: no arguments, and a scalar-kind target
// that is not a sole primary key (a composite-PK member is allowed — the
// composite backing index does not serve single-property lookups on it).
//
// Redundancy is judged over the types that actually emit the uniqueness
// constraint, not over the type carrying the annotation; see
// [completer.indexOnPrimaryKeyIsRedundant].
func validateIndexProperty(c *completer, t Type, prop Property, a Annotation) {
	if a.argCount() > 0 {
		c.annotationErrorf(a, a.Span(), diag.E_INVALID_ANNOTATION,
			"@index takes no arguments; for a composite index use @@index(...) at the type level")
		return
	}
	if constraintKindUnknown(prop.Constraint()) {
		return // the target's type is already diagnosed; blaming the annotation would bury it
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
	if emitter, redundant := c.indexOnPrimaryKeyIsRedundant(t); redundant {
		c.reportIndexRedundancy(a, prop.Span(), t, emitter,
			"@index on primary-key property %q is redundant: %q keys on it alone, so the uniqueness constraint it emits already backs an index",
			prop.Name(), emitter.Name())
	}
}

// reportIndexRedundancy reports an index over a sole primary key as redundant,
// at span, naming the emitter that made it redundant. When the emitter is not
// the annotated type t — t may be an abstract mixin that emits nothing — a
// related span points at the emitter.
func (c *completer) reportIndexRedundancy(a Annotation, span location.Span, t, emitter Type, format string, args ...any) {
	var related []diag.RelatedInfo
	if emitter != t {
		related = []diag.RelatedInfo{{
			Span:    emitter.Span(),
			Message: "sole primary key emitted here",
		}}
	}
	c.annotationErrorWithRelated(a, span, diag.E_INVALID_ANNOTATION_TARGET, related, format, args...)
}

// indexOnPrimaryKeyIsRedundant reports whether EVERY concrete type that emits a
// uniqueness constraint over t's primary key keys on ONE property, and returns
// one such emitter to name in the diagnostic. Only where a constraint covers the
// property alone does its backing index already serve single-property lookups,
// which is what makes @index on a primary-key property redundant.
//
// The emitters are t itself when it is concrete, plus every concrete descendant.
// Counting primary keys on the declaring type alone is unsound: an abstract
// mixin emits no constraints at all, and its key is only settled once a concrete
// type assembles it, so a composite key split across two mixins reads as a sole
// key on each of them and a legitimate @index is rejected at load — while the
// same key declared in one type body is accepted.
//
// EVERY, not ANY, is deliberate. One annotation serves every emitter, so when
// emitters disagree — one keys on the property alone, another keys on it
// compositely and genuinely needs the index — there is no edit that satisfies
// both, and reporting an error the user cannot act on is worse than the
// redundant index the mixed case emits. The rule therefore reports only what can
// be safely removed. This is the one case where a redundant index still ships,
// and no tool reports it: the neo4j package's Diff counts an online index a
// constraint backs as the declared index's match while the plan keeps that
// constraint.
//
// Emitters are measured by their EXTRACTED primary keys, via the non-allocating
// [Type.primaryKeyCount], not by counting `primary` flags. But an extracted
// count of 1 is only trustworthy once the key shape is settled: a rejected
// primary ([Type.hasRejectedPrimary]) means a composite the user intended
// currently reads as sole, so the check defers there rather than stacking a
// redundancy error on the E_INVALID_PRIMARY_KEY_TYPE the user has to fix first.
// A member the emitter's merged view may lack ([completer.chainIncomplete]) may
// be a co-key in the same way.
//
// It also stays silent when there is no concrete emitter (nothing is emitted, so
// nothing is redundant) and when any emitter still has an unresolved supertype
// that could contribute a co-key — the deferral its sibling checks perform
// (validateIndexType's deferUnknown, validatePrimaryKeys).
//
// KNOWN LIMIT — descendants declared in OTHER schemas are invisible, because
// completion records subtypes for local types only. An abstract mixin annotated
// in one file and made concrete in another therefore draws nothing, while the
// same model written in a single file is rejected. Closing that needs load-wide
// descendant visibility at validation time. Until then the rule is sound for what
// it can see and silent beyond it, which errs toward accepting.
func (c *completer) indexOnPrimaryKeyIsRedundant(t Type) (Type, bool) {
	var first Type
	for e := range c.concreteEmitters(t) {
		// Firing on an emitter whose key shape is not settled would stack a
		// redundancy error on the reported cause.
		if c.keyShapeUnsettled(e) {
			return Type{}, false
		}
		// A part is keyed on its composed path, so no constraint over its
		// declared key backs an index.
		if e.primaryKeyCount() != 1 || e.IsPart() {
			return Type{}, false
		}
		if first.IsZero() {
			first = e
		}
	}
	return first, !first.IsZero()
}

// keyShapeUnsettled reports whether t's key is sole or composite has no
// stable answer yet: a member its merged view may lack may be a co-key
// ([completer.chainIncomplete]), and a rejected primary means the intended
// composite reads as sole. Each cause is already reported.
func (c *completer) keyShapeUnsettled(t Type) bool {
	return c.chainIncomplete(t) || t.hasRejectedPrimary()
}

// concreteEmitters yields the types that emit store-level constraints covering
// t's members: t itself when it is not abstract, plus each of its concrete
// descendants ([Type.SubTypes] is transitively closed). An abstract type
// receives no Neo4j label and emits nothing.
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

// validateVectorProperty checks @vector: exactly one similarity keyword and a
// Vector-constrained target.
func validateVectorProperty(c *completer, _ Type, prop Property, a Annotation) {
	if len(a.args) != 1 {
		c.annotationErrorf(a, a.Span(), diag.E_INVALID_ANNOTATION,
			"@vector takes exactly one similarity keyword: %s", vectorSimilarityText)
		return
	}
	// A quoted argument is a distinct mistake from an unrecognised keyword, and
	// annotationTokenKind exists precisely so the two can be told apart. Only
	// suggest un-quoting when the unquoted value is actually a valid keyword;
	// otherwise the "write @vector(x)" advice would just produce a second error.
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

// validateWriteOnceProperty checks @writeOnce: no arguments, and never on a
// primary-key property (sole or composite member) — every merge match key is
// immutable on match by construction, so the marker would be redundant and
// confusing there.
func validateWriteOnceProperty(c *completer, t Type, prop Property, a Annotation) {
	if t.IsPart() {
		// A part is replaced whole on every parent write, so create-once
		// semantics cannot hold there.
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

// validateFulltextProperty checks @fulltext: no arguments, and a text-kind
// target. Primary-key members are allowed, sole or composite: a uniqueness
// constraint's backing index is a range index and cannot serve fulltext
// queries, so a fulltext index over a primary key is a distinct, legitimate
// object — the @index sole-key redundancy rule does not transfer.
func validateFulltextProperty(c *completer, _ Type, prop Property, a Annotation) {
	if a.argCount() > 0 {
		c.annotationErrorf(a, a.Span(), diag.E_INVALID_ANNOTATION,
			"@fulltext takes no arguments; for a multi-property fulltext index use @@fulltext(...) at the type level")
		return
	}
	if constraintKindUnknown(prop.Constraint()) {
		return // the target's type is already diagnosed; blaming the annotation would bury it
	}
	if !isFulltextEligible(prop.Constraint()) {
		c.annotationErrorf(a, prop.Span(), diag.E_INVALID_ANNOTATION_TARGET,
			"@fulltext requires a text property (String, Pattern, or Enum); property %q is %s",
			prop.Name(), ResolveAlias(prop.Constraint()).Kind())
	}
}

// validateFulltextType checks @@fulltext: at least one property-reference
// argument, no duplicate references, and each reference resolving to a text
// property of the type (own or inherited; primary-key members are allowed —
// see validateFulltextProperty for why the @index redundancy rule does not
// transfer). Unknown-property reporting defers when the type's merged view may
// lack the member ([completer.chainIncomplete]), mirroring validateIndexType.
//
// Literal arguments are rejected, and that rejection is a reserved surface,
// not just hygiene: a trailing string literal is the extension slot for a
// future analyzer option, which stays additive only while v1 refuses it.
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

// validateIndexType checks @@index: at least one property-reference argument,
// no duplicate references, and each reference resolving to a scalar property of
// the type, own or inherited. A primary-key member is allowed, but a one-member
// @@index over a sole key is redundant where @index on it would be. Unknown-property
// reporting defers when the type's merged view may lack the member
// ([completer.chainIncomplete]): it may live on an ancestor not visible here, or
// be the member a syntax error lost.
func validateIndexType(c *completer, t Type, _ Property, a Annotation) {
	if a.argCount() == 0 {
		c.annotationErrorf(a, a.Span(), diag.E_INVALID_ANNOTATION, "@@index requires at least one property reference")
		return
	}
	deferUnknown := c.chainIncomplete(t)
	seenRef := make(map[string]bool)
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
		// A one-member @@index over a primary key is the index @index on that
		// key spells, so it is redundant exactly when @index there is.
		if a.argCount() == 1 && ref.IsPrimaryKey() {
			if emitter, redundant := c.indexOnPrimaryKeyIsRedundant(t); redundant {
				c.reportIndexRedundancy(a, arg.span, t, emitter,
					"@@index over primary-key property %q alone is redundant: %q keys on it alone, so the uniqueness constraint it emits already backs an index",
					arg.text, emitter.Name())
				continue
			}
		}
		a.setArgKind(i, ArgPropertyRef)
	}
}

// isIndexableScalar reports whether a property constraint's underlying kind is a
// scalar type eligible for a range index. Vector, List, and unresolved aliases
// are not indexable scalars. Aliases are resolved to their terminal first.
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

// isFulltextEligible reports whether a property constraint's underlying kind is
// text and therefore eligible for a fulltext index: String, Pattern, and Enum —
// the subset of the range-indexable scalars whose values a fulltext analyzer
// tokenizes. UUID is deliberately excluded: it is stored as a string but is an
// opaque identifier, not tokenized text. Aliases are resolved to their terminal
// first.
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

// annotationDisplay renders a type-level annotation the way it is written in
// source: "@@name(a, b)" with arguments, "@@name" without. The grammar's
// argument list requires at least one argument, so an unconditional "(%s)" would
// show the user "@@name()" — a spelling that is itself a syntax error.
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
