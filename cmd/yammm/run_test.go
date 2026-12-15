package main

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/simon-lentz/yammm/internal/cli"
)

// runCLI drives run and captures the process streams, so a test sees the exit code and output of the shipped
// binary. It swaps process-global state and must not run in parallel.
func runCLI(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	// t.Setenv panics in a parallel test, so a parallel caller fails at once.
	t.Setenv("YAMMM_RUNCLI_SERIAL", "1")

	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}

	origArgs, origOut, origErr := os.Args, os.Stdout, os.Stderr
	os.Args = append([]string{"yammm"}, args...)
	os.Stdout, os.Stderr = outW, errW

	var wg sync.WaitGroup
	var outBuf, errBuf strings.Builder
	// A single reader draining the pipes in sequence deadlocks as soon as the command fills the other one.
	for _, x := range []struct {
		r *os.File
		b *strings.Builder
	}{{outR, &outBuf}, {errR, &errBuf}} {
		wg.Go(func() {
			_, _ = io.Copy(x.b, x.r)
		})
	}

	code, _ = run()

	os.Args, os.Stdout, os.Stderr = origArgs, origOut, origErr
	_ = outW.Close()
	_ = errW.Close()
	wg.Wait()
	_ = outR.Close()
	_ = errR.Close()

	if t.Failed() {
		t.Logf("stdout:\n%s\nstderr:\n%s", outBuf.String(), errBuf.String())
	}
	return code, outBuf.String(), errBuf.String()
}

// An unreadable file is an I/O failure whichever command opened it.
func TestRun_MissingPathExitsRuntimeEverywhere(t *testing.T) {
	dir := t.TempDir()
	missingSchema := filepath.Join(dir, "nonexistent.yammm")
	missingData := filepath.Join(dir, "nonexistent.json")
	missingSnap := filepath.Join(dir, "nonexistent.ys")
	valid := "testdata/valid.yammm"

	tests := []struct {
		name string
		args []string
	}{
		{"validate", []string{"validate", missingSchema}},
		{"fmt", []string{"fmt", missingSchema}},
		{"check", []string{"check", valid, missingData}},
		{"snapshot save", []string{"snapshot", "save", "-o", filepath.Join(dir, "o.ys"), valid, missingData}},
		{"snapshot verify", []string{"snapshot", "verify", valid, missingSnap}},
		{"snapshot info", []string{"snapshot", "info", missingSnap}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, _, errOut := runCLI(t, tt.args...)
			if code != cli.ExitRuntime {
				t.Errorf("exit code = %d, want %d — exit code for a missing path", code, cli.ExitRuntime)
			}
			if errOut == "" {
				t.Errorf("stderr is empty — a failure must say something")
			}
		})
	}
}

func TestRun_VerifyJudgesItsOperandsInOrder(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"", "", "--module-root", ""}, `resolve schema file ""`},
		{[]string{"a.yammm", "", "--module-root", ""}, `resolve snapshot file ""`},
		{[]string{"a.yammm", "a.ys", "--module-root", ""}, `resolve module root ""`},
	} {
		code, _, stderr := runCLI(t, append([]string{"snapshot", "verify"}, c.args...)...)
		if code != cli.ExitUsage || !strings.Contains(stderr, c.want) {
			t.Errorf("verify %q: exit %d, want %d and %s:\n%s", c.args, code, cli.ExitUsage, c.want, stderr)
		}
	}
}

// A missing schema reaches these commands through cli.LoadSchema, a path apart from a missing data file's.
func TestRun_MissingSchemaExitsRuntime(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nonexistent.yammm")
	data := "testdata/data.json"

	tests := []struct {
		name string
		args []string
	}{
		{"check", []string{"check", missing, data}},
		{"gen", []string{"gen", "--to", "go", missing}},
		{"snapshot save", []string{"snapshot", "save", "-o", filepath.Join(t.TempDir(), "o.ys"), missing, data}},
		{"snapshot verify", []string{"snapshot", "verify", missing, "testdata/data.json"}},
		{"gen --to cypher", []string{"gen", "--to", "cypher", missing}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, _, errOut := runCLI(t, tt.args...)
			if code != cli.ExitRuntime {
				t.Errorf("exit code = %d, want %d — an unreadable schema is an I/O failure", code, cli.ExitRuntime)
			}
			if !strings.Contains(errOut, "E_LOAD_IO_FAILURE") {
				t.Errorf("stderr does not mention %q:\n%s", "E_LOAD_IO_FAILURE", errOut)
			}
		})
	}
}

