package instance_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

// composedOf returns the children vi composes under relation, in input order.
func composedOf(vi instance.ValidInstance, relation string) []instance.ValidInstance {
	return slices.Collect(vi.Composed(relation))
}

// compositionSchema builds the canonical composition schema — part type
// Address(id) plus Person(id) with a many-valued "addresses" composition —
// parameterized on whether the composition is optional.
func compositionSchema(t *testing.T, optional bool) schema.Schema {
	t.Helper()
	multiplicity := "one:many"
	if optional {
		multiplicity = "many"
	}
	return mustLoad(t, fmt.Sprintf(`schema "test"

part type Address {
	id String primary
}

type Person {
	id String primary
	*-> ADDRESSES (%s) Address
}
`, multiplicity))
}

func TestValidateCompositions_Single(t *testing.T) {
	s := mustLoad(t, `schema "test"

part type Address {
	id String primary
	street String required
}

type Person {
	id String primary
	*-> ADDRESSES (many) Address
}
`)

	validator := instance.NewValidator(s)

	raw := instance.RawInstance{
		Properties: map[string]any{
			"id": "1",
			"addresses": []any{
				map[string]any{"id": "100", "street": "Main St"},
			},
		},
	}

	valid, err := validator.ValidateOne(t.Context(), "Person", raw)

	require.NoError(t, err)
	require.False(t, valid.IsZero())

	assert.Len(t, composedOf(valid, "ADDRESSES"), 1)
}

func TestValidateCompositions_Multiple(t *testing.T) {
	s := mustLoad(t, `schema "test"

part type Address {
	id String primary
	street String required
}

type Person {
	id String primary
	*-> ADDRESSES (many) Address
}
`)

	validator := instance.NewValidator(s)

	raw := instance.RawInstance{
		Properties: map[string]any{
			"id": "1",
			"addresses": []any{
				map[string]any{"id": "100", "street": "Main St"},
				map[string]any{"id": "101", "street": "Oak Ave"},
				map[string]any{"id": "102", "street": "Pine Rd"},
			},
		},
	}

	valid, err := validator.ValidateOne(t.Context(), "Person", raw)

	require.NoError(t, err)
	require.False(t, valid.IsZero())

	children := composedOf(valid, "ADDRESSES")
	require.Len(t, children, 3)
	for i, want := range []string{`["100"]`, `["101"]`, `["102"]`} {
		assert.Equal(t, want, children[i].PrimaryKey().String(), "child %d", i)
	}
}

func TestValidateCompositions_Optional_Nil(t *testing.T) {
	s := compositionSchema(t, true)

	validator := instance.NewValidator(s)

	raw := instance.RawInstance{
		Properties: map[string]any{
			"id": "1",
			// "addresses" is not present - optional composition
		},
	}

	valid, err := validator.ValidateOne(t.Context(), "Person", raw)

	require.NoError(t, err)
	require.False(t, valid.IsZero())

	assert.Empty(t, composedOf(valid, "ADDRESSES"))
}

func TestValidateCompositions_Optional_Empty(t *testing.T) {
	s := compositionSchema(t, true)

	validator := instance.NewValidator(s)

	raw := instance.RawInstance{
		Properties: map[string]any{
			"id":        "1",
			"addresses": []any{}, // Empty array - valid for optional
		},
	}

	valid, err := validator.ValidateOne(t.Context(), "Person", raw)

	require.NoError(t, err)
	require.False(t, valid.IsZero())

	assert.Empty(t, composedOf(valid, "ADDRESSES"))
}

func TestValidateCompositions_Required_Missing(t *testing.T) {
	s := compositionSchema(t, false)

	validator := instance.NewValidator(s)

	raw := instance.RawInstance{
		Properties: map[string]any{
			"id": "1",
			// "addresses" missing - required composition
		},
	}

	valid, result := diagtest.Issues(t, func() (instance.ValidInstance, error) {
		return validator.ValidateOne(t.Context(), "Person", raw)
	})

	assert.True(t, valid.IsZero())
	require.Error(t, diagtest.Err(result))
	assert.Contains(t, result.String(), "missing required composition")
}

