// The Windows clock behind process times ticks too coarsely for these runs.

//go:build unix

package parse

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

// maxLinearLexRatio separates eight times the source at linear cost, measured at 10 to 18 on a loaded host, from
// a rescan from every opener, measured at 73 to 107.
const maxLinearLexRatio = 32

func TestLex_UnterminatedOpenersLexInLinearTime(t *testing.T) {
	raceskip.Skip(t)
	l := newLexers(t)
	for name := range unterminatedOpeners(1) {
		ratio := yammmtest.CostRatio(t, maxLinearLexRatio, 1<<12, func(n int) time.Duration {
			src := unterminatedOpeners(n)[name]
			start := yammmtest.CPUTime(t)
			lx, err := l.def.LexString("", src)
			drain(t, lx, err)
			return yammmtest.CPUTime(t) - start
		})
		assert.Less(t, ratio, float64(maxLinearLexRatio), "%s: the cost of eight times the source", name)
	}
}
