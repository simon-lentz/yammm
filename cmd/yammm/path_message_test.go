package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/cmd/yammm/internal/cli"
)

// TestUpdateMetadata_NamesThePathOnce holds update-metadata's failures to the
// CLI's message rule: the role, then the path named once.
func TestUpdateMetadata_NamesThePathOnce(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "absent.ys")
	code, _, stderr := runCLI(t, "snapshot", "update-metadata", "--set", "k=v", missing)
	if code != cli.ExitRuntime {
		t.Errorf("exit %d, want %d:\n%s", code, cli.ExitRuntime, stderr)
	}
	if !strings.Contains(stderr, "read snapshot file: ") || strings.Count(stderr, missing) != 1 {
		t.Errorf("a failed read must state the role and name %s once:\n%s", missing, stderr)
	}
}

// TestUpdateMetadata_AFailedWriteNamesThePathOnce is the write's half of
// [TestUpdateMetadata_NamesThePathOnce].
func TestUpdateMetadata_AFailedWriteNamesThePathOnce(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a directory whose write bit holds")
	}
	dir := t.TempDir()
	ro := filepath.Join(dir, "ro")
	if err := os.Mkdir(ro, 0o750); err != nil {
		t.Fatal(err)
	}
	path := snapshotFixture(t, ro, "u.ys")
	if err := os.Chmod(ro, 0o550); err != nil { //nolint:gosec // a directory the write must not be able to stage in
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(ro, 0o750) }) //nolint:gosec // restores the directory for TempDir's removal
	code, _, stderr := runCLI(t, "snapshot", "update-metadata", "--set", "k=v", path)
	if code != cli.ExitRuntime {
		t.Errorf("exit %d, want %d:\n%s", code, cli.ExitRuntime, stderr)
	}
	if !strings.Contains(stderr, "write snapshot file: ") || strings.Count(stderr, path) != 1 {
		t.Errorf("a failed write must state the role and name %s once:\n%s", path, stderr)
	}
}

// TestSnapshotInfoDir_QuotesADirectoryThatIsNotUTF8 holds a --dir that does
// not open to the operand rule: named quoted, as typed, since a JSON document
// writes an invalid byte as U+FFFD and the operator could not read it back.
func TestSnapshotInfoDir_QuotesADirectoryThatIsNotUTF8(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "absent\xff")
	code, _, stderr := runCLI(t, "snapshot", "info", "--json", "--dir", dir)
	if code != cli.ExitRuntime {
		t.Errorf("exit %d, want %d:\n%s", code, cli.ExitRuntime, stderr)
	}
	doc := decodeDocument(t, stderr)
	if len(doc.Issues) == 0 || !strings.Contains(doc.Issues[0].Message, strconv.Quote(dir)) {
		t.Errorf("the failure must name %s quoted: %+v", strconv.Quote(dir), doc.Issues)
	}
}
