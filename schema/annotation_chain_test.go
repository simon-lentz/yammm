package schema_test

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/schema"
)

// The linearized ancestor list holds a parent's ancestors before the parent, so a grandchild sees the
// grandparent's annotated declaration as well as the parent's re-declaration.
func TestAnnotation_Chain_GrandchildDoesNotResurrectShadowedWriteOnce(t *testing.T) {
	t.Parallel()
	s, res := loadNoErr(t, `schema "main"
abstract type Tracked {
	first_seen Timestamp required @writeOnce
}
type Shadowed extends Tracked {
	id String primary
	first_seen Timestamp required
}
type Grandchild extends Shadowed {
	extra String
}`)

	if _, ok := typeProperty(t, schemaType(t, s, "Shadowed"), "first_seen").Annotation("writeOnce"); ok {
		t.Error("Shadowed.first_seen should not carry the shadowed @writeOnce")
	}
	if _, ok := typeProperty(t, schemaType(t, s, "Grandchild"), "first_seen").Annotation("writeOnce"); ok {
		t.Error("Grandchild.first_seen must inherit Shadowed's decision, not resurrect Tracked's @writeOnce")
	}
	if n := codeCounts(res)[diag.W_ANNOTATION_SHADOWED]; n != 1 {
		t.Errorf("want exactly 1 W_ANNOTATION_SHADOWED (Shadowed's), got %d: %v", n, res)
	}
}

func TestAnnotation_Chain_GrandchildDoesNotResurrectAcrossNarrowing(t *testing.T) {
	t.Parallel()
	s, _ := loadNoErr(t, `schema "main"
abstract type Base {
	code String @index
}
type Mid extends Base {
	id String primary
	code String required
}
type Leaf extends Mid {
	extra String
}`)

	if _, ok := typeProperty(t, schemaType(t, s, "Mid"), "code").Annotation("index"); ok {
		t.Error("Mid.code should not carry the shadowed @index")
	}
	if _, ok := typeProperty(t, schemaType(t, s, "Leaf"), "code").Annotation("index"); ok {
		t.Error("Leaf.code must inherit Mid's decision, not resurrect Base's @index")
	}
}

func TestAnnotation_Chain_GrandchildSeesReplacedAnnotationSet(t *testing.T) {
	t.Parallel()
	s, _ := loadNoErr(t, `schema "main"
abstract type Base {
	state String @index
}
type Mid extends Base {
	id String primary
	state String @writeOnce
}
type Leaf extends Mid {
	extra String
}`)

	for _, typeName := range []string{"Mid", "Leaf"} {
		got := propAnnNames(typeProperty(t, schemaType(t, s, typeName), "state"))
		slices.Sort(got)
		if want := []string{"writeOnce"}; !slices.Equal(got, want) {
			t.Errorf("%s.state annotations: got %v, want %v", typeName, got, want)
		}
	}
}

func TestAnnotation_Chain_ReshadowingGrandchildDoesNotWarn(t *testing.T) {
	t.Parallel()
	_, res := loadNoErr(t, `schema "main"
abstract type Base {
	first_seen Timestamp @writeOnce
}
type Mid extends Base {
	id String primary
	first_seen Timestamp
}
type Leaf extends Mid {
	first_seen Timestamp
}`)

	if n := codeCounts(res)[diag.W_ANNOTATION_SHADOWED]; n != 1 {
		t.Errorf("only Mid drops an annotation; want 1 W_ANNOTATION_SHADOWED, got %d: %v", n, res)
	}
}

// An ancestor that merely inherits an annotated property yields the same declared Property.
func TestAnnotation_Chain_ShadowWarningNotDuplicatedThroughChain(t *testing.T) {
	t.Parallel()
	_, res := loadNoErr(t, `schema "main"
type Base {
	id String primary
	first_seen Timestamp @writeOnce
}
type Mid extends Base {
	m String
}
type Leaf extends Mid {
	first_seen Timestamp
}`)

	if n := codeCounts(res)[diag.W_ANNOTATION_SHADOWED]; n != 1 {
		t.Errorf("one shadowing declaration must draw one warning, got %d: %v", n, res)
	}
}

