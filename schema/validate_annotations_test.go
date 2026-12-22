package schema_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/schema"
)

func TestLoad_ARedundantIndexNamesTheFirstEmitter(t *testing.T) {
	t.Parallel()
	issues := issuesOfSource(t, "schema \"i\"\n\nabstract type Base {\n\tid String primary @index\n}\n\ntype Zed extends Base {\n}\n\ntype Yak extends Base {\n}\n")
	if assert.Len(t, issues, 1) {
		assert.Contains(t, issues[0].Message(), `"Zed"`)
	}
}

func TestAnnotation_VectorOnAStringIsAnInvalidTarget(t *testing.T) {
	t.Parallel()
	_, err := schema.LoadString(t.Context(), `schema "main"

type Trade {
	id String primary
	x String required @vector(cosine)
}
`, "main.yammm")
	assert.ErrorIs(t, err, schema.E_INVALID_ANNOTATION_TARGET)
}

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
	assert.Zero(t, codeCounts(res)[schema.E_INVALID_ANNOTATION_TARGET], "no edit satisfies both emitters, so the rule stays silent: %v", res)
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
	assert.Zero(t, codeCounts(res)[schema.E_INVALID_ANNOTATION_TARGET], "Yak keys on id and k, so the index serves it: %v", res)
}

func TestAnnotation_IndexOnPrimary_SoleKeyThroughAbstractBase_Rejected(t *testing.T) {
	t.Parallel()
	res := loadErr(t, `schema "main"
abstract type Base {
	a String primary @index
}
type Concrete extends Base {
	x String
}`)
	wantCounts(t, res, map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION_TARGET: 1})
}

func TestAnnotation_IndexOnPrimary_TwoSoleKeyedDescendants_OneDiagnostic(t *testing.T) {
	t.Parallel()
	res := loadErr(t, `schema "main"
abstract type Base {
	a String primary @index
}
type C1 extends Base {
	x String
}
type C2 extends Base {
	y String
}`)
	wantCounts(t, res, map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION_TARGET: 1})
}

func TestAnnotation_IndexOnPrimary_AbstractWithNoEmitter_Silent(t *testing.T) {
	t.Parallel()
	_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadString(t.Context(), `schema "main"
abstract type Mixin {
	a String primary @index
}
type Unrelated {
	id String primary
}`, "main.yammm", schema.WithWarnings(warn))
	})
	assert.Zero(t, codeCounts(res)[schema.E_INVALID_ANNOTATION_TARGET], "an abstract type with no concrete descendant emits no constraint to be redundant against: %v", res)
	assert.NoError(t, diagnostictest.Err(res))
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
	assert.NotErrorIs(t, err, schema.E_INVALID_ANNOTATION_TARGET, "a descendant with an unresolved supertype may still gain a co-key")
}

func TestAnnotation_IndexOnPrimary_DeferredSupertype_Silent(t *testing.T) {
	t.Parallel()
	_, err := schema.LoadString(t.Context(), `schema "main"

type Entity extends ext.Base {
	id String primary @index
}
`, "main.yammm")
	assert.NotErrorIs(t, err, schema.E_INVALID_ANNOTATION_TARGET, "@index on a primary key under an unresolved supertype is not redundant")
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
	require.NoError(t, diagnostictest.Err(res))
	assert.Zero(t, codeCounts(res)[schema.E_INVALID_ANNOTATION_TARGET], "the cross-schema descendant is invisible to the rule, so it stays silent: %v", res)
}

