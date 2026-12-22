package cli_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/cli/clitest"
	"github.com/simon-lentz/yammm/internal/hostpath"
)

// assertMode checks path's permission bits, which Windows does not keep.
func assertMode(t *testing.T, want fs.FileMode, path string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		return
	}
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, want, info.Mode().Perm(), "the mode of %s", path)
}

func TestWriteFile_WritesTheFileThePathReaches(t *testing.T) {
	t.Parallel()
	longName := strings.Repeat("n", 240) + ".json"
	for _, tc := range []struct {
		name    string
		files   map[string]fs.FileMode
		links   map[string]string
		path    string
		reaches string
	}{
		{name: "a file that does not exist yet", path: "new.txt", reaches: "new.txt"},
		{name: "a name near the length limit", path: longName, reaches: longName},
		{
			name:  "an existing file, with a bit a umask clears",
			files: map[string]fs.FileMode{"f.txt": 0o660},
			path:  "f.txt", reaches: "f.txt",
		},
		{
			name:  "an existing file through a parent element",
			files: map[string]fs.FileMode{"f.txt": 0o640, "sub/x": 0o600},
			path:  "sub/../f.txt", reaches: "f.txt",
		},
		{
			name:  "a link",
			files: map[string]fs.FileMode{"real.txt": 0o640},
			links: map[string]string{"link.txt": "real.txt"},
			path:  "link.txt", reaches: "real.txt",
		},
		{
			name:  "a dangling link",
			links: map[string]string{"link.txt": "absent.txt"},
			path:  "link.txt", reaches: "absent.txt",
		},
		{
			name:  "a chain of two links",
			files: map[string]fs.FileMode{"real.txt": 0o640},
			links: map[string]string{"outer.txt": "middle.txt", "middle.txt": "real.txt"},
			path:  "outer.txt", reaches: "real.txt",
		},
		{
			name:  "a relative link into another directory",
			files: map[string]fs.FileMode{"b/real.txt": 0o640},
			links: map[string]string{"a/link.txt": "../b/real.txt"},
			path:  "a/link.txt", reaches: "b/real.txt",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			plant(t, dir, tc.files, tc.links)
			want := tree(t, dir)

			require.NoError(t, cli.WriteFile(t.Context(), dir+sep+filepath.FromSlash(tc.path), []byte(payload)))

			want[tc.reaches] = entry{Body: payload}
			assert.Empty(t, cmp.Diff(want, tree(t, dir)))
			mode, existed := tc.files[tc.reaches]
			if !existed {
				mode = cli.NewFileMode
			}
			assertMode(t, mode, filepath.Join(dir, tc.reaches))
		})
	}
}

// A refused write leaves the tree as it was, and its error names the path as typed, once, and no other file.
func TestWriteFile_ARefusedWriteChangesNothing(t *testing.T) {
	t.Parallel()
	file := map[string]fs.FileMode{"f.txt": 0o600}
	readOnly := map[string]fs.FileMode{"f.txt": 0o400}
	for _, tc := range []struct {
		name   string
		files  map[string]fs.FileMode
		links  map[string]string
		sealed string // a directory no file can be staged in
		path   string
		want   error
		says   string
	}{
		{name: "a read-only file", files: readOnly, path: "f.txt", want: fs.ErrPermission},
		{
			name:  "a link to a read-only file",
			files: readOnly, links: map[string]string{"link.txt": "f.txt"},
			path: "link.txt", want: fs.ErrPermission,
		},
		{name: "a looping link", links: map[string]string{"loop": "loop"}, path: "loop", want: syscall.ELOOP},
		{name: "a path under a regular file", files: file, path: "f.txt/x.json"},
		{
			name:  "a link to a path under a regular file",
			files: file, links: map[string]string{"link.txt": "f.txt/x.json"},
			path: "link.txt",
		},
		{
			name:  "a directory",
			files: map[string]fs.FileMode{"adir/x": 0o600},
			path:  "adir", want: syscall.EISDIR, says: "is a directory",
		},
		{
			name:   "a writable file in a read-only directory",
			files:  map[string]fs.FileMode{"ro/f.txt": 0o600},
			sealed: "ro", path: "ro/f.txt", want: fs.ErrPermission,
		},
		{
			name:   "a new file in a read-only directory",
			files:  map[string]fs.FileMode{"ro/f.txt": 0o600},
			sealed: "ro", path: "ro/new.txt", want: fs.ErrPermission,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if errors.Is(tc.want, fs.ErrPermission) && os.Geteuid() == 0 {
				t.Skip("root ignores the write bit")
			}
			if tc.sealed != "" && runtime.GOOS == "windows" {
				t.Skip("Windows does not honour a directory's permission bits")
			}
			dir := t.TempDir()
			plant(t, dir, tc.files, tc.links)
			if tc.sealed != "" {
				seal(t, filepath.Join(dir, tc.sealed))
			}
			before := tree(t, dir)
			path := filepath.Join(dir, tc.path)

			err := cli.WriteFile(t.Context(), path, []byte(payload))

			require.Error(t, err)
			if tc.want != nil {
				require.ErrorIs(t, err, tc.want)
			}
			require.ErrorContains(t, err, tc.says)
			assert.Equal(t, 1, strings.Count(err.Error(), path), "%v names the path other than once", err)
			assert.NotContains(t, strings.ReplaceAll(err.Error(), path, ""), dir, "the error names another file")
			assert.Empty(t, cmp.Diff(before, tree(t, dir)))
		})
	}
}

