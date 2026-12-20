package fmtcmd_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/cli/clitest"
	"github.com/simon-lentz/yammm/internal/cli/root"
	"github.com/simon-lentz/yammm/schema"
)

const (
	// unformatted holds the schema of canonical, spaced otherwise.
	unformatted = "testdata/unformatted.yammm"
	canonical   = "../testdata/valid.yammm"

	// syntaxError does not match the grammar at line 2.
	syntaxError = "schema \"test\"\ntype {\n"
)

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(data)
}

func TestFmt_EachFlagOverSeveralFiles(t *testing.T) {
	t.Parallel()
	before, after := readFile(t, unformatted), readFile(t, canonical)
	for _, tt := range []struct {
		name   string
		flags  []string
		prints bool
		lists  bool
		writes bool
	}{
		{name: "no flag", prints: true},
		{name: "-l", flags: []string{"-l"}, lists: true},
		{name: "--write", flags: []string{"--write"}, writes: true},
		{name: "-l -w", flags: []string{"-l", "-w"}, lists: true, writes: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			first, formatted, last := clitest.CopyFile(t, unformatted), clitest.CopyFile(t, canonical), clitest.CopyFile(t, unformatted)
			r := clitest.Run(t, slices.Concat([]string{"fmt"}, tt.flags, []string{first, formatted, last})...)
			assert.Equal(t, cli.ExitOK, r.Code)
			assert.Empty(t, r.Stderr)

			var stdout string
			if tt.prints {
				stdout = strings.Repeat(after, 3)
			}
			if tt.lists {
				stdout = first + "\n" + last + "\n"
			}
			assert.Equal(t, stdout, r.Stdout)

			left := before
			if tt.writes {
				left = after
			}
			assert.Equal(t, left, readFile(t, first))
			assert.Equal(t, after, readFile(t, formatted))
			assert.Equal(t, left, readFile(t, last))
		})
	}
}

// The formatter makes each CR LF one LF and never converts back.
func TestFmt_ComparesTheBytesOfAFileWithItsCanonicalForm(t *testing.T) {
	t.Parallel()
	formatted := readFile(t, canonical)
	for _, tt := range []struct{ name, src, want string }{
		{"CR LF line endings", strings.ReplaceAll(formatted, "\n", "\r\n"), formatted},
		{"a canonical form of the same length", "schema \"s\"\n\ntype A{\n\tid String primary \n}\n", "schema \"s\"\n\ntype A {\n\tid String primary\n}\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := clitest.WriteFile(t, "s.yammm", tt.src)
			r := clitest.Run(t, "fmt", "-l", path)
			assert.Equal(t, cli.ExitOK, r.Code, r.Stderr)
			assert.Equal(t, path+"\n", r.Stdout)

			r = clitest.Run(t, "fmt", "-w", path)
			assert.Equal(t, cli.ExitOK, r.Code, r.Stderr)
			assert.Equal(t, tt.want, readFile(t, path))
		})
	}
}

func TestFmt_WriteLeavesACanonicalFileUntouched(t *testing.T) {
	t.Parallel()
	path := clitest.CopyFile(t, canonical)
	old := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)
	require.NoError(t, os.Chtimes(path, old, old))
	r := clitest.Run(t, "fmt", "--write", path)
	assert.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.True(t, info.ModTime().Equal(old), "the modification time is %v", info.ModTime())
}

// The canonical form of each schema here is easy to get wrong.
func TestFmt_KeepsWhatASchemaMeans(t *testing.T) {
	t.Parallel()
	roundtrip := filepath.Join("..", "..", "format", "testdata", "roundtrip")
	hash := func(t *testing.T, src string) string {
		t.Helper()
		s, err := schema.LoadString(t.Context(), src, "s.yammm")
		require.NoError(t, err, src)
		return schema.StructuralHash(s)
	}
	for name, src := range map[string]string{
		"an enum value on the opening line": readFile(t, filepath.Join(roundtrip, "enum_value_on_opening_line.yammm")),
		"a logical operator with no space around it": strings.ReplaceAll(
			readFile(t, filepath.Join(roundtrip, "logical_op_in_trailing_comment.yammm")), " && ", "&&"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := clitest.WriteFile(t, "s.yammm", src)
			printed := clitest.Run(t, "fmt", path)
			require.Equal(t, cli.ExitOK, printed.Code, printed.Stderr)
			assert.Equal(t, hash(t, src), hash(t, printed.Stdout), printed.Stdout)

			r := clitest.Run(t, "fmt", "-l", path)
			assert.Equal(t, cli.ExitOK, r.Code, r.Stderr)
			assert.Equal(t, src, readFile(t, path))

			r = clitest.Run(t, "fmt", "--write", path)
			assert.Equal(t, cli.ExitOK, r.Code, r.Stderr)
			assert.Equal(t, printed.Stdout, readFile(t, path))
		})
	}
}

