package jsondata

import (
	"testing"

	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
)

// The validator answers E_MISSING_REQUIRED for a null and for an absent key, so only the parser keeps the two
// apart. A value that reads nil is also what a missing key gives, so this asks for the key.
func TestParse_AnExplicitNullKeepsItsKey(t *testing.T) {
	t.Parallel()
	byType, result := Parse(t.Context(), yammmtest.Must(location.NewSourceID("test://null.json")),
		[]byte(`{"Person":[{"id":"p1","name":null,"tags":[null]}]}`))
	if diagtest.Err(result) != nil {
		t.Fatalf("parse: %s", result)
	}
	props := byType["Person"].Elements[0].Properties
	if v, stated := props["name"]; !stated || v != nil {
		t.Errorf(`"name": stated=%v value=%#v, want the key present and nil`, stated, v)
	}
	if tags, _ := props["tags"].([]any); len(tags) != 1 || tags[0] != nil {
		t.Errorf(`"tags" = %#v, want one nil element`, props["tags"])
	}
}
