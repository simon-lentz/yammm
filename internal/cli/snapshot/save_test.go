package snapshot_test

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/cli/clitest"
	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/location"
)

// A refusal that came after a read would exit 3 for a path that does not exist.
func TestSave_RefusesItsFlagsBeforeAnyRead(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	base := clitest.CopyFile(t, validSnapshot)
	before := readFile(t, base)
	out := filepath.Join(dir, "out.ys")
	missing := filepath.Join(dir, "missing")

	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"no output and no merged file", []string{validSchema, peopleData}, "either --output or --into is required"},
		{"an empty output", []string{"-o", "", validSchema, peopleData}, `resolve output file "": location: path is empty`},
		{"an empty output beside a merged file", []string{"--into", base, "-o", "", validSchema, carolData}, `resolve output file "": location: path is empty`},
		{"an empty output and no file that exists", []string{"--into", missing + ".ys", "-o", "", missing + ".yammm", missing + ".json"}, `resolve output file "": location: path is empty`},
		{"an empty merged file", []string{"--into", "", validSchema, peopleData}, `resolve snapshot file "": location: path is empty`},
		{"a metadata key that is not UTF-8", []string{"-m", "k\xff=v", "-o", out, validSchema, peopleData}, `invalid metadata "k\xff=v": key is not valid UTF-8`},
		{"a metadata value that is not UTF-8", []string{"-m", "k=\xff", "-o", out, validSchema, peopleData}, `invalid metadata "k=\xff": value is not valid UTF-8`},
		{"bad metadata beside no schema", []string{"-m", "k=\xff", "-o", out, missing + ".yammm", peopleData}, `invalid metadata "k=\xff": value is not valid UTF-8`},
		{"empty metadata", []string{"-m", "", "-o", out, validSchema, peopleData}, `invalid metadata "": expected key=value format`},
		{"an empty metadata key", []string{"-m", "=v", "-o", out, validSchema, peopleData}, `invalid metadata "=v": key must not be empty`},
		{"a repeated metadata key", []string{"-m", "k=1", "-m", "k=2", "-o", out, validSchema, peopleData}, `metadata key "k" is given more than once`},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := clitest.Run(t, append([]string{"snapshot", "save"}, c.args...)...)
			assert.Equal(t, cli.ExitUsage, r.Code)
			assert.Empty(t, r.Stdout)
			assert.Equal(t, "error: "+c.want+"\n", r.Stderr)
			assert.NoFileExists(t, out)
			assert.Equal(t, before, readFile(t, base))
		})
	}
}

func TestSave_InvalidDataWritesNothing(t *testing.T) {
	t.Parallel()
	out := filepath.Join(t.TempDir(), "out.ys")
	data := clitest.WriteFile(t, "bad.json", `{"Person": [{"id": "x"}]}`)
	r := clitest.Run(t, "snapshot", "save", validSchema, data, "-o", out)
	assert.Equal(t, cli.ExitValidation, r.Code, r.Stderr)
	assert.NoFileExists(t, out)
}

func TestSave_TimestampWritesWholeSecondsInUTC(t *testing.T) {
	t.Parallel()
	before := time.Now().UTC().Truncate(time.Second)
	doc := readFile(t, clitest.Save(t, "--timestamp", validSchema, peopleData))
	after := time.Now().UTC()

	m := regexp.MustCompile(`"created_at":"(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ)"`).FindStringSubmatch(doc)
	require.NotNil(t, m, doc)
	stamp, err := time.Parse(time.RFC3339, m[1])
	require.NoError(t, err)
	assert.False(t, stamp.Before(before), "%s is before %s", stamp, before)
	assert.False(t, stamp.After(after), "%s is after %s", stamp, after)
}

func TestSave_StoresAMetadataValueAsTyped(t *testing.T) {
	t.Parallel()
	path := clitest.Save(t, "-m", "k=a\r\nb", validSchema, peopleData)
	assert.Equal(t, map[string]string{"k": "a\r\nb"}, statFile(t, path).Metadata)
}

// foreignStamp has a fraction and an offset, which --timestamp never writes.
const (
	foreignStamp  = "2020-02-02T02:02:02.020202+02:00"
	foreignHeader = `"created_at":"` + foreignStamp + `","metadata":{"env":"prod","owner":"simon"}`
)