func TestAnnotation_IndexOnPrimary_TypeLevelOverSoleKey_Rejected(t *testing.T) {
	t.Parallel()
	const src = `schema "main"
type T {
	id String primary
	@@index(id)
}`
	res := loadErr(t, src)
	wantCounts(t, res, map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION_TARGET: 1})
	assert.Contains(t, res.String(), `@@index over primary-key property "id" alone is redundant`)
	for is := range res.Issues() {
		at := src[is.Span().Start.Offset:]
		assert.True(t, strings.HasPrefix(at, "id)"), "the refusal stands at %q, want its member", at)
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
	res := loadErr(t, src)
	wantCounts(t, res, map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION_TARGET: 1})
	for is := range res.Issues() {
		assert.Contains(t, is.Message(), `"Concrete" keys on it alone`)
		related := is.Related()
		if assert.Len(t, related, 1) {
			assert.Equal(t, "primary key emitted here", related[0].Message)
			assert.True(t, strings.HasPrefix(src[related[0].Span.Start.Offset:], "type Concrete"), "want one related span at Concrete, the emitter; got %v", related)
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
	res := loadErr(t, `schema "main"
type T {
	a Integer primary @index
	b String primary
}`)
	assert.Zero(t, codeCounts(res)[schema.E_INVALID_ANNOTATION_TARGET], "redundancy defers while a co-primary is rejected: %v", res)
	assert.True(t, res.HasCode(schema.E_INVALID_PRIMARY_KEY_TYPE), "the rejected co-primary should still draw E_INVALID_PRIMARY_KEY_TYPE: %v", res)
}

// The lost member may be a co-key.
func TestAnnotation_IndexOnPrimary_DefersOnALostMember(t *testing.T) {
	t.Parallel()
	for _, src := range []string{
		"schema \"main\"\ntype T {\n\ta String primary\n\tb String Primary\n\t@@index(a)\n}",
		"schema \"main\"\ntype T {\n\ta String primary @index\n\tb String Primary\n}",
		"schema \"main\"\nabstract type Base {\n\ta String primary\n\tb String Primary\n}\ntype C extends Base {\n\t@@index(a)\n}",
	} {
		res := loadErr(t, src)
		wantCounts(t, res, map[diagnostic.Code]int{schema.E_SYNTAX: 1})
	}
}

// An annotation's name written apart from its "@" loses no member.
func TestAnnotation_IndexOnPrimary_IsJudgedPastAnAnnotationNameApartFromItsAtSign(t *testing.T) {
	t.Parallel()
	for _, src := range []string{
		"schema \"main\"\ntype B {\n\tid String primary\n}\ntype T {\n\ta String primary @index\n\t--> R (one) B\n\t@ unique\n}",
		"schema \"main\"\ntype B {\n\tid String primary\n}\ntype T {\n\ta String primary\n\t@@index(a)\n\t--> R (one) B\n\t@ unique\n}",
	} {
		res := loadErr(t, src)
		wantCounts(t, res, map[diagnostic.Code]int{schema.E_SYNTAX: 1, schema.E_INVALID_ANNOTATION_TARGET: 1})
	}
}

// A composite key's constraint backs the index over its properties in key order alone, so that @@index is
// refused and one in another order is not.
func TestAnnotation_IndexOnACompositeKeyInKeyOrder_Rejected(t *testing.T) {
	t.Parallel()
	res := loadErr(t, `schema "main"
type T {
	a String primary
	b String primary
	@@index(a, b)
}`)
	wantCounts(t, res, map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION_TARGET: 1})
	for is := range res.Issues() {
		assert.Contains(t, is.Message(), `@@index over the primary key (a, b) in key order is redundant: "T" keys on it`)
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
	res = loadErr(t, throughBase)
	wantCounts(t, res, map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION_TARGET: 1})
	for is := range res.Issues() {
		related := is.Related()
		if assert.Len(t, related, 1) {
			assert.Equal(t, "primary key emitted here", related[0].Message)
			assert.True(t, strings.HasPrefix(throughBase[related[0].Span.Start.Offset:], "type C"), "want one related span at C, the emitter; got %v", related)
		}
	}
}

const mainTHead = "schema \"main\"\ntype T {\n\tid String primary\n"

