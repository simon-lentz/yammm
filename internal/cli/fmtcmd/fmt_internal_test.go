package fmtcmd

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/format"
)

func TestFormatFailure_ARefusalIsTheFormattersFault(t *testing.T) {
	t.Parallel()
	err := formatFailure("a.yammm", fmt.Errorf("%w: token 3", format.ErrNotPreserved))
	require.EqualError(t, err, "a.yammm: format: output does not preserve the source: token 3; the file is left unchanged")
	assert.Equal(t, cli.ExitRuntime, cli.ExitForError(err))
}
