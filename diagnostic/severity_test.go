package diagnostic_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/diagnostic"
)

// A lower value is more severe, and the zero value names no severity.
func TestSeverity_Values(t *testing.T) {
	t.Parallel()
	assert.Equal(t, []diagnostic.Severity{1, 2, 3, 4, 5}, severities())
}

func TestSeverity_String(t *testing.T) {
	t.Parallel()
	for sev, want := range map[diagnostic.Severity]string{
		diagnostic.Fatal:   "fatal",
		diagnostic.Error:   "error",
		diagnostic.Warning: "warning",
		diagnostic.Info:    "info",
		diagnostic.Hint:    "hint",
		0:                  "unknown",
		255:                "unknown",
	} {
		assert.Equal(t, want, sev.String(), "%d", uint8(sev))
	}
}