func TestAnnotation_RefusalsReadInFull(t *testing.T) {
	t.Parallel()
	const head = mainTHead
	for _, c := range []struct {
		name string
		body string
		code diagnostic.Code
		want []string
	}{
		{
			"a property annotation at the type placement", "\t@@writeOnce\n", schema.E_INVALID_ANNOTATION,
			[]string{"@@writeOnce is a property-level annotation; write it as @writeOnce"},
		},
		{
			"an unknown property annotation", "\tx String @nope\n", schema.E_UNKNOWN_ANNOTATION,
			[]string{"unknown annotation @nope"},
		},
		{
			"an unknown type annotation", "\t@@nope\n", schema.E_UNKNOWN_ANNOTATION,
			[]string{"unknown annotation @@nope"},
		},
		{
			"a zero-argument type annotation twice", "\t@@writeOnce\n\t@@writeOnce\n", schema.E_INVALID_ANNOTATION,
			[]string{
				"@@writeOnce is a property-level annotation; write it as @writeOnce",
				`type "T" declares @@writeOnce more than once`,
			},
		},
		{
			"@vector with no keyword", "\te Vector[4] @vector\n", schema.E_INVALID_ANNOTATION,
			[]string{"@vector takes exactly one similarity keyword: cosine or euclidean"},
		},
		{
			"@vector with a literal", "\te Vector[4] @vector(\"bogus\")\n", schema.E_INVALID_ANNOTATION,
			[]string{"@vector similarity must be a bare keyword cosine or euclidean, not a literal"},
		},
		{
			"@vector with an unknown keyword", "\te Vector[4] @vector(dot)\n", schema.E_INVALID_ANNOTATION,
			[]string{`unknown @vector similarity "dot": must be cosine or euclidean`},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			res := loadErr(t, head+c.body+"}")
			var got []string
			for i := range res.Issues() {
				if !assert.Equal(t, c.code, i.Code(), i.Message()) {
					continue
				}
				got = append(got, i.Message())
			}
			assert.Equal(t, c.want, got)
		})
	}
}

// Each schema is otherwise valid, so wantCounts pins the annotation diagnostic with no incidental extras.
func TestAnnotation_Validation_Errors(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		source string
		want   map[diagnostic.Code]int
	}{
		{
			name: "unknown property annotation",
			source: `schema "main"
type T {
	id String primary
	x String @nope
}`,
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_ANNOTATION: 1},
		},
		{
			name: "unknown type annotation",
			source: `schema "main"
type T {
	id String primary
	@@nope(id)
}`,
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_ANNOTATION: 1},
		},
		{
			name: "placement mismatch: writeOnce at type level",
			source: `schema "main"
type T {
	id String primary
	@@writeOnce
}`,
			want: map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION: 1},
		},
		{
			name: "placement mismatch: vector at type level",
			source: `schema "main"
type T {
	id String primary
	@@vector(cosine)
}`,
			want: map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION: 1},
		},
		{
			name:   "@index takes no arguments",
			source: indexOnIDSchema,
			want:   map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION: 1},
		},
		{
			name: "@index on non-scalar (Vector)",
			source: `schema "main"
type T {
	id String primary
	v Vector[4] @index
}`,
			want: map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION_TARGET: 1},
		},
		{
			name: "@index on sole primary key",
			source: `schema "main"
type T {
	id String primary @index
}`,
			want: map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION_TARGET: 1},
		},
		{
			name: "@@index unknown property",
			source: `schema "main"
type T {
	id String primary
	@@index(ghost)
}`,
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_ANNOTATION_TARGET: 1},
		},
		{
			name: "@@index duplicate reference",
			source: `schema "main"
type T {
	id String primary
	x String
	@@index(x, x)
}`,
			want: map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION: 1},
		},
		{
			name: "@@index non-scalar member",
			source: `schema "main"
type T {
	id String primary
	v Vector[4]
	@@index(id, v)
}`,
			want: map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION_TARGET: 1},
		},
		{
			name:   "@fulltext takes no arguments",
			source: fulltextOnIDSchema,
			want:   map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION: 1},
		},
		{
			name: "@fulltext on non-text scalar (Integer)",
			source: `schema "main"
type T {
	id String primary
	n Integer @fulltext
}`,
			want: map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION_TARGET: 1},
		},
		{
			// UUID is range-indexable but is an opaque identifier, not tokenized text.
			name: "@fulltext on UUID",
			source: `schema "main"
type T {
	id String primary
	u UUID @fulltext
}`,
			want: map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION_TARGET: 1},
		},
		{
			name: "@fulltext on Vector",
			source: `schema "main"
type T {
	id String primary
	v Vector[4] @fulltext
}`,
			want: map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION_TARGET: 1},
		},
		{
			name: "@@fulltext with no arguments",
			source: `schema "main"
type T {
	id String primary
	x String
	@@fulltext
}`,
			want: map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION: 1},
		},
		{
			name: "@@fulltext unknown property",
			source: `schema "main"
type T {
	id String primary
	@@fulltext(ghost)
}`,
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_ANNOTATION_TARGET: 1},
		},
		{
			name: "@@fulltext duplicate reference",
			source: `schema "main"
type T {
	id String primary
	x String
	@@fulltext(x, x)
}`,
			want: map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION: 1},
		},
		{
			name: "@@fulltext non-text member (Date)",
			source: `schema "main"
type T {
	id String primary
	x String
	d Date
	@@fulltext(x, d)
}`,
			want: map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION_TARGET: 1},
		},
		{
			name: "@@fulltext literal argument",
			source: `schema "main"
type T {
	id String primary
	x String
	@@fulltext("x")
}`,
			want: map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION: 1},
		},
		{
			name: "@vector wrong keyword",
			source: `schema "main"
type T {
	id String primary
	v Vector[4] @vector(hnsw)
}`,
			want: map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION: 1},
		},
		{
			name: "@vector on a Vector over 4096 dimensions",
			source: `schema "main"
type T {
	id String primary
	v Vector[4097] @vector(cosine)
}`,
			want: map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION_TARGET: 1},
		},
		{
			name: "@vector on a datatype Vector over 4096 dimensions",
			source: `schema "main"
type Wide = Vector[65536]
type T {
	id String primary
	v Wide @vector(euclidean)
}`,
			want: map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION_TARGET: 1},
		},
		{
			name: "@vector on non-Vector",
			source: `schema "main"
type T {
	id String primary
	x String @vector(cosine)
}`,
			want: map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION_TARGET: 1},
		},
		{
			name: "@writeOnce on sole primary key",
			source: `schema "main"
type T {
	id String primary @writeOnce
}`,
			want: map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION_TARGET: 1},
		},
		{
			name: "@writeOnce on composite primary-key member",
			source: `schema "main"
type T {
	a String primary @writeOnce
	b String primary
}`,
			want: map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION_TARGET: 1},
		},
		{
			name: "literal argument where reference required",
			source: `schema "main"
type T {
	id String primary
	x String
	@@index("x")
}`,
			want: map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION: 1},
		},
		{
			name: "own-body exact-duplicate @@index",
			source: `schema "main"
type T {
	id String primary
	x String
	@@index(x)
	@@index(x)
}`,
			want: map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION: 1},
		},
		{
			name: "duplicate property annotation name",
			source: `schema "main"
type T {
	id String primary
	x String @index @index
}`,
			want: map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION: 1},
		},
		{
			name: "multiple independent annotation errors reported together",
			source: `schema "main"
type T {
	id String primary
	x String @nope
	y String @vector(cosine)
}`,
			want: map[diagnostic.Code]int{schema.E_UNKNOWN_ANNOTATION: 1, schema.E_INVALID_ANNOTATION_TARGET: 1},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			res := loadErr(t, tc.source)
			wantCounts(t, res, tc.want)
		})
	}
}