// A JSON document writes an invalid byte as U+FFFD.
func TestWriteFile_QuotesAPathThatIsNotUTF8(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "absent\xff", "out.json")
	err := cli.WriteFile(t.Context(), path, []byte(payload))
	require.ErrorContains(t, err, strconv.Quote(path))
	assert.NotContains(t, err.Error(), path)
}

func TestWriteFile_ADeviceIsWrittenThrough(t *testing.T) {
	t.Parallel()
	isDevice := func(t *testing.T) {
		t.Helper()
		info, err := os.Stat(os.DevNull)
		require.NoError(t, err)
		assert.NotZero(t, info.Mode()&fs.ModeDevice, "%s is no longer a device", os.DevNull)
	}
	require.NoError(t, cli.WriteFile(t.Context(), os.DevNull, []byte(payload)))
	isDevice(t)

	if runtime.GOOS == "windows" {
		t.Skip("a symlink cannot name NUL")
	}
	dir := t.TempDir()
	plant(t, dir, nil, map[string]string{"null": os.DevNull})
	before := tree(t, dir)
	require.NoError(t, cli.WriteFile(t.Context(), filepath.Join(dir, "null"), []byte(payload)))
	assert.Empty(t, cmp.Diff(before, tree(t, dir)))
	isDevice(t)
}

