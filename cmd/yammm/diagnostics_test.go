package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/cmd/yammm/internal/cli"
)

// The fixtures are edited saved snapshots with a recomputed integrity_hash, so each draws only the diagnostic
// it is named for.
const (
	// A header-only read reports the unrecognized algorithm as a Warning and a body read as an Error.
	hashAlgoFixture = "testdata/hash_algo_unsupported.ys"
	// shadowedSchema loads clean with W_ANNOTATION_SHADOWED.
	shadowedSchema = "testdata/annotation_shadowed.yammm"
)

// The sink's noColor and isTTY parameters are two adjacent bools. Swapped, --no-color turns colour on when
// stderr is not a terminal, as here.
func TestNoColorReachesTheRenderer(t *testing.T) {
	t.Parallel()

	code, _, stderr := executeCmdOutput(t, "--no-color", "validate", "testdata/invalid.yammm")
	if code != cli.ExitValidation {
		t.Fatalf("exit = %d, want %d", code, cli.ExitValidation)
	}
	if !strings.Contains(stderr, "error") {
		t.Fatalf("stderr carries no diagnostic:\n%s", stderr)
	}
	if strings.Contains(stderr, "\x1b[") {
		t.Fatalf("stderr is coloured under --no-color:\n%q", stderr)
	}
}

// Every row loads a schema that draws W_ANNOTATION_SHADOWED and then fails on something later. The control is
// the clean path.
func TestDiagnosticsSurviveEveryEarlyReturn(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	missingData := filepath.Join(dir, "nonexistent.json")
	if err := os.WriteFile(filepath.Join(dir, "empty.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		args []string
	}{
		{"check, unreadable data file", []string{"check", shadowedSchema, missingData}},
		{"snapshot save, an unreadable second data file", []string{
			"snapshot", "save", "-o", filepath.Join(dir, "out.ys"), shadowedSchema, filepath.Join(dir, "empty.json"), missingData,
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, stderr := executeCmdStderr(t, tt.args...)
			if !strings.Contains(stderr, "W_ANNOTATION_SHADOWED") {
				t.Errorf("the schema load's warning was discarded by an early return; stderr:\n%s", stderr)
			}
		})
	}
}

// An unrecognised --edition loads no schema, so the schema's warning never appears, and stdout stays empty.
func TestGenCypher_RefusesAnEditionBeforeWork(t *testing.T) {
	code, stdout, stderr := runCLI(t, "gen", "--to", "cypher", "--edition", "bogus", shadowedSchema)
	if code != cli.ExitUsage || !strings.Contains(stderr, `invalid edition "bogus"`) {
		t.Errorf("exit code = %d, want %d and the edition refused; stderr:\n%s", code, cli.ExitUsage, stderr)
	}
	if stdout != "" || strings.Contains(stderr, "W_ANNOTATION_SHADOWED") {
		t.Errorf("work ran before the flag was refused; stdout %q, stderr:\n%s", stdout, stderr)
	}
}

// A render gated on HasErrors would print the summary, exit 0 and write nothing to stderr.
func TestSnapshotInfoSurfacesWarnings(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		args []string
		code string
	}{
		{
			name: "header-only, unrecognized hash algorithm",
			args: []string{"snapshot", "info", "--header-only", hashAlgoFixture},
			code: "E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			code, stdout, stderr := executeCmdOutput(t, tt.args...)
			if code != cli.ExitOK {
				t.Errorf("exit code = %d, want %d: a warning is not a failure", code, cli.ExitOK)
			}
			if !strings.Contains(stderr, tt.code) {
				t.Errorf("stderr does not carry %s; got:\n%s", tt.code, stderr)
			}
			if !strings.Contains(stdout, "Snapshot: test") {
				t.Errorf("the summary must still print; stdout:\n%s", stdout)
			}
		})
	}
}