// SilenceErrors discards what a command does not print itself, so run must not return a code without a
// message.
func TestRun_EveryFailurePrints(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want int
	}{
		{"unknown command", []string{"nosuchcommand"}, cli.ExitUsage},
		{"unknown flag", []string{"validate", "--nosuchflag", "testdata/valid.yammm"}, cli.ExitUsage},
		{"too few args", []string{"validate"}, cli.ExitUsage},
		{"too many args", []string{"validate", "a.yammm", "b.yammm"}, cli.ExitUsage},
		{"bad --json value", []string{"validate", "--json=bogus", "testdata/valid.yammm"}, cli.ExitUsage},
		{"missing required flag", []string{"gen", "testdata/valid.yammm"}, cli.ExitUsage},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, _, errOut := runCLI(t, tt.args...)
			if code != tt.want {
				t.Errorf("exit code = %d, want %d", code, tt.want)
			}
			if errOut == "" {
				t.Errorf("stderr is empty — a failure must not exit silently")
			}
		})
	}
}

// cli.WithDiagnostics does not wrap help and completion, and neo4j diff must refuse the value before its --uri
// guard.
func TestRun_ABadJSONValueExitsUsage(t *testing.T) {
	for _, args := range [][]string{
		{"validate", "--json=bogus", "testdata/valid.yammm"},
		{"fmt", "--json=bogus", "testdata/valid.yammm"},
		{"neo4j", "diff", "--json=bogus", shadowedSchema},
		{"help", "--json=bogus"},
		{"completion", "bash", "--json=bogus"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			code, out, errOut := runCLI(t, args...)
			if code != cli.ExitUsage {
				t.Errorf("exit code = %d, want %d", code, cli.ExitUsage)
			}
			if !strings.Contains(errOut, `"bogus"`) || !strings.Contains(errOut, "--json") {
				t.Errorf("stderr does not name the flag and its value:\n%s", errOut)
			}
			if out != "" {
				t.Errorf("a refusal wrote %q to stdout", out)
			}
		})
	}
}

// With no RunE, cobra prints help and exits 0, so a script that drops a subcommand reports success.
func TestRun_ParentCommandsRequireASubcommand(t *testing.T) {
	for _, parent := range []string{"neo4j", "snapshot"} {
		t.Run(parent, func(t *testing.T) {
			code, _, errOut := runCLI(t, parent)
			if code != cli.ExitUsage {
				t.Errorf("exit code = %d, want %d", code, cli.ExitUsage)
			}
			if errOut == "" {
				t.Error("stderr is empty — a parent that refuses must say so")
			}
		})
	}
}

// Without a RunE cobra prints the program's help and exits 0.
func TestRun_TheProgramRequiresASubcommand(t *testing.T) {
	code, stdout, stderr := runCLI(t)
	if code != cli.ExitUsage || stdout != "" || !strings.Contains(stderr, "requires a subcommand") {
		t.Errorf("exit code = %d, stdout %q, want %d and the refusal; stderr:\n%s", code, stdout, cli.ExitUsage, stderr)
	}
	code, stdout, stderr = runCLI(t, "--json")
	if code != cli.ExitUsage || stdout != "" {
		t.Errorf("--json: exit code = %d, stdout %q, want %d", code, stdout, cli.ExitUsage)
	}
	if doc := decodeDocument(t, stderr); len(doc.Issues) != 1 || doc.Issues[0].Code != "E_COMMAND_FAILED" {
		t.Errorf("--json: the document must hold the one refusal: %+v", doc.Issues)
	}
}

