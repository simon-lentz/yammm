package root_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/cli/clitest"
	"github.com/simon-lentz/yammm/internal/cli/root"
)

const (
	validSchema   = "../testdata/valid.yammm"
	validData     = "../testdata/data.json"
	validSnapshot = "../testdata/valid_snapshot.ys"
)

// A failure is one line of text, or one E_COMMAND_FAILED issue that carries the exit code when --json stands
// anywhere on the command line. Standard output stays empty.
func TestRun_AFailureIsStatedOnce(t *testing.T) {
	t.Parallel()
	missing := filepath.Join(t.TempDir(), "nonexistent.ys")
	_, openErr := os.Open(missing)
	require.Error(t, openErr)
	for _, tt := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{}, cli.ExitUsage, `"yammm" requires a subcommand; run "yammm --help" to list them`},
		{[]string{"neo4j"}, cli.ExitUsage, `"yammm neo4j" requires a subcommand; run "yammm neo4j --help" to list them`},
		{[]string{"snapshot"}, cli.ExitUsage, `"yammm snapshot" requires a subcommand; run "yammm snapshot --help" to list them`},
		{[]string{"completion"}, cli.ExitUsage, `"yammm completion" requires a subcommand; run "yammm completion --help" to list them`},

		{[]string{"nosuchcommand"}, cli.ExitUsage, `unknown command "nosuchcommand" for "yammm"`},
		{[]string{"snapshot", "verfiy", "a.yammm", "b.ys"}, cli.ExitUsage, `unknown command "verfiy" for "yammm snapshot"`},
		{[]string{"neo4j", "constrants", "a.yammm"}, cli.ExitUsage, `unknown command "constrants" for "yammm neo4j"`},
		{[]string{"completion", "no-such-shell"}, cli.ExitUsage, `unknown command "no-such-shell" for "yammm completion"`},

		// cobra answers --help before it judges a command's words.
		{[]string{"bogus", "--help"}, cli.ExitUsage, `unknown command "bogus" for "yammm"`},
		{[]string{"neo4j", "bogus", "--help"}, cli.ExitUsage, `unknown command "bogus" for "yammm neo4j"`},
		{[]string{"neo4j", "bogus", "-h"}, cli.ExitUsage, `unknown command "bogus" for "yammm neo4j"`},
		{[]string{"snapshot", "bogus", "--help"}, cli.ExitUsage, `unknown command "bogus" for "yammm snapshot"`},
		{[]string{"completion", "bogus", "--help"}, cli.ExitUsage, `unknown command "bogus" for "yammm completion"`},
		{[]string{"neo4j", "--help", "bogus"}, cli.ExitUsage, `unknown command "bogus" for "yammm neo4j"`},
		{[]string{"neo4j", "--help", "diff", "--nosuch"}, cli.ExitUsage, "unknown flag: --nosuch"},

		// The refusal comes before any connection opens, whatever flags follow.
		{[]string{"neo4j", "introspect", "--uri", "bolt://127.0.0.1:1"}, cli.ExitUsage, `unknown command "introspect" for "yammm neo4j"`},
		{[]string{"neo4j", "introspect", "--help"}, cli.ExitUsage, `unknown command "introspect" for "yammm neo4j"`},
		{[]string{"neo4j", "introspect", "-h"}, cli.ExitUsage, `unknown command "introspect" for "yammm neo4j"`},
		{[]string{"neo4j", "introspect", "--schema", "inventory", "--output", "x.yammm"}, cli.ExitUsage, `unknown command "introspect" for "yammm neo4j"`},

		{[]string{"help", "no-such-topic"}, cli.ExitUsage, `unknown help topic "no-such-topic"; run "yammm --help" to list the commands`},
		{[]string{"help", "snapshot", "no-such-topic"}, cli.ExitUsage, `unknown help topic "snapshot no-such-topic"; run "yammm --help" to list the commands`},
		{[]string{"help", "validate", "extra"}, cli.ExitUsage, `unknown help topic "validate extra"; run "yammm --help" to list the commands`},

		{[]string{"validate"}, cli.ExitUsage, "accepts 1 arg(s), received 0"},
		{[]string{"validate", "a.yammm", "b.yammm"}, cli.ExitUsage, "accepts 1 arg(s), received 2"},
		{[]string{"check", validSchema}, cli.ExitUsage, "requires at least 2 arg(s), only received 1"},
		{[]string{"snapshot", "update-metadata", "-s", "k=v"}, cli.ExitUsage, "accepts 1 arg(s), received 0"},
		{[]string{"gen", validSchema}, cli.ExitUsage, `required flag(s) "to" not set`},
		{[]string{"validate", "--nosuchflag", validSchema}, cli.ExitUsage, "unknown flag: --nosuchflag"},
		{[]string{"fmt", "--check", validSchema}, cli.ExitUsage, "unknown flag: --check"},
		{[]string{"gen", "--to", "go", "--schema-id", "https://example.com/x.json", validSchema}, cli.ExitUsage, "unknown flag: --schema-id"},
		// The version flag is the program's alone and takes no -v.
		{[]string{"--version", "check"}, cli.ExitUsage, "unknown flag: --version"},
		{[]string{"-v"}, cli.ExitUsage, "unknown shorthand flag: 'v' in -v"},

		// A failure the command itself returns.
		{[]string{"gen", "--to", "jsonschema", validSchema}, cli.ExitUsage, `invalid --to "jsonschema": must be go, cypher or md`},
		{[]string{"snapshot", "info", missing}, cli.ExitRuntime, "open file: " + openErr.Error()},
	} {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			t.Parallel()
			r := clitest.Run(t, tt.args...)
			assert.Equal(t, clitest.Result{Code: tt.code, Stderr: "error: " + tt.want + "\n"}, r)

			for _, args := range [][]string{slices.Concat([]string{"--json"}, tt.args), slices.Concat(tt.args, []string{"--json"})} {
				r := clitest.Run(t, args...)
				assert.Equal(t, tt.code, r.Code, "%q", args)
				assert.Empty(t, r.Stdout, "%q", args)
				want := []clitest.Issue{{
					Severity: "error", Code: "E_COMMAND_FAILED", Message: tt.want,
					Details: []clitest.Detail{{Key: "exit_code", Value: strconv.Itoa(tt.code)}},
				}}
				if diff := cmp.Diff(want, r.Issues(t)); diff != "" {
					t.Errorf("%q: the document's issues (-want +got):\n%s", args, diff)
				}
			}
		})
	}
}

