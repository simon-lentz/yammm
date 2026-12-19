package cli_test

import (
	"bytes"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/google/go-cmp/cmp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/cli/clitest"
	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/location"
)

// A missing file fails at its open and a directory at its read.
func TestReadFile_NamesThePathAsSpelled(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, "d.json"), 0o750))
	for _, name := range []string{"missing.yammm", "d.json"} {
		typed := dir + sep + "d" + sep + ".." + sep + name
		_, err := cli.ReadFile(t.Context(), typed)
		require.ErrorContains(t, err, typed)
	}
}

// encoding/json turns an invalid byte into U+FFFD.
func TestReadFile_QuotesAnOperandThatIsNotUTF8(t *testing.T) {
	t.Parallel()
	typed := t.TempDir() + sep + "b\xff" + sep + ".." + sep + "missing.json"
	_, err := cli.ReadFile(t.Context(), typed)
	require.ErrorContains(t, err, strconv.Quote(typed))
	assert.True(t, utf8.ValidString(err.Error()), "%q", err)
}

func TestReadFile_AllocatesTheFileOnce(t *testing.T) {
	raceskip.Skip(t)
	for _, size := range []int{1 << 20, 4 << 20} {
		path := filepath.Join(t.TempDir(), "data.json")
		require.NoError(t, os.WriteFile(path, bytes.Repeat([]byte{'x'}, size), 0o600))
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		data, err := cli.ReadFile(t.Context(), path)
		runtime.ReadMemStats(&after)
		require.NoError(t, err)
		require.Len(t, data, size)
		assert.LessOrEqual(t, after.TotalAlloc-before.TotalAlloc, uint64(size)+uint64(size)/4, "bytes allocated for a file of %d", size)
	}
}

// A pipe's Size counts its unread bytes on darwin.
func TestReadOperand_GivesTheSizeOfARegularFileAlone(t *testing.T) {
	t.Parallel()
	const content = "unread bytes"
	sizeOf := func(path string) int64 {
		size, err := cli.ReadOperand(t.Context(), path, func(_ io.Reader, size int64) (int64, error) { return size, nil })
		require.NoError(t, err)
		return size
	}
	assert.Equal(t, int64(len(content)), sizeOf(clitest.WriteFile(t, "f", content)))

	if runtime.GOOS == "windows" {
		t.Skip("Windows has no descriptor paths")
	}
	r, w, err := os.Pipe()
	require.NoError(t, err)
	defer r.Close()
	defer w.Close()
	_, err = w.WriteString(content)
	require.NoError(t, err)
	assert.Zero(t, sizeOf("/dev/fd/"+strconv.FormatUint(uint64(r.Fd()), 10)))
}

// kernelsFile is content no command can read, at the path a Unix kernel reaches and the loader does not.
const kernelsFile = "the kernel's file\n"

// The loader takes ".." on the text, and climbs a working directory entered through a link by its logical
// spelling.
func TestCommands_ReadWhatTheLoaderReads(t *testing.T) {
	schema := absPath(t, "testdata/valid.yammm")
	dir := t.TempDir()
	linkedDir(t, dir)
	for name, fixture := range map[string]string{"f.yammm": schema, "s.ys": "testdata/valid_snapshot.ys"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(readFile(t, fixture)), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "real", "deep", name), []byte(kernelsFile), 0o600))
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "real", "deep", "kernel.ys"), []byte(kernelsFile), 0o600))

	check := func(t *testing.T, loaders string) {
		t.Helper()
		for _, c := range []struct {
			args []string
			want string
		}{
			{[]string{"fmt", loaders + sep + "f.yammm"}, "type Person"},
			{[]string{"snapshot", "info", loaders + sep + "s.ys"}, "Total instances: 2"},
			{[]string{"snapshot", "info", "--header-only", loaders + sep + "s.ys"}, "Integrity"},
			{[]string{"snapshot", "info", "--dir", loaders}, "s.ys"},
			{[]string{"snapshot", "verify", schema, loaders + sep + "s.ys"}, ""},
		} {
			r := clitest.Run(t, c.args...)
			assert.Equal(t, cli.ExitOK, r.Code, "%q: %s", c.args, r.Stderr)
			assert.Contains(t, r.Stdout, c.want, "%q", c.args)
			assert.NotContains(t, r.Stdout, "kernel.ys", "%q", c.args)
		}
	}
	t.Run("through a linked directory", func(t *testing.T) { check(t, dir+sep+"link"+sep+"..") })
	t.Run("from a linked working directory", func(t *testing.T) {
		t.Chdir(filepath.Join(dir, "link"))
		check(t, "..")
	})
}

