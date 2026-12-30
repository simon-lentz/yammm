package gen_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/cli/clitest"
)

const validSchema = "../testdata/valid.yammm"

// The schema does not exist, so a refusal judged after the read would exit 3.
func TestGen_RefusesAFlagBeforeItReadsTheSchema(t *testing.T) {
	t.Parallel()
	missing := filepath.Join(t.TempDir(), "missing.yammm")
	initialism := func(quoted string) string {
		return "error: invalid --initialisms " + quoted + ": an acronym is one or more letters\n"
	}
	packageName := func(quoted string) string {
		return "error: invalid --package " + quoted + ": a Go package name is an identifier other than a keyword, \"_\" or \"documentation\"\n"
	}
	const noOutput = "error: resolve output file \"\": location: path is empty\n"
	for _, tt := range []struct {
		name   string
		args   []string
		stderr string
	}{
		{"a package name with a hyphen", []string{"go", "--package", "my-pkg"}, packageName(`"my-pkg"`)},
		{"a keyword as the package name", []string{"go", "--package", "type"}, packageName(`"type"`)},
		{"the blank package name", []string{"go", "--package", "_"}, packageName(`"_"`)},

		{"an acronym with a digit", []string{"go", "--initialisms", "S3"}, initialism(`"S3"`)},
		{"an acronym with a digit first in the list", []string{"go", "--initialisms", "S3,JWT"}, initialism(`"S3"`)},
		{"an acronym with a hyphen", []string{"go", "--initialisms", "JWT,o-idc"}, initialism(`"o-idc"`)},
		{"a trailing comma", []string{"go", "--initialisms", "JWT,"}, initialism(`""`)},
		{"an empty acronym", []string{"go", "--initialisms", ""}, initialism(`""`)},
		{"an empty acronym after another", []string{"go", "--initialisms", "JWT", "--initialisms", ""}, initialism(`""`)},
		{"an empty acronym before another", []string{"go", "--initialisms", "", "--initialisms", "JWT"}, initialism(`""`)},
		{"a newline in an acronym", []string{"go", "--initialisms", "JWT\nfoo1"}, initialism(`"JWT\nfoo1"`)},
		{"a quoted acronym", []string{"go", "--initialisms", `"JWT",OIDC`}, initialism(`"\"JWT\""`)},

		{"an empty output file", []string{"md", "-o", ""}, noOutput},
		{"an empty output file after an equals sign", []string{"md", "--output="}, noOutput},

		{"a connection URI", []string{"cypher", "--uri", "x"}, "error: unknown flag: --uri\n"},
		{"a user name", []string{"cypher", "--username", "x"}, "error: unknown flag: --username\n"},
		{"a password", []string{"cypher", "--password", "x"}, "error: unknown flag: --password\n"},
		{"a database", []string{"cypher", "--database", "x"}, "error: unknown flag: --database\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := clitest.Run(t, slices.Concat([]string{"gen", "--to"}, tt.args, []string{missing})...)
			assert.Equal(t, cli.ExitUsage, r.Code)
			assert.Equal(t, tt.stderr, r.Stderr)
			assert.Empty(t, r.Stdout)
		})
	}
}

func TestGen_InitialismsCanBeGivenAgain(t *testing.T) {
	t.Parallel()
	r := clitest.Run(t, "gen", "--to", "go", "--initialisms", "JWT", "--initialisms", "url,OIDC", validSchema)
	assert.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.NotEmpty(t, r.Stdout)

	r = clitest.Run(t, "__complete", "gen", validSchema, "--to", "go", "--initialisms", "JWT", "--i")
	assert.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	assert.Regexp(t, `(?m)^--initialisms`, r.Stdout)
}

func TestGen_HelpStatesEachFlagsTargetAndDefault(t *testing.T) {
	t.Parallel()
	r := clitest.Run(t, "gen", "--help")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	rows := map[string]string{}
	for line := range strings.Lines(r.Stdout) {
		if row := strings.TrimSpace(line); strings.HasPrefix(row, "--") {
			// A bool flag's help reads "--name[=true|false]".
			name, _, _ := strings.Cut(strings.Fields(row)[0], "[")
			rows[name] = row
		}
	}
	assert.Regexp(t, `^--to string +target: go, cypher or md \(required\)$`, rows["--to"])
	assert.Regexp(t, `^--initialisms strings `, rows["--initialisms"])
	assert.NotContains(t, rows["--initialisms"], "default")
	assert.Contains(t, rows["--labels"], "go target: ")
	assert.Contains(t, rows["--edition"], "cypher target: ")
	for _, flag := range []string{"--prefix", "--separator"} {
		assert.Contains(t, rows[flag], "cypher target, and go with --labels: ", flag)
	}
	assert.Regexp(t, ` \(default "__"\)$`, rows["--separator"])
}

// One source reached by two import paths, through a symlinked directory, has no embedded store the re-load
// can read.
func TestGen_AGeneratorFailureExitsRuntime(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for name, body := range map[string]string{
		"main.yammm":     "schema \"main\"\n\nimport \"a\" as a\nimport \"b\" as b\n\ntype M {\n\tid String primary\n\t--> TO_A (one) a.A\n\t--> TO_B (one) b.B\n}\n",
		"a.yammm":        "schema \"a\"\n\nimport \"lib/dep\" as dep\n\ntype A {\n\tid String primary\n\t--> TO_D (one) dep.D\n}\n",
		"b.yammm":        "schema \"b\"\n\nimport \"real/dep\" as dep\n\ntype B {\n\tid String primary\n\t--> TO_D (one) dep.D\n}\n",
		"real/dep.yammm": "schema \"dep\"\n\ntype D {\n\tid String primary\n}\n",
	} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
		require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	}
	if err := os.Symlink("real", filepath.Join(dir, "lib")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	r := clitest.Run(t, "gen", "--to", "go", "--package", "geo", "--module-root", dir, filepath.Join(dir, "main.yammm"))
	assert.Equal(t, cli.ExitRuntime, r.Code)
	assert.Contains(t, r.Stderr, "generate go:")
}

// No issue limit applies, so no note says that issues were dropped.
func TestGen_CypherReportsEveryRefusedProperty(t *testing.T) {
	t.Parallel()
	const types = 150
	var src strings.Builder
	src.WriteString("schema \"res\"\n")
	for i := range types {
		fmt.Fprintf(&src, "\ntype T%03d {\n\tid String primary\n\tnested List<List<Integer>>\n}\n", i)
	}
	r := clitest.Run(t, "gen", "--to", "cypher", clitest.WriteFile(t, "res.yammm", src.String()))
	assert.Equal(t, cli.ExitValidation, r.Code)
	assert.Empty(t, r.Stdout)
	assert.Equal(t, types, strings.Count(r.Stderr, "error[E_NEO4J_UNSUPPORTED_TYPE]"))
	for i := range types {
		assert.Contains(t, r.Stderr, fmt.Sprintf(`unsupported type for property "nested" on type "T%03d": list element kind List`, i))
	}
	assert.NotContains(t, r.Stderr, "dropped at an issue limit")
}
