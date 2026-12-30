package cli_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/cli/clitest"
	"github.com/simon-lentz/yammm/internal/module"
	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

// The load's sources reach the sink, so a failed load renders its excerpt as on a terminal.
func TestLoadSchema_AFailedLoadShowsItsExcerpt(t *testing.T) {
	t.Parallel()
	for _, flags := range [][]string{nil, {"--module-root", "testdata"}} {
		cmd := &cobra.Command{}
		cli.RegisterModuleRootFlag(cmd)
		require.NoError(t, cmd.ParseFlags(flags))
		cmd.SetContext(t.Context())
		var out strings.Builder
		sink := cli.NewDiagnosticSink(&out, cli.FormatText, true, true)
		_, err := cli.LoadSchema(cmd, sink, "testdata/invalid.yammm")
		assert.Equal(t, cli.ExitValidation, cli.ExitForError(sink.Close(err)), "flags %v", flags)
		assert.Contains(t, out.String(), "E_UNKNOWN_TYPE", "flags %v", flags)
		assert.Contains(t, out.String(), "\n4 | \tid UnknownType primary\n", "flags %v", flags)
	}
}

// A location is relative to the directory the module root names, whatever links or case the typed paths hold.
func TestLoadSchema_LocationsAreRelativeToTheModuleRoot(t *testing.T) {
	t.Parallel()
	schematest.RequireNoModuleRoot(t)
	content, err := os.ReadFile("testdata/invalid.yammm")
	require.NoError(t, err)
	validate := []string{"validate"}
	for _, c := range []struct {
		name    string
		command []string
		file    string // where the schema is, under the case's own directory, as every path here
		marker  string // the directory that holds a yammm.mod
		link    string
		target  string
		root    string // the --module-root typed, "" for none
		typed   string // the schema operand typed, "" for file
		folds   bool   // whether the paths name file on a case-folding filesystem alone
		want    string
	}{
		{name: "a plain directory", command: validate, file: "plain/bad.yammm", want: "bad.yammm"},
		{
			name: "a discovered root", command: validate, file: "proj/sub/bad.yammm", marker: "proj", want: "sub/bad.yammm",
		},
		{name: "a --module-root above the schema", command: validate, file: "proj/sub/bad.yammm", root: "proj", want: "sub/bad.yammm"},
		{
			name: "a schema reached through a symlinked file", command: validate, file: "real/bad.yammm",
			link: "other.yammm", target: "real/bad.yammm", typed: "other.yammm", want: "bad.yammm",
		},
		{name: "a directory with a decomposed name", command: validate, file: "cafe\u0301/bad.yammm", want: "bad.yammm"},
		{
			name: "a decomposed name as --module-root", command: validate, file: "cafe\u0301/bad.yammm", root: "cafe\u0301", want: "bad.yammm",
		},
		{
			name: "a --module-root typed in another case", command: validate, file: "Proj/bad.yammm", root: "proj", folds: true, want: "bad.yammm",
		},
		{
			name: "both paths typed in another case", command: validate, file: "real/bad.yammm",
			root: "REAL", typed: "REAL/bad.yammm", folds: true, want: "bad.yammm",
		},
		{
			name: "both paths typed through a link", command: validate, file: "real/bad.yammm",
			link: "ln", target: "real", root: "ln", typed: "ln/bad.yammm", want: "bad.yammm",
		},
		{
			name: "gen, both paths typed through a link", command: []string{"gen", "--to", "go"}, file: "real/bad.yammm",
			link: "ln", target: "real", root: "ln", typed: "ln/bad.yammm", want: "bad.yammm",
		},
		{
			name: "neo4j diff", command: []string{"neo4j", "diff", "--uri", "bolt://localhost:7687"}, file: "plain/bad.yammm", want: "bad.yammm",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			base := t.TempDir()
			if c.folds && !yammmtest.CaseFoldingFilesystem(t, base) {
				t.Skip("the filesystem is case-sensitive, so two spellings name two directories")
			}
			file := filepath.Join(base, c.file)
			require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o750))
			require.NoError(t, os.WriteFile(file, content, 0o600))
			if c.marker != "" {
				require.NoError(t, os.WriteFile(filepath.Join(base, c.marker, module.Marker), nil, 0o600))
			}
			if c.link != "" {
				if err := os.Symlink(filepath.FromSlash(c.target), filepath.Join(base, c.link)); err != nil {
					t.Skipf("symlinks unavailable: %v", err)
				}
			}
			args := c.command
			if c.root != "" {
				args = append(slices.Clip(args), "--module-root", filepath.Join(base, c.root))
			}
			typed := file
			if c.typed != "" {
				typed = filepath.Join(base, c.typed)
			}

			r := clitest.Run(t, append(slices.Clip(args), typed)...)
			assert.Equal(t, cli.ExitValidation, r.Code)
			assert.True(t, strings.HasPrefix(r.Stderr, c.want+":4:5: error[E_UNKNOWN_TYPE]: "), r.Stderr)
			onDisk, err := yammmtest.DiskSpelling(base)
			require.NoError(t, err)
			assert.NotContains(t, r.Stderr, onDisk)
		})
	}
}

func TestLoadSchema_NamesTheOperandAsTyped(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, "d"), 0o750))
	t.Chdir(dir)
	for _, c := range []struct{ command, want string }{
		{"validate d/", `schema path "d/"`},
		{"check d/ x.json", `schema path "d/"`},
		{"--json validate d/", `schema path \"d/\"`},
	} {
		r := clitest.Run(t, strings.Fields(c.command)...)
		assert.Equal(t, cli.ExitRuntime, r.Code, c.command)
		assert.Contains(t, r.Stderr, c.want, c.command)
	}
}

func TestLoadSchema_NamesARootThatIsNotUTF8Once(t *testing.T) {
	t.Parallel()
	r := clitest.Run(t, "validate", "--module-root", "r\xff", "testdata/valid.yammm")
	assert.Equal(t, cli.ExitUsage, r.Code)
	assert.Equal(t, 1, strings.Count(r.Stderr, `"r\xff"`), r.Stderr)
}

// W_ANNOTATION_SHADOWED is the only guard against a subtype that drops an inherited @writeOnce, so a load that
// succeeds reports it, and so does a command that fails after the load.
func TestLoadSchema_AWarningReachesStandardErrorOnEveryPath(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.json")
	empty := filepath.Join(dir, "empty.json")
	require.NoError(t, os.WriteFile(empty, []byte("{}"), 0o600))
	for name, c := range map[string]struct {
		args []string
		want int
	}{
		"validate":                       {[]string{"validate", shadowedSchema}, cli.ExitOK},
		"gen --to cypher":                {[]string{"gen", "--to", "cypher", shadowedSchema}, cli.ExitOK},
		"gen --to md":                    {[]string{"gen", "--to", "md", shadowedSchema}, cli.ExitOK},
		"check, an unreadable data file": {[]string{"check", shadowedSchema, missing}, cli.ExitRuntime},
		"snapshot save, an unreadable second data file": {[]string{"snapshot", "save", "-o", filepath.Join(dir, "out.ys"), shadowedSchema, empty, missing}, cli.ExitRuntime},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := clitest.Run(t, c.args...)
			assert.Equal(t, c.want, r.Code, r.Stderr)
			assert.Equal(t, 1, strings.Count(r.Stderr, "warning[W_ANNOTATION_SHADOWED]"), r.Stderr)
		})
	}
}