func TestAnnotation_Validation_ValidKindsLoadClean(t *testing.T) {
	t.Parallel()
	loadOK(t, documentSchema)
}

func TestAnnotation_Fulltext_ValidKindsLoadClean(t *testing.T) {
	t.Parallel()
	loadOK(t, `schema "main"
type Email = Pattern["^[^@]+@[^@]+$"]
type Document {
	content_hash String primary
	title String required @fulltext
	body String @fulltext @index
	state Enum["draft", "published"] @fulltext
	contact Email @fulltext
	@@fulltext(title, body)
}`)
}

// The uniqueness constraint's backing index is a range index and cannot serve fulltext queries.
func TestAnnotation_Fulltext_PrimaryKeyAllowed(t *testing.T) {
	t.Parallel()
	loadOK(t, `schema "main"
type Sole {
	id String primary @fulltext
	@@fulltext(id)
}
type Composite {
	a String primary @fulltext
	b String primary
}`)
}

func TestAnnotation_Fulltext_InheritedPropertyRefResolves(t *testing.T) {
	t.Parallel()
	loadOK(t, `schema "main"
abstract type Base {
	id String primary
	title String
}
type Derived extends Base {
	summary String
	@@fulltext(title, summary)
}`)
}

// The property may live on an ancestor the failed reference hides.
func TestAnnotation_Fulltext_DeferredSupertype_UnknownRefSilent(t *testing.T) {
	t.Parallel()
	_, err := schema.LoadString(t.Context(), `schema "main"

type Entity extends ext.Base {
	id String primary
	@@fulltext(ghost)
}
`, "main.yammm")
	assert.NotErrorIs(t, err, schema.E_UNKNOWN_ANNOTATION_TARGET, "@@fulltext under an unresolved supertype defers the unknown-reference report")
}