// A branch on HasErrors alone would print "ok" for an entry that carries only warnings.
func TestSnapshotInfoDirMarksWarnings(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	copyFile(t, hashAlgoFixture, filepath.Join(dir, "unverifiable.ys"))
	copyFile(t, "testdata/valid_snapshot.ys", filepath.Join(dir, "clean.ys"))

	t.Run("text", func(t *testing.T) {
		t.Parallel()
		code, stdout, _ := executeCmdOutput(t, "snapshot", "info", "--dir", dir)
		if code != cli.ExitOK {
			t.Errorf("exit code = %d, want %d: a warning is not a failure", code, cli.ExitOK)
		}
		line := lineContaining(t, stdout, "unverifiable.ys")
		if !strings.Contains(line, "warn") {
			t.Errorf("the warned entry is not marked; line: %q", line)
		}
		if !strings.Contains(stdout, "1 ok, 1 warn") {
			t.Errorf("the summary must count warned entries apart from healthy ones; stdout:\n%s", stdout)
		}
		if clean := lineContaining(t, stdout, "clean.ys"); !strings.Contains(clean, "ok") {
			t.Errorf("the clean entry must still read ok; line: %q", clean)
		}
	})

	t.Run("an unreadable directory says why", func(t *testing.T) {
		t.Parallel()
		code, _, stderr := executeCmdOutput(t, "snapshot", "info", "--dir", filepath.Join(dir, "absent"))
		if code != cli.ExitRuntime {
			t.Errorf("exit code = %d, want %d", code, cli.ExitRuntime)
		}
		if !strings.Contains(stderr, "E_SNAPSHOT_IO") {
			t.Errorf("the scan's own failure must render; stderr:\n%s", stderr)
		}
	})

	t.Run("json still carries the issue", func(t *testing.T) {
		t.Parallel()
		_, stdout, _ := executeCmdOutput(t, "snapshot", "info", "--dir", dir, "--json")
		if !strings.Contains(stdout, "E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM") {
			t.Errorf("the JSON entry must carry the warning; stdout:\n%s", stdout)
		}
	})
}

// The cypher generator refuses a property Neo4j cannot store, after the schema has loaded.
func TestOwnPhaseDiagnosticsReachTheOperator(t *testing.T) {
	t.Parallel()

	t.Run("gen --to cypher refusing a nested collection", func(t *testing.T) {
		t.Parallel()
		code, _, stderr := executeCmdOutput(t, "gen", "--to", "cypher", "--type-constraints", "none", "testdata/nested_collection.yammm")
		if code != cli.ExitValidation {
			t.Errorf("exit code = %d, want %d", code, cli.ExitValidation)
		}
		if !strings.Contains(stderr, "E_NEO4J_UNSUPPORTED_TYPE") {
			t.Errorf("the emitter's own error was discarded; stderr:\n%s", stderr)
		}
	})
}

// update-metadata reports the algorithm as the Error every whole-document read reports.
func TestUpdateMetadataReportsAnUnsupportedAlgorithmOnce(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "subject.ys")
	copyFile(t, hashAlgoFixture, path)

	code, _, stderr := executeCmdOutput(t, "snapshot", "update-metadata", "-s", "a=b", path)
	if code != cli.ExitValidation {
		t.Errorf("exit code = %d, want %d", code, cli.ExitValidation)
	}
	if got := strings.Count(stderr, "E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM"); got != 1 || !strings.Contains(stderr, "error[E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM]") {
		t.Errorf("stderr reports the break %d times, want one Error:\n%s", got, stderr)
	}
}

// A terminal carries both streams, so the warning must come above the report. One buffer holds both, since
// captured apart the two orders look the same.
func TestDiagnosticsPrecedeThePayload(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		args           []string
		first, payload string
	}{
		{
			name:    "snapshot info --header-only",
			args:    []string{"snapshot", "info", "--header-only", hashAlgoFixture},
			first:   "E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM",
			payload: "Snapshot: test",
		},
		{
			name:    "gen --to cypher",
			args:    []string{"gen", "--to", "cypher", "testdata/annotation_shadowed_indexed.yammm"},
			first:   "W_ANNOTATION_SHADOWED",
			payload: "CREATE CONSTRAINT",
		},
		{
			name:    "gen",
			args:    []string{"gen", "--to", "md", shadowedSchema},
			first:   "W_ANNOTATION_SHADOWED",
			payload: "# Schema",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			combined := executeCmdCombined(t, tt.args...)
			at, payloadAt := strings.Index(combined, tt.first), strings.Index(combined, tt.payload)
			if at < 0 {
				t.Fatalf("output does not carry %q; got:\n%s", tt.first, combined)
			}
			if payloadAt < 0 {
				t.Fatalf("output does not carry the payload %q; got:\n%s", tt.payload, combined)
			}
			if at > payloadAt {
				t.Errorf("the diagnostic follows the payload; got:\n%s", combined)
			}
		})
	}
}

