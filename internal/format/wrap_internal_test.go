package format

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// When phase 3 changes the text, phase 4 parses it again, so a formatted file must cost one parse. Phase 1
// writes a list that phase 3 leaves over its lines with phase 3's indentation.
func TestWrapLongLines_LeavesAFormattedFile(t *testing.T) {
	t.Parallel()
	for path, src := range corpus(t) {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			formatted, err := Source([]byte(src))
			require.NoError(t, err)
			ls, _, err := lexicalLines(string(formatted))
			require.NoError(t, err)
			ls = collapseBlankLines(ls)
			assert.Equal(t, joinLines(ls), joinLines(wrapLongLines(ls)))
		})
	}
}
