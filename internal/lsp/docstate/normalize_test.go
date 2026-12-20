package docstate_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/lsp/docstate"
)

func TestNormalizeLineEndings(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ name, input, want string }{
		{"LF", "a\nb\n", "a\nb\n"},
		{"CRLF", "a\r\nb\r\n", "a\nb\n"},
		{"CR", "a\rb\r", "a\nb\n"},
		{"each in one text", "a\r\nb\rc\nd", "a\nb\nc\nd"},
		{"two CRs before an LF", "a\r\r\nb", "a\n\nb"},
		{"no line ending", "a", "a"},
		{"empty", "", ""},
	} {
		assert.Equal(t, tt.want, docstate.NormalizeLineEndings(tt.input), tt.name)
	}
}
