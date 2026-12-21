package hostpath_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/simon-lentz/yammm/internal/hostpath"
)

// procfs gives a memfd the target "/memfd:<name> (deleted)", which reaches no file.
func TestDescriptorName_AMemfdHasNoName(t *testing.T) {
	t.Parallel()
	fd, err := unix.MemfdCreate("x.ys", 0)
	require.NoError(t, err)
	defer unix.Close(fd)
	name, ok := hostpath.DescriptorName(fd)
	assert.False(t, ok, "DescriptorName = %q", name)
}