// A relative link stands where a Unix kernel reaches. Followed from the directory the text names, it would
// name g.ys there.
func TestCommands_ReadBackWhatTheyWroteThroughALinkedDirectory(t *testing.T) {
	schema, data := absPath(t, "testdata/valid.yammm"), absPath(t, "testdata/data.json")
	check := func(t *testing.T, dir, out string) {
		t.Helper()
		plant(t, dir, map[string]fs.FileMode{"real/deep/g.ys": 0o600}, map[string]string{"real/deep/f.ys": "g.ys"})
		before := tree(t, dir)
		r := clitest.Run(t, "snapshot", "save", "--output", out, schema, data)
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		after := tree(t, dir)
		require.Contains(t, after, "f.ys")
		delete(after, "f.ys")
		assert.Empty(t, cmp.Diff(before, after))
		r = clitest.Run(t, "snapshot", "verify", schema, out)
		assert.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	}
	t.Run("through a linked directory", func(t *testing.T) {
		dir := t.TempDir()
		linkedDir(t, dir)
		check(t, dir, dir+sep+"link"+sep+".."+sep+"f.ys")
	})
	t.Run("from a linked working directory", func(t *testing.T) {
		dir := t.TempDir()
		linkedDir(t, dir)
		t.Chdir(filepath.Join(dir, "link"))
		check(t, dir, ".."+sep+"f.ys")
	})
}

// copyFixtures copies the fixtures into a new directory, each under its extension with the stem "f", and links
// "l" to it.
func copyFixtures(t *testing.T, fixtures ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, fixture := range fixtures {
		ext := filepath.Ext(fixture)
		require.NoError(t, os.WriteFile(filepath.Join(dir, "f"+ext), []byte(readFile(t, fixture)), 0o600))
		symlink(t, "f"+ext, filepath.Join(dir, "l"+ext))
	}
	return dir
}

// A path that ends in a separator or a dot element names a directory. The refusal reads the same on every
// host, and it does not stand for a missing file.
func TestCommands_AFileInDirectoryFormIsNotRead(t *testing.T) {
	t.Parallel()
	const schema, data, more = "testdata/valid.yammm", "testdata/data.json", "testdata/data_carol.json"
	for _, suffix := range slices.Compact([]string{"/", sep, sep + "."}) {
		for _, name := range []string{"f", "l", "absent"} {
			for _, c := range []struct {
				name, ext string
				args      func(operand string) []string
			}{
				{"check", ".json", func(p string) []string { return []string{"check", schema, p} }},
				{"gen", ".yammm", func(p string) []string { return []string{"gen", "--to", "md", p} }},
				{"snapshot info", ".ys", func(p string) []string { return []string{"snapshot", "info", "--header-only", p} }},
				{"snapshot save --into", ".ys", func(p string) []string { return []string{"snapshot", "save", "--into", p, schema, more} }},
			} {
				t.Run(c.name+" "+name+c.ext+suffix, func(t *testing.T) {
					t.Parallel()
					dir := copyFixtures(t, schema, data, "testdata/valid_snapshot.ys")
					before := tree(t, dir)
					r := clitest.Run(t, c.args(filepath.Join(dir, name+c.ext)+suffix)...)
					assert.Equal(t, cli.ExitRuntime, r.Code, r.Stderr)
					if name == "absent" {
						assert.NotContains(t, r.Stderr, "not a directory")
					} else {
						assert.Contains(t, r.Stderr, "not a directory")
					}
					assert.Empty(t, cmp.Diff(before, tree(t, dir)))
				})
			}
		}
	}
}

// A write would create its last element as a file, so an absent one is refused too, and one under a missing
// directory is refused for that directory.
func TestCommands_AFileInDirectoryFormIsNotWritten(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, out    string
		notDirectory bool
	}{
		{"an existing file", "f.ys" + sep, true},
		{"an absent file", "absent.ys" + sep, true},
		{"a link whose target is in directory form", "to-new", true},
		{"a file under a missing directory", filepath.Join("nodir", "out.ys") + sep, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			plant(t, dir, map[string]fs.FileMode{"f.ys": 0o600}, map[string]string{"to-new": "new.ys" + sep})
			before := tree(t, dir)
			r := clitest.Run(t, "snapshot", "save", "-o", dir+sep+tc.out, "testdata/valid.yammm", "testdata/data_carol.json")
			assert.Equal(t, cli.ExitRuntime, r.Code, r.Stderr)
			assert.Equal(t, tc.notDirectory, strings.Contains(r.Stderr, "not a directory"), r.Stderr)
			assert.Empty(t, cmp.Diff(before, tree(t, dir)))
		})
	}
}

