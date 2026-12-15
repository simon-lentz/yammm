package schema_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/schema"
)

// Counting primary keys on the declaring mixin would read the split key as sole.
func TestAnnotation_IndexOnPrimary_CompositeAcrossMixins_Accepted(t *testing.T) {
	t.Parallel()
	loadNoErr(t, `schema "main"
abstract type A {
	a String primary @index
}
abstract type B {
	b String primary
}
type C extends A, B {
	x String
}`)
}

// One annotation serves both emitters, so the rule reports only what can be safely removed.
func TestAnnotation_IndexOnPrimary_EmittersDisagree_Silent(t *testing.T) {
	t.Parallel()
	_, res := loadNoErr(t, `schema "main"
type Base {
	a String primary @index
}
type Derived extends Base {
	b String primary
}`)
	if n := codeCounts(res)[diag.E_INVALID_ANNOTATION_TARGET]; n != 0 {
		t.Errorf("no edit satisfies both emitters, so the rule must stay silent; got %d: %v", n, res)
	}
}

func TestAnnotation_IndexOnPrimary_EmittersThroughAbstractBaseDisagree_Silent(t *testing.T) {
	t.Parallel()
	_, res := loadNoErr(t, `schema "main"
abstract type Base {
	id String primary @index
}
type Zed extends Base {
}
type Yak extends Base {
	k String primary
}`)
	if n := codeCounts(res)[diag.E_INVALID_ANNOTATION_TARGET]; n != 0 {
		t.Errorf("Yak keys on id and k, so the index serves it; got %d: %v", n, res)
	}
}

func TestAnnotation_IndexOnPrimary_SoleKeyThroughAbstractBase_Rejected(t *testing.T) {
	t.Parallel()
	res := loadStringErr(t, `schema "main"
abstract type Base {
	a String primary @index
}
type Concrete extends Base {
	x String
}`)
	wantCounts(t, res, map[diag.Code]int{diag.E_INVALID_ANNOTATION_TARGET: 1})
}

func TestAnnotation_IndexOnPrimary_TwoSoleKeyedDescendants_OneDiagnostic(t *testing.T) {
	t.Parallel()
	res := loadStringErr(t, `schema "main"
abstract type Base {
	a String primary @index
}
type C1 extends Base {
	x String
}
type C2 extends Base {
	y String
}`)
	wantCounts(t, res, map[diag.Code]int{diag.E_INVALID_ANNOTATION_TARGET: 1})
}

func TestAnnotation_IndexOnPrimary_AbstractWithNoEmitter_Silent(t *testing.T) {
	t.Parallel()
	_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadString(t.Context(), `schema "main"
abstract type Mixin {
	a String primary @index
}
type Unrelated {
	id String primary
}`, "main.yammm", schema.WithWarnings(warn))
	})
	if n := codeCounts(res)[diag.E_INVALID_ANNOTATION_TARGET]; n != 0 {
		t.Errorf("an abstract type with no concrete descendant emits no constraint to be redundant against; got %d: %v", n, res)
	}
	if diagtest.Err(res) != nil {
		t.Errorf("schema should load clean: %v", res)
	}
}

// The descendant may inherit a co-key once the reference resolves.
func TestAnnotation_IndexOnPrimary_DescendantDeferredSupertype_Silent(t *testing.T) {
	t.Parallel()
	_, err := schema.LoadString(t.Context(), `schema "main"

abstract type Keyed {
	id String primary @index
}

type Doc extends Keyed, ext.Unresolved {
}
`, "main.yammm")
	if errors.Is(err, diag.E_INVALID_ANNOTATION_TARGET) {
		t.Errorf("a descendant with an unresolved supertype may still gain a co-key; got: %v", err)
	}
}

func TestAnnotation_IndexOnPrimary_DeferredSupertype_Silent(t *testing.T) {
	t.Parallel()
	_, err := schema.LoadString(t.Context(), `schema "main"

type Entity extends ext.Base {
	id String primary @index
}
`, "main.yammm")
	if errors.Is(err, diag.E_INVALID_ANNOTATION_TARGET) {
		t.Errorf("@index on a primary key under an unresolved supertype must not be flagged redundant, got: %v", err)
	}
}

