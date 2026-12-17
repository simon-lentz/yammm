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

func composedOf(vi instance.ValidInstance, relation string) []instance.ValidInstance {
	return slices.Collect(vi.Composed(relation))
}

// compositionSchema has a Person with a many-valued "addresses" composition of the part type Address.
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
			"addresses": []any{},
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
			"addresses": []any{},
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
				map[string]any{"id": "100"},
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
				map[string]any{"id": "100"},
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
				"not an object",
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
			"addresses": map[string]any{"id": "100"},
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
	s := compositionSchema(t, false)

	validator := instance.NewValidator(s)

	raw := instance.RawInstance{
		Properties: map[string]any{
			"id": "1",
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
	s := compositionSchema(t, false)

	validator := instance.NewValidator(s)

	raw := instance.RawInstance{
		Properties: map[string]any{
			"id":        "1",
			"addresses": []any{},
		},
	}

	valid, result := diagtest.Issues(t, func() (instance.ValidInstance, error) {
		return validator.ValidateOne(t.Context(), "Person", raw)
	})

	assert.True(t, valid.IsZero())
	require.Error(t, diagtest.Err(result))

	yammmtest.GoldenJSON(t, "composition_diag_reason_empty", issueProjection(result))
}

// The anchor is the repeat, at a one-component key and a composite one.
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

// A composition always arrives as an array, so its shape does not settle its multiplicity.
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

	valid, result := diagtest.Issues(t, func() (instance.ValidInstance, error) {
		return validator.ValidateOne(t.Context(), "Person", person(addr("100")))
	})
	require.NoError(t, diagtest.Err(result), result.String())
	require.False(t, valid.IsZero())

	_, result = diagtest.Issues(t, func() (instance.ValidInstance, error) {
		return validator.ValidateOne(t.Context(), "Person", person(addr("100"), addr("200")))
	})
	require.Error(t, diagtest.Err(result))
	assert.True(t, result.HasCode(diag.E_DUPLICATE_COMPOSED_PK),
		"want E_DUPLICATE_COMPOSED_PK, got %s", result.String())

	// The cardinality check must not take the empty case.
	_, result = diagtest.Issues(t, func() (instance.ValidInstance, error) {
		return validator.ValidateOne(t.Context(), "Person", person([]any{}...))
	})
	require.NoError(t, diagtest.Err(result), result.String())

	// A nil slice holds no value, so it is the absent slot and not an empty array.
	_, nullResult := diagtest.Issues(t, func() (instance.ValidInstance, error) {
		return validator.ValidateOne(t.Context(), "Person", instance.RawInstance{Properties: map[string]any{"id": "1", "home": nil}})
	})
	_, result = diagtest.Issues(t, func() (instance.ValidInstance, error) {
		return validator.ValidateOne(t.Context(), "Person", person())
	})
	require.NoError(t, diagtest.Err(result), result.String())
	assert.Equal(t, nullResult.String(), result.String(), "a nil slice must draw what an explicit null draws")
}