func TestSave_IntoCarriesTheHeaderForward(t *testing.T) {
	t.Parallel()
	base := sealedWith(t, foreignHeader)
	r := clitest.Run(t, "snapshot", "save", validSchema, carolData, "--into", base)
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)

	info := statFile(t, base)
	assert.Equal(t, 3, info.TotalInstances)
	assert.Contains(t, readFile(t, base), `"created_at":"`+foreignStamp+`"`)
	assert.Equal(t, map[string]string{"env": "prod", "owner": "simon"}, info.Metadata)
}

func TestSave_AFlagOverridesTheHeaderIntoCarries(t *testing.T) {
	t.Parallel()
	base := sealedWith(t, foreignHeader)
	before := time.Now().UTC().Truncate(time.Second)
	r := clitest.Run(t, "snapshot", "save", "--timestamp", "-m", "env=staging", validSchema, carolData, "--into", base)
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)

	info := statFile(t, base)
	assert.False(t, info.CreatedAt.Before(before), "created_at %s is before the save", info.CreatedAt)
	assert.Equal(t, map[string]string{"env": "staging", "owner": "simon"}, info.Metadata)
}

func TestSave_IntoMergesEveryType(t *testing.T) {
	t.Parallel()
	dir := writeDir(t, map[string]string{
		"two.yammm": `schema "two"

type Person {
	id String primary
}

type Company {
	id String primary
}
`,
		"people.json":    `{"Person": [{"id": "alice"}, {"id": "bob"}]}`,
		"companies.json": `{"Company": [{"id": "acme"}]}`,
	})
	schemaPath := filepath.Join(dir, "two.yammm")
	base := clitest.Save(t, schemaPath, filepath.Join(dir, "people.json"))
	r := clitest.Run(t, "snapshot", "save", schemaPath, filepath.Join(dir, "companies.json"), "--into", base)
	assert.Equal(t, clitest.Result{Code: cli.ExitOK}, r)

	info := statFile(t, base)
	assert.Equal(t, 3, info.TotalInstances)
	assert.Len(t, info.Types, 2)
}

func TestSave_IntoRefusesADocumentItCannotMerge(t *testing.T) {
	t.Parallel()
	valid := readFile(t, validSnapshot)
	for _, c := range []struct {
		name, schema, base string
		want               []string
	}{
		{"malformed", validSchema, "{}", []string{"E_SNAPSHOT_MALFORMED"}},
		{"of another schema", "../testdata/county.yammm", valid, []string{"E_SNAPSHOT_INCOMPATIBLE_SCHEMA", "E_SNAPSHOT_UNKNOWN_TYPE"}},
		{"edited after its save", validSchema, replaceIn(t, valid, `"alice"`, `"alicX"`), []string{"E_SNAPSHOT_INTEGRITY_MISMATCH"}},
		{"of an unsupported hash algorithm", validSchema, readFile(t, hashAlgoSnapshot), []string{"E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			base := clitest.WriteFile(t, "base.ys", c.base)
			r := clitest.Run(t, "snapshot", "save", "--json", c.schema, carolData, "--into", base)
			assert.Equal(t, cli.ExitValidation, r.Code)
			assert.Equal(t, c.want, clitest.Codes(r.Issues(t)))
			assert.Equal(t, c.base, readFile(t, base))
		})
	}
}

func TestSave_IntoNamesTheFileItRefuses(t *testing.T) {
	t.Parallel()
	bad := clitest.WriteFile(t, "bad.ys", "{}")
	out := filepath.Join(t.TempDir(), "out.ys")
	assertRefusesFile(t, "E_SNAPSHOT_MALFORMED", "/", "bad.ys", "snapshot", "save", validSchema, peopleData, "--into", bad, "-o", out)
}

// The warning states that a snapshot was written, so a failed write draws none.
func TestSave_WarnsOfAWrittenFileNoScanFinds(t *testing.T) {
	t.Parallel()
	dir := writeDir(t, map[string]string{"file": ""})
	for _, c := range []struct {
		name, out string
		code      int
		want      string
	}{
		{"a .ys file", "made.ys", cli.ExitOK, ""},
		{"a file of another extension", "made.dat", cli.ExitOK, "/made.dat: warning[W_SNAPSHOT_PATH_EXTENSION]: "},
		// A parent that is a regular file fails the write on every host and for root.
		{"a write that fails", filepath.Join("file", "made.dat"), cli.ExitRuntime, "error: write output: "},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := clitest.Run(t, "snapshot", "save", "-o", filepath.Join(dir, c.out), validSchema, peopleData)
			assert.Equal(t, c.code, r.Code)
			assert.Contains(t, r.Stderr, c.want)
			if c.want == "" {
				assert.Empty(t, r.Stderr)
			}
			if c.code != cli.ExitOK {
				assert.NotContains(t, r.Stderr, "W_SNAPSHOT_PATH_EXTENSION")
			}
		})
	}
}