// The payload lands between what the descriptor wrote before and after it, and the file it holds is not
// replaced, which would leave the descriptor writing to a file no path reaches.
func TestWriteFile_ADescriptorPathContinuesItsStream(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no descriptor paths")
	}
	proc := func(table string) func(*testing.T, string) string {
		return func(t *testing.T, fd string) string {
			t.Helper()
			if _, err := os.Stat(table); err != nil {
				t.Skipf("this host has no %s", table)
			}
			return filepath.Join(table, fd)
		}
	}
	for _, spelling := range []struct {
		name string
		path func(t *testing.T, fd string) string
	}{
		{"by its path", func(_ *testing.T, fd string) string { return "/dev/fd/" + fd }},
		{"through a link to /dev", func(t *testing.T, fd string) string {
			t.Helper()
			dev := filepath.Join(t.TempDir(), "dev")
			symlink(t, "/dev", dev)
			return filepath.Join(dev, "fd", fd)
		}},
		{"through a link into a link to its directory", func(t *testing.T, fd string) string {
			t.Helper()
			dir := t.TempDir()
			plant(t, dir, nil, map[string]string{"fdl": "/dev/fd", "L": "fdl/" + fd})
			return filepath.Join(dir, "L")
		}},
		{"through a link whose joined text passes the path limit", func(t *testing.T, fd string) string {
			t.Helper()
			dir := t.TempDir()
			symlink(t, "/dev/fd", filepath.Join(dir, "fdl"))
			return longLink(t, dir, "fdl/"+fd)
		}},
		// The kernel climbs the target from /usr to the root.
		{"through a link that climbs out of a linked directory", func(t *testing.T, fd string) string {
			t.Helper()
			if usr, err := filepath.EvalSymlinks("/usr"); err != nil || usr != "/usr" {
				t.Skip("/usr is not a directory directly under /")
			}
			dir := t.TempDir()
			plant(t, dir, nil, map[string]string{"u": "/usr", "out": "u/../dev/fd/" + fd})
			return filepath.Join(dir, "out")
		}},
		{"by the process's table", proc("/proc/self/fd")},
		{"by the process's numbered table", proc(fmt.Sprintf("/proc/%d/fd", os.Getpid()))},
		{"by the thread's table", proc("/proc/thread-self/fd")},
		{"by the thread's numbered table", func(t *testing.T, fd string) string {
			t.Helper()
			thread, err := filepath.EvalSymlinks("/proc/thread-self")
			if err != nil {
				t.Skip("this host has no /proc/thread-self")
			}
			return filepath.Join(thread, "fd", fd)
		}},
	} {
		for _, opened := range []struct {
			name string
			flag int
		}{{"opened to append", os.O_APPEND}, {"at its own offset", os.O_TRUNC}} {
			t.Run(spelling.name+", "+opened.name, func(t *testing.T) {
				t.Parallel()
				f, err := os.OpenFile(filepath.Join(t.TempDir(), "held.txt"), os.O_CREATE|os.O_EXCL|os.O_WRONLY|opened.flag, 0o600)
				require.NoError(t, err)
				defer f.Close()
				fd := strconv.FormatUint(uint64(f.Fd()), 10)
				if _, err := os.Stat("/dev/fd/" + fd); err != nil {
					t.Skipf("descriptor paths are not available here: %v", err)
				}
				path := spelling.path(t, fd)
				before, err := os.Stat(f.Name())
				require.NoError(t, err)

				_, err = f.WriteString("earlier\n")
				require.NoError(t, err)
				require.NoError(t, cli.WriteFile(t.Context(), path, []byte(payload)))
				_, err = f.WriteString("later\n")
				require.NoError(t, err)

				after, err := os.Stat(f.Name())
				require.NoError(t, err)
				assert.True(t, os.SameFile(before, after), "the write replaced the file the descriptor holds")
				assert.Equal(t, "earlier\n"+payload+"later\n", readFile(t, f.Name()))
			})
		}
	}
}

// A command's -o /dev/stdin under `< file` is such a write.
func TestWriteFile_ADescriptorOpenForReadingRefusesTheWrite(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no descriptor paths")
	}
	dir := t.TempDir()
	plant(t, dir, map[string]fs.FileMode{"in.txt": 0o600}, nil)
	f, err := os.Open(filepath.Join(dir, "in.txt"))
	require.NoError(t, err)
	defer f.Close()
	require.Error(t, cli.WriteFile(t.Context(), fmt.Sprintf("/dev/fd/%d", f.Fd()), []byte(payload)))
	assert.Equal(t, seed, readFile(t, f.Name()))
}

// Linux's /dev/shm is the one directory in /dev that holds regular files. "1" and "stdout" name a descriptor
// only in their own directories.
func TestWriteFile_ARegularFileUnderDevIsReplaced(t *testing.T) {
	t.Parallel()
	if info, err := os.Stat("/dev/shm"); err != nil || !info.IsDir() {
		t.Skip("this host has no /dev/shm")
	}
	dir, err := os.MkdirTemp("/dev/shm", "yammm-test-*") //nolint:usetesting // t.TempDir cannot place a directory under /dev/shm
	if err != nil {
		t.Skipf("/dev/shm is not writable here: %v", err)
	}
	t.Cleanup(func() { assert.NoError(t, os.RemoveAll(dir)) })
	plant(t, dir, map[string]fs.FileMode{"existing.json": 0o600, "1": 0o600, "stdout": 0o600}, nil)
	want := tree(t, dir)
	for _, name := range []string{"new.json", "existing.json", "1", "stdout"} {
		require.NoError(t, cli.WriteFile(t.Context(), filepath.Join(dir, name), []byte(payload)))
		want[name] = entry{Body: payload}
	}
	assert.Empty(t, cmp.Diff(want, tree(t, dir)))
}

