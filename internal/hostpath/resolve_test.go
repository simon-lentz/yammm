package hostpath_test

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/hostpath"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

// yammmtest.DiskSpelling reads directory listings and shares no code with Resolve.
func TestResolve_OneAnswerForEverySpellingOfAFile(t *testing.T) {
	t.Parallel()
	root := yammmtest.Must(yammmtest.DiskSpelling(t.TempDir()))
	if !yammmtest.CaseFoldingFilesystem(t, root) {
		t.Skip("the filesystem is case-sensitive, so two spellings name two files")
	}
	created := filepath.Join(root, "Proj", "Sub", "File.yammm")
	require.NoError(t, os.MkdirAll(filepath.Dir(created), 0o750))
	require.NoError(t, os.WriteFile(created, nil, 0o600))
	typed := filepath.Join(root, "proj", "sub", "file.yammm")
	for _, p := range []string{created, typed} {
		got, err := hostpath.Resolve(p)
		require.NoError(t, err, p)
		assert.Equal(t, created, got, p)
	}
	assert.Equal(t, created, yammmtest.Must(yammmtest.DiskSpelling(typed)))
}

// A load that names a file before it exists must not re-key it afterwards.
func TestResolve_AnswerDoesNotChangeWhenTheFileIsCreated(t *testing.T) {
	t.Parallel()
	// t.TempDir is reached through a symlink on darwin (/var -> /private/var), so a resolver that gives up on
	// a missing file answers two paths.
	p := filepath.Join(t.TempDir(), "later.yammm")
	before, err := hostpath.Resolve(p)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(p, nil, 0o600))
	after, err := hostpath.Resolve(p)
	require.NoError(t, err)
	assert.Equal(t, before, after)
}

// holdLinkIdentity holds the path typed, which reaches a file through a link, to the file the host opens
// through it, before and after content is written at the resolved path.
func holdLinkIdentity(t *testing.T, typed string, content []byte) {
	t.Helper()
	before, err := hostpath.Resolve(typed)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(before, content, 0o600))
	got, err := os.ReadFile(typed)
	require.NoError(t, err)
	require.True(t, bytes.Equal(content, got),
		"reading %q returns %q, not the file written at its resolved path %q: the host reaches another file through the link", typed, got, before)
	after, err := hostpath.Resolve(typed)
	require.NoError(t, err)
	assert.Equal(t, before, after, "the answer after the write")
	assert.Equal(t, before, yammmtest.Must(yammmtest.DiskSpelling(typed)), "the on-disk spelling")
}

// The read through the link is the judge: Unix takes a ".." in a target on disk, and Windows on the text.
func TestResolve_DanglingLinkKeepsItsAnswerWhenItsTargetIsCreated(t *testing.T) {
	t.Parallel()
	symlinkedSub := func(t *testing.T, base string) {
		t.Helper()
		require.NoError(t, os.MkdirAll(filepath.Join(base, "real", "deep"), 0o750))
		symlink(t, filepath.Join("real", "deep"), filepath.Join(base, "sub"))
	}
	symlinkedAlias := func(t *testing.T, base string) {
		t.Helper()
		require.NoError(t, os.MkdirAll(filepath.Join(base, "real", "dir"), 0o750))
		symlink(t, filepath.Join("real", "dir"), filepath.Join(base, "alias"))
	}
	rows := []struct {
		name string
		// setup builds the tree under base and returns the dangling path to resolve.
		setup func(t *testing.T, base string) string
	}{
		{"a relative target with .. after a symlinked directory", func(t *testing.T, base string) string {
			t.Helper()
			symlinkedSub(t, base)
			symlink(t, filepath.FromSlash("sub/../x"), filepath.Join(base, "l"))
			return filepath.Join(base, "l")
		}},
		{"an absolute target with .. after a symlinked directory", func(t *testing.T, base string) string {
			t.Helper()
			symlinkedSub(t, base)
			symlink(t, base+filepath.FromSlash("/sub/../x"), filepath.Join(base, "l"))
			return filepath.Join(base, "l")
		}},
		{"a relative target inside a symlinked directory", func(t *testing.T, base string) string {
			t.Helper()
			symlinkedAlias(t, base)
			symlink(t, "x", filepath.Join(base, "real", "dir", "l"))
			return filepath.Join(base, "alias", "l")
		}},
		{"a relative target with .. inside a symlinked directory", func(t *testing.T, base string) string {
			t.Helper()
			symlinkedAlias(t, base)
			symlink(t, filepath.FromSlash("../x"), filepath.Join(base, "real", "dir", "l"))
			return filepath.Join(base, "alias", "l")
		}},
		{"a relative target whose second .. follows another symlinked directory", func(t *testing.T, base string) string {
			t.Helper()
			symlinkedSub(t, base)
			require.NoError(t, os.MkdirAll(filepath.Join(base, "real", "other", "deep"), 0o750))
			symlink(t, filepath.Join("other", "deep"), filepath.Join(base, "real", "alias"))
			symlink(t, filepath.FromSlash("sub/../alias/../x"), filepath.Join(base, "l"))
			return filepath.Join(base, "l")
		}},
		{"a relative target inside a directory typed in another case", func(t *testing.T, base string) string {
			t.Helper()
			if !yammmtest.CaseFoldingFilesystem(t, base) {
				t.Skip("the filesystem is case-sensitive, so two spellings name two directories")
			}
			require.NoError(t, os.Mkdir(filepath.Join(base, "Dir"), 0o750))
			symlink(t, "x", filepath.Join(base, "Dir", "l"))
			return filepath.Join(base, "dir", "l")
		}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			base := yammmtest.Must(yammmtest.DiskSpelling(t.TempDir()))
			holdLinkIdentity(t, row.setup(t, base), []byte(row.name))
		})
	}
}