func TestAnnotation_Chain_ShadowWarningNotDuplicatedThroughDiamond(t *testing.T) {
	t.Parallel()
	_, res := loadNoErr(t, `schema "main"
abstract type A {
	id String primary
	x String @index
}
abstract type B extends A {
	b String
}
abstract type C extends A {
	c String
}
type D extends B, C {
	x String
}`)

	if n := codeCounts(res)[diag.W_ANNOTATION_SHADOWED]; n != 1 {
		t.Errorf("one shadowed annotation reaching a diamond by both arms is one warning, got %d: %v", n, res)
	}
}

func TestAnnotation_Chain_ShadowedChainStillUnionsWithMixin(t *testing.T) {
	t.Parallel()
	for _, order := range []string{"Mid, Mixin", "Mixin, Mid"} {
		s, _ := loadNoErr(t, `schema "main"
abstract type Base {
	state String @writeOnce
}
abstract type Mid extends Base {
	state String
}
abstract type Mixin {
	state String @index
}
type Leaf extends `+order+` {
	id String primary
}`)
		got := propAnnNames(typeProperty(t, schemaType(t, s, "Leaf"), "state"))
		slices.Sort(got)
		if want := []string{"index"}; !slices.Equal(got, want) {
			t.Errorf("extends %s: Leaf.state annotations: got %v, want %v", order, got, want)
		}
	}
}

// A cross-schema ancestor's TypeID is produced by a different completer.
func TestAnnotation_CrossSchema_InheritsAnnotation(t *testing.T) {
	t.Parallel()
	s, res := loadAnnotationImport(t,
		`schema "base"
abstract type Tracked {
	first_seen Timestamp @writeOnce
}`,
		`schema "main"
import "./base" as base
type Doc extends base.Tracked {
	id String primary
}`)
	if diagtest.Err(res) != nil {
		t.Fatalf("cross-file load should succeed: %v", res)
	}
	if _, ok := typeProperty(t, schemaType(t, s, "Doc"), "first_seen").Annotation("writeOnce"); !ok {
		t.Error("Doc.first_seen should inherit the imported ancestor's @writeOnce")
	}
}

func TestAnnotation_CrossSchema_ShadowingHoldsAcrossImport(t *testing.T) {
	t.Parallel()
	s, res := loadAnnotationImport(t,
		`schema "base"
abstract type Tracked {
	first_seen Timestamp @writeOnce
}
abstract type Shadowed extends Tracked {
	first_seen Timestamp
}`,
		`schema "main"
import "./base" as base
type Doc extends base.Shadowed {
	id String primary
}`)
	if diagtest.Err(res) != nil {
		t.Fatalf("cross-file load should succeed: %v", res)
	}
	if _, ok := typeProperty(t, schemaType(t, s, "Doc"), "first_seen").Annotation("writeOnce"); ok {
		t.Error("Doc must honour the imported parent's shadowing, not resurrect the grandparent's @writeOnce")
	}
}

func TestAnnotation_CrossSchema_UnionsWithLocalMixin(t *testing.T) {
	t.Parallel()
	s, res := loadAnnotationImport(t,
		`schema "base"
abstract type Audited {
	state String @writeOnce
}`,
		`schema "main"
import "./base" as base
abstract type Searchable {
	state String @index
}
type Doc extends base.Audited, Searchable {
	id String primary
}`)
	if diagtest.Err(res) != nil {
		t.Fatalf("cross-file load should succeed: %v", res)
	}
	got := propAnnNames(typeProperty(t, schemaType(t, s, "Doc"), "state"))
	slices.Sort(got)
	if want := []string{"index", "writeOnce"}; !slices.Equal(got, want) {
		t.Errorf("Doc.state annotations: got %v, want %v", got, want)
	}
}

// Comparing an annotation with its own duplicate would add a self-contradictory conflict on every subtype.
func TestAnnotation_Chain_DuplicateOnAncestorIsOneDiagnostic(t *testing.T) {
	t.Parallel()
	res := loadStringErr(t, `schema "main"
abstract type Base {
	id String primary
	emb Vector[8] @vector(cosine) @vector(euclidean)
}
type Derived extends Base {
	x String
}`)
	wantCounts(t, res, map[diag.Code]int{diag.E_INVALID_ANNOTATION: 1})
}