// A chain as long as the host's bound is written, and one link more is refused. darwin and Linux set
// different bounds, so the bound is measured.
func TestWriteFile_FollowsAsManyLinksAsTheKernel(t *testing.T) {
	t.Parallel()
	const chain = 300
	dir := t.TempDir()
	plant(t, dir, map[string]fs.FileMode{"l0": 0o600}, nil)
	link := func(i int) string { return filepath.Join(dir, fmt.Sprintf("l%d", i)) }
	for i := range chain {
		symlink(t, filepath.Base(link(i)), link(i+1))
	}
	bound := 0
	for bound < chain {
		if _, err := os.Stat(link(bound + 1)); err != nil {
			break
		}
		bound++
	}
	require.Less(t, bound, chain, "the kernel followed the whole chain")
	want := tree(t, dir)

	require.NoError(t, cli.WriteFile(t.Context(), link(bound), []byte(payload)), "a chain of %d links", bound)
	require.ErrorIs(t, cli.WriteFile(t.Context(), link(bound+1), []byte("x")), syscall.ELOOP, "a chain of %d links", bound+1)

	want["l0"] = entry{Body: payload}
	assert.Empty(t, cmp.Diff(want, tree(t, dir)))
}

// pathLimit returns the host's limit on a path's length, and skips where the tests do not know it.
func pathLimit(t *testing.T) int {
	t.Helper()
	limit, ok := map[string]int{"darwin": 1024, "linux": 4096}[runtime.GOOS]
	if !ok {
		t.Skipf("the path limit of %s is not known here", runtime.GOOS)
	}
	return limit
}

// longLink makes dir/L a link to base whose target fits the host's path limit, while the target joined to dir
// does not. It returns the link.
func longLink(t *testing.T, dir, base string) string {
	t.Helper()
	target := strings.Repeat("./", (pathLimit(t)-len(base)-16)/2) + base
	_, err := os.Lstat(dir + sep + target)
	require.ErrorIs(t, err, syscall.ENAMETOOLONG)
	link := filepath.Join(dir, "L")
	symlink(t, target, link)
	return link
}

// The kernel reads a link's target from the link's directory, so the target alone counts against the path
// limit, and a refusal names its own cause and not the length of the joined text.
func TestWriteFile_FollowsALongLinkFromItsDirectory(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, base, reaches string
		want                error
	}{
		{name: "to a file", base: "x.dat", reaches: "x.dat"},
		{name: "to a link", base: "M", reaches: "absent.dat"},
		{name: "into a missing directory", base: "missing/x.ys", want: syscall.ENOENT},
		{name: "under a regular file", base: "x.dat/x.ys", want: syscall.ENOTDIR},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			plant(t, dir, map[string]fs.FileMode{"x.dat": 0o600}, map[string]string{"M": "absent.dat"})
			link := longLink(t, dir, tc.base)
			want := tree(t, dir)
			if tc.want == nil {
				want[tc.reaches] = entry{Body: payload}
			}
			for range 3 {
				require.ErrorIs(t, cli.WriteFile(t.Context(), link, []byte(payload)), tc.want)
			}
			assert.Empty(t, cmp.Diff(want, tree(t, dir)))
			if tc.want == nil {
				assert.Equal(t, payload, readFile(t, link), "what the kernel reads through the link")
			}
		})
	}
}

// darwin counts a link's body and the rest of the path against MAXPATHLEN, so through a link of 1,014 bytes
// "/x.dat" fits and a staging name spelled through the link does not.
func TestWriteFile_ReplacesAFileReachedThroughALongDirectoryLink(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the link needs a Unix kernel's MAXPATHLEN arithmetic")
	}
	dir := t.TempDir()
	plant(t, dir, map[string]fs.FileMode{"x.dat": 0o600}, map[string]string{"L": strings.Repeat("./", 507)})
	want := tree(t, dir)
	want["x.dat"] = entry{Body: payload}
	path := filepath.Join(dir, "L", "x.dat")
	require.Equal(t, seed, readFile(t, path))
	for range 5 {
		require.NoError(t, cli.WriteFile(t.Context(), path, []byte(payload)))
	}
	assert.Empty(t, cmp.Diff(want, tree(t, dir)))
}

// The paths are one level or two below a cycle of links, a final link to one, one through a link into the
// cycle, and the cycle's directories in directory form.
func TestWriteFile_ACycleInADirectoryIsRefused(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	plant(t, dir, nil, map[string]string{"d1": "d2", "d2": "d1", "to-deep": "d1/sub/out.ys", "mid": "d1/y"})
	before := tree(t, dir)
	for _, path := range []string{"d1/out.ys", "d1/sub/out.ys", "to-deep", "mid/out.ys", "d1/", "d1/sub/"} {
		err := cli.WriteFile(t.Context(), dir+sep+filepath.FromSlash(path), []byte(payload))
		require.ErrorIs(t, err, syscall.ELOOP, path)
	}
	assert.Empty(t, cmp.Diff(before, tree(t, dir)))
}

