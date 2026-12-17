package raceskip

import (
	"fmt"
	"runtime/debug"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The go command records the -race setting in the test binary, which the constant cannot influence.
func TestEnabled_MatchesTheBuild(t *testing.T) {
	info, ok := debug.ReadBuildInfo()
	require.True(t, ok, "the test binary carries no build information")
	race := false
	for _, s := range info.Settings {
		if s.Key == "-race" {
			race = s.Value == "true"
		}
	}
	assert.Equal(t, enabled, race, "want the build's own -race setting")
}

type recordingTB struct {
	testing.TB
	skipped string
}

func (r *recordingTB) Helper() {}

func (r *recordingTB) Skip(args ...any) { r.skipped = fmt.Sprint(args...) }

func TestSkip_SkipsExactlyWhenBuiltWithRace(t *testing.T) {
	tb := &recordingTB{TB: t}
	Skip(tb)
	assert.Equal(t, enabled, tb.skipped != "")
}
