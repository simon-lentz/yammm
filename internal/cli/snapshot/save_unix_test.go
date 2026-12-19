//go:build unix && !aix && !solaris

package snapshot_test

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/cli/clitest"
)

// createHeld creates the file name in dir and holds it open until t ends.
func createHeld(t *testing.T, dir, name string) *os.File {
	t.Helper()
	f, err := os.Create(filepath.Join(dir, name))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, f.Close()) })
	return f
}

// saveTo saves to out, which must succeed, and returns standard error.
func saveTo(t *testing.T, out string) string {
	t.Helper()
	r := clitest.Run(t, "snapshot", "save", "-o", out, validSchema, peopleData)
	assert.Equal(t, cli.ExitOK, r.Code, "-o %s: %s", out, r.Stderr)
	return r.Stderr
}

// A scan for .ys files finds a descriptor's file by the name the file has, and by no other.
func TestSave_ADescriptorIsFoundByItsFilesName(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name             string
		unlink, recreate bool
	}{
		{"a named file", false, false},
		{"an unlinked file", true, false},
		{"an unlinked file whose name is taken again", true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			held := createHeld(t, t.TempDir(), "held.ys")
			if c.unlink {
				require.NoError(t, os.Remove(held.Name()))
			}
			if c.recreate {
				require.NoError(t, os.WriteFile(held.Name(), nil, 0o600))
			}
			stderr := saveTo(t, fmt.Sprintf("/dev/fd/%d", held.Fd()))
			if c.unlink {
				assert.Contains(t, stderr, "warning[W_SNAPSHOT_PATH_EXTENSION]")
			} else {
				assert.Empty(t, stderr)
			}
		})
	}
}

// A scan in another process cannot reach this process's stream through the link.
func TestSave_AYsLinkToADescriptorWarns(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	stream := createHeld(t, dir, "r.bin")
	targets := map[string]string{"fd.ys": fmt.Sprintf("/dev/fd/%d", stream.Fd())}
	if runtime.GOOS == "linux" {
		// A thread's table holds the process's own descriptors.
		targets["thread.ys"] = fmt.Sprintf("/proc/thread-self/fd/%d", stream.Fd())
	}
	// The target's text joined to its link's directory passes the host's path limit, and the write still
	// reaches the descriptor.
	if limit := map[string]int{"darwin": 1024, "linux": 4096}[runtime.GOOS]; limit > 0 {
		require.NoError(t, os.Symlink("/dev/fd", filepath.Join(dir, "fdl")))
		tail := fmt.Sprintf("fdl/%d", stream.Fd())
		targets["long.ys"] = strings.Repeat("./", (limit-len(tail)-16)/2) + tail
	}
	for name, target := range targets {
		link := filepath.Join(dir, name)
		require.NoError(t, os.Symlink(target, link))
		assert.Contains(t, saveTo(t, link), "/"+name+": warning[W_SNAPSHOT_PATH_EXTENSION]: ", target)
	}
}

// A scan reads the file another process's descriptor holds.
func TestSave_AnotherProcessesDescriptorDrawsNoWarning(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("only procfs names another process's descriptor")
	}
	dir := t.TempDir()
	holder := exec.CommandContext(t.Context(), "sleep", "60")
	holder.ExtraFiles = []*os.File{createHeld(t, dir, "held.ys")}
	require.NoError(t, holder.Start())
	t.Cleanup(func() {
		holder.Process.Kill() //nolint:gosec // ending the test's own process
		holder.Wait()         //nolint:gosec // its exit is the kill's
	})
	entry := fmt.Sprintf("/proc/%d/fd/3", holder.Process.Pid)
	link := filepath.Join(dir, "x.ys")
	require.NoError(t, os.Symlink(entry, link))
	for _, out := range []string{link, entry} {
		assert.Empty(t, saveTo(t, out), out)
	}
}

func TestSave_AYsFileInADirectoryNoScanCanListWarns(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("needs a directory mode the process obeys")
	}
	dir := filepath.Join(t.TempDir(), "d")
	require.NoError(t, os.Mkdir(dir, 0o300))
	t.Cleanup(func() { os.Chmod(dir, 0o700) }) //nolint:gosec // restoring the test's own directory
	link := filepath.Join(t.TempDir(), "x.bin")
	require.NoError(t, os.Symlink(filepath.Join(dir, "y.ys"), link))
	for _, out := range []string{filepath.Join(dir, "x.ys"), link} {
		assert.Contains(t, saveTo(t, out), "warning[W_SNAPSHOT_PATH_EXTENSION]", out)
	}
}

// A scan admits no FIFO, whatever its name.
func TestSave_WarnsOnAFIFOWhoseNameEndsInTheExtension(t *testing.T) {
	t.Parallel()
	fifo := filepath.Join(t.TempDir(), "pipe.ys")
	require.NoError(t, syscall.Mkfifo(fifo, 0o600))
	drained := make(chan error, 1)
	go func() {
		r, err := os.Open(fifo)
		if err != nil {
			drained <- err
			return
		}
		_, err = io.Copy(io.Discard, r)
		drained <- errors.Join(err, r.Close())
	}()
	r := clitest.Run(t, "snapshot", "save", validSchema, peopleData, "-o", fifo)
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	require.NoError(t, <-drained)
	assert.Contains(t, r.Stderr, "W_SNAPSHOT_PATH_EXTENSION")
}