// executeCmdCombined runs the CLI with both writers on one buffer.
func executeCmdCombined(t *testing.T, args ...string) string {
	t.Helper()

	var buf bytes.Buffer
	cmd := newRootCmd("test")
	cmd.SetOut(&buf)
	cmd.SetErr(&buf)
	cmd.SetArgs(args)
	_ = cmd.Execute()

	if t.Failed() {
		t.Logf("combined output:\n%s", buf.String())
	}
	return buf.String()
}

// Under --json, stderr carries exactly one JSON document: two fail a reader that parses one, and an empty
// stream reads the same for a clean run and a process that died.
func TestStderrIsOneJSONDocument(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	missing := filepath.Join(dir, "nonexistent")
	corrupt := filepath.Join(dir, "corrupt.ys")
	if err := os.WriteFile(corrupt, []byte(`{"yammm_snapshot":{`), 0o600); err != nil {
		t.Fatalf("write corrupt fixture: %v", err)
	}
	// update-metadata rewrites its operand in place.
	hashAlgoCopy := filepath.Join(dir, "hash_algo_unsupported.ys")
	copyFile(t, hashAlgoFixture, hashAlgoCopy)

	tests := []struct{ name, cmd string }{
		{"validate, unreadable schema", "validate " + missing},
		{"validate, invalid schema", "validate testdata/invalid.yammm"},
		{"fmt, unreadable path", "fmt " + missing},
		{"check, unreadable schema", "check " + missing + " testdata/data.json"},
		{"check, unreadable data", "check " + shadowedSchema + " " + missing + ".json"},
		{"check, validation errors", "check " + shadowedSchema + " testdata/annotation_shadowed_bad.json"},
		{"gen, unreadable schema", "gen --to go " + missing},
		{"gen, unsupported target", "gen --to rust " + shadowedSchema},
		{"snapshot save, unreadable schema", "snapshot save -o " + missing + ".ys " + missing + " testdata/data.json"},
		{"snapshot save, a data file that is not JSON", "snapshot save -o " + missing + ".ys " + shadowedSchema + " " + shadowedSchema},
		{"snapshot save, no destination", "snapshot save " + shadowedSchema + " testdata/data.json"},
		{"snapshot info, unreadable file", "snapshot info " + missing + ".ys"},
		{"snapshot info, corrupt file", "snapshot info " + corrupt},
		{"snapshot info, header-only warning", "snapshot info --header-only " + hashAlgoFixture},
		{"snapshot info, unreadable directory", "snapshot info --dir " + missing},
		{"snapshot info, no argument", "snapshot info"},
		{"snapshot verify, unreadable schema", "snapshot verify " + missing + " " + corrupt},
		{"snapshot verify, corrupt snapshot", "snapshot verify " + shadowedSchema + " " + corrupt},
		{"snapshot update-metadata, unreadable file", "snapshot update-metadata -s a=b " + missing + ".ys"},
		{"snapshot update-metadata, no operation", "snapshot update-metadata " + corrupt},
		{"snapshot update-metadata, header warning", "snapshot update-metadata -s a=b " + hashAlgoCopy},
		{"gen --to cypher, unreadable schema", "gen --to cypher " + missing},
		{"gen --to cypher, unrecognized edition", "gen --to cypher --edition bogus " + shadowedSchema},
		{"neo4j diff, no --uri", "neo4j diff " + shadowedSchema},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			args := append([]string{"--json"}, strings.Fields(tt.cmd)...)
			_, _, stderr := executeCmdOutput(t, args...)
			assertOneJSONDocument(t, stderr)
		})
	}
}

// A line written straight to the process stream stops the document parsing, and the command-writer harness
// cannot see it, so this drives run. A failure adds run's own "error: " line, so only success paths are here.
func TestStderrIsOneJSONDocumentOnSuccess(t *testing.T) {
	dir := t.TempDir()
	snap := filepath.Join(dir, "made.ys")
	notYS := filepath.Join(dir, "made.snap")
	meta := filepath.Join(dir, "meta.ys")
	copyFile(t, "testdata/valid_snapshot.ys", meta)

	tests := []struct {
		name string
		args []string
	}{
		{"validate, clean", []string{"validate", "--json", "testdata/valid.yammm"}},
		{"check, clean", []string{"check", "--json", "testdata/valid.yammm", "testdata/data.json"}},
		{"fmt -l, clean", []string{"fmt", "--json", "-l", "testdata/valid.yammm"}},
		{"snapshot save", []string{
			"snapshot", "save", "--json", "-o", snap,
			shadowedSchema, "testdata/annotation_shadowed_good.json",
		}},
		{"snapshot save onto a path that is not .ys", []string{
			"snapshot", "save", "--json", "-o", notYS,
			shadowedSchema, "testdata/annotation_shadowed_good.json",
		}},
		{"snapshot update-metadata", []string{
			"snapshot", "update-metadata", "--json", "-s", "a=b", meta,
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, _, stderr := runCLI(t, tt.args...)
			if code != cli.ExitOK {
				t.Fatalf("exit code = %d, want %d; stderr:\n%s", code, cli.ExitOK, stderr)
			}
			assertOneJSONDocument(t, stderr)
		})
	}
}

