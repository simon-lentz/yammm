package neo4j

import (
	"errors"
	"slices"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/schema"
)

func TestImmutableKeysFor_OwnAndInherited(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "writeonce.yammm")
	st, ok := s.Type("Entity")
	if !ok {
		t.Fatal("type Entity not found")
	}
	got := immutableKeysFor(st)
	want := []string{"first_seen", "origin"}
	if !slices.Equal(got, want) {
		t.Errorf("immutableKeysFor(Entity) = %v; want %v", got, want)
	}
}

func TestImmutableKeysFor_NoAnnotations(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "writeonce.yammm")
	st, ok := s.Type("Plain")
	if !ok {
		t.Fatal("type Plain not found")
	}
	if got := immutableKeysFor(st); got != nil {
		t.Errorf("immutableKeysFor(Plain) = %v; want nil", got)
	}
}

// A part is replaced on every parent write, so the load refuses the annotation there.
func TestWriteOnce_RejectedOnPartType(t *testing.T) {
	t.Parallel()
	const src = `schema "wo_part"

type Root {
	id String primary
	*-> NOTES (_:many) Note
}

part type Note {
	body  String    required
	added Timestamp @writeOnce
}
`
	_, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		"entry.yammm": []byte(src),
	}, "entry.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("."))
	if err == nil {
		t.Fatal("@writeOnce on a part-type property must fail the load")
	}
	if !errors.Is(err, diag.E_INVALID_ANNOTATION_TARGET) {
		t.Errorf("want E_INVALID_ANNOTATION_TARGET, got: %v", err)
	}
}

func TestImmutableKeysFor_NilType(t *testing.T) {
	t.Parallel()
	if got := immutableKeysFor(schema.Type{}); got != nil {
		t.Errorf("immutableKeysFor(nil) = %v; want nil", got)
	}
}

// A subtype that declares the inherited property again without the annotation drops it.
func TestImmutableKeysFor_ShadowedDropsInherited(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "writeonce_shadow.yammm")
	st, ok := s.Type("Shadowed")
	if !ok {
		t.Fatal("type Shadowed not found")
	}
	if got := immutableKeysFor(st); got != nil {
		t.Errorf("immutableKeysFor(Shadowed) = %v; want nil (annotation dropped by re-declaration)", got)
	}
}
