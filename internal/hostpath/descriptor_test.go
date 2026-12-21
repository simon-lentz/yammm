package hostpath_test

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/hostpath"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

// procDescriptorPaths returns every spelling of descriptor fd's path through a procfs descriptor table here,
// and none where there is no procfs.
func procDescriptorPaths(t *testing.T, fd uintptr) []string {
	t.Helper()
	if _, err := os.Stat("/proc/self/fd"); err != nil {
		return nil
	}
	n := fmt.Sprint(fd)
	paths := []string{
		filepath.Join("/proc/self/fd", n),
		filepath.Join("/proc", strconv.Itoa(os.Getpid()), "fd", n),
	}
	thread, err := filepath.EvalSymlinks("/proc/thread-self")
	if err != nil {
		return paths
	}
	return append(paths, filepath.Join("/proc/thread-self/fd", n), filepath.Join(thread, "fd", n))
}

// opensAs reports whether an open of p reaches the file want describes.
func opensAs(t *testing.T, p string, want fs.FileInfo) bool {
	t.Helper()
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	return err == nil && os.SameFile(info, want)
}

// Two ".." after a link are each taken on disk, and a directory named fd outside /dev is decided by its file.
func TestDescriptor_SeesAPathTheKernelTakesIntoDev(t *testing.T) {
	if resolved, err := filepath.EvalSymlinks("/usr"); err != nil || resolved != "/usr" {
		t.Skip("/usr is not a directory directly under /")
	}
	if info, err := os.Stat("/dev"); err != nil || !info.IsDir() {
		t.Skip("this host has no /dev")
	}
	root := t.TempDir()
	sep := string(filepath.Separator)
	require.NoError(t, os.Mkdir(filepath.Join(root, "a"), 0o750))
	require.NoError(t, os.Mkdir(filepath.Join(root, "fd"), 0o750))
	for name, target := range map[string]string{"u": "/usr", "devl": "/dev", "lnk": "/usr"} {
		symlink(t, target, filepath.Join(root, name))
	}
	descriptors := []string{
		root + sep + "a" + sep + ".." + sep + "u" + sep + ".." + sep + "dev" + sep + "stdout",
		root + sep + "a" + sep + ".." + sep + "u" + sep + ".." + sep + "dev" + sep + "fd" + sep + "0",
		root + sep + "devl" + sep + "stderr",
		// On Linux /dev/fd links out of /dev, so the link to /dev reaches /proc/self/fd.
		root + sep + "devl" + sep + "fd" + sep + "0",
		"/dev/stdin",
		"/dev/fd/12",
	}
	if paths := procDescriptorPaths(t, 0); paths != nil {
		descriptors = append(descriptors, paths...)
		// A link named other than fd, to a descriptor table /dev/fd is not.
		require.NoError(t, os.Symlink("/proc/thread-self/fd", filepath.Join(root, "tfd")))
		descriptors = append(descriptors, root+sep+"tfd"+sep+"0")
	}
	for _, p := range descriptors {
		assert.True(t, hostpath.Descriptor(p), "the kernel reaches a descriptor path through %s", p)
	}
	for _, p := range []string{
		root + sep + "a" + sep + "stdout",
		"/dev/null",
		"/dev/shm/x",
		"/dev/stdout.json",
		"/dev/fd",
		"/dev/fd/1a",
		"/dev/fd/-1",
		root + sep + "devl" + sep + "null",
		root + sep + "devl" + sep + "shm" + sep + "stdout",
		root + sep + "fd" + sep + "3",
		"/proc/self/fdinfo/0",
	} {
		assert.False(t, hostpath.Descriptor(p), "its file decides %s", p)
	}
	t.Chdir(filepath.Join(root, "lnk"))
	assert.True(t, hostpath.Descriptor("."+sep+".."+sep+"dev"+sep+"stdout"), "the kernel climbs from /usr into /dev")
}