// Completion records subtypes for local types only, so a mixin made concrete in another file has no visible
// emitter. In one file the same model is rejected
// ([TestAnnotation_IndexOnPrimary_SoleKeyThroughAbstractBase_Rejected]).
func TestAnnotation_IndexOnPrimary_CrossSchemaDescendantInvisible(t *testing.T) {
	t.Parallel()
	_, res := loadAnnotationImport(t,
		`schema "base"
abstract type Mixin {
	a String primary @index
}`,
		`schema "main"
import "./base" as base
type Concrete extends base.Mixin {
	x String
}`)
	if diagtest.Err(res) != nil {
		t.Fatalf("cross-file load should succeed: %v", res)
	}
	if n := codeCounts(res)[diag.E_INVALID_ANNOTATION_TARGET]; n != 0 {
		t.Errorf("the cross-schema descendant is invisible to the rule, so it must stay silent; got %d: %v", n, res)
	}
}

func TestAnnotation_IndexOnPrimary_TypeLevelOverSoleKey_Rejected(t *testing.T) {
	t.Parallel()
	const src = `schema "main"
type T {
	id String primary
	@@index(id)
}`
	res := loadStringErr(t, src)
	wantCounts(t, res, map[diag.Code]int{diag.E_INVALID_ANNOTATION_TARGET: 1})
	if !strings.Contains(res.String(), `@@index over primary-key property "id" alone is redundant`) {
		t.Errorf("the refusal does not name the @@index: %v", res)
	}
	for is := range res.Issues() {
		if at := src[is.Span().Start.Offset:]; !strings.HasPrefix(at, "id)") {
			t.Errorf("the refusal stands at %q, want its member", at)
		}
	}
}

func TestAnnotation_IndexOnPrimary_TypeLevelThroughAbstractBase(t *testing.T) {
	t.Parallel()
	const src = `schema "main"
abstract type Base {
	a String primary
	@@index(a)
}
type Concrete extends Base {
	x String
}`
	res := loadStringErr(t, src)
	wantCounts(t, res, map[diag.Code]int{diag.E_INVALID_ANNOTATION_TARGET: 1})
	for is := range res.Issues() {
		if !strings.Contains(is.Message(), `"Concrete" keys on it alone`) {
			t.Errorf("the refusal does not name the emitter: %s", is.Message())
		}
		related := is.Related()
		if len(related) != 1 || related[0].Message != "primary key emitted here" ||
			!strings.HasPrefix(src[related[0].Span.Start.Offset:], "type Concrete") {
			t.Errorf("want one related span at Concrete, the emitter; got %v", related)
		}
	}
	loadNoErr(t, `schema "main"
abstract type Base {
	a String primary
	@@index(a)
}
type Concrete extends Base {
	b String primary
}`)
}

func TestAnnotation_IndexOnPrimary_TypeLevelOverTwoMembersAccepted(t *testing.T) {
	t.Parallel()
	loadNoErr(t, `schema "main"
type T {
	id String primary
	name String
	@@index(id, name)
}`)
}

// A part is keyed on the path it is composed under, so its declared key backs no index.
func TestAnnotation_IndexOnPrimary_PartKeyAccepted(t *testing.T) {
	t.Parallel()
	for _, member := range []string{"id String primary @index", "id String primary\n\t@@index(id)"} {
		loadNoErr(t, strings.ReplaceAll(`schema "main"
type Owner {
	id String primary
	*-> HOLDS (many) Item
}
part type Item {
	MEMBER
}`, "MEMBER", member))
	}
}

