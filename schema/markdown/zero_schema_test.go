package markdown_test

import (
	"testing"

	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/markdown"
)

// TestMarshal_PanicsOnAZeroSchema pins the programmer error's report: the
// package and the cause, as graph.New names them.
func TestMarshal_PanicsOnAZeroSchema(t *testing.T) {
	t.Parallel()
	got := yammmtest.AssertPanics(t, func() { _, _ = markdown.Marshal(schema.Schema{}) })
	if want := "markdown.Marshal: zero Schema"; got != want {
		t.Errorf("Marshal(schema.Schema{}) panicked with %v, want %q", got, want)
	}
}