func TestDescriptorNumber_AThreadTableHoldsTheProcesssDescriptors(t *testing.T) {
	t.Parallel()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	paths := procDescriptorPaths(t, 0)
	if paths == nil {
		t.Skip("needs a procfs descriptor table")
	}
	for _, p := range paths {
		n, own := hostpath.DescriptorNumber(p)
		assert.True(t, own, p)
		assert.Equal(t, 0, n, p)
	}
}

// A case-folding /dev takes the path in any case, darwin's fdesc reads a number with a leading zero as the
// number, and procfs names no such entry. A missing entry is named as an existing one, never by a process ID.
func TestResolve_NamesEachDescriptorOnce(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no descriptor paths")
	}
	f := openFile(t, os.Args[0])
	n := fmt.Sprint(f.Fd())
	own := "/dev/fd/" + n
	want := map[string]string{own: own}
	for typed, w := range map[string]string{"/DEV/stdin": "/dev/stdin", "/DEV/FD/0": "/dev/fd/0", "/dev/FD/2": "/dev/fd/2"} {
		if _, err := os.Stat(filepath.Dir(typed)); err == nil {
			want[typed] = w
		}
	}
	if _, err := os.Stat("/dev/fd/0" + n); err == nil {
		want["/dev/fd/0"+n] = own
	} else {
		assert.False(t, hostpath.Descriptor("/dev/fd/0"+n), "the kernel answers %v", err)
	}
	if paths := procDescriptorPaths(t, f.Fd()); paths != nil {
		for _, p := range paths[:2] {
			want[p] = own
		}
		for _, p := range []string{"/dev/fd/06", "/proc/self/fd/06", "/proc/" + strconv.Itoa(os.Getpid()) + "/fd/06"} {
			want[p] = "/dev/fd/06"
		}
	}
	for typed, w := range want {
		t.Run(typed, func(t *testing.T) {
			t.Parallel()
			got, err := hostpath.Resolve(typed)
			require.NoError(t, err)
			assert.Equal(t, w, got)
		})
	}
}

// The resolver's answer must open the file the descriptor holds. On Linux another process's entry keeps its
// spelling, since this process's /dev/fd does not hold it.
func TestResolve_ADescriptorPathNamesTheFileItHolds(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no descriptor paths")
	}
	t.Run("through a link to /dev", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		held := filepath.Join(dir, "held")
		require.NoError(t, os.WriteFile(held, nil, 0o600))
		f := openFile(t, held)
		symlink(t, "/dev", filepath.Join(dir, "devl"))
		got, err := hostpath.Resolve(filepath.Join(dir, "devl", "fd", fmt.Sprint(f.Fd())))
		require.NoError(t, err)
		assert.Equal(t, fmt.Sprintf("/dev/fd/%d", f.Fd()), got)
	})
	t.Run("a directory", func(t *testing.T) {
		t.Parallel()
		named := filepath.Join(t.TempDir(), "d")
		require.NoError(t, os.Mkdir(named, 0o750))
		d := openFile(t, named)
		heldDir, err := d.Stat()
		require.NoError(t, err)
		got, err := hostpath.Resolve(fmt.Sprintf("/dev/fd/%d", d.Fd()))
		require.NoError(t, err)
		assert.True(t, opensAs(t, got, heldDir), "Resolve = %q, which opens no directory named d", got)
	})
	t.Run("another process's", func(t *testing.T) {
		t.Parallel()
		if runtime.GOOS != "linux" {
			t.Skip("needs a procfs descriptor table")
		}
		other, err := os.Create(filepath.Join(t.TempDir(), "other"))
		require.NoError(t, err)
		t.Cleanup(func() { _ = other.Close() })
		heldOther, err := other.Stat()
		require.NoError(t, err)
		holder := exec.CommandContext(t.Context(), "sleep", "60")
		holder.ExtraFiles = []*os.File{other}
		require.NoError(t, holder.Start())
		t.Cleanup(func() {
			_ = holder.Process.Kill()
			_ = holder.Wait()
		})
		entry := fmt.Sprintf("/proc/%d/fd/3", holder.Process.Pid)
		got, err := hostpath.Resolve(entry)
		require.NoError(t, err)
		assert.Equal(t, entry, got)
		assert.True(t, opensAs(t, got, heldOther), "%q opens another file", got)
	})
}