// A Unix kernel refuses a target whose ".." follows a component it cannot enter, so the resolver must not
// cancel the component on the text.
func TestResolve_RefusesALinkTargetThatClimbsPastWhatTheKernelCannotEnter(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		name, target string
		want         error
	}{
		{"a missing component", "m/../e.json", fs.ErrNotExist},
		{"a missing component, then more", "m/x/../../e.json", fs.ErrNotExist},
		{"a regular file", "f/../e.json", syscall.ENOTDIR},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			base := yammmtest.Must(yammmtest.DiskSpelling(t.TempDir()))
			for _, f := range []string{"e.json", "f"} {
				require.NoError(t, os.WriteFile(filepath.Join(base, f), []byte(f), 0o600))
			}
			link := filepath.Join(base, "u.json")
			symlink(t, filepath.FromSlash(row.target), link)
			if runtime.GOOS == "windows" {
				// Windows evaluates the target's ".." on its text, so the kernel reads e.json.
				want, err := hostpath.Resolve(filepath.Join(base, "e.json"))
				require.NoError(t, err)
				got, err := os.ReadFile(link)
				require.NoError(t, err)
				require.Equal(t, "e.json", string(got), "the kernel reads e.json through the link")
				host, err := hostpath.Resolve(link)
				require.NoError(t, err)
				assert.Equal(t, want, host, "the file the kernel read")
				return
			}
			_, err := os.ReadFile(link)
			require.Error(t, err, "the kernel refuses the link")
			host, err := hostpath.Resolve(link)
			require.ErrorIs(t, err, row.want, "Resolve = %q", host)
		})
	}
}

// A file at each answer means a resolver with the other host's rule names a file the host does not open.
func TestResolve_LinkNamesTheFileTheHostReaches(t *testing.T) {
	t.Parallel()
	rows := []struct {
		name string
		// files are the paths under base written before the link is resolved, each holding its own name.
		files []string
	}{
		{"a file at both answers", []string{"x", filepath.FromSlash("real/x")}},
		{"a file at the text's answer alone", []string{"x"}},
		{"a file at the disk's answer alone", []string{filepath.FromSlash("real/x")}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			base := yammmtest.Must(yammmtest.DiskSpelling(t.TempDir()))
			require.NoError(t, os.MkdirAll(filepath.Join(base, "real", "deep"), 0o750))
			symlink(t, filepath.Join("real", "deep"), filepath.Join(base, "sub"))
			symlink(t, filepath.FromSlash("sub/../x"), filepath.Join(base, "l"))
			for _, f := range row.files {
				require.NoError(t, os.WriteFile(filepath.Join(base, f), []byte(f), 0o600))
			}
			holdLinkIdentity(t, filepath.Join(base, "l"), []byte(row.name))
		})
	}
}

