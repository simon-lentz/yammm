package diag_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/diag"
)

// A lower value is more severe, and the zero value names no severity.
func TestSeverity_Values(t *testing.T) {
	t.Parallel()
	assert.Equal(t, []diag.Severity{1, 2, 3, 4, 5}, severities())
}

func TestSeverity_String(t *testing.T) {
	t.Parallel()
	for sev, want := range map[diag.Severity]string{
		diag.Fatal:   "fatal",
		diag.Error:   "error",
		diag.Warning: "warning",
		diag.Info:    "info",
		diag.Hint:    "hint",
		0:            "unknown",
		255:          "unknown",
	} {
		assert.Equal(t, want, sev.String(), "%d", uint8(sev))
	}
}