// operandFailure is one way a path operand can fail. It exits 2 for a path refused before any lookup, and 3
// for anything the filesystem answers.
type operandFailure struct {
	name string
	exit int
	// sourceExit is the exit for an operand that names a source.
	sourceExit int
	// says is what standard error holds.
	says string
	// operand returns the failing path, under dir with extension ext.
	operand func(t *testing.T, dir, ext string) string
}

func operandFailures(dirOperand bool) []operandFailure {
	under := func(name string) func(*testing.T, string, string) string {
		return func(_ *testing.T, dir, ext string) string { return filepath.Join(dir, name+ext) }
	}
	dangling := func(target string) func(*testing.T, string, string) string {
		return func(t *testing.T, dir, ext string) string {
			t.Helper()
			link := filepath.Join(dir, "link"+ext)
			symlink(t, target+ext, link)
			if got, err := os.Readlink(link); err != nil || got != target+ext {
				t.Skipf("this host rewrites the link's target to %q (%v)", got, err)
			}
			return link
		}
	}
	plain := func(t *testing.T, dir, ext string) string {
		t.Helper()
		path := filepath.Join(dir, "plain"+ext)
		require.NoError(t, os.WriteFile(path, []byte("x"), 0o600))
		return path
	}
	failures := []operandFailure{
		{"an empty path", cli.ExitUsage, cli.ExitUsage, "path is empty", func(*testing.T, string, string) string { return "" }},
		{"a path that is not UTF-8", cli.ExitRuntime, cli.ExitUsage, "", under("caf\xe9")},
		{"a missing path", cli.ExitRuntime, cli.ExitRuntime, "", under("missing")},
		{"a path under a regular file", cli.ExitRuntime, cli.ExitRuntime, "", func(t *testing.T, dir, ext string) string {
			t.Helper()
			return filepath.Join(plain(t, dir, ".txt"), "x"+ext)
		}},
		{"a dangling link", cli.ExitRuntime, cli.ExitRuntime, "", dangling("missing")},
		{"a dangling link whose target is not UTF-8", cli.ExitRuntime, cli.ExitRuntime, "", dangling("missing-\xff")},
		{"a symbolic link loop", cli.ExitRuntime, cli.ExitRuntime, "", dangling("link")},
	}
	if dirOperand {
		return append(failures, operandFailure{"a regular file", cli.ExitRuntime, cli.ExitRuntime, "", plain})
	}
	return append(failures,
		operandFailure{"a directory", cli.ExitRuntime, cli.ExitRuntime, "", func(t *testing.T, dir, ext string) string {
			t.Helper()
			path := filepath.Join(dir, "adir"+ext)
			require.NoError(t, os.Mkdir(path, 0o750))
			return path
		}},
		operandFailure{"an unreadable file", cli.ExitRuntime, cli.ExitRuntime, "", func(t *testing.T, dir, ext string) string {
			t.Helper()
			if runtime.GOOS == "windows" || os.Geteuid() == 0 {
				t.Skip("this host reads a file of mode 0")
			}
			path := plain(t, dir, ext)
			require.NoError(t, os.Chmod(path, 0))
			return path
		}},
	)
}