// heldByADescriptor is what each file [checkReadsThrough] reads holds.
const heldByADescriptor = "held by a descriptor"

// checkReadsThrough requires the descriptor path typed to answer itself, and a read of it to give
// [heldByADescriptor].
func checkReadsThrough(t *testing.T, typed string) {
	t.Helper()
	host, err := hostpath.Resolve(typed)
	require.NoError(t, err)
	assert.Equal(t, typed, host)
	got, err := os.ReadFile(host)
	require.NoError(t, err)
	assert.Equal(t, heldByADescriptor, string(got))
}

// The host may give an open file no name, and a read of the resolver's answer must read that file.
func TestResolve_AnswersAPathThatReachesADescriptorsFile(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no descriptor paths")
	}
	descriptorPath := func(f *os.File) string { return fmt.Sprintf("/dev/fd/%d", f.Fd()) }
	held := func(t *testing.T, name string) (*os.File, string) {
		t.Helper()
		path := filepath.Join(t.TempDir(), name)
		require.NoError(t, os.WriteFile(path, []byte(heldByADescriptor), 0o600))
		return openFile(t, path), path
	}

	t.Run("a pipe", func(t *testing.T) {
		t.Parallel()
		r, w, err := os.Pipe()
		require.NoError(t, err)
		defer r.Close()
		_, err = w.WriteString(heldByADescriptor)
		require.NoError(t, err)
		require.NoError(t, w.Close())
		checkReadsThrough(t, descriptorPath(r))
	})
	t.Run("a regular file", func(t *testing.T) {
		t.Parallel()
		f, _ := held(t, "held.txt")
		checkReadsThrough(t, descriptorPath(f))
	})
	// darwin's realpath(3) answers /dev/fd/<the file's name>, here another descriptor's path.
	t.Run("a regular file named for another descriptor", func(t *testing.T) {
		t.Parallel()
		f, _ := held(t, "0")
		checkReadsThrough(t, descriptorPath(f))
	})
	t.Run("a path under a descriptor's regular file", func(t *testing.T) {
		t.Parallel()
		f, _ := held(t, "held.txt")
		host, err := hostpath.Resolve(descriptorPath(f) + "/x")
		assert.Error(t, err, "Resolve answered %q for a path under a regular file", host)
	})
	t.Run("an unlinked file", func(t *testing.T) {
		t.Parallel()
		f, path := held(t, "gone.txt")
		require.NoError(t, os.Remove(path))
		checkReadsThrough(t, descriptorPath(f))
	})
}

// The host may name the descriptor's file by a path that reaches no file or another one, so the typed path is
// the one name sure to reach it.
func TestResolve_KeepsTheTypedPathOfALinkToADescriptor(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no descriptor paths")
	}
	dir := yammmtest.Must(yammmtest.DiskSpelling(t.TempDir()))
	// Named "0", darwin's realpath answers /dev/fd/0 for its descriptor.
	held := filepath.Join(dir, "0")
	require.NoError(t, os.WriteFile(held, []byte(heldByADescriptor), 0o600))
	f := openFile(t, held)
	links := map[string]string{
		"to-fd":     fmt.Sprintf("/dev/fd/%d", f.Fd()),
		"to-stdin":  "/dev/stdin",
		"to-closed": "/dev/fd/9999",
		"chain":     "to-fd",
		"to-dev":    "/dev",
	}
	for name, target := range links {
		symlink(t, target, filepath.Join(dir, name))
	}
	got, err := os.ReadFile(filepath.Join(dir, "chain"))
	require.NoError(t, err)
	assert.Equal(t, heldByADescriptor, string(got), "the chain reaches the descriptor's file")
	// Only the link's own element has no sure name, so it stands in its directory's spelling.
	alias := filepath.Join(yammmtest.Must(yammmtest.DiskSpelling(t.TempDir())), "alias")
	symlink(t, dir, alias)
	want := map[string]string{
		filepath.Join(alias, "to-fd"):          filepath.Join(dir, "to-fd"),
		filepath.Join(dir, "to-dev", "stdout"): "/dev/stdout",
	}
	for _, name := range []string{"to-fd", "to-stdin", "to-closed", "chain"} {
		want[filepath.Join(dir, name)] = filepath.Join(dir, name)
	}
	for typed, w := range want {
		t.Run(strings.TrimPrefix(typed, filepath.Dir(dir)), func(t *testing.T) {
			t.Parallel()
			got, err := hostpath.Resolve(typed)
			require.NoError(t, err)
			assert.Equal(t, w, got)
		})
	}
}