// An escape sequence and a newline in a name are written escaped, on one line.
func TestFmt_AListedNameActsOnNoTerminal(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows refuses a control character in a file name")
	}
	path := clitest.WriteFile(t, "d\x1b[2J\nx.yammm", readFile(t, unformatted))
	r := clitest.Run(t, "fmt", "-l", path)
	assert.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Equal(t, filepath.Join(filepath.Dir(path), "d␛[2J␊x.yammm")+"\n", r.Stdout)
}

func TestFmt_AnUnreadableFileDoesNotStopTheList(t *testing.T) {
	t.Parallel()
	missing := filepath.Join(t.TempDir(), "absent.yammm")
	path := clitest.CopyFile(t, unformatted)
	r := clitest.Run(t, "fmt", "-l", missing, path)
	assert.Equal(t, cli.ExitRuntime, r.Code)
	assert.Equal(t, path+"\n", r.Stdout)
	assert.Contains(t, r.Stderr, "absent.yammm")
}

func TestFmt_WriteNamesEveryFileItRefuses(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root ignores the write bit")
	}
	missing := filepath.Join(t.TempDir(), "gone.yammm")
	readOnly := clitest.WriteFile(t, "readonly.yammm", readFile(t, unformatted))
	require.NoError(t, os.Chmod(readOnly, 0o400))
	r := clitest.Run(t, "fmt", "-w", missing, readOnly)
	assert.Equal(t, cli.ExitRuntime, r.Code)
	assert.Contains(t, r.Stderr, "gone.yammm")
	assert.Contains(t, r.Stderr, "readonly.yammm")
}

func TestFmt_RefusesACheckFlag(t *testing.T) {
	t.Parallel()
	r := clitest.Run(t, "fmt", "--check", canonical)
	assert.Equal(t, cli.ExitUsage, r.Code)
	assert.Equal(t, "error: unknown flag: --check\n", r.Stderr)
}

func TestFmt_ASyntaxErrorIsAPositionedDiagnostic(t *testing.T) {
	t.Parallel()
	path := clitest.WriteFile(t, "broken.yammm", "schema \"test\"\ntype Person {\n\n")
	r := clitest.Run(t, "fmt", "-l", path)
	assert.Equal(t, cli.ExitValidation, r.Code)
	assert.Contains(t, r.Stderr, "broken.yammm:4:1: error[E_SYNTAX]")

	r = clitest.Run(t, "--json", "fmt", "-l", path)
	assert.Equal(t, cli.ExitValidation, r.Code)
	issues := r.Issues(t)
	require.Equal(t, []string{"E_SYNTAX"}, clitest.Codes(issues))
	require.NotNil(t, issues[0].Span)
	assert.Equal(t, "broken.yammm", filepath.Base(issues[0].Span.Source))
	assert.Equal(t, 4, issues[0].Span.Start.Line)
}

func TestFmt_ASyntaxErrorPrecedesTheNextFilesOutput(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	code := root.Run(t.Context(), clitest.Version, []string{"fmt", clitest.WriteFile(t, "broken.yammm", syntaxError), unformatted}, &out, &out)
	assert.Equal(t, cli.ExitValidation, code)
	first, found := strings.CutSuffix(out.String(), readFile(t, canonical))
	require.True(t, found, out.String())
	assert.Contains(t, first, "error[E_SYNTAX]")
}

// The formatter parses the text with each CR LF made one LF, and the offset must be the file's own.
func TestFmt_ASyntaxDiagnosticHoldsTheFilesByteOffsets(t *testing.T) {
	t.Parallel()
	src := "schema \"s\"\r\n\r\ntype T {\r\n\tid String primary\r\n\te Enum[\"a\", \"\\xZZ\"]\r\n}\r\n"
	path := clitest.WriteFile(t, "crlf.yammm", src)
	validated := clitest.Run(t, "validate", "--json", path).Issues(t)
	require.Len(t, validated, 1)
	require.NotNil(t, validated[0].Span)
	assert.Equal(t, strings.Index(src, `"\xZZ"`), validated[0].Span.Start.Offset)

	formatted := clitest.Run(t, "fmt", "--json", path).Issues(t)
	require.Len(t, formatted, 1)
	assert.Equal(t, validated[0].Span, formatted[0].Span)
}