func TestValidateCompositions_Required_Empty(t *testing.T) {
	s := compositionSchema(t, false)

	validator := instance.NewValidator(s)

	raw := instance.RawInstance{
		Properties: map[string]any{
			"id":        "1",
			"addresses": []any{}, // Empty - not valid for required
		},
	}

	valid, result := diagtest.Issues(t, func() (instance.ValidInstance, error) {
		return validator.ValidateOne(t.Context(), "Person", raw)
	})

	assert.True(t, valid.IsZero())
	require.Error(t, diagtest.Err(result))
	assert.Contains(t, result.String(), "required composition cannot be empty")
}

func TestValidateCompositions_DuplicatePK(t *testing.T) {
	s := compositionSchema(t, true)

	validator := instance.NewValidator(s)

	raw := instance.RawInstance{
		Properties: map[string]any{
			"id": "1",
			"addresses": []any{
				map[string]any{"id": "100"},
				map[string]any{"id": "100"}, // Duplicate PK
			},
		},
	}

	valid, result := diagtest.Issues(t, func() (instance.ValidInstance, error) {
		return validator.ValidateOne(t.Context(), "Person", raw)
	})

	assert.True(t, valid.IsZero())
	require.Error(t, diagtest.Err(result))
	assert.Contains(t, result.String(), "duplicate primary key")
}

func TestValidateCompositions_ChildValidationFails(t *testing.T) {
	s := mustLoad(t, `schema "test"

part type Address {
	id String primary
	street String required
}

type Person {
	id String primary
	*-> ADDRESSES (many) Address
}
`)

	validator := instance.NewValidator(s)

	raw := instance.RawInstance{
		Properties: map[string]any{
			"id": "1",
			"addresses": []any{
				map[string]any{"id": "100"}, // Missing required "street"
			},
		},
	}

	valid, result := diagtest.Issues(t, func() (instance.ValidInstance, error) {
		return validator.ValidateOne(t.Context(), "Person", raw)
	})

	assert.True(t, valid.IsZero())
	require.Error(t, diagtest.Err(result))
	assert.Contains(t, result.String(), "missing required")
}

func TestValidateCompositions_InvalidChildShape(t *testing.T) {
	s := compositionSchema(t, true)

	validator := instance.NewValidator(s)

	raw := instance.RawInstance{
		Properties: map[string]any{
			"id": "1",
			"addresses": []any{
				"not an object", // Invalid - should be object
			},
		},
	}

	valid, result := diagtest.Issues(t, func() (instance.ValidInstance, error) {
		return validator.ValidateOne(t.Context(), "Person", raw)
	})

	assert.True(t, valid.IsZero())
	require.Error(t, diagtest.Err(result))
	assert.Contains(t, result.String(), "composition child must be an object")
}

func TestValidateCompositions_NotArray(t *testing.T) {
	s := compositionSchema(t, true)

	validator := instance.NewValidator(s)

	raw := instance.RawInstance{
		Properties: map[string]any{
			"id":        "1",
			"addresses": map[string]any{"id": "100"}, // Object instead of array
		},
	}

	valid, result := diagtest.Issues(t, func() (instance.ValidInstance, error) {
		return validator.ValidateOne(t.Context(), "Person", raw)
	})

	assert.True(t, valid.IsZero())
	require.Error(t, diagtest.Err(result))
	assert.Contains(t, result.String(), "expected array")
}

func TestValidateCompositions_ReasonDetail_Absent(t *testing.T) {
	// Verify E_UNRESOLVED_REQUIRED_COMPOSITION includes reason="absent" for missing field.
	s := compositionSchema(t, false)

	validator := instance.NewValidator(s)

	raw := instance.RawInstance{
		Properties: map[string]any{
			"id": "1",
			// "addresses" absent
		},
	}

	valid, result := diagtest.Issues(t, func() (instance.ValidInstance, error) {
		return validator.ValidateOne(t.Context(), "Person", raw)
	})

	assert.True(t, valid.IsZero())
	require.Error(t, diagtest.Err(result))

	yammmtest.GoldenJSON(t, "composition_diag_reason_absent", issueProjection(result))
}

func TestValidateCompositions_ReasonDetail_Empty(t *testing.T) {
	// Verify E_UNRESOLVED_REQUIRED_COMPOSITION includes reason="empty" for empty array.
	s := compositionSchema(t, false)

	validator := instance.NewValidator(s)

	raw := instance.RawInstance{
		Properties: map[string]any{
			"id":        "1",
			"addresses": []any{}, // Empty array
		},
	}

	valid, result := diagtest.Issues(t, func() (instance.ValidInstance, error) {
		return validator.ValidateOne(t.Context(), "Person", raw)
	})

	assert.True(t, valid.IsZero())
	require.Error(t, diagtest.Err(result))

	yammmtest.GoldenJSON(t, "composition_diag_reason_empty", issueProjection(result))
}

