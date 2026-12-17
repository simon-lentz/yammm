package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/location"
)

func createYSFixture(t *testing.T, tmpDir string) string {
	t.Helper()
	ysPath := filepath.Join(tmpDir, "test.ys")

	code := executeCmd(t, "snapshot", "save", "testdata/valid.yammm", "testdata/data.json", "-o", ysPath)
	require.Equal(t, cli.ExitOK, code, "failed to create .ys fixture")

	return ysPath
}

func TestSnapshotInfo_MalformedFile(t *testing.T) {
	t.Parallel()

	tmp := filepath.Join(t.TempDir(), "bad.ys")
	require.NoError(t, os.WriteFile(tmp, []byte(`not json at all`), 0o600))

	code := executeCmd(t, "snapshot", "info", tmp)
	assert.Equal(t, cli.ExitValidation, code)
}

func TestSnapshotInfo_DirFlag_MutuallyExclusiveWithPositional(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	file := createYSFixture(t, tmpDir)

	code := executeCmd(t, "snapshot", "info", "--dir", tmpDir, file)
	assert.Equal(t, cli.ExitUsage, code)
}

func TestSnapshotInfo_ASummaryPrintsBesideAStructuralError(t *testing.T) {
	t.Parallel()

	doc, err := os.ReadFile("testdata/valid_snapshot.ys")
	require.NoError(t, err)
	tampered := regexp.MustCompile(`"integrity_hash":"sha256:[0-9a-f]{4}`).
		ReplaceAll(doc, []byte(`"integrity_hash":"sha256:0000`))
	require.NotEqual(t, doc, tampered)
	path := filepath.Join(t.TempDir(), "tampered.ys")
	require.NoError(t, os.WriteFile(path, tampered, 0o600))

	code, stdout, stderr := executeCmdOutput(t, "snapshot", "info", path)
	assert.Equal(t, cli.ExitValidation, code)
	assert.Contains(t, stderr, "E_SNAPSHOT_INTEGRITY_MISMATCH")
	assert.Contains(t, stdout, "Integrity:  mismatch")
	assert.Contains(t, stdout, "Total instances: 2")

	code, stdout, stderr = executeCmdOutput(t, "--json", "snapshot", "info", path)
	assert.Equal(t, cli.ExitValidation, code)
	assert.Contains(t, stderr, "E_SNAPSHOT_INTEGRITY_MISMATCH")
	var summary struct {
		Instances int `json:"total_instances"`
	}
	require.NoError(t, json.Unmarshal([]byte(stdout), &summary), "stdout:\n%s", stdout)
	assert.Equal(t, 2, summary.Instances)
}

func TestSnapshotInfo_AStructuralErrorPrecedesTheSummary(t *testing.T) {
	doc, err := os.ReadFile("testdata/valid_snapshot.ys")
	require.NoError(t, err)
	tampered := regexp.MustCompile(`"integrity_hash":"sha256:[0-9a-f]{4}`).
		ReplaceAll(doc, []byte(`"integrity_hash":"sha256:0000`))
	path := filepath.Join(t.TempDir(), "tampered.ys")
	require.NoError(t, os.WriteFile(path, tampered, 0o600))

	out := executeCmdCombined(t, "snapshot", "info", path)
	errAt := strings.Index(out, "E_SNAPSHOT_INTEGRITY_MISMATCH")
	summaryAt := strings.Index(out, "Total instances:")
	require.True(t, errAt >= 0 && summaryAt >= 0, "output:\n%s", out)
	assert.Less(t, errAt, summaryAt, "the error is written below the summary:\n%s", out)
}

// The warning carries its exact message, the algorithm version as its one detail, and the file, in both
// formats.
func TestSnapshotInfo_HeaderOnlyNamesAnUnsupportedHashAlgorithm(t *testing.T) {
	t.Parallel()

	const message = "unrecognized schema hash algorithm version 99; schema hash verification skipped"
	id, err := location.SourceIDFromPath(hashAlgoFixture)
	require.NoError(t, err)
	source, err := json.Marshal(id.String())
	require.NoError(t, err)

	code, _, stderr := executeCmdOutput(t, "snapshot", "info", "--header-only", "--json", hashAlgoFixture)
	assert.Equal(t, cli.ExitOK, code)
	assert.JSONEq(t, `{"issues":[{
		"span": {"source": `+string(source)+`, "start": {"line": 0, "column": 0}, "end": {"line": 0, "column": 0}},
		"severity": "warning",
		"code": "E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM",
		"message": "`+message+`",
		"details": [{"key": "hash_algorithm", "value": "99"}]
	}]}`, stderr)

	code, _, stderr = executeCmdOutput(t, "snapshot", "info", "--header-only", hashAlgoFixture)
	assert.Equal(t, cli.ExitOK, code)
	assert.Equal(t, filepath.ToSlash(hashAlgoFixture)+": warning[E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM]: "+message+"\n", stderr)
}

// A file that does not open is an open failure.
func TestSnapshotInfo_AFileThatDoesNotOpenIsAnOpenFailure(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.ys")
	for _, args := range [][]string{{"snapshot", "info", missing}, {"snapshot", "info", "--header-only", missing}} {
		code, _, stderr := runCLI(t, args...)
		if code != cli.ExitRuntime || !strings.Contains(stderr, "open file: open "+missing+":") {
			t.Errorf("%v: exit %d, want %d and an open failure: %s", args, code, cli.ExitRuntime, stderr)
		}
	}
}

// A directory that does not open is named once, as typed.
func TestSnapshotInfoDir_NamesAClimbingDirectoryAsTyped(t *testing.T) {
	root := t.TempDir()
	cwd := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(cwd, 0o750); err != nil {
		t.Fatal(err)
	}
	t.Chdir(cwd)
	typed := filepath.Join("..", "..", "missing")
	code, _, stderr := runCLI(t, "snapshot", "info", "--dir", typed)
	if code != cli.ExitRuntime {
		t.Errorf("exit %d, want %d: %s", code, cli.ExitRuntime, stderr)
	}
	if !strings.Contains(stderr, "open "+typed+":") || strings.Count(stderr, "missing") != 1 {
		t.Errorf("want the directory named once, as typed (%s): %s", typed, stderr)
	}
}
