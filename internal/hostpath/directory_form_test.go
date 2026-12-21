package hostpath_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/hostpath"
)

func TestErrNotDirectory_MatchesENOTDIRAndNoMissingPath(t *testing.T) {
	t.Parallel()
	wrapped := &fs.PathError{Op: "stat", Path: "f/", Err: hostpath.ErrNotDirectory}
	for _, err := range []error{hostpath.ErrNotDirectory, wrapped} {
		require.ErrorIs(t, err, syscall.ENOTDIR)
		require.NotErrorIs(t, err, fs.ErrNotExist, "a file that exists is not missing")
		assert.True(t, strings.HasSuffix(err.Error(), "not a directory"), err.Error())
	}
	if runtime.GOOS != "windows" {
		return
	}
	// Windows' ENOTDIR is ERROR_PATH_NOT_FOUND, so only the climb to the first existing element tells a path
	// under a file from a missing one.
	const errorPathNotFound = syscall.Errno(3)
	assert.Equal(t, errorPathNotFound, syscall.ENOTDIR)
	require.ErrorIs(t, syscall.ENOTDIR, fs.ErrNotExist)
	file := filepath.Join(t.TempDir(), "f")
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	_, err := os.Stat(filepath.Join(file, "x"))
	require.ErrorIs(t, err, fs.ErrNotExist)
}

// A write is also refused as not a directory where it would create a file in an existing directory, and as
// missing under a missing one.
func TestRefusedWrite_JudgesTheElementADirectoryFormNames(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	file := filepath.Join(base, "f.ys")
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	dir := filepath.Join(base, "d")
	require.NoError(t, os.Mkdir(dir, 0o750))
	absent := filepath.Join(base, "n.ys")
	underFile := filepath.Join(file, "x")
	underMissing := filepath.Join(base, "nodir", "n.ys")
	sep := string(filepath.Separator)
	root := filepath.VolumeName(base) + sep

	const (
		allowed = iota
		notDirectory
		missing
		failed
	)
	type row struct {
		path        string
		read, write int
	}
	tests := []row{
		{file + sep, notDirectory, notDirectory},
		{file + "/", notDirectory, notDirectory},
		{file + sep + ".", notDirectory, notDirectory},
		{file + sep + sep, notDirectory, notDirectory},
		{file + sep + "." + sep, notDirectory, notDirectory},
		{file + sep + "." + sep + ".", notDirectory, notDirectory},
		{underFile + sep, notDirectory, notDirectory},
		{filepath.Join(underFile, "y") + sep + ".", notDirectory, notDirectory},
		{absent + sep, allowed, notDirectory},
		{absent + sep + ".", allowed, notDirectory},
		{absent + sep + "." + sep + ".", allowed, notDirectory},
		{underMissing + sep, allowed, missing},
		{filepath.Join(underMissing, "deeper") + sep, allowed, missing},
		{dir + sep, allowed, allowed},
		{dir + sep + ".", allowed, allowed},
		{"." + sep, allowed, allowed},
		{root + ".", allowed, allowed},
		{file, allowed, allowed},
		{underFile, notDirectory, allowed},
		{absent, allowed, allowed},
		{dir, allowed, allowed},
	}
	// Windows makes a link only with a privilege.
	if toFile := filepath.Join(base, "to-file"); os.Symlink(file, toFile) == nil {
		tests = append(tests, row{toFile + sep, notDirectory, notDirectory})
	}
	if runtime.GOOS != "windows" {
		toDir, dangling := filepath.Join(base, "to-dir"), filepath.Join(base, "dangling")
		symlink(t, dir, toDir)
		symlink(t, absent, dangling)
		tests = append(tests,
			row{os.DevNull + sep, notDirectory, notDirectory},
			row{toDir + sep, allowed, allowed},
			row{dangling + sep, allowed, notDirectory})

		// macOS 26 opens a device through "x/", so the refusal cannot be left to a Unix kernel.
		for name, target := range map[string]string{"to-null": "/dev/null", "to-stderr": "/dev/stderr"} {
			symlink(t, target, filepath.Join(base, name))
			tests = append(tests, row{filepath.Join(base, name) + sep, notDirectory, notDirectory})
		}

		// A link target's ".." is taken on disk: s/.. is other, not base.
		other := filepath.Join(base, "other")
		for _, d := range []string{filepath.Join(other, "deep"), filepath.Join(other, "isdir"), filepath.Join(base, "absent-there"), filepath.Join(base, "missing-there"), filepath.Join(base, "isfile")} {
			require.NoError(t, os.MkdirAll(d, 0o750))
		}
		for _, f := range []string{filepath.Join(base, "isdir"), filepath.Join(other, "isfile")} {
			require.NoError(t, os.WriteFile(f, nil, 0o600))
		}
		symlink(t, filepath.Join("other", "deep"), filepath.Join(base, "s"))
		viaS := func(name string) string { return filepath.Join(base, "s") + sep + ".." + sep + name + sep }
		dirForm := filepath.Join(base, "to-file-dir-form")
		symlink(t, file+sep, dirForm)
		tests = append(tests,
			row{viaS("isdir"), allowed, allowed},
			row{viaS("isfile"), notDirectory, notDirectory},
			row{viaS("absent-there"), allowed, notDirectory},
			row{viaS(filepath.Join("missing-there", "x")), allowed, missing},
			row{filepath.Join(dirForm, "x") + sep, notDirectory, notDirectory})

		// A dangling link is judged where the kernel lands through it.
		toMissing, chain, underFileLink, loop := filepath.Join(base, "to-missing"), filepath.Join(base, "chain"), filepath.Join(base, "to-under-file"), filepath.Join(base, "loop")
		symlink(t, filepath.Join("nodir", "x"), toMissing)
		symlink(t, "to-missing", chain)
		symlink(t, filepath.Join("f.ys", "x"), underFileLink)
		symlink(t, "loop", loop)
		tests = append(tests,
			row{toMissing + sep, allowed, missing},
			row{chain + sep, allowed, missing},
			row{underFileLink + sep, notDirectory, notDirectory},
			row{loop + sep, allowed, failed})

		// Each hop's own directory-form ending is judged away, and an empty target is no link.
		toMissingDirForm, toAbsentDot, empty := filepath.Join(base, "to-missing-dir-form"), filepath.Join(base, "to-absent-dot"), filepath.Join(base, "empty")
		symlink(t, "to-missing"+sep, toMissingDirForm)
		symlink(t, "n.ys"+sep+".", toAbsentDot)
		tests = append(tests,
			row{toMissingDirForm + sep, allowed, missing},
			row{toAbsentDot + sep, allowed, notDirectory})
		if err := os.Symlink("", empty); err == nil {
			tests = append(tests, row{empty + sep, allowed, notDirectory})
		}
	}
	stat := func(p string) error { _, err := hostpath.Stat(p); return err }
	open := func(p string) error {
		f, err := hostpath.OpenFile(p, os.O_RDONLY)
		if err == nil {
			_ = f.Close()
		}
		return err
	}
	for _, tc := range tests {
		for _, door := range []struct {
			name    string
			refused func(string) error
			want    int
			write   bool
		}{
			{"Stat", stat, tc.read, false},
			{"OpenFile", open, tc.read, false},
			{"RefusedWrite", hostpath.RefusedWrite, tc.write, true},
		} {
			t.Run(door.name+" "+strings.TrimPrefix(tc.path, base), func(t *testing.T) {
				t.Parallel()
				err := door.refused(tc.path)
				switch {
				case door.want == notDirectory:
					require.ErrorIs(t, err, hostpath.ErrNotDirectory)
				case !door.write:
					require.NotErrorIs(t, err, hostpath.ErrNotDirectory)
				case door.want == allowed:
					require.NoError(t, err)
				case door.want == missing:
					require.ErrorIs(t, err, fs.ErrNotExist, "the host's missing-path error")
					require.NotErrorIs(t, err, hostpath.ErrNotDirectory)
				case door.want == failed:
					require.Error(t, err, "the stat's own failure")
					require.NotErrorIs(t, err, hostpath.ErrNotDirectory)
					require.NotErrorIs(t, err, fs.ErrNotExist)
				}
			})
		}
	}
}

