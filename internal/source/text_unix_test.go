// The Windows clock behind process times ticks too coarsely for these runs.

//go:build unix

package source_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/internal/source"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

// A column counted from its line's start would cost eight times as much on a line eight times as long, and
// placing each token of such a line would cost its square.
func TestText_PlacesAnOffsetAtOneCostOnALineOfAnyLength(t *testing.T) {
	raceskip.Skip(t)
	ratio := yammmtest.CostRatio(t, 4.0, 1<<12, func(n int) time.Duration {
		text := source.NewText([]byte(strings.Repeat("é", n)))
		start := yammmtest.CPUTime(t)
		for range 10_000 {
			_ = text.Position(2 * n)
		}
		return yammmtest.CPUTime(t) - start
	})
	assert.Less(t, ratio, 4.0)
}