func TestAnnotation_Fulltext_StampsArgKinds(t *testing.T) {
	t.Parallel()
	s := loadOK(t, `schema "main"
type T {
	id String primary
	title String
	@@fulltext(id, title)
}`)
	ty := schemaType(t, s, "T")
	all := slices.Collect(ty.AllAnnotations())
	require.NotEmpty(t, all, "T should carry the @@fulltext annotation")
	for i, arg := range all[0].Args() {
		assert.Equal(t, schema.ArgPropertyRef, arg.Kind(), "%d", i)
	}
}

func TestAnnotation_Fulltext_ArityHintsTypeLevel(t *testing.T) {
	t.Parallel()
	res := loadErr(t, fulltextOnIDSchema)
	var messages []string
	for issue := range res.Issues() {
		if issue.Code() == schema.E_INVALID_ANNOTATION {
			messages = append(messages, issue.Message())
		}
	}
	require.NotEmpty(t, messages, "%v", res)
	assert.Contains(t, messages[0], "@@fulltext", "the arity message hints the @@fulltext form")
}

func TestAnnotation_Validation_CompositePKMemberIndexAllowed(t *testing.T) {
	t.Parallel()
	// The composite backing index does not serve single-property lookups on a member.
	loadOK(t, `schema "main"
type T {
	a String primary @index
	b String primary
}`)
}

func TestAnnotation_Validation_InheritedPropertyRefResolves(t *testing.T) {
	t.Parallel()
	loadOK(t, `schema "main"
abstract type Base {
	id String primary
	state String
}
type Derived extends Base {
	published_on Date
	@@index(state, published_on)
}`)
}

func TestAnnotation_Validation_PartTypeAnnotations(t *testing.T) {
	t.Parallel()
	// A part is replaced whole on every parent write, so create-once semantics cannot hold there.
	loadOK(t, `schema "main"
part type Wheel {
	serial String primary
	size Integer @index
}`)

	res := loadErr(t, `schema "main"
part type Wheel {
	serial String primary
	size Integer
	first_seen Timestamp @writeOnce
}`)
	wantCounts(t, res, map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION_TARGET: 1})

	// On a part's declared primary the part rejection wins.
	res = loadErr(t, `schema "main"
part type Wheel {
	serial String primary @writeOnce
	size Integer
}`)
	wantCounts(t, res, map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION_TARGET: 1})
}

func TestAnnotation_Validation_StampsArgKinds(t *testing.T) {
	t.Parallel()
	s := loadOK(t, `schema "main"
type T {
	id String primary
	state String
	embedding Vector[768] @vector(cosine)
	@@index(id, state)
}`)
	ty := schemaType(t, s, "T")
	v, ok := typeProperty(t, ty, "embedding").Annotation("vector")
	require.True(t, ok, "embedding should carry @vector")
	args := v.Args()
	require.Len(t, args, 1)
	assert.Equal(t, schema.ArgKeyword, args[0].Kind())
	all := slices.Collect(ty.AllAnnotations())
	require.NotEmpty(t, all, "T should carry the @@index annotation")
	idx := all[0]
	for i, arg := range idx.Args() {
		assert.Equal(t, schema.ArgPropertyRef, arg.Kind(), "%d", i)
	}
}

func TestAnnotation_Validation_IndexArityHintsComposite(t *testing.T) {
	t.Parallel()
	// The hint is for a single @ meant as type-level.
	res := loadErr(t, indexOnIDSchema)
	var messages []string
	for issue := range res.Issues() {
		if issue.Code() == schema.E_INVALID_ANNOTATION {
			messages = append(messages, issue.Message())
		}
	}
	require.NotEmpty(t, messages, "%v", res)
	assert.Contains(t, messages[0], "@@index", "the arity message hints the @@index composite form")
}