// runStreams drives run with stdout and stderr as the process streams and returns the exit code. It must not
// run in parallel, as runCLI.
func runStreams(t *testing.T, stdout, stderr *os.File, args ...string) int {
	t.Helper()
	t.Setenv("YAMMM_RUNCLI_SERIAL", "1")
	origArgs, origOut, origErr := os.Args, os.Stdout, os.Stderr
	defer func() { os.Args, os.Stdout, os.Stderr = origArgs, origOut, origErr }()
	os.Args = append([]string{"yammm"}, args...)
	os.Stdout, os.Stderr = stdout, stderr
	code, _ := run()
	return code
}

// unwritableFile returns a file open for reading alone, so every write to it fails.
func unwritableFile(t *testing.T) *os.File {
	t.Helper()
	path := filepath.Join(t.TempDir(), "unwritable")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

// runCLIUnwritableStdout drives run with a standard output that refuses every write, and returns the exit
// code and stderr.
func runCLIUnwritableStdout(t *testing.T, args ...string) (int, string) {
	t.Helper()
	stderr, read := fileStream(t)
	code := runStreams(t, unwritableFile(t), stderr, args...)
	return code, read()
}

// A relative operand is named as typed, as every other operand is.
func TestRun_ARelativeSchemaOperandIsNamedAsTyped(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "d"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "x.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"validate", "d/"}, `schema path "d/"`},
		{[]string{"check", "d/", "x.json"}, `schema path "d/"`},
		{[]string{"--json", "validate", "d/"}, `schema path \"d/\"`},
	} {
		code, _, stderr := runCLI(t, tc.args...)
		if code != cli.ExitRuntime || !strings.Contains(stderr, tc.want) {
			t.Errorf("%q: exit code = %d, want %d and %s; stderr:\n%s", tc.args, code, cli.ExitRuntime, tc.want, stderr)
		}
	}
}

// The document's failed write exits 3, as a failed write of standard output does, and outranks the exit the
// diagnostics earn.
func TestRun_AFailedWriteOfTheDocumentExitsRuntime(t *testing.T) {
	for _, schema := range []string{"testdata/valid.yammm", "testdata/invalid.yammm"} {
		stdout, _ := fileStream(t)
		if code := runStreams(t, stdout, unwritableFile(t), "--json", "validate", schema); code != cli.ExitRuntime {
			t.Errorf("%s: exit code = %d, want %d", schema, code, cli.ExitRuntime)
		}
	}
}

// A payload, help, the version and a completion script that cannot be written fail the run, as a failed
// write of a file does.
func TestRun_AFailedWriteOfStandardOutputExitsRuntime(t *testing.T) {
	unformatted := filepath.Join(t.TempDir(), "u.yammm")
	if err := os.WriteFile(unformatted, []byte("schema  \"u\"\ntype T {\n      id UUID primary\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"fmt", "testdata/valid.yammm"},
		{"fmt", "-l", unformatted},
		{"snapshot", "info", "testdata/valid_snapshot.ys"},
		{"snapshot", "info", "--header-only", "testdata/valid_snapshot.ys"},
		{"gen", "--to", "md", "testdata/valid.yammm"},
		{"--help"},
		{"help"},
		{"help", "fmt"},
		{"fmt", "--help"},
		{"--version"},
		{"completion", "bash"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			code, stderr := runCLIUnwritableStdout(t, args...)
			if code != cli.ExitRuntime || strings.Count(stderr, "write standard output") != 1 {
				t.Errorf("exit code = %d, want %d and the failure named once; stderr:\n%s", code, cli.ExitRuntime, stderr)
			}
			code, stderr = runCLIUnwritableStdout(t, append([]string{"--json"}, args...)...)
			if code != cli.ExitRuntime {
				t.Errorf("--json: exit code = %d, want %d", code, cli.ExitRuntime)
			}
			doc := decodeDocument(t, stderr)
			if !slices.ContainsFunc(doc.Issues, func(iss documentIssue) bool {
				return iss.Code == "E_COMMAND_FAILED" && strings.Contains(iss.Message, "write standard output")
			}) {
				t.Errorf("--json: the document does not state the failed write: %+v", doc.Issues)
			}
		})
	}
}