// Windows answers the cycle with ERROR_CANT_RESOLVE_FILENAME, and a path under it or a link into it as
// missing.
func TestRefusedWrite_ACycleIsRefusedWithABareELOOP(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.Symlink("d2", filepath.Join(dir, "d1")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	require.NoError(t, os.Symlink("d1", filepath.Join(dir, "d2")))
	require.NoError(t, os.Symlink(filepath.Join("d1", "y"), filepath.Join(dir, "mid")))
	sep := string(filepath.Separator)
	loops := []string{filepath.Join(dir, "d1") + sep, filepath.Join(dir, "d1", "sub") + sep, filepath.Join(dir, "mid", "sub") + sep}
	if runtime.GOOS != "windows" {
		require.NoError(t, os.Symlink("loop", filepath.Join(dir, "loop")))
		loops = append(loops, filepath.Join(dir, "loop")+sep)
	}
	for _, p := range loops {
		t.Run(strings.TrimPrefix(p, dir), func(t *testing.T) {
			t.Parallel()
			err := hostpath.RefusedWrite(p)
			require.ErrorIs(t, err, syscall.ELOOP)
			_, isPath := errors.AsType[*fs.PathError](err)
			assert.False(t, isPath, "the refusal names no path: %#v", err)
		})
	}
	notLoops := []string{filepath.Join(dir, "x.ys") + sep, filepath.Join(dir, "missing", "sub", "x.ys") + sep}
	if runtime.GOOS == "windows" {
		for l := 'Z'; l >= 'D'; l-- {
			if _, err := os.Stat(string(l) + `:\`); errors.Is(err, fs.ErrNotExist) {
				notLoops = append(notLoops, string(l)+`:\missing\x.ys\`)
				break
			}
		}
	}
	for _, p := range notLoops {
		assert.NotErrorIs(t, hostpath.RefusedWrite(p), syscall.ELOOP, p)
	}
}