// The kernel reaches the file through its directory at every instant, so every answer is the on-disk
// spelling.
func TestResolve_KeepsItsAnswerWhileTheFileChurns(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		name   string
		exists bool
		// churn changes the file at target once, and reports whether the change landed.
		churn func(dir, target string) (bool, error)
	}{
		{"replaced", true, func(dir, target string) (bool, error) {
			next := filepath.Join(dir, "next")
			if err := os.WriteFile(next, nil, 0o600); err != nil {
				return false, err
			}
			err := os.Rename(next, target)
			// Windows refuses to replace a file while a resolve holds a handle on it.
			if runtime.GOOS == "windows" && errors.Is(err, fs.ErrPermission) {
				return false, nil
			}
			return err == nil, err
		}},
		// The file is removed between the stat that finds it and the spelling.
		{"removed", false, func(_, target string) (bool, error) {
			if err := os.WriteFile(target, nil, 0o600); err != nil {
				// Windows refuses to create a file a resolve's handle still holds for deletion.
				if runtime.GOOS == "windows" && errors.Is(err, fs.ErrPermission) {
					return false, nil
				}
				return false, err
			}
			return os.Remove(target) == nil, nil
		}},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			require.NoError(t, os.Mkdir(filepath.Join(dir, "real"), 0o750))
			symlink(t, "real", filepath.Join(dir, "lnk"))
			target := filepath.Join(dir, "real", "a.json")
			if row.exists {
				require.NoError(t, os.WriteFile(target, nil, 0o600))
			}
			want, err := hostpath.Resolve(target)
			require.NoError(t, err)
			stop := make(chan struct{})
			var churner sync.WaitGroup
			var landed atomic.Int64
			var churnErr error
			churner.Go(func() {
				for {
					select {
					case <-stop:
						return
					default:
					}
					ok, err := row.churn(dir, target)
					if err != nil {
						churnErr = err
						return
					}
					if ok {
						landed.Add(1)
					}
				}
			})
			var got string
			for range 5000 {
				got, err = hostpath.Resolve(filepath.Join(dir, "lnk", "a.json"))
				if err != nil || got != want {
					break
				}
			}
			close(stop)
			churner.Wait()
			require.NoError(t, churnErr)
			require.NoError(t, err)
			assert.Equal(t, want, got)
			assert.NotZero(t, landed.Load(), "no change landed while the resolves ran, so none was judged")
		})
	}
}

// Every host reports it as the Unix kernel does, so a caller tells it from a missing path by errors.Is.
func TestResolve_RefusesAnElementThatIsNotADirectory(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	file := filepath.Join(dir, "f.json")
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	sep := string(filepath.Separator)
	typed := []string{
		file + sep, file + sep + sep, file + "/", file + sep + ".", file + sep + "." + sep,
		filepath.Join(file, "under.json"),
	}
	if runtime.GOOS != "windows" {
		link := filepath.Join(dir, "to-file")
		symlink(t, file, link)
		typed = append(typed, link+sep, fmt.Sprintf("/dev/fd/%d/", openFile(t, file).Fd()))
	}
	for _, p := range typed {
		t.Run(strings.TrimPrefix(p, dir), func(t *testing.T) {
			t.Parallel()
			_, err := hostpath.Resolve(p)
			require.ErrorIs(t, err, syscall.ENOTDIR)
			require.ErrorIs(t, err, hostpath.ErrNotDirectory)
			require.NotErrorIs(t, err, fs.ErrNotExist)
			var pe *fs.PathError
			require.ErrorAs(t, err, &pe)
			assert.Equal(t, "resolve", pe.Op)
			assert.Equal(t, p, pe.Path)
			assert.True(t, strings.HasSuffix(err.Error(), "not a directory"), err.Error())
		})
	}
}

func TestResolve_ADirectoryFormResolvesAsItsElement(t *testing.T) {
	t.Parallel()
	base := yammmtest.Must(yammmtest.DiskSpelling(t.TempDir()))
	file := filepath.Join(base, "b.json")
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	dir := filepath.Join(base, "sub")
	require.NoError(t, os.Mkdir(dir, 0o750))
	sep := string(filepath.Separator)
	for typed, want := range map[string]string{
		dir + sep:                        dir,
		dir + sep + ".":                  dir,
		filepath.Join(base, "new") + sep: filepath.Join(base, "new"),
		file:                             file,
	} {
		t.Run(strings.TrimPrefix(typed, base), func(t *testing.T) {
			t.Parallel()
			got, err := hostpath.Resolve(typed)
			require.NoError(t, err)
			assert.Equal(t, want, got)
		})
	}
}