func TestAnnotation_Chain_ConflictNamesContributingSupertypes(t *testing.T) {
	t.Parallel()
	res := loadStringErr(t, `schema "main"
abstract type Base { emb Vector[8] }
abstract type Cos { emb Vector[8] @vector(cosine) }
abstract type Euc { emb Vector[8] @vector(euclidean) }
abstract type X extends Base, Cos { xx String }
abstract type M extends Base, Euc { mm String }
type C extends X, M { id String primary }`)

	wantCounts(t, res, map[diag.Code]int{diag.E_INVALID_ANNOTATION: 1})

	var msg string
	for i := range res.Issues() {
		if i.Code() == diag.E_INVALID_ANNOTATION {
			msg = i.Message()
			break
		}
	}
	if msg == "" {
		t.Fatal("no E_INVALID_ANNOTATION was reported")
	}
	if !strings.Contains(msg, "from X and M") {
		t.Errorf("conflict should name the contributing supertypes X and M; got %q", msg)
	}
}

func TestAnnotation_Chain_SameNameMixinsBothWarn(t *testing.T) {
	t.Parallel()
	_, res := loadNoErr(t, `schema "main"
abstract type A {
	id String primary
	x String @index
}
abstract type B {
	x String @index
}
type C extends A, B {
	x String
}`)
	if n := codeCounts(res)[diag.W_ANNOTATION_SHADOWED]; n != 2 {
		t.Errorf("both mixins' dropped @index must be reported, got %d: %v", n, res)
	}
}

// Re-stating an annotation the load rejects would only draw a second copy of the same error.
func TestAnnotation_Chain_NoShadowWarningForRejectedAnnotation(t *testing.T) {
	t.Parallel()
	res := loadStringErr(t, `schema "main"
type Base {
	id String primary
	x String @nope
}
type Derived extends Base {
	x String
}`)
	wantCounts(t, res, map[diag.Code]int{diag.E_UNKNOWN_ANNOTATION: 1})
}

func TestAnnotation_Chain_NoShadowWarningForIneligibleAnnotation(t *testing.T) {
	t.Parallel()
	res := loadStringErr(t, `schema "main"
type Base {
	id String primary
	v Vector[4] @index
}
type Derived extends Base {
	v Vector[4]
}`)
	wantCounts(t, res, map[diag.Code]int{diag.E_INVALID_ANNOTATION_TARGET: 1})
}

func TestAnnotation_Chain_PropertyConflictReportedOnce(t *testing.T) {
	t.Parallel()
	res := loadStringErr(t, `schema "main"
abstract type G1 { x String }
abstract type G2 { x Integer }
abstract type A extends G1 { aa String }
abstract type B extends G2 { bb String }
type C extends A, B { id String primary }`)
	wantCounts(t, res, map[diag.Code]int{diag.E_PROPERTY_CONFLICT: 1})
}

// Editor navigation reads the annotation objects, so they must come from the ancestor that determines the
// view.
func TestAnnotation_Chain_MergedViewCarriesEffectiveAncestorsAnnotation(t *testing.T) {
	t.Parallel()
	s, _ := loadNoErr(t, `schema "main"
abstract type A {
	id String primary
	x String @index
}
abstract type B extends A {
	x String @index
}
type D extends B {
	extra String
}`)
	bAnn, ok := typeProperty(t, schemaType(t, s, "B"), "x").Annotation("index")
	if !ok {
		t.Fatal("B.x should carry its own @index")
	}
	dAnn, ok := typeProperty(t, schemaType(t, s, "D"), "x").Annotation("index")
	if !ok {
		t.Fatal("D.x should inherit @index")
	}
	if dAnn.Span() != bAnn.Span() {
		t.Errorf("D.x's @index should be B's restatement (span %v), got span %v", bAnn.Span(), dAnn.Span())
	}
}