// --help preempts the missing-subcommand error.
func TestRun_ParentCommandsStillHelp(t *testing.T) {
	for _, parent := range []string{"neo4j", "snapshot"} {
		t.Run(parent, func(t *testing.T) {
			code, out, _ := runCLI(t, parent, "--help")
			if code != cli.ExitOK {
				t.Errorf("exit code = %d, want %d", code, cli.ExitOK)
			}
			if !strings.Contains(out, "Usage:") {
				t.Errorf("stdout does not mention %q:\n%s", "Usage:", out)
			}
		})
	}
}

// One path's failure must not mask another's in the exit code.
func TestRun_FmtReportsEveryPath(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "gone.yammm")

	if os.Geteuid() == 0 {
		t.Skip("root ignores the write bit, so the unwritable half cannot be set up")
	}
	readOnly := filepath.Join(dir, "readonly.yammm")
	unformatted := "schema  \"A\"\ntype T {\n      id UUID primary\n}\n"
	if err := os.WriteFile(readOnly, []byte(unformatted), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	// WriteFile keeps an existing file's mode.
	if err := os.Chmod(readOnly, 0o400); err != nil {
		t.Fatalf("chmod fixture: %v", err)
	}

	code, _, errOut := runCLI(t, "fmt", "-w", missing, readOnly)

	if code != cli.ExitRuntime {
		t.Errorf("exit code = %d, want %d — both paths fail on I/O", code, cli.ExitRuntime)
	}
	if !strings.Contains(errOut, "gone.yammm") {
		t.Errorf("stderr does not mention %q (the unreadable path must be named):\n%s", "gone.yammm", errOut)
	}
	if !strings.Contains(errOut, "readonly.yammm") {
		t.Errorf("stderr does not mention %q (the unwritable path must not be masked by the first failure):\n%s", "readonly.yammm", errOut)
	}
}

// A script that still calls it must fail before any connection opens, whatever flags follow.
func TestRun_Neo4jHasNoIntrospectCommand(t *testing.T) {
	for name, args := range map[string][]string{
		"with --uri":         {"--uri", "bolt://127.0.0.1:1"},
		"with --help":        {"--help"},
		"with -h":            {"-h"},
		"with a former flag": {"--schema", "inventory", "--output", "inferred.yammm"},
	} {
		t.Run(name, func(t *testing.T) {
			code, stdout, stderr := runCLI(t, append([]string{"neo4j", "introspect"}, args...)...)
			if code != cli.ExitUsage {
				t.Errorf("exit code = %d, want %d; stderr:\n%s", code, cli.ExitUsage, stderr)
			}
			if !strings.Contains(stderr, `unknown command "introspect" for "yammm neo4j"`) {
				t.Errorf("stderr does not name the unknown command:\n%s", stderr)
			}
			if stdout != "" {
				t.Errorf("stdout = %q, want nothing", stdout)
			}
		})
	}
}

// cobra answers --help before it judges a command's words. The group's own help still exits 0.
func TestRun_AGroupRefusesAnUnknownSubcommandBeforeHelp(t *testing.T) {
	for _, group := range []string{"neo4j", "snapshot", "completion"} {
		t.Run(group, func(t *testing.T) {
			code, stdout, stderr := runCLI(t, group, "bogus", "--help")
			if code != cli.ExitUsage {
				t.Errorf("exit code = %d, want %d; stderr:\n%s", code, cli.ExitUsage, stderr)
			}
			if want := `unknown command "bogus" for "yammm ` + group + `"`; !strings.Contains(stderr, want) {
				t.Errorf("stderr does not say %s:\n%s", want, stderr)
			}
			if stdout != "" {
				t.Errorf("stdout = %q, want nothing", stdout)
			}
			if code, stdout, stderr := runCLI(t, group, "--help"); code != cli.ExitOK || stdout == "" {
				t.Errorf("%s --help: exit code = %d and %d bytes of help, want %d and the help; stderr:\n%s", group, code, len(stdout), cli.ExitOK, stderr)
			}
		})
	}
}

