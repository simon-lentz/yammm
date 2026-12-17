package instance_test

import (
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/schema"
)

func listElemSchema(t *testing.T) schema.Schema {
	t.Helper()
	s, err := schema.LoadString(t.Context(), `schema "test"
type T {
    id String primary
    tags List<String>
    counts List<Integer>
}`, "test.yammm")
	if err != nil {
		t.Fatalf("schema: %s", err)
	}
	return s
}

func validateT(t *testing.T, s schema.Schema, props map[string]any) (instance.ValidInstance, string) {
	t.Helper()
	valid, result := diagtest.Issues(t, func() (instance.ValidInstance, error) {
		return instance.NewValidator(s).ValidateOne(t.Context(), "T", instance.RawInstance{Properties: props})
	})
	return valid, result.String()
}

// The checker accepts a nil whole value, so an element needs its own guard, in the check and in the coercion.
func TestListNullElement_IsRejected(t *testing.T) {
	s := listElemSchema(t)

	for _, tc := range []struct {
		name  string
		props map[string]any
		want  string
	}{
		{"null among strings", map[string]any{"id": "1", "tags": []any{"a", nil}}, "expected string, got null"},
		{"null among integers", map[string]any{"id": "1", "counts": []any{int64(1), nil}}, "expected integer, got null"},
		{"null as the only element", map[string]any{"id": "1", "tags": []any{nil}}, "expected string, got null"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			valid, detail := validateT(t, s, tc.props)
			if !valid.IsZero() {
				t.Error("a null list element validated")
			}
			if !strings.Contains(detail, tc.want) {
				t.Errorf("diagnostic = %s, want it to name %q", detail, tc.want)
			}
		})
	}
}

func TestListNullElement_NamesTheIndex(t *testing.T) {
	_, detail := validateT(t, listElemSchema(t),
		map[string]any{"id": "1", "tags": []any{"a", "b", nil}})

	if !strings.Contains(detail, "element [2]") {
		t.Errorf("diagnostic does not name the index: %s", detail)
	}
}

func TestListNullElement_WholeValueNullIsStillOptional(t *testing.T) {
	valid, detail := validateT(t, listElemSchema(t), map[string]any{"id": "1", "tags": nil})

	if valid.IsZero() {
		t.Fatalf("an optional List set to null should validate: %s", detail)
	}
	if _, present := valid.Property("tags"); present {
		t.Error("an optional List set to null was stored rather than dropped")
	}
}

func TestListNullElement_EmptyListIsValid(t *testing.T) {
	if valid, detail := validateT(t, listElemSchema(t),
		map[string]any{"id": "1", "tags": []any{}}); valid.IsZero() {
		t.Errorf("an empty list should validate: %s", detail)
	}
}

func TestListNullElement_VectorAgreesWithList(t *testing.T) {
	s, err := schema.LoadString(t.Context(), `schema "test"
type T {
    id String primary
    v Vector[2]
}`, "test.yammm")
	if err != nil {
		t.Fatalf("schema: %s", err)
	}

	valid, detail := validateT(t, s, map[string]any{"id": "1", "v": []any{1.0, nil}})
	if !valid.IsZero() {
		t.Fatal("a null Vector element validated")
	}
	if !strings.Contains(detail, "element [1]") {
		t.Errorf("the Vector diagnostic does not name the index: %s", detail)
	}
}