// Honouring either arm would silently override the other's decision.
func TestAnnotation_Diamond_DisagreementIsAnError(t *testing.T) {
	t.Parallel()
	res := loadStringErr(t, `schema "main"
abstract type Base { first_seen Timestamp @writeOnce }
abstract type Mutable extends Base { first_seen Timestamp }
abstract type Other extends Base { tag String }
type Doc extends Mutable, Other { id String primary }`)

	// Mutable's own shadow warning stands beside the disagreement error at Doc.
	wantCounts(t, res, map[diag.Code]int{diag.E_INVALID_ANNOTATION: 1, diag.W_ANNOTATION_SHADOWED: 1})
	var msg string
	for i := range res.Issues() {
		if i.Code() == diag.E_INVALID_ANNOTATION {
			msg = i.Message()
			break
		}
	}
	for _, want := range []string{"@writeOnce", "Other", "Mutable", "re-state or omit"} {
		if !strings.Contains(msg, want) {
			t.Errorf("disagreement message should mention %q; got %q", want, msg)
		}
	}
}

func TestAnnotation_Diamond_RestatingResolves(t *testing.T) {
	t.Parallel()
	s, res := loadNoErr(t, `schema "main"
abstract type Base { first_seen Timestamp @writeOnce }
abstract type Mutable extends Base { first_seen Timestamp }
abstract type Other extends Base { tag String }
type Doc extends Mutable, Other {
	id String primary
	first_seen Timestamp @writeOnce
}`)
	if _, ok := typeProperty(t, schemaType(t, s, "Doc"), "first_seen").Annotation("writeOnce"); !ok {
		t.Error("Doc's own re-statement should settle the disagreement in favour of @writeOnce")
	}
	if res.HasCode(diag.E_INVALID_ANNOTATION) {
		t.Errorf("re-stating must clear the disagreement: %v", res)
	}
}

func TestAnnotation_Diamond_OmittingResolves(t *testing.T) {
	t.Parallel()
	s, res := loadNoErr(t, `schema "main"
abstract type Base { first_seen Timestamp @writeOnce }
abstract type Mutable extends Base { first_seen Timestamp }
abstract type Other extends Base { tag String }
type Doc extends Mutable, Other {
	id String primary
	first_seen Timestamp
}`)
	if _, ok := typeProperty(t, schemaType(t, s, "Doc"), "first_seen").Annotation("writeOnce"); ok {
		t.Error("omitting on the subtype should settle the disagreement against @writeOnce")
	}
	if res.HasCode(diag.E_INVALID_ANNOTATION) {
		t.Errorf("omitting must clear the disagreement: %v", res)
	}
	// A shadow warning at Doc would tell the user to undo the fix they were told to make.
	for i := range res.Issues() {
		if i.Code() == diag.W_ANNOTATION_SHADOWED && i.Span().Start.Line >= 6 {
			t.Errorf("Doc's resolving re-declaration must not draw a shadow warning; got at line %d: %s",
				i.Span().Start.Line, i.Message())
		}
	}
}

func TestAnnotation_Diamond_PlainAbsenceStillUnions(t *testing.T) {
	t.Parallel()
	s, res := loadNoErr(t, `schema "main"
abstract type A {
	id String primary
	created Timestamp
}
abstract type Audited {
	created Timestamp @writeOnce
}
type Entity extends A, Audited { name String }`)
	if _, ok := typeProperty(t, schemaType(t, s, "Entity"), "created").Annotation("writeOnce"); !ok {
		t.Error("an ancestor that never mentioned the annotation must not veto it")
	}
	if res.Len() != 0 {
		t.Errorf("the mixin union must stay silent, got: %v", res)
	}
}

func TestAnnotation_Diamond_DropPropagatesThroughChain(t *testing.T) {
	t.Parallel()
	res := loadStringErr(t, `schema "main"
abstract type Base { first_seen Timestamp @writeOnce }
abstract type Mutable extends Base { first_seen Timestamp }
abstract type Deeper extends Mutable { extra String }
abstract type Other extends Base { tag String }
type Doc extends Deeper, Other { id String primary }`)
	// Mutable's own shadow warning stands beside the disagreement error at Doc.
	wantCounts(t, res, map[diag.Code]int{diag.E_INVALID_ANNOTATION: 1, diag.W_ANNOTATION_SHADOWED: 1})
}

