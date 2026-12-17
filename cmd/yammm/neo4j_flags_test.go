package main

import (
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/cli"
)

// [cypher.Config.CheckIdentifiers] refuses the labels before gen writes a statement and before neo4j diff
// connects.
func TestRun_LabelFlagsAreJudgedOverTheLoadedSchema(t *testing.T) {
	commands := map[string][]string{
		"gen --to cypher": {"gen", "--to", "cypher", "testdata/valid.yammm"},
		"neo4j diff":      {"neo4j", "diff", "--uri", "bolt://127.0.0.1:1", "testdata/valid.yammm"},
	}
	flags := map[string][]string{
		"a separator that is not identifier text": {"--separator", "::"},
		"a prefix that is not identifier text":    {"--prefix", "1bad "},
	}

	for cmdName, base := range commands {
		for flagName, flag := range flags {
			t.Run(cmdName+", "+flagName, func(t *testing.T) {
				code, stdout, stderr := runCLI(t, append(append([]string{}, base...), flag...)...)
				if code != cli.ExitValidation {
					t.Errorf("exit code = %d, want %d; stderr:\n%s", code, cli.ExitValidation, stderr)
				}
				// Both generators judge the labels, and the setting is reported once.
				if strings.Count(stderr, "E_NEO4J_INVALID_IDENTIFIER") != 1 || !strings.Contains(stderr, "compose no node label") {
					t.Errorf("stderr does not report the label setting once:\n%s", stderr)
				}
				if strings.Contains(stderr, "connect") {
					t.Errorf("neo4j diff connected before it judged the labels:\n%s", stderr)
				}
				if stdout != "" {
					t.Errorf("stdout = %q, want nothing", stdout)
				}
			})
		}
	}
}

func TestRun_AnEmptySeparatorIsTheDefault(t *testing.T) {
	code, stdout, stderr := runCLI(t, "gen", "--to", "cypher", "--separator", "", "testdata/valid.yammm")
	if code != cli.ExitOK {
		t.Fatalf("exit code = %d, want %d; stderr:\n%s", code, cli.ExitOK, stderr)
	}
	if !strings.Contains(stdout, "FOR (n:`test__Person`)") {
		t.Errorf("stdout does not label Person as test__Person:\n%s", stdout)
	}
}

// gen opens no connection, so it refuses a connection flag as unknown.
func TestRun_OnlyDiffTakesTheConnectionFlags(t *testing.T) {
	for _, flag := range []string{"--uri", "--username", "--password", "--database"} {
		t.Run(flag, func(t *testing.T) {
			code, stdout, stderr := runCLI(t, "gen", "--to", "cypher", flag, "x", "testdata/valid.yammm")
			if code != cli.ExitUsage {
				t.Errorf("exit code = %d, want %d; stderr:\n%s", code, cli.ExitUsage, stderr)
			}
			if !strings.Contains(stderr, "unknown flag: "+flag) {
				t.Errorf("stderr does not refuse %s as unknown:\n%s", flag, stderr)
			}
			if stdout != "" {
				t.Errorf("stdout = %q, want nothing", stdout)
			}
		})
	}
}

// The schema's load warning would otherwise reach stderr.
func TestRun_DiffRefusesAMissingURIBeforeLoading(t *testing.T) {
	t.Setenv("YAMMM_NEO4J_URI", "")
	code, stdout, stderr := runCLI(t, "neo4j", "diff", shadowedSchema)
	if code != cli.ExitUsage {
		t.Errorf("exit code = %d, want %d; stderr:\n%s", code, cli.ExitUsage, stderr)
	}
	if !strings.Contains(stderr, "--uri is required") || strings.Contains(stderr, "W_ANNOTATION_SHADOWED") {
		t.Errorf("want the --uri refusal before any load; stderr:\n%s", stderr)
	}
	if stdout != "" {
		t.Errorf("stdout = %q, want nothing", stdout)
	}
}

// The exit is 2 whatever the schema holds, and nothing dials.
func TestRun_DiffJudgesTheURIBeforeAnyRead(t *testing.T) {
	uris := []string{"bogus://127.0.0.1", "bolt://", "bolt://127.0.0.1:", "bolt://127.0.0.1:99999", "bolt+unix://"}
	schemas := map[string]string{
		"a valid schema":             "testdata/valid.yammm",
		"a schema that is invalid":   "testdata/invalid.yammm",
		"a schema that is not there": filepath.Join(t.TempDir(), "missing.yammm"),
	}
	for _, uri := range uris {
		for schemaName, schemaPath := range schemas {
			t.Run(uri+", "+schemaName, func(t *testing.T) {
				code, stdout, stderr := runCLI(t, "neo4j", "diff", "--uri", uri, schemaPath)
				if code != cli.ExitUsage {
					t.Errorf("exit code = %d, want %d; stderr:\n%s", code, cli.ExitUsage, stderr)
				}
				if want := "connect to neo4j at " + strconv.Quote(uri); !strings.Contains(stderr, want) {
					t.Errorf("stderr lacks %q:\n%s", want, stderr)
				}
				if strings.Contains(stderr, "[E_") || strings.Contains(stderr, "verify neo4j connectivity") {
					t.Errorf("neo4j diff read the schema or dialed before it judged the URI:\n%s", stderr)
				}
				if stdout != "" {
					t.Errorf("stdout = %q, want nothing", stdout)
				}
			})
		}
	}
}