// The path's directory fits the limit.
func TestWriteFile_AnOperandPastThePathLimitIsRefused(t *testing.T) {
	t.Parallel()
	limit := pathLimit(t)
	dir := t.TempDir()
	for len(dir) < limit-200 {
		dir = filepath.Join(dir, strings.Repeat("a", 100))
	}
	require.NoError(t, os.MkdirAll(dir, 0o700))
	path := filepath.Join(dir, strings.Repeat("n", 240)+".ys")
	require.ErrorIs(t, cli.WriteFile(t.Context(), path, []byte(payload)), syscall.ENAMETOOLONG)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestWriteFile_AnAbsoluteLinkIntoAMissingDirectoryIsNotExist(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	link, target := filepath.Join(dir, "L"), filepath.Join(dir, "absent", "x.ys")
	symlink(t, target, link)
	require.ErrorIs(t, cli.WriteFile(t.Context(), link, []byte(payload)), fs.ErrNotExist)
	names, err := cli.WrittenNames(link)
	require.NoError(t, err)
	assert.Equal(t, []string{link, target}, names)
}

// macOS 26 follows a link to standard error through "x/".
func TestWrittenNames_RefusesADirectoryFormAsWriteFileDoes(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	plant(t, dir, map[string]fs.FileMode{"f.ys": 0o600}, nil)
	names := []string{"missing", "f.ys"}
	if runtime.GOOS != "windows" {
		plant(t, dir, nil, map[string]string{"x": "/dev/stderr"})
		names = append(names, "x")
	}
	before := tree(t, dir)
	for _, name := range names {
		path := filepath.Join(dir, name) + sep
		_, err := cli.WrittenNames(path)
		require.ErrorIs(t, err, syscall.ENOTDIR, path)
		require.ErrorIs(t, cli.WriteFile(t.Context(), path, []byte(payload)), syscall.ENOTDIR)
	}
	assert.Empty(t, cmp.Diff(before, tree(t, dir)))
}

// The link's target climbs out of a linked directory. The directory its text names is sealed, so a write
// staged there fails.
func TestWriteFile_StagesBesideTheFileALinkReaches(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not honour a directory's permission bits")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores the write bit")
	}
	dir := t.TempDir()
	linkedDir(t, dir)
	plant(t, dir, nil, map[string]string{"u.json": "link/../t.json"})
	seal(t, dir)
	want := tree(t, dir)
	require.NoError(t, cli.WriteFile(t.Context(), filepath.Join(dir, "u.json"), []byte(payload)))
	want["real/deep/t.json"] = entry{Body: payload}
	assert.Empty(t, cmp.Diff(want, tree(t, dir)))
}

// spellingElements are a directory, a relative and an absolute link to a directory in another branch, "..",
// ".", a name nothing answers to, and a regular file.
var spellingElements = []string{"d", "lr", "la", "..", ".", "m", "f"}

// spellingFiles are absent, a regular file, a link to a sibling, a link that climbs out of a linked
// directory, and an absolute link into the other branch.
var spellingFiles = []string{"n.json", "e.json", "r.json", "u.json", "a.json"}

// spellingTree returns a root and a start three down a chain of "d" six deep, so three climbs stay inside. A
// second chain is at b1/b2/far, and every directory holds the elements and files above.
func spellingTree(t *testing.T) (root, start string) {
	t.Helper()
	root = t.TempDir()
	far := filepath.Join(root, "b1", "b2", "far")
	chain := filepath.Join("d", "d", "d", "d", "d", "d")
	require.NoError(t, os.MkdirAll(filepath.Join(root, chain), 0o750))
	require.NoError(t, os.MkdirAll(filepath.Join(far, chain), 0o750))
	for name, e := range tree(t, root) {
		if !e.Type.IsDir() {
			continue
		}
		dir := filepath.Join(root, name)
		rel, err := filepath.Rel(dir, far)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(dir, "f"), []byte("file\n"), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "e.json"), []byte("old "+name+"\n"), 0o600))
		plant(t, dir, nil, map[string]string{
			"lr":     rel,
			"la":     far,
			"r.json": "e.json",
			"u.json": "lr/../e.json",
			"a.json": filepath.Join(far, "e.json"),
		})
	}
	return root, filepath.Join(root, "d", "d", "d")
}