func TestRun_ABadJSONValueExitsUsage(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{
		{"validate", "--json=bogus", validSchema},
		{"fmt", "--json=bogus", validSchema},
		{"neo4j", "diff", "--json=bogus", validSchema},
		{"help", "--json=bogus"},
		{"completion", "bash", "--json=bogus"},
	} {
		want := clitest.Result{Code: cli.ExitUsage, Stderr: "error: invalid argument \"bogus\" for \"--json\" flag: must be true or false\n"}
		assert.Equal(t, want, clitest.Run(t, args...), "%q", args)
	}
}

// cobra took "--json" as another flag's value, so the failure is written once, as text.
func TestRun_AJSONThatIsAFlagsValueAsksForText(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		args []string
		to   string
	}{
		{[]string{"gen", "--to", "--json", validSchema}, "--json"},
		{[]string{"gen", "--to=--json", validSchema}, "--json"},
		{[]string{"gen", "-o", "--json", "--to", "nope", validSchema}, "nope"},
	} {
		want := clitest.Result{Code: cli.ExitUsage, Stderr: "error: invalid --to " + strconv.Quote(tt.to) + ": must be go, cypher or md\n"}
		assert.Equal(t, want, clitest.Run(t, tt.args...), "%q", tt.args)
	}
}

// A command's refusal of its input is in its diagnostics, and no "error: " line repeats it.
func TestRun_ADiagnosedFailureIsNotRepeated(t *testing.T) {
	t.Parallel()
	r := clitest.Run(t, "gen", "--to", "cypher", "--prefix", "1bad ", validSchema)
	assert.Equal(t, clitest.Result{
		Code: cli.ExitValidation,
		Stderr: "error[E_NEO4J_INVALID_IDENTIFIER]: label prefix \"1bad \" and separator \"__\" compose no node label: " +
			"the prefix is not an ASCII letter or underscore followed by ASCII letters, digits and underscores\n",
	}, r)
}

func TestRun_HelpTheVersionAndACompletionScriptAreAnswered(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		args   []string
		stdout string
	}{
		{[]string{"--version"}, "yammm version " + clitest.Version + "\n"},
		{[]string{"--help"}, "Usage:\n  yammm [flags]"},
		{[]string{"--help"}, "write diagnostics, and snapshot info's payload, as JSON"},
		{[]string{"help"}, "yammm is a schema validation DSL"},
		{[]string{"help", "snapshot"}, "Build, inspect, and validate persisted graph snapshots"},
		{[]string{"help", "completion", "bash"}, "the bash shell"},
		{[]string{"completion", "bash"}, "bash completion"},
		{[]string{"neo4j", "--help"}, "Usage:\n  yammm neo4j [flags]"},
		{[]string{"snapshot", "--help"}, "Usage:\n  yammm snapshot [flags]"},
		{[]string{"completion", "--help"}, "Usage:\n  yammm completion [flags]"},
		// A help flag before a command's name helps that command.
		{[]string{"neo4j", "--help", "diff"}, "Usage:\n  yammm neo4j diff <schema.yammm>"},
		{[]string{"neo4j", "-h", "diff"}, "Usage:\n  yammm neo4j diff <schema.yammm>"},
		{[]string{"neo4j", "--help", "--json", "diff"}, "Usage:\n  yammm neo4j diff <schema.yammm>"},
		{[]string{"--help", "neo4j"}, "Usage:\n  yammm neo4j [flags]"},
		{[]string{"--no-color", "-h", "validate"}, "Usage:\n  yammm validate <schema.yammm>"},
		{[]string{"snapshot", "-h", "info"}, "Usage:\n  yammm snapshot info"},
		{[]string{"completion", "--help", "bash"}, "Usage:\n  yammm completion bash"},
	} {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			t.Parallel()
			r := clitest.Run(t, tt.args...)
			assert.Equal(t, cli.ExitOK, r.Code)
			assert.Contains(t, r.Stdout, tt.stdout)
			assert.Empty(t, r.Stderr)
		})
	}
}

