//go:build windows

package hostpath_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/hostpath"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

func TestResolve_ResolvesAJunction(t *testing.T) {
	t.Parallel()
	base := yammmtest.Must(yammmtest.DiskSpelling(t.TempDir()))
	target := filepath.Join(base, "real")
	require.NoError(t, os.Mkdir(target, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(target, "x"), nil, 0o600))
	junction := filepath.Join(base, "j")
	if out, err := exec.CommandContext(t.Context(), "cmd", "/c", "mklink", "/j", junction, target).CombinedOutput(); err != nil {
		t.Skipf("mklink /j: %v\n%s", err, out)
	}
	t.Cleanup(func() { _ = os.Remove(junction) })

	want := filepath.Join(target, "x")
	got, err := hostpath.Resolve(filepath.Join(junction, "x"))
	require.NoError(t, err)
	assert.Equal(t, want, got)
	direct, err := hostpath.Resolve(want)
	require.NoError(t, err)
	assert.Equal(t, direct, got, "two spellings of one file resolve apart")
}

func TestResolve_AnExtendedPathResolvesAsItsDrivePath(t *testing.T) {
	t.Parallel()
	file := filepath.Join(yammmtest.Must(yammmtest.DiskSpelling(t.TempDir())), "f")
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	want, err := hostpath.Resolve(file)
	require.NoError(t, err)
	got, err := hostpath.Resolve(`\\?\` + file)
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

// substDrive maps a free drive letter to dir with subst, which needs no administrator, and returns it, or
// skips t.
func substDrive(t *testing.T, args func(drive string) []string, undo func(drive string) []string) string {
	t.Helper()
	for c := 'Z'; c >= 'M'; c-- {
		drive := string(c) + ":"
		if _, err := os.Stat(drive + `\`); err == nil {
			continue
		}
		a := args(drive)
		if out, err := exec.CommandContext(t.Context(), a[0], a[1:]...).CombinedOutput(); err != nil { //nolint:gosec // the test's own subst and net use command lines
			t.Skipf("%v: %v\n%s", a, err, out)
		}
		t.Cleanup(func() {
			u := undo(drive)
			exec.Command(u[0], u[1:]...).Run() //nolint:gosec,noctx // best-effort removal of the test's own drive
		})
		return drive
	}
	t.Skip("no free drive letter from M: to Z:")
	return ""
}

func TestResolve_ASubstDriveResolvesToItsTarget(t *testing.T) {
	base := yammmtest.Must(yammmtest.DiskSpelling(t.TempDir()))
	file := filepath.Join(base, "x")
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	drive := substDrive(t,
		func(d string) []string { return []string{"subst", d, base} },
		func(d string) []string { return []string{"subst", d, "/d"} })
	checkOneFileOneResolution(t, drive+`\x`, file)
}

// The handle is opened through the share, so its final path is the share's: a share of a local directory
// keeps an identity beside the local path's.
func TestResolve_AMappedDriveResolvesToItsShare(t *testing.T) {
	base := yammmtest.Must(yammmtest.DiskSpelling(t.TempDir()))
	file := filepath.Join(base, "x")
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	vol := filepath.VolumeName(base)
	if len(vol) != 2 || vol[1] != ':' {
		t.Skipf("the temporary directory %q is on no drive letter", base)
	}
	share := `\\localhost\` + vol[:1] + "$"
	drive := substDrive(t,
		func(d string) []string { return []string{"net", "use", d, share} },
		func(d string) []string { return []string{"net", "use", d, "/delete", "/y"} })
	typed := drive + base[len(vol):] + `\x`
	checkOneFileOneResolution(t, typed, share+base[len(vol):]+`\x`)
	got, err := hostpath.Resolve(typed)
	require.NoError(t, err)
	local, err := hostpath.Resolve(file)
	require.NoError(t, err)
	assert.False(t, strings.EqualFold(got, local), "Resolve(%q) = %q, the local path's identity", typed, got)
}

// checkOneFileOneResolution fails t unless typed and direct name one file and resolve to one host path.
func checkOneFileOneResolution(t *testing.T, typed, direct string) {
	t.Helper()
	a, err := os.Stat(typed)
	require.NoError(t, err)
	b, err := os.Stat(direct)
	require.NoError(t, err)
	require.True(t, os.SameFile(a, b), "%q and %q are two files", typed, direct)
	got, err := hostpath.Resolve(typed)
	require.NoError(t, err)
	want, err := hostpath.Resolve(direct)
	require.NoError(t, err)
	assert.Equal(t, want, got, "one file resolves apart")
}