// The kernel reaches nothing through an empty target, so the link must not take its directory's name.
func TestResolve_ALinkWithAnEmptyTargetResolvesAsMissing(t *testing.T) {
	t.Parallel()
	dir := yammmtest.Must(yammmtest.DiskSpelling(t.TempDir()))
	link := filepath.Join(dir, "empty")
	if err := os.Symlink("", link); err != nil {
		t.Skipf("this host makes no link with an empty target: %v", err)
	}
	for _, typed := range []string{link, filepath.Join(link, "x")} {
		t.Run(strings.TrimPrefix(typed, dir), func(t *testing.T) {
			t.Parallel()
			got, err := hostpath.Resolve(typed)
			require.NoError(t, err)
			assert.Equal(t, typed, got)
		})
	}
}

func TestResolve_ARelativePathUnderARemovedDirectoryNamesThePath(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "gone")
	require.NoError(t, os.Mkdir(dir, 0o750))
	t.Chdir(dir)
	if err := os.Remove(dir); err != nil {
		t.Skipf("this host keeps a working directory in use: %v", err)
	}
	if _, err := os.Getwd(); err == nil {
		t.Skip("this host still names a removed working directory")
	}
	_, err := hostpath.Resolve("x.yammm")
	var pe *fs.PathError
	require.ErrorAs(t, err, &pe)
	assert.Equal(t, "resolve", pe.Op)
	assert.Equal(t, "x.yammm", pe.Path)
}

// childResolveEnv carries the path a child run of a test resolves, and childWantEnv the host path the child
// must get back.
const (
	childResolveEnv = "LOCATION_TEST_CHILD_RESOLVE"
	childWantEnv    = "LOCATION_TEST_CHILD_WANT"
)

// resolveInChild runs the top-level test name again in a new process, handing it typed and want. A resolver
// that gives realpath(3) a short buffer can crash the process, and the crash then fails only t.
func resolveInChild(t *testing.T, name, typed, want string) {
	t.Helper()
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+name+"$", "-test.count=1") //nolint:gosec // runs this test binary again
	child.Env = append(os.Environ(), childResolveEnv+"="+typed, childWantEnv+"="+want)
	output, err := child.CombinedOutput()
	require.NoError(t, err, "the child run of %s for %q:\n%s", name, typed, output[:min(len(output), 4096)])
}

// PATH_MAX is 1024 bytes with its NUL on darwin.
func TestResolve_SpellsALongPathInFull(t *testing.T) {
	t.Parallel()
	if typed, ok := os.LookupEnv(childResolveEnv); ok {
		want := os.Getenv(childWantEnv)
		got, err := hostpath.Resolve(typed)
		require.NoError(t, err)
		assert.Equal(t, want, got, "%d bytes, want %d", len(got), len(want))
		return
	}
	if runtime.GOOS == "windows" {
		t.Skip("a Windows path longer than MAX_PATH depends on the host's long-path setting")
	}

	for _, n := range []int{257, 600, 1023} {
		t.Run(strconv.Itoa(n)+" bytes", func(t *testing.T) {
			t.Parallel()
			// The path is typed from t.TempDir as given, so its resolved form is the one that is n bytes
			// long.
			typedBase := t.TempDir()
			base := yammmtest.Must(yammmtest.DiskSpelling(typedBase))
			const nameMax = 255
			var dirs []string
			room := n - len(base) - len(string(filepath.Separator))
			for room > nameMax {
				dirs = append(dirs, strings.Repeat("d", 200))
				room -= 200 + len(string(filepath.Separator))
			}
			require.Greater(t, room, len(".yammm"), "%q leaves no room for a path of %d bytes", base, n)
			leaf := strings.Repeat("f", room-len(".yammm")) + ".yammm"
			require.NoError(t, os.MkdirAll(filepath.Join(append([]string{base}, dirs...)...), 0o750))
			require.NoError(t, os.WriteFile(filepath.Join(append(append([]string{base}, dirs...), leaf)...), nil, 0o600))
			typed := filepath.Join(append(append([]string{typedBase}, dirs...), leaf)...)
			want := yammmtest.Must(yammmtest.DiskSpelling(typed))
			require.Len(t, want, n, "%q resolves to %d bytes on disk", typed, len(want))
			resolveInChild(t, "TestResolve_SpellsALongPathInFull", typed, want)
		})
	}
}