// checkLandings writes, under prefix, each file name after every spelling of up to two elements. A write
// succeeds exactly when [hostpath.Resolve] names a file in a directory that exists, and changes that file
// alone.
func checkLandings(t *testing.T, write func(path string, data []byte) error, root, prefix string, names ...string) {
	t.Helper()
	disk, err := hostpath.Resolve(root)
	require.NoError(t, err)
	// filepath.Join would clean a spelling, so each is concatenated.
	spellings := []string{""}
	for _, a := range spellingElements {
		spellings = append(spellings, sep+a)
		for _, b := range spellingElements {
			spellings = append(spellings, sep+a+sep+b)
		}
	}
	before := tree(t, root)
	for _, spelling := range spellings {
		for _, name := range names {
			typed := prefix + spelling + sep + name
			reached, resolveErr := hostpath.Resolve(typed)
			lands := false
			if resolveErr == nil {
				info, err := os.Stat(filepath.Dir(reached))
				lands = err == nil && info.IsDir()
			}

			err := write(typed, []byte(payload))

			if !lands {
				require.Error(t, err, "%s names no writable place (%v)", typed, resolveErr)
				require.Empty(t, cmp.Diff(before, tree(t, root)), typed)
				continue
			}
			require.NoError(t, err, "%s names %s", typed, reached)
			rel, err := filepath.Rel(disk, reached)
			require.NoError(t, err)
			rel = filepath.ToSlash(rel)
			want := maps.Clone(before)
			want[rel] = entry{Body: payload}
			require.Empty(t, cmp.Diff(want, tree(t, root)), typed)

			if old, existed := before[rel]; existed {
				require.NoError(t, os.WriteFile(reached, []byte(old.Body), 0o600))
			} else {
				require.NoError(t, os.Remove(reached))
			}
		}
	}
}

func TestWriteFile_LandsWhereTheLoaderReads(t *testing.T) {
	t.Parallel()
	for writer, write := range map[string]func(context.Context, string, []byte) error{
		"the commands' writer": cli.WriteFile,
		"the library's writer": func(_ context.Context, path string, data []byte) error { return snapshot.WriteFile(path, data) },
	} {
		for _, name := range spellingFiles {
			t.Run(writer+"/"+name, func(t *testing.T) {
				t.Parallel()
				root, start := spellingTree(t)
				checkLandings(t, func(path string, data []byte) error { return write(t.Context(), path, data) }, root, start, name)
			})
		}
	}
}

// A ".." that climbs out of the working directory climbs from its logical spelling, as [filepath.Abs] does,
// and not from the directory the link reached.
func TestWriteFile_RelativeSpellingsLandWhereTheLoaderReads(t *testing.T) {
	root, start := spellingTree(t)
	// Two climbs reach the root from the link, and root/d from the start.
	linked := filepath.Join(root, "b1", "lw")
	symlink(t, start, linked)
	t.Chdir(linked)
	checkLandings(t, func(path string, data []byte) error { return cli.WriteFile(t.Context(), path, data) }, root, ".", spellingFiles...)
}

// writeCommand is a command line that writes a file the operator named.
type writeCommand struct {
	name    string
	file    string // the written file's name
	before  string // what the file holds before the command
	creates bool   // the command also writes a file that does not exist
	args    func(out string) []string
}

