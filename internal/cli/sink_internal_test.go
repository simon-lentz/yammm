package cli

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
)

// A test that panics cannot choose the text of its stack.
func TestClosePanic_PrintsTheStackEscapedOnce(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	err := NewDiagnosticSink(&out, FormatText, true, false).closePanic("boom", []byte("goroutine 1 [running]:\n\x1b[31mred\n"))
	assert.Equal(t, ExitRuntime, ExitForError(err))
	assert.Equal(t, "error[E_INTERNAL]: internal error: boom\ngoroutine 1 [running]:\n␛[31mred\n", out.String())
}
