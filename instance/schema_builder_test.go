package instance_test

import (
	"encoding/json"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/schema"
)

// personSchema covers one-component and composite keys, (one) and (many) associations, and (one) and (many)
// compositions.
func personSchema(t *testing.T) schema.Schema {
	t.Helper()
	return mustLoad(t, `schema "test"

part type Address {
	id String primary
	street String required
}

part type Note {
	body String required
}

type Company {
	id String primary
}

abstract type Vehicle {
	vin String primary
}

type Part {
	publisher_id String primary
	book_id String primary
}

type Person {
	id String primary
	name String required
	nickname String
	--> WORKS_AT (_:one) Company
	--> KNOWS (many) Person
	--> HAS_PART (_:one) Part
	*-> ADDRESSES (many) Address
	*-> PRIMARY_NOTE (_:one) Note
}
`)
}

// edgePropsSchema declares one association with two required edge properties, and one with an optional edge
// property.
func edgePropsSchema(t *testing.T) schema.Schema {
	t.Helper()
	const src = `schema "edgepropstest"

type Company {
    id String primary
}

type OptionalCompany {
    id String primary
}

type Employee {
    id String primary
    --> WORKS_AT (_:one) Company {
        role String required
        since String required
    }
    --> VISITS (_:many) OptionalCompany {
        note String
    }
}
`
	return mustLoadString(t, src, "edgepropstest.yammm")
}

func TestBuilderFor_ZeroSchemaPanics(t *testing.T) {
	require.PanicsWithValue(t, "instance.BuilderFor: zero Schema", func() {
		_, _ = instance.BuilderFor(schema.Schema{}, "Person")
	})
}

func TestBuilderFor_ALongUnknownTypeIsCut(t *testing.T) {
	s := personSchema(t)
	long := strings.Repeat("G", 100)
	b, err := instance.BuilderFor(s, long)
	require.Error(t, err)
	assert.Nil(t, b)
	assert.Equal(t, "1 error(s)\n  E_INSTANCE_TYPE_NOT_FOUND: type \""+long[:32]+"\"… (100 bytes) not found", err.Error())
}

func TestBuilderFor_PartTypeSucceeds(t *testing.T) {
	// A part type is a valid composed child.
	s := personSchema(t)
	b, err := instance.BuilderFor(s, "Address")
	require.NoError(t, err)
	require.NotNil(t, b)
}

func TestSchemaBuilder_Property_Happy(t *testing.T) {
	s := personSchema(t)
	b, err := instance.BuilderFor(s, "Person")
	require.NoError(t, err)

	raw, err := b.
		Property("id", "p1").
		Property("name", "Alice").
		Property("nickname", "Al").
		Build()
	require.NoError(t, err)

	assert.Equal(t, "p1", raw.Properties["id"])
	assert.Equal(t, "Alice", raw.Properties["name"])
	assert.Equal(t, "Al", raw.Properties["nickname"])
}

func TestSchemaBuilder_Property_Overwrite(t *testing.T) {
	s := personSchema(t)
	b, err := instance.BuilderFor(s, "Person")
	require.NoError(t, err)

	raw, err := b.
		Property("id", "p1").
		Property("name", "Alice").
		Property("name", "Bob").
		Build()
	require.NoError(t, err)
	assert.Equal(t, "Bob", raw.Properties["name"])
}

func TestSchemaBuilder_Property_NilValue(t *testing.T) {
	s := personSchema(t)
	b, err := instance.BuilderFor(s, "Person")
	require.NoError(t, err)

	raw, err := b.
		Property("id", "p1").
		Property("nickname", nil).
		Build()
	require.NoError(t, err)
	val, ok := raw.Properties["nickname"]
	assert.True(t, ok)
	assert.Nil(t, val)
}

func TestSchemaBuilder_Property_Unknown(t *testing.T) {
	s := personSchema(t)
	b, err := instance.BuilderFor(s, "Person")
	require.NoError(t, err)

	_, err = b.Property("bogus", 42).Build()
	require.Error(t, err)
	assert.Contains(t, err.Error(), `unknown field "bogus"`)
	assert.Contains(t, err.Error(), "Person")
	assert.Contains(t, err.Error(), "schema_builder_test.go:")
}

