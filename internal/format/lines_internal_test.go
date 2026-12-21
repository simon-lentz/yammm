package format

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/yammmtest"
)

// Phase 1 records each line from the tokens it writes, and recordLines from a parse of the finished text, so a
// difference is a defect in one of them. A formatted text is the one phase 4 reads from phase 1's records.
func TestRecordLines_AgreesWithPhaseOne(t *testing.T) {
	t.Parallel()
	for path, src := range corpus(t) {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			for name, variant := range variants(src) {
				ls, _, err := lexicalLines(variant)
				if err != nil && variant != src {
					continue
				}
				require.NoError(t, err)
				again, _, err := lexicalLines(rewrite(ls))
				require.NoError(t, err, name)
				for _, ls := range [][]line{ls, again, collapseBlankLines(ls), collapseBlankLines(again)} {
					yammmtest.Diff(t, recordLines(joinLines(ls)), ls, cmp.AllowUnexported(line{}, lexical{}, member{}, span{}))
				}
			}
		})
	}
}