func writeCommands(t *testing.T) []writeCommand {
	t.Helper()
	const schema, data, more = "testdata/valid.yammm", "testdata/data.json", "testdata/data_carol.json"
	stored := readFile(t, "testdata/valid_snapshot.ys")
	return []writeCommand{
		{"gen --output", "gen.go", seed, true, func(out string) []string {
			return []string{"gen", "--to", "go", "--output", out, schema}
		}},
		{"snapshot save -o", "saved.ys", seed, true, func(out string) []string {
			return []string{"snapshot", "save", "-o", out, schema, data}
		}},
		{"snapshot save --into and -o the same path", "merge.ys", stored, false, func(out string) []string {
			return []string{"snapshot", "save", "--into", out, "-o", out, schema, more}
		}},
		{"snapshot save --into and -o two spellings", "merge.ys", stored, false, func(out string) []string {
			spelled := filepath.Dir(out) + sep + "sub" + sep + ".." + sep + filepath.Base(out)
			return []string{"snapshot", "save", "--into", out, "-o", spelled, schema, more}
		}},
		{"snapshot update-metadata", "meta.ys", stored, false, func(out string) []string {
			return []string{"snapshot", "update-metadata", "-s", "phase=link", out}
		}},
		{"fmt --write", "unformatted.yammm", "schema  \"A\"\n", false, func(out string) []string {
			return []string{"fmt", "-w", out}
		}},
	}
}

// An export can carry every value in the graph.
func TestCommands_ANewFileIsOwnerOnly(t *testing.T) {
	t.Parallel()
	for _, c := range writeCommands(t) {
		if !c.creates {
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			out := filepath.Join(dir, c.file)
			r := clitest.Run(t, c.args(out)...)
			require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
			assertMode(t, 0o600, out)
			entries, err := os.ReadDir(dir)
			require.NoError(t, err)
			assert.Len(t, entries, 1, "the write left a file beside its output")
		})
	}
}

// A crash mid-write must leave the previous content, and only the file's identity tells a replacement from a
// truncation. A decoy holds bytes no command can read, where another rule for the path would reach.
func TestCommands_AWriteReplacesTheFileItsPathReaches(t *testing.T) {
	t.Parallel()
	// A Unix kernel takes a link target's ".." from the directory the link before it reached, and Windows
	// takes it on the text.
	reached, notReached := "real/deep/NAME.real", "NAME.real"
	if runtime.GOOS == "windows" {
		reached, notReached = notReached, reached
	}
	for _, place := range []struct {
		name    string
		path    string
		links   map[string]string
		reaches string
		decoy   string
		mode    fs.FileMode
	}{
		{name: "the file", path: "NAME", reaches: "NAME", mode: 0o644},
		{
			name: "a link to the file", path: "NAME", reaches: "NAME.real", mode: 0o600,
			links: map[string]string{"NAME": "NAME.real"},
		},
		{
			name: "a link that climbs out of a linked directory", path: "NAME", reaches: reached, decoy: notReached, mode: 0o640,
			links: map[string]string{"NAME": "link/../NAME.real"},
		},
		{
			name: "a parent element after a linked directory", path: "link/../NAME", reaches: "NAME", decoy: "real/deep/NAME", mode: 0o640,
		},
	} {
		for _, c := range writeCommands(t) {
			t.Run(c.name+"/"+place.name, func(t *testing.T) {
				t.Parallel()
				named := func(s string) string { return strings.ReplaceAll(s, "NAME", c.file) }
				dir := t.TempDir()
				linkedDir(t, dir)
				for link, target := range place.links {
					symlink(t, filepath.FromSlash(named(target)), filepath.Join(dir, named(link)))
				}
				out := filepath.Join(dir, named(place.reaches))
				require.NoError(t, os.WriteFile(out, []byte(c.before), 0o600))
				require.NoError(t, os.Chmod(out, place.mode))
				if place.decoy != "" {
					require.NoError(t, os.WriteFile(filepath.Join(dir, named(place.decoy)), []byte("a decoy\n"), 0o600))
				}
				typed := dir + sep + filepath.FromSlash(named(place.path))
				loaded, err := hostpath.Resolve(typed)
				require.NoError(t, err)
				before, err := os.Stat(out)
				require.NoError(t, err)
				loadedInfo, err := os.Stat(loaded)
				require.NoError(t, err)
				require.True(t, os.SameFile(before, loadedInfo), "the loader reads %s, not %s", loaded, out)
				want := tree(t, dir)

				r := clitest.Run(t, c.args(typed)...)

				require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
				got, written := tree(t, dir), named(place.reaches)
				assert.NotEqual(t, want[written], got[written], "%s was not written", out)
				want[written] = got[written]
				assert.Empty(t, cmp.Diff(want, got), "the command changed another file")
				assertMode(t, place.mode, out)
				after, err := os.Stat(out)
				require.NoError(t, err)
				assert.False(t, os.SameFile(before, after), "the file was written in place")
			})
		}
	}
}