// fullDisk fails every write.
type fullDisk struct{}

func (fullDisk) Write([]byte) (int, error) { return 0, errors.New("disk full") }

// A payload, help, the version and a completion script that cannot be written fail the run, as a failed
// write of a file does.
func TestRun_AFailedWriteOfStandardOutputExitsRuntime(t *testing.T) {
	t.Parallel()
	unformatted := clitest.WriteFile(t, "u.yammm", "schema  \"u\"\ntype T {\n      id UUID primary\n}\n")
	for _, args := range [][]string{
		{"fmt", validSchema},
		{"fmt", "-l", unformatted},
		{"snapshot", "info", validSnapshot},
		{"snapshot", "info", "--header-only", validSnapshot},
		{"gen", "--to", "md", validSchema},
		{"--help"},
		{"help"},
		{"help", "fmt"},
		{"fmt", "--help"},
		{"--version"},
		{"completion", "bash"},
		{"completion", "zsh"},
		{"completion", "fish"},
		{"completion", "powershell"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			t.Parallel()
			var stderr bytes.Buffer
			assert.Equal(t, cli.ExitRuntime, root.Run(t.Context(), "test", args, fullDisk{}, &stderr))
			assert.Equal(t, "error: write standard output: disk full\n", stderr.String())

			stderr.Reset()
			assert.Equal(t, cli.ExitRuntime, root.Run(t.Context(), "test", append([]string{"--json"}, args...), fullDisk{}, &stderr))
			issues := clitest.Issues(t, stderr.String())
			require.Len(t, issues, 1)
			assert.Equal(t, "E_COMMAND_FAILED", issues[0].Code)
			assert.Equal(t, "write standard output: disk full", issues[0].Message)
		})
	}
}

// The document's failed write outranks the exit the diagnostics earn.
func TestRun_AFailedWriteOfTheDocumentExitsRuntime(t *testing.T) {
	t.Parallel()
	for _, schema := range []string{validSchema, "../testdata/invalid.yammm"} {
		assert.Equal(t, cli.ExitRuntime, root.Run(t.Context(), "test", []string{"--json", "validate", schema}, io.Discard, fullDisk{}), schema)
	}
}

// Each failure here is judged before the command does any work.
func TestRun_AFlagRefusalExitsUsage(t *testing.T) {
	t.Parallel()
	snap := clitest.CopyFile(t, validSnapshot)
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"gen", "--to", "md", "--package", "foo", validSchema}, "flag --package applies only to --to go"},
		{[]string{"gen", "--to", "go", "--no-class-diagram", validSchema}, "flag --no-class-diagram applies only to --to md"},
		{[]string{"gen", "--to", "go", "--package", "type", "/nonexistent/x.yammm"}, `invalid --package "type": a Go package name is an identifier other than a keyword, "_" or "documentation"`},
		{[]string{"gen", "--to", "go", "--package", "", validSchema}, `invalid --package "": a Go package name is an identifier other than a keyword, "_" or "documentation"`},
		{[]string{"snapshot", "save", validSchema, validData}, "either --output or --into is required"},
		{[]string{"snapshot", "save", "-o", "/nonexistent/out.ys", "--metadata", "novalue", validSchema, validData}, `invalid metadata "novalue": expected key=value format`},
		{[]string{"snapshot", "save", "-o", "/nonexistent/out.ys", "--metadata", "=v", validSchema, validData}, `invalid metadata "=v": key must not be empty`},
		{[]string{"snapshot", "info"}, "either --dir or a positional .ys file is required"},
		{[]string{"snapshot", "info", "--dir", "", validSnapshot}, "--dir is mutually exclusive with a positional file argument"},
		{[]string{"snapshot", "update-metadata", "-s", "=v", snap}, `invalid metadata "=v": key must not be empty`},
		{[]string{"snapshot", "update-metadata", "-s", "env=staging", "--unset", "env", snap}, `--set and --unset both name "env"; pass one or the other`},
		{[]string{"neo4j", "diff", validSchema}, "--uri is required (or set YAMMM_NEO4J_URI)"},
		{[]string{"neo4j", "diff", "--uri", "notascheme://x", validSchema}, `connect to neo4j at "notascheme://x": URI scheme notascheme is not supported`},
		{[]string{"validate", "--module-root", "", validSchema}, `resolve module root "": location: path is empty`},
		{[]string{"validate", "--module-root", "x\xff", validSchema}, `resolve module root "x\xff": location: path is not valid UTF-8`},
	} {
		assert.Equal(t, clitest.Result{Code: cli.ExitUsage, Stderr: "error: " + tt.want + "\n"}, clitest.Run(t, tt.args...), "%q", tt.args)
	}
}