// The intended composite reads as sole while its co-key is rejected, and E_INVALID_PRIMARY_KEY_TYPE is the
// real error.
func TestAnnotation_IndexOnPrimary_RejectedCoPrimaryDefers(t *testing.T) {
	t.Parallel()
	res := loadStringErr(t, `schema "main"
type T {
	a Integer primary @index
	b String primary
}`)
	if n := codeCounts(res)[diag.E_INVALID_ANNOTATION_TARGET]; n != 0 {
		t.Errorf("redundancy must defer while a co-primary is rejected; got %d E_INVALID_ANNOTATION_TARGET: %v", n, res)
	}
	if !res.HasCode(diag.E_INVALID_PRIMARY_KEY_TYPE) {
		t.Errorf("the rejected co-primary should still draw E_INVALID_PRIMARY_KEY_TYPE: %v", res)
	}
}

// The lost member may be a co-key.
func TestAnnotation_IndexOnPrimary_DefersOnALostMember(t *testing.T) {
	t.Parallel()
	for _, src := range []string{
		"schema \"main\"\ntype T {\n\ta String primary\n\tb String Primary\n\t@@index(a)\n}",
		"schema \"main\"\ntype T {\n\ta String primary @index\n\tb String Primary\n}",
		"schema \"main\"\nabstract type Base {\n\ta String primary\n\tb String Primary\n}\ntype C extends Base {\n\t@@index(a)\n}",
	} {
		res := loadStringErr(t, src)
		wantCounts(t, res, map[diag.Code]int{diag.E_SYNTAX: 1})
	}
}

// An annotation's name written apart from its "@" loses no member.
func TestAnnotation_IndexOnPrimary_IsJudgedPastAnAnnotationNameApartFromItsAtSign(t *testing.T) {
	t.Parallel()
	for _, src := range []string{
		"schema \"main\"\ntype B {\n\tid String primary\n}\ntype T {\n\ta String primary @index\n\t--> R (one) B\n\t@ unique\n}",
		"schema \"main\"\ntype B {\n\tid String primary\n}\ntype T {\n\ta String primary\n\t@@index(a)\n\t--> R (one) B\n\t@ unique\n}",
	} {
		res := loadStringErr(t, src)
		wantCounts(t, res, map[diag.Code]int{diag.E_SYNTAX: 1, diag.E_INVALID_ANNOTATION_TARGET: 1})
	}
}

// A composite key's constraint backs the index over its properties in key order alone, so that @@index is
// refused and one in another order is not.
func TestAnnotation_IndexOnACompositeKeyInKeyOrder_Rejected(t *testing.T) {
	t.Parallel()
	res := loadStringErr(t, `schema "main"
type T {
	a String primary
	b String primary
	@@index(a, b)
}`)
	wantCounts(t, res, map[diag.Code]int{diag.E_INVALID_ANNOTATION_TARGET: 1})
	for is := range res.Issues() {
		if !strings.Contains(is.Message(), `@@index over the primary key (a, b) in key order is redundant: "T" keys on it`) {
			t.Errorf("message = %q", is.Message())
		}
	}
	for _, accepted := range []string{"@@index(b, a)", "@@index(a)", "@@index(a, b, c)"} {
		loadNoErr(t, "schema \"main\"\ntype T {\n\ta String primary\n\tb String primary\n\tc String\n\t"+accepted+"\n}")
	}
	loadNoErr(t, `schema "main"
type Base {
	a String primary
	b String primary
	@@index(a, b)
}
type Wider extends Base {
	c String primary
}`)
	const throughBase = `schema "main"
abstract type Base {
	a String primary
	b String primary
	@@index(a, b)
}
type C extends Base {
	x String
}`
	res = loadStringErr(t, throughBase)
	wantCounts(t, res, map[diag.Code]int{diag.E_INVALID_ANNOTATION_TARGET: 1})
	for is := range res.Issues() {
		related := is.Related()
		if len(related) != 1 || related[0].Message != "primary key emitted here" ||
			!strings.HasPrefix(throughBase[related[0].Span.Start.Offset:], "type C") {
			t.Errorf("want one related span at C, the emitter; got %v", related)
		}
	}
}