// OP marks the operand under test in each command line. The other operands are valid.
func TestExitCodes_EveryPathOperandByFailure(t *testing.T) {
	t.Parallel()
	valid := map[string]string{
		"SCHEMA": "testdata/valid.yammm",
		"DATA":   "testdata/data.json",
		"SNAP":   "testdata/valid_snapshot.ys",
	}
	for _, c := range []struct {
		line   string
		ext    string
		dir    bool
		source bool
	}{
		{"validate OP", ".yammm", false, true},
		{"fmt OP", ".yammm", false, false},
		{"check OP DATA", ".yammm", false, true},
		{"check SCHEMA OP", ".json", false, true},
		{"check SCHEMA DATA OP", ".json", false, true},
		{"gen --to go OP", ".yammm", false, true},
		{"gen --to cypher OP", ".yammm", false, true},
		{"neo4j diff --uri bolt://127.0.0.1:1 OP", ".yammm", false, true},
		{"snapshot save -o OUT OP DATA", ".yammm", false, true},
		{"snapshot save -o OUT SCHEMA OP", ".json", false, true},
		{"snapshot save -o OUT SCHEMA DATA OP", ".json", false, true},
		{"snapshot save -o OUT --into OP SCHEMA DATA", ".ys", false, false},
		{"snapshot info OP", ".ys", false, false},
		{"snapshot info --header-only OP", ".ys", false, false},
		{"snapshot info --dir OP", "", true, false},
		{"snapshot verify OP SNAP", ".yammm", false, true},
		{"snapshot verify SCHEMA OP", ".ys", false, false},
		{"snapshot update-metadata -s k=v OP", ".ys", false, false},
		// The schema imports nothing, so only the root's own judgment can refuse it.
		{"validate --module-root OP SCHEMA", "", true, true},
		{"check --module-root OP SCHEMA DATA", "", true, true},
		{"gen --to go --module-root OP SCHEMA", "", true, true},
		{"gen --to cypher --module-root OP SCHEMA", "", true, true},
		{"snapshot save -o OUT --module-root OP SCHEMA DATA", "", true, true},
		{"snapshot verify --module-root OP SCHEMA SNAP", "", true, true},
	} {
		for _, f := range operandFailures(c.dir) {
			t.Run(c.line+" with "+f.name, func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				fields := maps.Clone(valid)
				fields["OP"] = f.operand(t, dir, c.ext)
				fields["OUT"] = filepath.Join(dir, "out.ys")
				args := strings.Fields(c.line)
				for i, arg := range args {
					if field, ok := fields[arg]; ok {
						args[i] = field
					}
				}
				want := f.exit
				if c.source {
					want = f.sourceExit
				}

				r := clitest.Run(t, args...)

				assert.Equal(t, want, r.Code, r.Stderr)
				require.NotEmpty(t, r.Stderr)
				assert.Contains(t, r.Stderr, f.says)
				if c.source && c.ext == ".yammm" && want == cli.ExitRuntime {
					assert.Contains(t, r.Stderr, "E_LOAD_IO_FAILURE")
				}
				if c.ext == ".json" && f.name == "a directory" {
					assert.Regexp(t, "is a directory|Incorrect function", r.Stderr)
				}
			})
		}
	}
}

func TestCommands_ReadAFileNamedInBytesThatAreNotUTF8(t *testing.T) {
	t.Parallel()
	const name = "f\xe9"
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, name), 0o750); err != nil {
		t.Skipf("this host holds no name in bytes that are not UTF-8: %v", err)
	}
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	if !slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return e.Name() == name }) {
		t.Skip("this host rewrites a name in bytes that are not UTF-8")
	}
	snap, schema, sub := filepath.Join(dir, name+".ys"), filepath.Join(dir, name+".yammm"), filepath.Join(dir, name)
	stored := []byte(readFile(t, "testdata/valid_snapshot.ys"))
	require.NoError(t, os.WriteFile(snap, stored, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(sub, "s.ys"), stored, 0o600))
	require.NoError(t, os.WriteFile(schema, []byte(readFile(t, "testdata/valid.yammm")), 0o600))
	for _, args := range [][]string{
		{"fmt", schema},
		{"snapshot", "info", snap},
		{"snapshot", "info", "--header-only", snap},
		{"snapshot", "info", "--dir", sub},
		{"snapshot", "verify", "testdata/valid.yammm", snap},
	} {
		r := clitest.Run(t, args...)
		assert.Equal(t, cli.ExitOK, r.Code, "%q: %s", args, r.Stderr)
	}
}

// The filesystem answered, whether the host fails to spell the directory or to read the schema through it.
func TestExitCodes_ARemovedWorkingDirectoryIsARuntimeFailure(t *testing.T) {
	gone := filepath.Join(t.TempDir(), "gone")
	require.NoError(t, os.Mkdir(gone, 0o750))
	t.Chdir(gone)
	if err := os.Remove(gone); err != nil {
		t.Skipf("this host cannot remove the working directory: %v", err)
	}
	r := clitest.Run(t, "validate", "s.yammm")
	assert.Equal(t, cli.ExitRuntime, r.Code, r.Stderr)
}

func TestCheckOperand_CarriesLocationsSentinel(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		err  error
		want error
	}{
		{"an empty operand", cli.CheckOperand("snapshot file", ""), location.ErrEmptyPath},
		{"an empty source", cli.CheckSourceOperand("data file", ""), location.ErrEmptyPath},
		{"a source that is not UTF-8", cli.CheckSourceOperand("data file", "x\xff.json"), location.ErrInvalidUTF8Path},
	} {
		require.ErrorIs(t, c.err, c.want, c.name)
		assert.Equal(t, cli.ExitUsage, cli.ExitForError(c.err), c.name)
	}
	require.NoError(t, cli.CheckOperand("snapshot file", "x\xff.ys"))
	// The resolver judges UTF-8 after it takes ".." on the text, so the operand check must too.
	require.NoError(t, cli.CheckSourceOperand("data file", "x\xff/../a.json"))
}