// --into alone names the output, so --output is not always required.
func TestSave_TheHelpStatesWhatIntoDoes(t *testing.T) {
	t.Parallel()
	r := clitest.Run(t, "snapshot", "save", "--help")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Regexp(t, `--output string .*--into`, r.Stdout)
	assert.NotRegexp(t, `--output .*\(required\)`, r.Stdout)
	assert.Contains(t, r.Stdout, "refuses a record whose key\nthat snapshot holds.")
	assert.Contains(t, r.Stdout, "by --into, which\nkeeps the one its file holds.")
}

var sourceNameMember = regexp.MustCompile(`"source_name":"([^"]*)"`)

// Each case saves the same files in two directories, so a name that holds either directory fails it.
func TestSave_NamesADataFileByItsPathFromTheModuleRoot(t *testing.T) {
	t.Parallel()
	schematest.RequireNoModuleRoot(t)
	for _, c := range []struct {
		name         string
		schema, data string
		files        []string // empty files beside them
		link         string   // the name of a link to data that the command is given
		want         string
	}{
		{name: "beside the schema", schema: "s.yammm", data: "d.json", want: "d.json"},
		{name: "in a directory under the root", schema: "s.yammm", data: "in/d.json", want: "in/d.json"},
		{name: "outside the root", schema: "schemas/s.yammm", data: "in/d.json", want: "../in/d.json"},
		{name: "under a root above the schema", schema: "schemas/s.yammm", data: "in/d.json", files: []string{"yammm.mod"}, want: "in/d.json"},
		{name: "through a link", schema: "s.yammm", data: "in/d.json", link: "l.json", want: "in/d.json"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var saved []string
			for range 2 {
				dir := t.TempDir()
				write := func(name, content string) string {
					path := filepath.Join(dir, filepath.FromSlash(name))
					require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
					require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
					return path
				}
				schema := write(c.schema, readFile(t, validSchema))
				data := write(c.data, readFile(t, peopleData))
				for _, name := range c.files {
					write(name, "")
				}
				if c.link != "" {
					link := filepath.Join(dir, c.link)
					symlinkOrSkip(t, data, link)
					data = link
				}
				saved = append(saved, readFile(t, clitest.Save(t, schema, data)))
			}
			names := sourceNameMember.FindAllStringSubmatch(saved[0], -1)
			require.NotEmpty(t, names, saved[0])
			for _, name := range names {
				assert.Equal(t, c.want, name[1])
			}
			assert.Equal(t, saved[0], saved[1])
		})
	}
}

func TestSave_IntoNamesTheFileOfTheRecordItHolds(t *testing.T) {
	t.Parallel()
	schematest.RequireNoModuleRoot(t)
	dir := writeDir(t, map[string]string{
		"s.yammm": readFile(t, validSchema), "old.json": readFile(t, peopleData), "new.json": readFile(t, peopleData),
	})
	schema, data := filepath.Join(dir, "s.yammm"), filepath.Join(dir, "new.json")
	base := clitest.Save(t, schema, filepath.Join(dir, "old.json"))
	args := []string{"snapshot", "save", "--into", base, schema, data, "--json"}

	issues := clitest.Run(t, args...).Issues(t)
	require.NotEmpty(t, issues)
	want, err := location.SourceIDFromPath(data)
	require.NoError(t, err)
	for _, issue := range issues {
		require.NotNil(t, issue.Span)
		assert.Equal(t, want.String(), issue.Span.Source)
		assert.Equal(t, "new.json", issue.SourceName)
		require.Len(t, issue.Related, 1)
		assert.Equal(t, "old.json", issue.Related[0].SourceName)
	}
}

