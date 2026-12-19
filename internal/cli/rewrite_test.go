package cli_test

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/cli/clitest"
)

// A write through a stream continues it, so the new document lands after or over the one read. A write that
// replaces a file, or reaches a file the command did not read, is no rewrite.
func TestCheckRewrite_RefusesAStreamWriteToTheFileRead(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no descriptor path")
	}
	dir := t.TempDir()
	plant(t, dir, map[string]fs.FileMode{"x.ys": 0o600, "y.ys": 0o600}, nil)
	file, other := filepath.Join(dir, "x.ys"), filepath.Join(dir, "y.ys")
	f, err := os.OpenFile(file, os.O_RDWR, 0)
	require.NoError(t, err)
	defer f.Close()
	fd := fmt.Sprintf("/dev/fd/%d", f.Fd())
	// darwin refuses an open for reading of the path of a descriptor open for writing alone.
	w, err := os.OpenFile(file, os.O_WRONLY|os.O_APPEND, 0)
	require.NoError(t, err)
	defer w.Close()
	writeOnly := fmt.Sprintf("/dev/fd/%d", w.Fd())
	linkToWriteOnly := filepath.Join(dir, "fd_link")
	symlink(t, writeOnly, linkToWriteOnly)

	for _, c := range []struct {
		name, write, read string
		refused           bool
	}{
		{"a descriptor path written back", fd, fd, true},
		{"a descriptor path to the file read", fd, file, true},
		{"a write-only descriptor path to the file read", writeOnly, file, true},
		{"a link to a write-only descriptor path to the file read", linkToWriteOnly, file, true},
		{"a descriptor path to another file", fd, other, false},
		{"a write-only descriptor path to another file", writeOnly, other, false},
		// No process holds so high a descriptor, so the path names no file.
		{"a descriptor path no descriptor holds", "/dev/fd/1048576", file, false},
		{"a file read through a descriptor path and replaced", file, fd, false},
		{"a file replaced", file, file, false},
		{"a file that does not exist yet", filepath.Join(dir, "new.ys"), file, false},
	} {
		err := cli.CheckRewrite(c.write, c.read)
		if c.refused {
			require.ErrorContains(t, err, "names a stream", c.name)
		} else {
			require.NoError(t, err, c.name)
		}
		require.Equal(t, seed, readFile(t, file), "%s: the check changed the file", c.name)
	}
}

// A descriptor open for writing alone, as a shell's ">>" opens it, is refused too.
func TestCommands_RefuseToRewriteTheFileReadThroughItsDescriptor(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no descriptor path")
	}
	const schema, more = "testdata/valid.yammm", "testdata/data_carol.json"
	stored := readFile(t, "testdata/valid_snapshot.ys")
	for _, c := range []struct {
		name    string
		content string
		flag    int
		args    func(fd, file string) []string
	}{
		{"fmt -w", "schema  \"A\"\n", os.O_RDWR, func(fd, _ string) []string {
			return []string{"fmt", "-w", fd}
		}},
		{"snapshot update-metadata", stored, os.O_RDWR, func(fd, _ string) []string {
			return []string{"snapshot", "update-metadata", "--set", "k=v", fd}
		}},
		{"snapshot save --into the file -o its descriptor", stored, os.O_RDWR, func(fd, file string) []string {
			return []string{"snapshot", "save", schema, more, "--into", file, "-o", fd}
		}},
		{"snapshot save --into its descriptor", stored, os.O_RDWR, func(fd, _ string) []string {
			return []string{"snapshot", "save", schema, more, "--into", fd}
		}},
		{"snapshot save --into the file -o a write-only descriptor", stored, os.O_WRONLY | os.O_APPEND, func(fd, file string) []string {
			return []string{"snapshot", "save", schema, more, "--into", file, "-o", fd}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			file := clitest.WriteFile(t, "x", c.content)
			f, err := os.OpenFile(file, c.flag, 0)
			require.NoError(t, err)
			defer f.Close()
			r := clitest.Run(t, c.args(fmt.Sprintf("/dev/fd/%d", f.Fd()), file)...)
			assert.Equal(t, cli.ExitRuntime, r.Code, r.Stderr)
			assert.Contains(t, r.Stderr, "names a stream")
			assert.Equal(t, c.content, readFile(t, file))
		})
	}
}
