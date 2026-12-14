package gogen_test

import (
	"testing"

	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/gogen"
)

func TestMarshal_PanicsOnAZeroSchema(t *testing.T) {
	t.Parallel()
	got := yammmtest.AssertPanics(t, func() { _, _ = gogen.Marshal(schema.Schema{}) })
	if want := "gogen.Marshal: zero Schema"; got != want {
		t.Errorf("Marshal(schema.Schema{}) panicked with %v, want %q", got, want)
	}
}