// An unreachable server fails at once, not after the driver's retry window.
func TestRun_DiffVerifiesTheServerBeforeItQueries(t *testing.T) {
	var lc net.ListenConfig
	listener, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve a port: %v", err)
	}
	uri := "bolt://" + listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatalf("release the port: %v", err)
	}

	code, stdout, stderr := runCLI(t, "neo4j", "diff", "--uri", uri, "testdata/valid.yammm")
	if code != cli.ExitRuntime {
		t.Errorf("exit code = %d, want %d; stderr:\n%s", code, cli.ExitRuntime, stderr)
	}
	if want := "verify neo4j connectivity at " + strconv.Quote(uri); !strings.Contains(stderr, want) {
		t.Errorf("stderr lacks %q:\n%s", want, stderr)
	}
	if stdout != "" {
		t.Errorf("stdout = %q, want nothing", stdout)
	}
}

func TestRun_TypeConstraintsIsReadAsTyped(t *testing.T) {
	code, stdout, stderr := runCLI(t, "gen", "--to", "cypher", "--type-constraints", "none", "testdata/valid.yammm")
	if code != cli.ExitOK {
		t.Fatalf("exit code = %d, want %d; stderr:\n%s", code, cli.ExitOK, stderr)
	}
	if strings.Contains(stdout, "IS ::") || !strings.Contains(stdout, "CREATE CONSTRAINT") {
		t.Errorf("stdout holds a type constraint or no constraint:\n%s", stdout)
	}
	for _, args := range [][]string{
		{"gen", "--to", "cypher", "--type-constraints", "NONE", "testdata/valid.yammm"},
		{"neo4j", "diff", "--uri", "bolt://127.0.0.1:1", "--type-constraints", "None", "testdata/valid.yammm"},
	} {
		code, stdout, stderr := runCLI(t, args...)
		if code != cli.ExitUsage || stdout != "" || !strings.Contains(stderr, "must be all, required or none") {
			t.Errorf("%q: exit code = %d, stdout %q, want %d and the values listed; stderr:\n%s", args, code, stdout, cli.ExitUsage, stderr)
		}
	}
}

func TestRun_EditionIsReadAsTyped(t *testing.T) {
	for _, args := range [][]string{
		{"gen", "--to", "cypher", "--edition", "Community", "testdata/valid.yammm"},
		{"gen", "--to", "cypher", "--edition", "COMMUNITY", "testdata/valid.yammm"},
		{"neo4j", "diff", "--uri", "bolt://127.0.0.1:1", "--edition", "Enterprise", "testdata/valid.yammm"},
	} {
		code, stdout, stderr := runCLI(t, args...)
		if code != cli.ExitUsage || stdout != "" || !strings.Contains(stderr, "must be enterprise or community") {
			t.Errorf("%q: exit code = %d, stdout %q, want %d and the values listed; stderr:\n%s", args, code, stdout, cli.ExitUsage, stderr)
		}
	}
}

// Port 0 asks a listener for a free port, so a dial reaches no server.
func TestRun_Neo4jRefusesPortZero(t *testing.T) {
	for _, uri := range []string{"bolt://localhost:0", "neo4j://127.0.0.1:00000"} {
		code, _, stderr := runCLI(t, "neo4j", "diff", "--uri", uri, "testdata/valid.yammm")
		if code != cli.ExitUsage || !strings.Contains(stderr, "port is 0") {
			t.Errorf("%s: exit code = %d, want %d and the port refused; stderr:\n%s", uri, code, cli.ExitUsage, stderr)
		}
	}
}

// The driver reads an empty database name as the user's home database. An empty variable reads as unset.
func TestRun_Neo4jRefusesAnEmptyDatabase(t *testing.T) {
	code, _, stderr := runCLI(t, "neo4j", "diff", "--uri", "bolt://127.0.0.1:1", "--database", "", "testdata/valid.yammm")
	if code != cli.ExitUsage || !strings.Contains(stderr, `invalid --database ""`) {
		t.Errorf("exit code = %d, want %d and the name refused; stderr:\n%s", code, cli.ExitUsage, stderr)
	}
	t.Setenv("YAMMM_NEO4J_DATABASE", "")
	if code, _, stderr := runCLI(t, "neo4j", "diff", "--uri", "bolt://127.0.0.1:1", "testdata/valid.yammm"); code != cli.ExitRuntime {
		t.Errorf("an empty YAMMM_NEO4J_DATABASE: exit code = %d, want %d, the dial's failure; stderr:\n%s", code, cli.ExitRuntime, stderr)
	}
}
