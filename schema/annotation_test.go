package schema_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/schema"
)

// loadAnnotationImport loads main from a temp module root, where it imports base as "./base".
func loadAnnotationImport(t *testing.T, base, main string) (schema.Schema, diagnostic.Result) {
	t.Helper()
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "main.yammm")
	for path, content := range map[string]string{
		filepath.Join(dir, "base.yammm"): base,
		mainPath:                         main,
	} {
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600), path)
	}
	return diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), mainPath, schema.WithModuleRoot(dir), schema.WithWarnings(warn))
	})
}

func propAnnNames(p schema.Property) []string {
	var names []string
	for a := range p.Annotations() {
		names = append(names, a.Name())
	}
	return names
}

func typeAnnNames(ty schema.Type) []string {
	var names []string
	for a := range ty.AllAnnotations() {
		names = append(names, a.Name())
	}
	return names
}

func argTexts(a schema.Annotation) []string {
	var texts []string
	for _, arg := range a.Args() {
		texts = append(texts, arg.Text())
	}
	return texts
}

func TestAnnotation_Model_PropertyLevelCollected(t *testing.T) {
	t.Parallel()
	s := loadOK(t, `schema "main"
type Document {
	content_hash String primary
	state String @index
}`)
	p := typeProperty(t, schemaType(t, s, "Document"), "state")
	require.Equal(t, []string{"index"}, propAnnNames(p))
	a, ok := p.Annotation("index")
	require.True(t, ok, `p.Annotation("index") not found`)
	assert.Empty(t, a.Args())
	assert.False(t, a.Span().IsZero(), "@index span is zero")
}

func TestAnnotation_Model_MultiplePropertyAnnotationsInOrder(t *testing.T) {
	t.Parallel()
	s := loadOK(t, `schema "main"
type Document {
	content_hash String primary
	state String @index @writeOnce
}`)
	p := typeProperty(t, schemaType(t, s, "Document"), "state")
	assert.Equal(t, []string{"index", "writeOnce"}, propAnnNames(p))
}

func TestAnnotation_Model_TypeLevelCompositeCollected(t *testing.T) {
	t.Parallel()
	s := loadOK(t, `schema "main"
type Document {
	content_hash String primary
	state String
	published_on Date
	@@index(state, published_on)
}`)
	ty := schemaType(t, s, "Document")
	anns := slices.Collect(ty.AllAnnotations())
	require.Len(t, anns, 1)
	assert.Equal(t, "index", anns[0].Name())
	assert.Equal(t, []string{"state", "published_on"}, argTexts(anns[0]))
}

func TestAnnotation_Model_VectorArgAndDocComment(t *testing.T) {
	t.Parallel()
	s := loadOK(t, `schema "main"
type Document {
	content_hash String primary
	state String
	embedding Vector[768] @vector(cosine)
	/* composite lookup */
	@@index(content_hash, state)
}`)
	ty := schemaType(t, s, "Document")
	v, ok := typeProperty(t, ty, "embedding").Annotation("vector")
	require.True(t, ok, `embedding.Annotation("vector") not found`)
	assert.Equal(t, []string{"cosine"}, argTexts(v))
	assert.NotEmpty(t, slices.Collect(ty.AllAnnotations())[0].Documentation(), "@@index doc comment not collected")
}

func TestAnnotation_Hash_ExcludedFromStructuralHash(t *testing.T) {
	t.Parallel()
	// Otherwise adding @index would invalidate every persisted .ys snapshot whose header hash is
	// cross-checked.
	bare := loadOK(t, `schema "main"
type Document {
	content_hash String primary
	state String
	published_on Date
	embedding Vector[768]
	first_seen Timestamp
}`)
	annotated := loadOK(t, documentSchema)
	assert.Equal(t, schema.StructuralHash(bare), schema.StructuralHash(annotated), "annotations do not affect StructuralHash")
}

func TestAnnotationArgKind_String(t *testing.T) {
	t.Parallel()
	cases := map[schema.AnnotationArgKind]string{
		0:                     "AnnotationArgKind(0)",
		schema.ArgPropertyRef: "property-ref",
		schema.ArgKeyword:     "keyword",
	}
	for k, want := range cases {
		assert.Equal(t, want, k.String(), "%d", k)
	}
	assert.Equal(t, "AnnotationArgKind(99)", schema.AnnotationArgKind(99).String())
	// The kinds keep the values v0.21.1 gave them, so a stored or compared kind reads the same across the
	// release.
	assert.Equal(t, schema.ArgPropertyRef, schema.AnnotationArgKind(1))
	assert.Equal(t, schema.ArgKeyword, schema.AnnotationArgKind(2))
}

func TestAnnotation_ArgsIsAFreshSlice(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), "schema \"m\"\ntype A {\n@@index(name)\nid String primary\nname String\n}\n", "m.yammm")
	require.NoError(t, err)
	a, ok := s.Type("A")
	require.True(t, ok, "no type A")
	for ann := range a.Annotations() {
		held := ann.Args()
		require.NotEmpty(t, held, ann.Name())
		held[0] = schema.AnnotationArg{}
		assert.NotEqual(t, held[0], ann.Args()[0], "@%s: Args handed out its stored slice", ann.Name())
	}
}

func TestAnnotation_ValidAnnotationsExposed(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), `schema "main"

type Trade {
	id String primary
	state String required @index
	@@index(id, state)
}
`, "main.yammm")
	require.NoError(t, err)
	ty := schemaType(t, s, "Trade")
	_, ok := typeProperty(t, ty, "state").Annotation("index")
	assert.True(t, ok, "state should carry @index")
	got := typeAnnNames(ty)
	if assert.Len(t, got, 1) {
		assert.Equal(t, "index", got[0])
	}
}