// A path that resolves to no identity is named by its quoted spelling.
func TestFmt_PositionsASyntaxErrorInAFileNoIdentityNames(t *testing.T) {
	t.Parallel()
	paths := map[string]string{}
	if runtime.GOOS == "darwin" {
		paths["a path that resolves past PATH_MAX"] = pastPathMax(t)
	}
	if p := filepath.Join(t.TempDir(), "\xff.yammm"); os.WriteFile(p, []byte(syntaxError), 0o600) == nil {
		if _, err := os.Stat(p); err == nil {
			paths["a name that is not valid UTF-8"] = p
		}
	}
	if len(paths) == 0 {
		t.Skip("this host makes no path that resolves to no identity")
	}
	for name, path := range paths {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := clitest.Run(t, "fmt", path)
			assert.Equal(t, cli.ExitValidation, r.Code)
			assert.Contains(t, r.Stderr, strconv.Quote(path)+":2:")
			assert.Contains(t, r.Stderr, "E_SYNTAX")

			r = clitest.Run(t, "--json", "fmt", path)
			assert.Equal(t, cli.ExitValidation, r.Code)
			issues := r.Issues(t)
			require.Equal(t, []string{"E_SYNTAX"}, clitest.Codes(issues))
			require.NotNil(t, issues[0].Span)
			assert.Equal(t, strconv.Quote(path), issues[0].Span.Source)
			assert.Equal(t, 2, issues[0].Span.Start.Line)
		})
	}
}

// pastPathMax returns base/hop/hop/bad.yammm, which the kernel reads and whose resolved form exceeds darwin's
// PATH_MAX. darwin refuses a mkdir by a path that long, so the tree is built through a directory descriptor.
func pastPathMax(t *testing.T) string {
	t.Helper()
	base := t.TempDir()
	chain := filepath.Join(slices.Repeat([]string{strings.Repeat("d", 200)}, 4)...)
	dir, err := os.OpenRoot(base)
	require.NoError(t, err)
	defer dir.Close()
	require.NoError(t, dir.MkdirAll(filepath.Join(chain, chain), 0o750))
	require.NoError(t, dir.Symlink(chain, "hop"))
	require.NoError(t, dir.Symlink(chain, filepath.Join(chain, "hop")))
	require.NoError(t, dir.WriteFile(filepath.Join(chain, chain, "bad.yammm"), []byte(syntaxError), 0o600))
	path := filepath.Join(base, "hop", "hop", "bad.yammm")
	_, err = os.Stat(path)
	require.NoError(t, err)
	return path
}

func TestFmt_JudgesEveryOperandBeforeFormattingAny(t *testing.T) {
	t.Parallel()
	const unformatted = "schema  \"A\"\n"
	dir := t.TempDir()
	plain, streamed := filepath.Join(dir, "a.yammm"), filepath.Join(dir, "b.yammm")
	for _, path := range []string{plain, streamed} {
		require.NoError(t, os.WriteFile(path, []byte(unformatted), 0o600))
	}
	check := func(code int, says string, operands ...string) {
		r := clitest.Run(t, append([]string{"fmt", "-w"}, operands...)...)
		assert.Equal(t, code, r.Code, r.Stderr)
		assert.Contains(t, r.Stderr, says)
		for _, path := range []string{plain, streamed} {
			content, err := os.ReadFile(path)
			require.NoError(t, err)
			assert.Equal(t, unformatted, string(content), filepath.Base(path))
		}
	}
	check(cli.ExitUsage, "path is empty", plain, "")

	if runtime.GOOS == "windows" {
		t.Skip("Windows has no descriptor path")
	}
	f, err := os.OpenFile(streamed, os.O_RDWR, 0)
	require.NoError(t, err)
	defer f.Close()
	check(cli.ExitRuntime, "names a stream", fmt.Sprintf("/dev/fd/%d", f.Fd()), plain)
}

// The shell's working directory is a link, so the process spells it apart from the file's identity.
func TestFmt_LocationsAreRelativeToALinkedWorkingDirectory(t *testing.T) {
	base := t.TempDir()
	real, link := filepath.Join(base, "real"), filepath.Join(base, "ln")
	require.NoError(t, os.Mkdir(real, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(real, "bad.yammm"),
		[]byte("schema \"f\"\n\ntype T {\n\tid String primary\n\tname String {\n}\n"), 0o600))
	if err := os.Symlink("real", link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	t.Chdir(link)

	r := clitest.Run(t, "fmt", "bad.yammm")
	assert.Equal(t, cli.ExitValidation, r.Code)
	assert.True(t, strings.HasPrefix(r.Stderr, "bad.yammm:5:"), r.Stderr)
}
