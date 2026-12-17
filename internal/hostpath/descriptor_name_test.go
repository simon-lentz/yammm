//go:build darwin || linux

package hostpath

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// heldFile creates name in a new directory and returns it open, with its path.
func heldFile(t *testing.T, name string) (*os.File, string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	f, err := os.Create(p)
	require.NoError(t, err)
	return f, p
}

func TestDescriptorName_NamesTheFileTheDescriptorHolds(t *testing.T) {
	t.Parallel()
	f, _ := heldFile(t, "held.ys")
	defer f.Close()
	name, ok := DescriptorName(int(f.Fd()))
	require.True(t, ok, "DescriptorName of an open file")
	named, err := os.Stat(name)
	require.NoError(t, err)
	held, err := f.Stat()
	require.NoError(t, err)
	assert.True(t, os.SameFile(named, held), "DescriptorName = %q, which reaches another file", name)
}

func TestDescriptorName_AnUnlinkedFileHasNoName(t *testing.T) {
	t.Parallel()
	f, p := heldFile(t, "gone.ys")
	defer f.Close()
	require.NoError(t, os.Remove(p))
	name, ok := DescriptorName(int(f.Fd()))
	assert.False(t, ok, "DescriptorName of an unlinked file = %q", name)
}

func TestDescriptorName_ANewFileAtTheOldPathIsNotTheHeldFile(t *testing.T) {
	t.Parallel()
	f, p := heldFile(t, "replaced.ys")
	defer f.Close()
	require.NoError(t, os.Remove(p))
	require.NoError(t, os.WriteFile(p, nil, 0o600))
	name, ok := DescriptorName(int(f.Fd()))
	assert.False(t, ok, "DescriptorName of an unlinked file whose path now holds another = %q", name)
}

func TestDescriptorName_APipeHasNoName(t *testing.T) {
	t.Parallel()
	r, w, err := os.Pipe()
	require.NoError(t, err)
	defer r.Close()
	defer w.Close()
	name, ok := DescriptorName(int(r.Fd()))
	assert.False(t, ok, "DescriptorName of a pipe = %q", name)
}