// A hook that reads any output as a finding must stay quiet.
func TestCommands_PrintNothingOnSuccess(t *testing.T) {
	dir := t.TempDir()
	meta := filepath.Join(dir, "meta.ys")
	copyFile(t, "testdata/valid_snapshot.ys", meta)
	formatted := filepath.Join(dir, "formatted.yammm")
	copyFile(t, "testdata/valid.yammm", formatted)

	made := filepath.Join(dir, "made.ys")
	// In order: the merge reads the file the save before it writes.
	for _, tt := range []struct {
		name string
		args []string
	}{
		{"validate", []string{"validate", "testdata/valid.yammm"}},
		{"check", []string{"check", "testdata/valid.yammm", "testdata/data.json"}},
		{"fmt -l -w", []string{"fmt", "-l", "-w", formatted}},
		{"snapshot save", []string{"snapshot", "save", "-o", made, "testdata/valid.yammm", "testdata/data.json"}},
		{"snapshot save --into", []string{"snapshot", "save", "--into", made, "testdata/valid.yammm", "testdata/data_carol.json"}},
		{"snapshot update-metadata", []string{"snapshot", "update-metadata", "-s", "a=b", meta}},
		{"gen -o", []string{"gen", "--to", "md", "-o", filepath.Join(dir, "doc.md"), "testdata/valid.yammm"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := runCLI(t, tt.args...)
			if code != cli.ExitOK {
				t.Fatalf("exit code = %d, want %d; stderr:\n%s", code, cli.ExitOK, stderr)
			}
			if stdout != "" || stderr != "" {
				t.Errorf("a success printed stdout %q and stderr %q", stdout, stderr)
			}
		})
	}
}

func TestNonYSExtensionIsADiagnostic(t *testing.T) {
	t.Parallel()

	out := filepath.Join(t.TempDir(), "made.snap")
	code, _, stderr := executeCmdOutput(t, "snapshot", "save", "-o", out,
		shadowedSchema, "testdata/annotation_shadowed_good.json")
	if code != cli.ExitOK {
		t.Fatalf("exit code = %d, want %d; stderr:\n%s", code, cli.ExitOK, stderr)
	}
	if !strings.Contains(stderr, "W_SNAPSHOT_PATH_EXTENSION") {
		t.Errorf("the extension warning must carry a code; stderr:\n%s", stderr)
	}
	if !strings.Contains(stderr, "warning[W_SNAPSHOT_PATH_EXTENSION]") {
		t.Errorf("the path was named deliberately and the write succeeded, so this is a warning; stderr:\n%s", stderr)
	}
}

func assertOneJSONDocument(t *testing.T, stderr string) {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(stderr))
	var doc json.RawMessage
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("stderr is not a JSON document: %v\ngot:\n%q", err, stderr)
	}
	if err := dec.Decode(&doc); !errors.Is(err, io.EOF) {
		t.Errorf("stderr carries more than one JSON document (second decode: %v); got:\n%s", err, stderr)
	}
}

func lineContaining(t *testing.T, out, want string) string {
	t.Helper()
	for line := range strings.SplitSeq(out, "\n") {
		if strings.Contains(line, want) {
			return line
		}
	}
	t.Fatalf("no line contains %q; got:\n%s", want, out)
	return ""
}

// copyFile copies src to dst, so a command that rewrites in place never touches the tracked fixture.
func copyFile(t *testing.T, src, dst string) {
	t.Helper()
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("read %s: %v", src, err)
	}
	if err := os.WriteFile(dst, data, 0o600); err != nil {
		t.Fatalf("write %s: %v", dst, err)
	}
}