func TestAnnotation_Validation_ARefusedVectorDimensionIsJudgedAsAVector(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		body string
	}{
		{"vector", "\te Vector[%s] @vector(cosine)"},
		{"index", "\te Vector[%s] @index"},
		{"compositeIndex", "\te Vector[%s]\n\t@@index(e)"},
		{"fulltext", "\te Vector[%s] @fulltext"},
		{"compositeFulltext", "\te Vector[%s]\n\t@@fulltext(e)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			load := func(dims string) map[diagnostic.Code]int {
				src := mainTHead + fmt.Sprintf(tt.body, dims) + "\n}"
				_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
					return schema.LoadString(t.Context(), src, "main.yammm", schema.WithWarnings(warn))
				})
				return codeCounts(res)
			}
			refused, legal := load("0"), load("3")
			require.Equal(t, 1, refused[schema.E_INVALID_CONSTRAINT])
			assert.Equal(t, legal[schema.E_INVALID_ANNOTATION_TARGET], refused[schema.E_INVALID_ANNOTATION_TARGET], "Vector[0] and Vector[3] draw one count of annotation-target errors")
		})
	}
}

func TestAnnotation_Vector_ArgumentDiagnostics(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, arg, wantSubstr string
	}{
		{"quoted keyword", `"cosine"`, "not a quoted string"},
		{"quoted non-keyword", `"bogus"`, "not a literal"},
		{"bare unknown", "sigmoid", "unknown @vector similarity"},
		{"numeric literal", "3", "not a literal"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			res := loadErr(t, `schema "main"
type T {
	id String primary
	emb Vector[8] @vector(`+tc.arg+`)
}`)
			var msg string
			for i := range res.Issues() {
				if i.Code() == schema.E_INVALID_ANNOTATION {
					msg = i.Message()
					break
				}
			}
			assert.Contains(t, msg, tc.wantSubstr, tc.arg)
		})
	}
}

func TestAnnotation_DuplicateDisplay_FaithfulSpelling(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, body, wantSubstr string
	}{
		{"identifier args", "id String primary\n\ta String\n\t@@index(a)\n\t@@index(a)", "@@index(a)"},
		// A string-literal argument's stored text is unquoted, so the echo re-quotes it.
		{"string literal arg", "id String primary\n\t@@index(\"a\")\n\t@@index(\"a\")", `@@index("a")`},
		{"bare literal arg", "id String primary\n\t@@index(3)\n\t@@index(3)", "@@index(3)"},
		// The echo holds the quotes the source used, not the double quotes strconv would write.
		{"single-quoted arg", "id String primary\n\t@@index('a')\n\t@@index('a')", "@@index('a')"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			res := loadErr(t, "schema \"main\"\ntype T {\n\t"+tc.body+"\n}")
			var msg string
			for i := range res.Issues() {
				if i.Code() == schema.E_INVALID_ANNOTATION && strings.Contains(i.Message(), "more than once") {
					msg = i.Message()
					break
				}
			}
			assert.Contains(t, msg, tc.wantSubstr)
			assert.NotContains(t, msg, "()", "the message renders no empty argument list")
		})
	}
}

func TestAnnotation_DuplicateDisplay_ZeroArgNoParens(t *testing.T) {
	t.Parallel()
	// @@writeOnce is both misplaced and duplicated.
	res := loadErr(t, `schema "main"
type T {
	id String primary
	@@writeOnce
	@@writeOnce
}`)
	for i := range res.Issues() {
		if strings.Contains(i.Message(), "more than once") {
			assert.NotContains(t, i.Message(), "()", "a zero-argument duplicate shows no ()")
		}
	}
}

// The lexer accepts an escape that Go's unquoter rejects, such as \u with no hex digits. An argument labelled
// as unquoted when it is not would make two distinct literals collide as a false duplicate.
func TestAnnotation_UnunquotableStringArgs_NotConflated(t *testing.T) {
	t.Parallel()
	res := loadErr(t, `schema "main"
type T {
	id String primary
	@@index("\u")
	@@index("\"\\u\"")
}`)
	assert.Equal(t, 2, codeCounts(res)[schema.E_INVALID_ANNOTATION], "%v", res)
	for i := range res.Issues() {
		assert.NotContains(t, i.Message(), "more than once", "distinct source literals are no duplicates")
	}
}