func TestSchemaBuilder_EdgeTo_OneHappy(t *testing.T) {
	s := personSchema(t)
	b, err := instance.BuilderFor(s, "Person")
	require.NoError(t, err)

	raw, err := b.
		Property("id", "p1").
		Property("name", "Alice").
		EdgeTo("WORKS_AT", "c1").
		Build()
	require.NoError(t, err)

	edge, ok := raw.Properties["works_at"].(map[string]any)
	require.True(t, ok, "works_at should be a single map for one-cardinality")
	assert.Equal(t, "c1", edge["_target_id"])
}

func TestSchemaBuilder_EdgeTo_ManyHappy(t *testing.T) {
	s := personSchema(t)
	b, err := instance.BuilderFor(s, "Person")
	require.NoError(t, err)

	raw, err := b.
		Property("id", "alice").
		Property("name", "Alice").
		EdgeTo("knows", "bob").
		EdgeTo("knows", "carol").
		Build()
	require.NoError(t, err)

	arr, ok := raw.Properties["knows"].([]any)
	require.True(t, ok, "knows should be an array for many-cardinality")
	require.Len(t, arr, 2)
	first, _ := arr[0].(map[string]any)
	second, _ := arr[1].(map[string]any)
	assert.Equal(t, "bob", first["_target_id"])
	assert.Equal(t, "carol", second["_target_id"])
}

func TestSchemaBuilder_EdgeTo_CompositePK(t *testing.T) {
	s := personSchema(t)
	b, err := instance.BuilderFor(s, "Person")
	require.NoError(t, err)

	raw, err := b.
		Property("id", "p1").
		Property("name", "Alice").
		EdgeTo("HAS_PART", "publisher-1", "book-99").
		Build()
	require.NoError(t, err)
	edge, _ := raw.Properties["has_part"].(map[string]any)
	assert.Equal(t, "publisher-1", edge["_target_publisher_id"])
	assert.Equal(t, "book-99", edge["_target_book_id"])
}

func TestSchemaBuilder_EdgeTo_PreBuiltSliceUnpack(t *testing.T) {
	s := personSchema(t)
	b, err := instance.BuilderFor(s, "Person")
	require.NoError(t, err)

	key := []any{"publisher-1", "book-99"}
	raw, err := b.
		Property("id", "p1").
		Property("name", "Alice").
		EdgeTo("HAS_PART", key...).
		Build()
	require.NoError(t, err)
	edge, _ := raw.Properties["has_part"].(map[string]any)
	assert.Equal(t, "publisher-1", edge["_target_publisher_id"])
	assert.Equal(t, "book-99", edge["_target_book_id"])
}

func TestSchemaBuilder_EdgeTo_LeavesARequiredEdgePropertyToTheValidator(t *testing.T) {
	s := edgePropsSchema(t)
	b, err := instance.BuilderFor(s, "Employee")
	require.NoError(t, err)

	raw, err := b.Property("id", "e1").EdgeTo("WORKS_AT", "c1").Build()
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"_target_id": "c1"}, raw.Properties["works_at"])

	_, err = instance.NewValidator(s).ValidateOne(t.Context(), "Employee", raw)
	var re *diag.ResultError
	require.ErrorAs(t, err, &re)
	var missing []string
	for issue := range re.Result.Issues() {
		if issue.Code() == diag.E_MISSING_REQUIRED {
			missing = append(missing, issue.Message())
		}
	}
	assert.Equal(t, []string{`missing required edge property "role"`, `missing required edge property "since"`}, missing)
}

func TestSchemaBuilder_Cardinality_ManyZeroCalls(t *testing.T) {
	// An empty (many) association is graph.Graph.Check's to judge.
	s := personSchema(t)
	b, err := instance.BuilderFor(s, "Person")
	require.NoError(t, err)

	raw, err := b.Property("id", "p1").Property("name", "Alice").Build()
	require.NoError(t, err)
	_, ok := raw.Properties["knows"]
	assert.False(t, ok, "no EdgeTo on many relation → no entry in Properties")
}