func TestAnnotation_Diamond_BothArmsDropIsSilent(t *testing.T) {
	t.Parallel()
	s, res := loadNoErr(t, `schema "main"
abstract type Base { first_seen Timestamp @writeOnce }
abstract type M1 extends Base { first_seen Timestamp }
abstract type M2 extends Base { first_seen Timestamp }
type Doc extends M1, M2 { id String primary }`)
	if _, ok := typeProperty(t, schemaType(t, s, "Doc"), "first_seen").Annotation("writeOnce"); ok {
		t.Error("both arms dropped it; it must stay dropped")
	}
	if res.HasCode(diag.E_INVALID_ANNOTATION) {
		t.Errorf("two arms agreeing is not a disagreement: %v", res)
	}
}

// The schema-level form of [TestAliasConstraint_Equal_ReflexiveWhenUndecidable].
func TestAnnotation_Chain_UnresolvableDatatypeDoesNotSelfConflict(t *testing.T) {
	t.Parallel()
	_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadString(t.Context(), `schema "main"

abstract type A {
	amount ext.Amount
}

abstract type B extends A {
}

abstract type C extends B {
}

type D extends A, B, C {
	id String primary
}
`, "main.yammm", schema.WithWarnings(warn))
	})

	for i := range res.Issues() {
		if i.Code() == diag.E_PROPERTY_CONFLICT {
			t.Errorf("one declaration must not conflict with itself: %s", i.Message())
		}
	}
}

// One edit to the surviving declaration clears both rivals. Naming only the first would send the user to fix
// B and meet C on reload.
func TestAnnotation_Chain_EqualRelationRivalsCollapseAndAreAllNamed(t *testing.T) {
	t.Parallel()
	res := loadStringErr(t, `schema "main"
type U { id String primary }
type V { id String primary }
abstract type A { --> REL (one) U }
abstract type B { --> REL (one) V }
abstract type C { --> REL (one) V }
type T extends A, B, C { id String primary }`)
	wantCounts(t, res, map[diag.Code]int{diag.E_RELATION_COLLISION: 1})

	gotLines := make(map[int]string)
	for i := range res.Issues() {
		if i.Code() == diag.E_RELATION_COLLISION {
			for _, r := range i.Related() {
				gotLines[r.Span.Start.Line] = r.Message
			}
		}
	}
	want := map[int]string{
		4: "surviving definition declared here",
		5: "conflicting definition declared here",
		6: "conflicting definition declared here",
	}
	if !maps.Equal(gotLines, want) {
		t.Errorf("related spans: got %v, want %v (both rivals B and C must be named)", gotLines, want)
	}
}

func TestAnnotation_Chain_DistinctRelationRivalsStaySeparate(t *testing.T) {
	t.Parallel()
	res := loadStringErr(t, `schema "main"
type U { id String primary }
type V { id String primary }
type W { id String primary }
abstract type A { --> REL (one) U }
abstract type B { --> REL (one) V }
abstract type C { --> REL (one) W }
type T extends A, B, C { id String primary }`)
	wantCounts(t, res, map[diag.Code]int{diag.E_RELATION_COLLISION: 2})
}

// directSuperTypes reduces the clause to its maximal supertypes, whichever order it is written in.
func TestAnnotation_Diamond_RedundantExtendsIsNotADisagreement(t *testing.T) {
	t.Parallel()
	for _, order := range []string{"Drop, Base", "Base, Drop"} {
		_, res := loadNoErr(t, `schema "main"
abstract type Base { x String @writeOnce }
abstract type Drop extends Base { x String }
type Leaf extends `+order+` { id String primary }`)
		if res.HasCode(diag.E_INVALID_ANNOTATION) {
			t.Errorf("extends %s: an ancestor listed beside its descendant is a chain, not a disagreement: %v", order, res)
		}
	}
}

// A suppression recorded for a rejected declaration would point the user at the subtype, when the only real
// fix is at the rejected declaration. Mark's definition is a twin of Base's, so the conflict forms at Mid
// alone.
func TestAnnotation_Chain_RejectedRedeclarationSuppressesNothing(t *testing.T) {
	t.Parallel()
	res := loadStringErr(t, `schema "main"
abstract type Base { x String @index }
abstract type Mark { x String @index }
abstract type Mid extends Base { x Integer }
type Leaf extends Mid, Mark { id String primary }`)
	wantCounts(t, res, map[diag.Code]int{diag.E_PROPERTY_CONFLICT: 1})
}