// The grammar binds an annotation that begins a line to the property above it. A reader used to prefix
// decorators means the property below, and nothing else in the load tells the two apart.
func TestAnnotation_DetachedFromProperty_IsRejected(t *testing.T) {
	t.Parallel()
	res := loadErr(t, `schema "main"
type Doc {
	id String primary
	state String
	@index
	published_on Date
}`)
	wantCounts(t, res, map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION: 1})
	var msg string
	for i := range res.Issues() {
		msg = i.Message()
	}
	for _, want := range []string{
		"@index", "stands on a line below", `"state"`, "@@index",
		"write it after that property on the line where the property ends",
	} {
		assert.Contains(t, msg, want)
	}
}

// The loader refuses @@vector and @@writeOnce.
func TestAnnotation_DetachedFromProperty_AdvisesOnlyAnAcceptedForm(t *testing.T) {
	t.Parallel()
	const detached = `stands on a line below property "a" declared on line 4, but attaches to it; ` +
		"write it after that property on the line where the property ends"
	for _, c := range []struct {
		line string
		code diagnostic.Code
		want string
	}{
		{"\t@index", schema.E_INVALID_ANNOTATION, "annotation @index " + detached + ", or use @@index for a type-level annotation"},
		{"\t@vector(cosine)", schema.E_INVALID_ANNOTATION, "annotation @vector " + detached},
		{"\t@writeOnce", schema.E_INVALID_ANNOTATION, "annotation @writeOnce " + detached},
		{"\t@nope", schema.E_UNKNOWN_ANNOTATION, "unknown annotation @nope"},
	} {
		res := loadErr(t, "schema \"main\"\ntype Doc {\n\tid String primary\n\ta Vector[3]\n"+c.line+"\n\tb String\n}")
		var got []string
		for i := range res.Issues() {
			got = append(got, i.Code().String()+" "+i.Message())
		}
		assert.Equal(t, []string{c.code.String() + " " + c.want}, got, c.line)
	}
}

func TestAnnotation_DetachedFromProperty_RefusesTheWholeLine(t *testing.T) {
	t.Parallel()
	const detached = `stands on a line below property "a" declared on line 4, but attaches to it; ` +
		"write it after that property on the line where the property ends"
	for _, c := range []struct {
		line string
		want []string
	}{
		{"\t@nope @index", []string{
			"E_UNKNOWN_ANNOTATION unknown annotation @nope",
			"E_INVALID_ANNOTATION annotation @index " + detached + ", or use @@index for a type-level annotation",
		}},
		{"\t@index @writeOnce", []string{
			"E_INVALID_ANNOTATION annotation @index " + detached + ", or use @@index for a type-level annotation",
			"E_INVALID_ANNOTATION annotation @writeOnce " + detached,
		}},
	} {
		res := loadErr(t, "schema \"main\"\ntype Doc {\n\tid String primary\n\ta String\n"+c.line+"\n\tb String\n}")
		var got []string
		for i := range res.Issues() {
			got = append(got, i.Code().String()+" "+i.Message())
		}
		assert.Equal(t, c.want, got, c.line)
	}
}

func TestAnnotation_AfterArgumentsThatSpanLinesIsAttached(t *testing.T) {
	t.Parallel()
	src := "schema \"main\"\ntype Doc {\n\tid String primary\n\tv Vector[3] @vector(\n\t\tcosine) @writeOnce\n}"
	_, res := loadNoErr(t, src)
	assert.Zero(t, res.Len())
}

const mainDocHead = "schema \"main\"\ntype Doc {\n\t"

func TestAnnotation_Vector_TakesUpTo4096Dimensions(t *testing.T) {
	t.Parallel()
	for _, body := range []string{
		"id String primary\n\tv Vector[4096] @vector(cosine)",
		"id String primary\n\tv Vector[65536]",
	} {
		_, res := loadNoErr(t, mainDocHead+body+"\n}")
		assert.Zero(t, res.Len(), body)
	}
}

func TestAnnotation_Vector_OverTheBoundIsRefusedAtItsProperty(t *testing.T) {
	t.Parallel()
	for _, src := range []string{
		"schema \"main\"\ntype Doc {\n\tid String primary\n\tv Vector[4097] @vector(cosine)\n}",
		"schema \"main\"\ntype Wide = Vector[5000]\ntype Doc {\n\tid String primary\n\tv Wide @vector(cosine)\n}",
	} {
		res := loadErr(t, src)
		wantCounts(t, res, map[diagnostic.Code]int{schema.E_INVALID_ANNOTATION_TARGET: 1})
		for is := range res.Issues() {
			at := src[is.Span().Start.Offset:]
			assert.True(t, strings.HasPrefix(at, "v "), "%q: the refusal stands at %q, want the property", src, at)
		}
	}
}