// A repeated key among composed children is anchored at the repeat, the token
// the caller's document holds, under a simple key and a composite one.
func TestValidateCompositions_ARepeatedKeyIsAnchoredAtTheRepeat(t *testing.T) {
	composite := mustLoad(t, `schema "test"

part type Enrollment {
	region String primary
	studentId String primary
}

type School {
	id String primary
	*-> ENROLLMENTS (many) Enrollment
}
`)
	address, enrollment := map[string]any{"id": "100"}, map[string]any{"region": "us", "studentId": "123"}
	for _, c := range []struct {
		name, typeName, field string
		schema                schema.Schema
		children              []any
		want, pk              string
	}{
		{"one key property", "Person", "addresses", compositionSchema(t, true), []any{address, address}, "$.addresses[1]", `["100"]`},
		{"two key properties", "School", "enrollments", composite, []any{enrollment, enrollment}, "$.enrollments[1]", `["us","123"]`},
	} {
		t.Run(c.name, func(t *testing.T) {
			raw := instance.RawInstance{Properties: map[string]any{"id": "1", c.field: c.children}}
			_, result := diagtest.Issues(t, func() (instance.ValidInstance, error) {
				return instance.NewValidator(c.schema).ValidateOne(t.Context(), c.typeName, raw)
			})
			issue := mustIssue(t, result, diag.E_DUPLICATE_COMPOSED_PK)
			assert.Equal(t, c.want, issue.Path())
			assert.Equal(t, []string{c.pk}, detailValues(issue, diag.DetailKeyPK))
		})
	}
}

// TestValidateCompositions_OneCardinality pins this package's own enforcement
// of (one) composition cardinality. A composition always arrives as an array,
// so nothing about the shape settles multiplicity the way a (one) association's
// object form does, and the check has to be explicit.
func TestValidateCompositions_OneCardinality(t *testing.T) {
	s := mustLoad(t, `schema "test"

part type Address {
	id String primary
	street String required
}

type Person {
	id String primary
	*-> HOME (_:one) Address
}
`)

	validator := instance.NewValidator(s)
	person := func(homes ...any) instance.RawInstance {
		return instance.RawInstance{Properties: map[string]any{"id": "1", "home": homes}}
	}
	addr := func(id string) any { return map[string]any{"id": id, "street": "Main St"} }

	// One child is the whole of what a (one) slot may hold.
	valid, result := diagtest.Issues(t, func() (instance.ValidInstance, error) {
		return validator.ValidateOne(t.Context(), "Person", person(addr("100")))
	})
	require.NoError(t, diagtest.Err(result), result.String())
	require.False(t, valid.IsZero())

	// Two is refused here, not deferred to the graph, under the code graph
	// assembly reports the same fact with.
	_, result = diagtest.Issues(t, func() (instance.ValidInstance, error) {
		return validator.ValidateOne(t.Context(), "Person", person(addr("100"), addr("200")))
	})
	require.Error(t, diagtest.Err(result))
	assert.True(t, result.HasCode(diag.E_DUPLICATE_COMPOSED_PK),
		"want E_DUPLICATE_COMPOSED_PK, got %s", result.String())

	// An empty array on an optional (one) slot stays legal — the cardinality
	// check must not swallow the empty case the arm above it handles.
	_, result = diagtest.Issues(t, func() (instance.ValidInstance, error) {
		return validator.ValidateOne(t.Context(), "Person", person([]any{}...))
	})
	require.NoError(t, diagtest.Err(result), result.String())

	// A nil slice is no empty array: it holds no value, so it is the absent
	// slot an explicit null is, as encoding/json writes it.
	_, nullResult := diagtest.Issues(t, func() (instance.ValidInstance, error) {
		return validator.ValidateOne(t.Context(), "Person", instance.RawInstance{Properties: map[string]any{"id": "1", "home": nil}})
	})
	_, result = diagtest.Issues(t, func() (instance.ValidInstance, error) {
		return validator.ValidateOne(t.Context(), "Person", person())
	})
	require.NoError(t, diagtest.Err(result), result.String())
	assert.Equal(t, nullResult.String(), result.String(), "a nil slice must draw what an explicit null draws")
}