// A scan finds a link by its own name or by any name the write passes through. A .ys name that reaches no
// regular file is skipped, so it warns too.
func TestSave_WarnsOnTheExtensionOfTheFileWritten(t *testing.T) {
	t.Parallel()
	type links map[string]string
	for _, c := range []struct {
		name, out, written string
		links              links
		warns              bool
	}{
		{name: "a parent element after the name", out: "out.ys/x/..", written: "out.ys"},
		{name: "a parent element before the name", out: "out/../out.ys", written: "out.ys"},
		{name: "the extension on a cancelled element", out: "out.ys/../out", written: "out", warns: true},
		{name: "a link to the extension", out: "lnk", written: "real.ys", links: links{"lnk": "real.ys"}},
		{name: "a link with the extension", out: "lnk.ys", written: "real", links: links{"lnk.ys": "real"}},
		{name: "a link without it", out: "lnk", written: "real", links: links{"lnk": "real"}, warns: true},
		{name: "a chain through it", out: "a", written: "c", links: links{"a": "b.ys", "b.ys": "c"}},
		{name: "a chain through it in another directory", out: "a", written: "c", links: links{"a": "sub/b.ys", "sub/b.ys": "../c"}},
		{name: "a chain without it", out: "a", written: "c", links: links{"a": "b", "b": "c"}, warns: true},
		{name: "a link to a device", out: "null.ys", links: links{"null.ys": os.DevNull}, warns: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if c.written == "" && runtime.GOOS == "windows" {
				t.Skip("a symlink cannot name NUL")
			}
			dir := t.TempDir()
			require.NoError(t, os.Mkdir(filepath.Join(dir, "sub"), 0o700))
			for link, target := range c.links {
				symlinkOrSkip(t, filepath.FromSlash(target), filepath.Join(dir, link))
			}
			out := dir + string(filepath.Separator) + filepath.FromSlash(c.out)
			r := clitest.Run(t, "snapshot", "save", "--json", validSchema, peopleData, "-o", out)
			require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
			if c.written != "" {
				assert.FileExists(t, filepath.Join(dir, c.written))
			}
			want := []string{}
			if c.warns {
				want = append(want, "W_SNAPSHOT_PATH_EXTENSION")
			}
			assert.Equal(t, want, clitest.Codes(r.Issues(t)))
		})
	}
}

// Text names the file relative to the schema's root, JSON places the warning as a read's issues are placed,
// and the message quotes the path as typed.
func TestSave_NamesTheOutputUnderTheRootRelatively(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, label string
		out         func(t *testing.T, dir string) string
	}{
		{"as given", "out.dat", func(_ *testing.T, dir string) string { return filepath.Join(dir, "out.dat") }},
		{"with a parent element", "out.dat", func(_ *testing.T, dir string) string {
			sep := string(filepath.Separator)
			return dir + sep + "Sub" + sep + ".." + sep + "out.dat"
		}},
		{"through a linked directory", "out.dat", func(t *testing.T, dir string) string {
			t.Helper()
			alias := filepath.Join(t.TempDir(), "alias")
			symlinkOrSkip(t, dir, alias)
			return filepath.Join(alias, "out.dat")
		}},
		{"as a link to the file", "out.dat", func(t *testing.T, dir string) string {
			t.Helper()
			link := filepath.Join(dir, "lnk.dat")
			symlinkOrSkip(t, "out.dat", link)
			return link
		}},
		{"in another case", "Sub/out.dat", func(t *testing.T, dir string) string {
			t.Helper()
			if _, err := os.Stat(filepath.Join(dir, "SUB")); err != nil {
				t.Skip("the volume tells case apart")
			}
			return filepath.Join(dir, "SUB", "out.dat")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			schema := clitest.CopyFile(t, validSchema)
			dir := filepath.Dir(schema)
			require.NoError(t, os.Mkdir(filepath.Join(dir, "Sub"), 0o700))
			out := c.out(t, dir)
			args := []string{"snapshot", "save", schema, peopleData, "-o", out}

			r := clitest.Run(t, args...)
			require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
			assert.True(t, strings.HasPrefix(r.Stderr, c.label+": warning[W_SNAPSHOT_PATH_EXTENSION]"), r.Stderr)
			assert.Contains(t, r.Stderr, "output path "+strconv.Quote(out)+" reaches no file")

			want, err := location.SourceIDFromPath(out)
			require.NoError(t, err)
			issues := clitest.Run(t, append(args, "--json")...).Issues(t)
			require.Len(t, issues, 1)
			require.NotNil(t, issues[0].Span)
			assert.Equal(t, want.String(), issues[0].Span.Source)
			assert.Empty(t, issues[0].SourceName)
		})
	}
}