func TestAnnotation_SameLine_StaysValid(t *testing.T) {
	t.Parallel()
	for _, body := range []string{
		"id String primary\n\tpublished_on Date @index",
		"id String primary\n\tfirst_seen Timestamp @writeOnce @index",
		"id String primary\n\tstate Enum[\n\t\t\"a\",\n\t\t\"b\",\n\t] @index",
	} {
		_, res := loadNoErr(t, mainDocHead+body+"\n}")
		assert.Zero(t, res.Len())
	}
}

// The rule is a property of the holder, so it must hold wherever the property was declared.
func TestAnnotation_WriteOnce_RejectedOnPartTypeWhereverDeclared(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"declared on the part type": carSchema,
		"inherited by the part type": `schema "s"

type Car {
	vin String primary
	*-> WHEEL (one) Wheel
}

abstract type Base {
	pos String @writeOnce
}

part type Wheel extends Base {
	extra String
}
`,
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := schema.LoadString(t.Context(), src, "part.yammm")
			require.ErrorIs(t, err, schema.E_INVALID_ANNOTATION_TARGET)
		})
	}
}

func TestAnnotation_WriteOnce_InheritedByConcreteSubtypeIsLegal(t *testing.T) {
	t.Parallel()
	_, err := schema.LoadString(t.Context(), `schema "s"

type Base {
	id String primary
	state String @writeOnce
}

type Leaf extends Base {
	extra String
}
`, "leaf.yammm")
	require.NoError(t, err, "an inherited @writeOnce on a concrete subtype is legal")
}

func TestAnnotation_WriteOnce_DeclaredOnPartTypeReportsOnce(t *testing.T) {
	t.Parallel()
	_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadString(t.Context(), carSchema, "part.yammm", schema.WithWarnings(warn))
	})
	var n int
	for iss := range res.Issues() {
		if iss.Code() == schema.E_INVALID_ANNOTATION_TARGET {
			n++
		}
	}
	require.Equal(t, 1, n, "%v", res)
}

// A part type that inherits the fault from a part supertype alone inherits its fix too, so it draws nothing.
func TestLoad_AnInheritedWriteOnceIsRefusedOnceOnAPartChain(t *testing.T) {
	t.Parallel()
	const head = "schema \"main\"\nabstract type Base {\n    seen Timestamp @writeOnce\n}\n"
	rows := []struct {
		name, body string
		lines      []int // the lines of the part types that draw it
	}{
		{"a chain of three part types", `part type P1 extends Base { id String primary }
part type P2 extends P1 { n Integer }
part type P3 extends P2 { m Integer }`, []int{5}},
		{"a part type that declares it, and one below", `part type P1 {
    id String primary
    seen Timestamp @writeOnce
}
part type P2 extends P1 { n Integer }`, []int{7}}, // at the declaration alone
		{"a diamond of a part type and the abstract type", `abstract type Mid extends Base { k Integer }
part type P1 extends Base { id String primary }
part type P2 extends P1, Mid { n Integer }`, []int{6, 7}}, // Mid carries it into P2 past P1's fix
		{"a second mixin after a part type", `abstract type M2 { seen Timestamp @writeOnce }
part type P1 extends Base { id String primary }
part type P2 extends P1, M2 { n Integer }`, []int{6, 7}},
		{"a second mixin before a part type", `abstract type M2 { seen Timestamp @writeOnce }
part type P1 extends Base { id String primary }
part type P2 extends M2, P1 { n Integer }`, []int{6, 7}},
		{"a part type below an abstract chain", `abstract type Mid extends Base { k Integer }
part type P1 extends Mid { id String primary }
part type P2 { id String primary }`, []int{6}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			res := loadErr(t, head+row.body+"\n")
			var lines []int
			for i := range res.Issues() {
				if i.Code() == schema.E_INVALID_ANNOTATION_TARGET && i.Span().Start.Line != 3 {
					lines = append(lines, i.Span().Start.Line)
				}
			}
			assert.Equal(t, row.lines, lines, "%v", res)
		})
	}
}
