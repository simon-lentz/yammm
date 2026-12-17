package cypher_test

import (
	"testing"

	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

func TestConfig_PanicsOnAZeroSchema(t *testing.T) {
	t.Parallel()
	c := cypher.Config{LabelPrefix: "9"}
	for want, call := range map[string]func(){
		"cypher.Config.Constraints: zero Schema":      func() { _, _ = c.Constraints(schema.Schema{}) },
		"cypher.Config.Indexes: zero Schema":          func() { _, _ = c.Indexes(schema.Schema{}) },
		"cypher.Config.CheckIdentifiers: zero Schema": func() { _ = c.CheckIdentifiers(schema.Schema{}) },
		"cypher.Config.Ownership: zero Schema":        func() { _ = c.Ownership(schema.Schema{}) },
	} {
		if got := yammmtest.AssertPanics(t, call); got != want {
			t.Errorf("panicked with %v, want %q", got, want)
		}
	}
}
