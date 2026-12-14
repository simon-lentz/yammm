package doclint_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/doclint"
)

// runDepGate runs the gate over a copy of testdata/depfixture restored as a module. It fails on a run that
// checked no row, so an absent report is evidence.
func runDepGate(t *testing.T) (*recorder, int) {
	t.Helper()
	r := &recorder{}
	checked, _ := doclint.AssertDependencyLines(r, materialize(t, "depfixture"))
	if checked == 0 {
		t.Fatalf("the gate checked no dependency line in the fixture: %v", r.msgs)
	}
	return r, checked
}

func TestAssertDependencyLines_AgreeingLinesAreSilent(t *testing.T) {
	t.Parallel()
	r, checked := runDepGate(t)
	for _, quiet := range []string{"correct", "wrapped", "prose"} {
		if r.reports(filepath.FromSlash("/" + quiet + "/")) {
			t.Errorf("%s reported: %v", quiet, r.msgs)
		}
	}
	if checked == 0 {
		t.Error("the gate checked no dependency line, so it asserts nothing")
	}
}

// A generator behind "ignore" never counts.
func TestAssertDependencyLines_ReadsEveryFileWhateverItsConstraint(t *testing.T) {
	t.Parallel()
	r, _ := runDepGate(t)
	if r.reports(filepath.FromSlash("/constrained/")) {
		t.Errorf("constrained reported: %v", r.msgs)
	}
}

func TestAssertDependencyLines_ReportsANameTheDirectoryDoesNotImport(t *testing.T) {
	t.Parallel()
	r, _ := runDepGate(t)
	if !r.reports("names other, which that directory does not import") {
		t.Errorf("the extra name was not reported: %v", r.msgs)
	}
}

func TestAssertDependencyLines_ReportsAnImportTheLineDoesNotName(t *testing.T) {
	t.Parallel()
	r, _ := runDepGate(t)
	if !r.reports("imports other, which its dependency row does not name") {
		t.Errorf("the unnamed import was not reported: %v", r.msgs)
	}
}

// A row is read against the directory its subject names, not the one whose doc carries it.
func TestAssertDependencyLines_ReadsAFamilyTableRowByRow(t *testing.T) {
	t.Parallel()
	r, _ := runDepGate(t)
	if !r.reports("the extra row names nothing-of-the-sort") {
		t.Errorf("a family table's false row was not read: %v", r.msgs)
	}
	for _, m := range r.msgs {
		if strings.Contains(m, "familyonly") && strings.Contains(m, "the correct row names leaf") {
			t.Errorf("a family table's TRUE row was reported: %s", m)
		}
	}
}

// A test file, a file whose constraint is the bare "ignore", and a file whose name starts with "_" hold no
// row.
func TestAssertDependencyLines_ReadsThePackageDocOfEveryFile(t *testing.T) {
	t.Parallel()
	r, _ := runDepGate(t)
	if !r.reports(filepath.FromSlash("/notdocfile/notdocfile.go: the notdocfile row names other")) {
		t.Errorf("a row in a file not named doc.go was not read: %v", r.msgs)
	}
	if !r.reports(filepath.FromSlash("/excludeddoc/doc.go: the excludeddoc row names other")) {
		t.Errorf("a row in a doc.go the pinned context excludes was not read: %v", r.msgs)
	}
	if !r.reports(filepath.FromSlash("/notdocfile/second.go: the notdocfile row names wrapped")) {
		t.Errorf("a second file's row in one directory was not read: %v", r.msgs)
	}
	for _, unread := range []string{"_hidden.go", "notdocfile_test.go", "generator.go"} {
		if r.reports(unread) {
			t.Errorf("a row in %s was read: %v", unread, r.msgs)
		}
	}
}

func TestAssertDependencyLines_ReportsAHeadingWithNoRow(t *testing.T) {
	t.Parallel()
	r, _ := runDepGate(t)
	if !r.reports("a # Dependencies heading with no") {
		t.Errorf("a heading carrying no readable row was not reported: %v", r.msgs)
	}
}

func TestAssertDependencyLines_ReadsAWrappedListWhole(t *testing.T) {
	t.Parallel()
	r, _ := runDepGate(t)
	if r.reports(filepath.FromSlash("/wrapped/")) {
		t.Errorf("a continuation entry was not read: %v", r.msgs)
	}
}

func TestAssertDependencyLines_StopsAtTheEndOfTheBlock(t *testing.T) {
	t.Parallel()
	r, _ := runDepGate(t)
	for _, m := range r.msgs {
		if strings.Contains(m, "paragraph") || strings.Contains(m, "must") {
			t.Errorf("prose after the block was read as a list entry: %s", m)
		}
	}
}

// A counted package with no row would make the caller compare the walk and not the claims. leaf states
// nothing.
func TestAssertDependencyLines_CountsOnlyDocsThatCarryARow(t *testing.T) {
	t.Parallel()
	r, checked := runDepGate(t)
	if r.reports(filepath.FromSlash("/leaf/")) {
		t.Errorf("a package with no dependency block was reported: %v", r.msgs)
	}
	if checked < 5 {
		t.Errorf("checked %d rows, want at least the five self-rows", checked)
	}
}

func TestAssertDependencyLines_MissingRootIsReported(t *testing.T) {
	t.Parallel()
	r := &recorder{}
	if checked, _ := doclint.AssertDependencyLines(r, "testdata/does-not-exist"); checked != 0 {
		t.Errorf("checked %d lines under a root that does not exist", checked)
	}
	if len(r.msgs) == 0 {
		t.Error("a missing root was not reported")
	}
}

// Not parallel: it builds its own repository (isolateFromEnclosingRepository).
func TestAssertDependencyLines_ReadsTheTrackedFilesOnly(t *testing.T) {
	isolateFromEnclosingRepository(t)
	root := materialize(t, "depfixture")
	git := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	git("add", "-A")
	probe := filepath.Join(root, "correct", "probe.go")
	if err := os.WriteFile(probe, []byte("package correct\n\nimport _ \"depfixture/other\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	r := &recorder{}
	if checked, _ := doclint.AssertDependencyLines(r, root); checked == 0 {
		t.Fatalf("the gate checked no dependency line: %v", r.msgs)
	}
	if r.reports("correct imports other") {
		t.Errorf("an untracked file's import was read: %v", r.msgs)
	}

	git("add", "correct/probe.go")
	r = &recorder{}
	doclint.AssertDependencyLines(r, root)
	if !r.reports("correct imports other, which its dependency row does not name") {
		t.Errorf("the same file, tracked, was not read: %v", r.msgs)
	}
}
