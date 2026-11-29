package cypher_test

import (
	"testing"

	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

// Each Config method that takes a schema panics on a zero one before it reads
// the Config, naming the method and the cause, as graph.New does.
func TestConfig_PanicsOnAZeroSchema(t *testing.T) {
	t.Parallel()
	c := cypher.Config{LabelPrefix: "9"}
	for want, call := range map[string]func(){
		"cypher.Config.Constraints: zero Schema": func() { _, _ = c.Constraints(schema.Schema{}) },
		"cypher.Config.Indexes: zero Schema":     func() { _, _ = c.Indexes(schema.Schema{}) },
		"cypher.Config.CheckLabels: zero Schema": func() { _ = c.CheckLabels(schema.Schema{}) },
		"cypher.Config.OwnedLabels: zero Schema": func() { _ = c.OwnedLabels(schema.Schema{}) },
	} {
		if got := yammmtest.AssertPanics(t, call); got != want {
			t.Errorf("panicked with %v, want %q", got, want)
		}
	}
}