// A word after the help flag that names no subcommand is still refused. --version before a command's name is
// judged on that command.
func TestRun_AHelpFlagBeforeASubcommandHelpsIt(t *testing.T) {
	for _, tt := range []struct {
		args  []string
		usage string
	}{
		{[]string{"neo4j", "--help", "diff"}, "yammm neo4j diff <schema.yammm>"},
		{[]string{"neo4j", "-h", "diff"}, "yammm neo4j diff <schema.yammm>"},
		{[]string{"neo4j", "--help", "--json", "diff"}, "yammm neo4j diff <schema.yammm>"},
		{[]string{"--help", "neo4j"}, "yammm neo4j [flags]"},
		{[]string{"--no-color", "-h", "validate"}, "yammm validate <schema.yammm>"},
		{[]string{"snapshot", "-h", "info"}, "yammm snapshot info"},
		{[]string{"completion", "--help", "bash"}, "yammm completion bash"},
	} {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			code, stdout, stderr := runCLI(t, tt.args...)
			if code != cli.ExitOK || !strings.Contains(stdout, "Usage:\n  "+tt.usage) {
				t.Errorf("exit code = %d, want %d and the usage %q; stdout:\n%s\nstderr:\n%s", code, cli.ExitOK, tt.usage, stdout, stderr)
			}
		})
	}
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"neo4j", "--help", "bogus"}, `unknown command "bogus" for "yammm neo4j"`},
		{[]string{"neo4j", "--help", "diff", "--nosuch"}, "unknown flag: --nosuch"},
		{[]string{"--version", "check"}, "unknown flag: --version"},
	} {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			code, stdout, stderr := runCLI(t, tt.args...)
			if code != cli.ExitUsage || !strings.Contains(stderr, tt.want) || stdout != "" {
				t.Errorf("exit code = %d, want %d, stderr naming %q and no stdout; stdout:\n%s\nstderr:\n%s", code, cli.ExitUsage, tt.want, stdout, stderr)
			}
		})
	}
}

func TestRun_AHelpRefusalAfterAHelpFlagIsOneJSONDocument(t *testing.T) {
	for _, args := range [][]string{
		{"neo4j", "bogus", "--help", "--json"},
		{"neo4j", "bogus", "-h", "--json"},
		{"bogus", "--help", "--json"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			code, _, stderr := runCLI(t, args...)
			if code != cli.ExitUsage {
				t.Errorf("exit code = %d, want %d", code, cli.ExitUsage)
			}
			if problem := oneJSONDocumentOutcome(stderr); problem != "" || !strings.Contains(stderr, `"E_COMMAND_FAILED"`) {
				t.Errorf("want one JSON document holding E_COMMAND_FAILED: %s\n%s", problem, stderr)
			}
		})
	}
}

// Accepted, they would delete the key, exit 0 and report "(0 keys)".
func TestRun_UpdateMetadataRefusesContradictoryKeys(t *testing.T) {
	snap := filepath.Join(t.TempDir(), "valid_snapshot.ys")
	copyFile(t, "testdata/valid_snapshot.ys", snap)
	code, _, errOut := runCLI(t, "snapshot", "update-metadata",
		"-s", "env=staging", "--unset", "env", snap)
	if code != cli.ExitUsage {
		t.Errorf("exit code = %d, want %d", code, cli.ExitUsage)
	}
	if !strings.Contains(errOut, "env") {
		t.Errorf("stderr does not mention %q:\n%s", "env", errOut)
	}
}

// -v stays free for a verbose flag.
func TestRun_VersionHasNoShortForm(t *testing.T) {
	if code, stdout, stderr := runCLI(t, "--version"); code != cli.ExitOK || !strings.Contains(stdout, "yammm version") {
		t.Errorf("--version: exit code = %d, stdout %q, want %d and the version; stderr:\n%s", code, stdout, cli.ExitOK, stderr)
	}
	code, stdout, stderr := runCLI(t, "-v")
	if code != cli.ExitUsage || stdout != "" || !strings.Contains(stderr, "unknown shorthand flag: 'v'") {
		t.Errorf("-v: exit code = %d, stdout %q, want %d and the refusal; stderr:\n%s", code, stdout, cli.ExitUsage, stderr)
	}
}
