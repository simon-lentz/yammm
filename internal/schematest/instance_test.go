package schematest_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

func loadPerson(t *testing.T) schema.Schema {
	t.Helper()
	s, err := schema.LoadString(t.Context(), `schema "person"

type Person {
	id String primary
	name String required
}
`, "person.yammm")
	require.NoError(t, err)
	return s
}

func TestValid_ReturnsTheValidatorsInstance(t *testing.T) {
	t.Parallel()
	vi := schematest.Valid(t, loadPerson(t), "Person", map[string]any{"id": "p7", "name": "Alice"})
	assert.Equal(t, `["p7"]`, vi.PrimaryKey().String())
	assert.True(t, vi.Provenance().IsZero())
}

func TestValidRaw_CarriesTheProvenance(t *testing.T) {
	t.Parallel()
	vi := schematest.ValidRaw(t, loadPerson(t), "Person", instance.RawInstance{
		Properties: map[string]any{"id": "p7", "name": "Alice"},
		Provenance: instance.NewProvenance("test.json", path.Root, location.Span{}),
	})
	assert.Equal(t, "test.json", vi.Provenance().SourceName())
}

func TestValid_FailsTheTestOnARefusal(t *testing.T) {
	t.Parallel()
	s := loadPerson(t)
	got := fatalOf(t, func(tb *recordingTB) {
		schematest.Valid(tb, s, "Person", map[string]any{"id": "p7"})
	})
	require.True(t, got.fatal, "a refused fixture did not fail the test")
	assert.Contains(t, got.message, "validate Person")
	assert.Contains(t, got.message, "E_MISSING_REQUIRED")
}
