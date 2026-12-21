//go:build darwin || linux

package hostpath_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/hostpath"
)

// heldFile creates name in a new directory and returns it open, with its path. The file is closed when t
// ends.
func heldFile(t *testing.T, name string) (*os.File, string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	f, err := os.Create(p)
	require.NoError(t, err)
	t.Cleanup(func() { _ = f.Close() })
	return f, p
}

func TestDescriptorName_NamesTheFileTheDescriptorHolds(t *testing.T) {
	t.Parallel()
	f, _ := heldFile(t, "held.ys")
	name, ok := hostpath.DescriptorName(int(f.Fd()))
	require.True(t, ok)
	named, err := os.Stat(name)
	require.NoError(t, err)
	held, err := f.Stat()
	require.NoError(t, err)
	assert.True(t, os.SameFile(named, held), "DescriptorName = %q, which reaches another file", name)
}

func TestDescriptorName_ReportsFalseWhereNoNameReachesTheHeldFile(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		name string
		fd   func(t *testing.T) uintptr
	}{
		{"an unlinked file", func(t *testing.T) uintptr {
			t.Helper()
			f, p := heldFile(t, "gone.ys")
			require.NoError(t, os.Remove(p))
			return f.Fd()
		}},
		{"an unlinked file whose path holds another", func(t *testing.T) uintptr {
			t.Helper()
			f, p := heldFile(t, "replaced.ys")
			require.NoError(t, os.Remove(p))
			require.NoError(t, os.WriteFile(p, nil, 0o600))
			return f.Fd()
		}},
		{"a pipe", func(t *testing.T) uintptr {
			t.Helper()
			r, w, err := os.Pipe()
			require.NoError(t, err)
			t.Cleanup(func() { _, _ = r.Close(), w.Close() })
			return r.Fd()
		}},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			name, ok := hostpath.DescriptorName(int(row.fd(t)))
			assert.False(t, ok, "DescriptorName = %q", name)
		})
	}
}