func TestResolve_RefusesALinkChainToADescriptorTheKernelRefuses(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no descriptor paths")
	}
	dir := yammmtest.Must(yammmtest.DiskSpelling(t.TempDir()))
	file := filepath.Join(dir, "f")
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	// darwin follows 32 links and Linux 40.
	const n = 64
	for prefix, end := range map[string]string{"d": "/dev/stdin", "f": file} {
		t.Run(end, func(t *testing.T) {
			t.Parallel()
			symlink(t, end, filepath.Join(dir, prefix+"0"))
			for i := 1; i < n; i++ {
				symlink(t, fmt.Sprintf("%s%d", prefix, i-1), filepath.Join(dir, fmt.Sprintf("%s%d", prefix, i)))
			}
			typed := filepath.Join(dir, fmt.Sprintf("%s%d", prefix, n-1))
			_, err := os.Stat(typed)
			require.ErrorIs(t, err, syscall.ELOOP, "the kernel's answer for %d links", n)
			got, err := hostpath.Resolve(typed)
			require.ErrorIs(t, err, syscall.ELOOP, "Resolve = %q", got)
		})
	}
}

// Linux spells the directory through procfs. darwin's speller answers inside the descriptor table, so the
// typed path stands.
func TestResolve_ReachesTheDirectoryADescriptorHolds(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no descriptor paths")
	}
	dir := yammmtest.Must(yammmtest.DiskSpelling(t.TempDir()))
	// Named "1", darwin's realpath answers /dev/fd/1 for its descriptor.
	held := filepath.Join(dir, "1")
	require.NoError(t, os.Mkdir(held, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(held, "x.yammm"), nil, 0o600))
	d := openFile(t, held)
	fd := fmt.Sprintf("/dev/fd/%d", d.Fd())
	symlink(t, fd, filepath.Join(dir, "ld"))
	want, err := os.Stat(held)
	require.NoError(t, err)
	t.Run("a file under it", func(t *testing.T) {
		t.Parallel()
		got, err := hostpath.Resolve(fd + "/x.yammm")
		require.NoError(t, err)
		assert.False(t, strings.HasPrefix(got, "/dev/fd/1/"), "Resolve = %q, under another descriptor's path", got)
	})
	for _, typed := range []string{fd, filepath.Join(dir, "ld")} {
		t.Run(strings.TrimPrefix(typed, dir), func(t *testing.T) {
			t.Parallel()
			got, err := hostpath.Resolve(typed)
			require.NoError(t, err)
			// darwin's stat of /dev/fd/N answers the descriptor table's own node; an open duplicates the
			// descriptor, so its fstat reaches the file.
			assert.True(t, opensAs(t, got, want), "Resolve = %q, which opens no held directory", got)
			assert.NotEqual(t, "/dev/fd/1", got, "another descriptor's path")
		})
	}
	// darwin's fdesc answers ENOTDIR for a directory's descriptor in directory form, and Linux follows its
	// procfs link to the directory.
	t.Run("in directory form", func(t *testing.T) {
		t.Parallel()
		typed := fd + "/"
		got, err := hostpath.Resolve(typed)
		if _, serr := os.Stat(typed); errors.Is(serr, syscall.ENOTDIR) {
			require.ErrorIs(t, err, syscall.ENOTDIR)
			return
		}
		require.NoError(t, err)
		assert.True(t, opensAs(t, got, want), "Resolve = %q, which opens no held directory", got)
	})
}