// An empty path must not resolve as the working directory. A writer cleans a path on its text, so an element
// that a dot-dot cancels is no part of it.
func TestResolve_RefusesAnEmptyPathAndOneThatIsNotValidUTF8(t *testing.T) {
	t.Parallel()
	dir := yammmtest.Must(yammmtest.DiskSpelling(t.TempDir()))
	sep := string(filepath.Separator)
	file := filepath.Join(dir, "file")
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	refusal := func(p string) string {
		return "resolve " + strconv.Quote(p) + ": " + hostpath.ErrInvalidUTF8Path.Error()
	}
	for _, row := range []struct{ name, typed, msg string }{
		{"an empty path", "", hostpath.ErrEmptyPath.Error()},
		{"a name that is not valid UTF-8", filepath.Join(dir, "caf\xff.yammm"), refusal(filepath.Join(dir, "caf\xff.yammm"))},
		{"an element that is not valid UTF-8", dir + sep + "\xff" + sep + "v.yammm", refusal(dir + sep + "\xff" + sep + "v.yammm")},
		// The walk would answer ENOTDIR under a regular file.
		{"a name that is not valid UTF-8 under a file", file + "/\xff", refusal(file + "/\xff")},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			want := hostpath.ErrInvalidUTF8Path
			if row.typed == "" {
				want = hostpath.ErrEmptyPath
			}
			_, err := hostpath.Resolve(row.typed)
			require.ErrorIs(t, err, want)
			assert.EqualError(t, err, row.msg)
		})
	}
	want, err := hostpath.Resolve(dir + sep + "v.yammm")
	require.NoError(t, err)
	got, err := hostpath.Resolve(dir + sep + "\xff" + sep + ".." + sep + "v.yammm")
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

// On Windows Go writes U+FFFD for the byte 0xFF, so that row runs only where the fixture reads back as given.
// Go keeps a lone surrogate in WTF-8 on every host.
func TestResolve_RefusesAResolutionThatIsNotValidUTF8(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cases := map[string]string{}
	for i, bad := range []struct {
		name, bytes string
		kept        bool
	}{
		{"the byte 0xFF", "\xff", false},
		{"a lone surrogate", "\xed\xa0\x80", true},
	} {
		link := filepath.Join(dir, "dangling"+strconv.Itoa(i)+".yammm")
		target := "missing-" + bad.bytes + "-name.yammm"
		if err := os.Symlink(target, link); err == nil {
			switch got, err := os.Readlink(link); {
			case err == nil && got == target:
				cases["a dangling link's target, "+bad.name] = link
			case bad.kept:
				assert.Fail(t, "os.Readlink changed the target", "%q = %q, %v; want %q", link, got, err, target)
			}
		}
		dirName := "caf" + bad.bytes
		named := filepath.Join(dir, dirName)
		if err := os.Mkdir(named, 0o750); err == nil {
			listed := slices.ContainsFunc(yammmtest.Must(os.ReadDir(dir)), func(e os.DirEntry) bool { return e.Name() == dirName })
			switch {
			case listed:
				through := filepath.Join(dir, "through"+strconv.Itoa(i))
				if err := os.Symlink(named, through); err == nil {
					cases["a directory named on disk, "+bad.name] = filepath.Join(through, "s.yammm")
				}
			case bad.kept:
				assert.Fail(t, "os.Mkdir made no such entry", "%s does not list %q", dir, dirName)
			}
		}
	}
	if len(cases) == 0 {
		t.Skip("this host makes neither a symbolic link nor a name in bytes that are not valid UTF-8")
	}
	for name, p := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			host, err := hostpath.Resolve(p)
			require.ErrorIs(t, err, hostpath.ErrInvalidUTF8Path, "Resolve = %q", host)
			msg := err.Error()
			assert.True(t, strings.HasPrefix(msg, "resolve "+strconv.Quote(p)+": "), msg)
			assert.Equal(t, 1, strings.Count(msg, strconv.Quote(p)), msg)
			assert.Contains(t, msg, ": it resolves to ")
		})
	}
}