func TestSchemaBuilder_RelationNameFormParity(t *testing.T) {
	s := mustLoad(t, `schema "test"

type Company {
	id String primary
}

type Person {
	id String primary
	--> WORKS_AT (_:one) Company
}
`)

	bA, err := instance.BuilderFor(s, "Person")
	require.NoError(t, err)
	rawA, err := bA.Property("id", "a").EdgeTo("WORKS_AT", "c1").Build()
	require.NoError(t, err)

	bB, err := instance.BuilderFor(s, "Person")
	require.NoError(t, err)
	rawB, err := bB.Property("id", "a").EdgeTo("works_at", "c1").Build()
	require.NoError(t, err)

	assertPropertiesEqual(t, rawA.Properties, rawB.Properties)
}

func TestSchemaBuilder_CallerLocator_SameFile(t *testing.T) {
	s := personSchema(t)
	b, err := instance.BuilderFor(s, "Person")
	require.NoError(t, err)

	_, _, captureLine, ok := runtime.Caller(0)
	require.True(t, ok, "runtime.Caller failed")
	b.Property("bogus", 1) // DO NOT MOVE: the offset below counts from captureLine.
	expectedLine := captureLine + 2
	_, err = b.Build()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "schema_builder_test.go:"+strconv.Itoa(expectedLine))
}

func TestSchemaBuilder_CallerLocator_CrossFile(t *testing.T) {
	// The locator names helperTripBogusProperty's file and not this one.
	s := personSchema(t)
	b, err := instance.BuilderFor(s, "Person")
	require.NoError(t, err)

	helperTripBogusProperty(b)
	_, err = b.Build()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "schema_builder_helper_test.go:")
	assert.NotContains(t, err.Error(), "schema_builder_test.go:")
}

func TestSchemaBuilder_RoundTrip_ValidatorAccepts(t *testing.T) {
	s := personSchema(t)
	validator := instance.NewValidator(s)

	p, err := instance.BuilderFor(s, "Person")
	require.NoError(t, err)

	raw, err := p.
		Property("id", "p1").
		Property("name", "Alice").
		EdgeTo("WORKS_AT", "c1").
		EdgeTo("knows", "p2").
		Build()
	require.NoError(t, err)

	valid, validateErr := validator.ValidateOne(t.Context(), "Person", raw)
	require.NoError(t, validateErr, "validator rejected builder output: %s", validateErr)
	require.False(t, valid.IsZero())
	assert.Equal(t, "Person", valid.TypeName())
}

func TestSchemaBuilder_NotConcurrentSafe_DocumentedShape(t *testing.T) {
	// One builder for each goroutine is the supported use.
	s := personSchema(t)
	var wg sync.WaitGroup
	results := make([]string, 2)
	errs := make([]error, 2)
	for i := range 2 {
		wg.Go(func() {
			b, err := instance.BuilderFor(s, "Person")
			if err != nil {
				errs[i] = err
				return
			}
			raw, err := b.Property("id", fmt.Sprintf("p%d", i)).Property("name", "X").Build()
			if err != nil {
				errs[i] = err
				return
			}
			results[i], _ = raw.Properties["id"].(string)
		})
	}
	wg.Wait()
	for i, err := range errs {
		require.NoError(t, err, "builder goroutine %d", i)
	}
	assert.Equal(t, "p0", results[0])
	assert.Equal(t, "p1", results[1])
}

// assertPropertiesEqual compares two maps by their JSON, whose keys are sorted.
func assertPropertiesEqual(t *testing.T, a, b map[string]any) {
	t.Helper()
	aj, err := json.Marshal(a)
	require.NoError(t, err)
	bj, err := json.Marshal(b)
	require.NoError(t, err)
	assert.Equal(t, string(aj), string(bj))
}