func TestResolve_SpellsAPathTheProcessCannotRead(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("a Windows permission bit does not stop a read")
	}
	if os.Geteuid() == 0 {
		t.Skip("root reads a path whatever its permission bits")
	}

	root := yammmtest.Must(yammmtest.DiskSpelling(t.TempDir()))
	// Typed in lower case where the filesystem folds case, so a resolver that keeps the typed spelling is
	// seen.
	retype := func(p string) string { return p }
	if yammmtest.CaseFoldingFilesystem(t, root) {
		retype = func(p string) string { return root + strings.ToLower(strings.TrimPrefix(p, root)) }
	}

	sealed := filepath.Join(root, "Sealed.yammm")
	unlisted := filepath.Join(root, "Unlisted")
	inUnlisted := filepath.Join(unlisted, "File.yammm")
	require.NoError(t, os.Mkdir(unlisted, 0o700))
	for _, f := range []string{sealed, inUnlisted} {
		require.NoError(t, os.WriteFile(f, nil, 0o600))
	}
	require.NoError(t, os.Chmod(sealed, 0o000))
	require.NoError(t, os.Chmod(unlisted, 0o300))       //nolint:gosec // a directory the process can traverse but not list
	t.Cleanup(func() { _ = os.Chmod(unlisted, 0o700) }) //nolint:gosec // the temp directory's removal lists it

	for _, row := range []struct{ name, created string }{
		{"a file with no permission bits", sealed},
		{"a directory the process can traverse but not list", unlisted},
		{"a file in a directory the process can traverse but not list", inUnlisted},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			got, err := hostpath.Resolve(retype(row.created))
			require.NoError(t, err)
			assert.Equal(t, row.created, got)
		})
	}
}

func TestResolve_KeepsWhatTheLSPDependsOn(t *testing.T) {
	t.Parallel()
	base := yammmtest.Must(yammmtest.DiskSpelling(t.TempDir()))
	sep := string(filepath.Separator)

	t.Run("a relative path is made absolute", func(t *testing.T) {
		t.Parallel()
		cwd, err := os.Getwd()
		require.NoError(t, err)
		rel := filepath.Join("does-not-exist", "schema.yammm")
		got, err := hostpath.Resolve(rel)
		require.NoError(t, err)
		// os.Getwd keeps a symlinked or differently cased $PWD.
		assert.Equal(t, filepath.Join(yammmtest.Must(yammmtest.DiskSpelling(cwd)), rel), got)
	})

	t.Run("cleaning runs before resolution", func(t *testing.T) {
		t.Parallel()
		dir := filepath.Join(base, "clean")
		require.NoError(t, os.MkdirAll(filepath.Join(dir, "a", "real"), 0o750))
		// The link's own directory is dir and its target's parent is dir/a, so the two orders reach two
		// different files.
		cleanedFirst := filepath.Join(dir, "target.yammm")
		resolvedFirst := filepath.Join(dir, "a", "target.yammm")
		for _, f := range []string{cleanedFirst, resolvedFirst} {
			require.NoError(t, os.WriteFile(f, nil, 0o600))
		}
		link := filepath.Join(dir, "link")
		symlink(t, filepath.Join(dir, "a", "real"), link)
		// Concatenated, since filepath.Join would collapse the ".." first.
		got, err := hostpath.Resolve(link + sep + ".." + sep + "target.yammm")
		require.NoError(t, err)
		assert.Equal(t, cleanedFirst, got, "cleaning removes the \"..\" before the link is followed to %q", resolvedFirst)
	})

	t.Run("a virtual name is kept", func(t *testing.T) {
		t.Parallel()
		virtual := filepath.Join(base, "notes.md") + "#block-0"
		got, err := hostpath.Resolve(virtual)
		require.NoError(t, err)
		assert.Equal(t, virtual, got)
	})
}

func TestNamesDirectory_ARootAloneDoesNotAsk(t *testing.T) {
	t.Parallel()
	sep := string(filepath.Separator)
	for _, p := range []string{"", sep, sep + sep, "/", "."} {
		assert.False(t, hostpath.NamesDirectory(p), p)
	}
	for _, p := range []string{"a" + sep, "a" + sep + ".", "." + sep} {
		assert.True(t, hostpath.NamesDirectory(p), p)
	}
}

func TestDirectoryForm_CarriesTheDirectoryAnswerPastAClean(t *testing.T) {
	t.Parallel()
	sep := string(filepath.Separator)
	for _, c := range []struct{ p, cleaned, want string }{
		{"f", "/r/f", "/r/f"},
		{"f" + sep, "/r/f", "/r/f" + sep},
		{"f" + sep + ".", "/r/f", "/r/f" + sep},
		{"f" + sep + sep, "/r/f", "/r/f" + sep},
		{"d" + sep + ".." + sep, "/r", "/r" + sep},
		{".", "/r", "/r"},
		{sep, sep, sep},
	} {
		assert.Equal(t, c.want, hostpath.DirectoryForm(c.p, c.cleaned), c.p)
	}
}
