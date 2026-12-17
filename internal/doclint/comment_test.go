package doclint_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/doclint"
)

// runCommentGate runs the gate over a copy of testdata/commentfixture restored as a module. It fails on a run
// that checked no comment, so an absent report is evidence.
func runCommentGate(t *testing.T) (*recorder, int) {
	t.Helper()
	r := &recorder{}
	checked := doclint.AssertDocCommentsRender(r, materialize(t, "commentfixture"))
	if checked == 0 {
		t.Fatalf("the gate checked no doc comment in the fixture: %v", r.msgs)
	}
	return r, checked
}

func TestAssertDocCommentsRender_WellFormedDocsAreSilent(t *testing.T) {
	t.Parallel()
	r, checked := runCommentGate(t)
	// The gate reports host paths.
	for _, quiet := range []string{filepath.FromSlash("/clean/"), filepath.FromSlash("/attached/")} {
		for _, m := range r.msgs {
			if strings.Contains(m, quiet) {
				t.Errorf("well-formed doc reported: %s", m)
			}
		}
	}
	if checked == 0 {
		t.Error("the gate read no doc comment, so it asserts nothing")
	}
}

func TestAssertDocCommentsRender_ReportsADetachedBlock(t *testing.T) {
	t.Parallel()
	r, _ := runCommentGate(t)
	// One declaration for each position a doc can occupy.
	for _, name := range []string{"from Orphan", "from OrphanConst", "from Holder.OrphanField"} {
		if !r.reports("separates this comment block " + name) {
			t.Errorf("%s was not reported: %v", name, r.msgs)
		}
	}
	// A gap comment that names no declaration is a note.
	for _, m := range r.msgs {
		if strings.Contains(m, "from Noted") || strings.Contains(m, "from KeptConst") || strings.Contains(m, "KeptField") {
			t.Errorf("a note or an attached doc was reported: %s", m)
		}
	}
}

func TestAssertDocCommentsRender_ReportsAsteriskPairEmphasis(t *testing.T) {
	t.Parallel()
	r, _ := runCommentGate(t)
	if !r.reports(filepath.FromSlash("emphasis/emphasis.go")) {
		t.Errorf("the emphasis was not reported: %v", r.msgs)
	}
}

func TestAssertDocCommentsRender_IgnoresUnexportedDeclarations(t *testing.T) {
	t.Parallel()
	r, _ := runCommentGate(t)
	if r.reports(filepath.FromSlash("/unexported/")) {
		t.Errorf("an unexported declaration was reported: %v", r.msgs)
	}
}

func TestAssertDocCommentsRender_SkipsTestFiles(t *testing.T) {
	t.Parallel()
	r, _ := runCommentGate(t)
	if r.reports("_test.go") {
		t.Errorf("a test file was read: %v", r.msgs)
	}
}

func TestAssertDocCommentsRender_MissingRootIsReported(t *testing.T) {
	t.Parallel()
	r := &recorder{}
	if checked := doclint.AssertDocCommentsRender(r, "testdata/does-not-exist"); checked != 0 {
		t.Errorf("read %d doc comments under a root that does not exist", checked)
	}
	if len(r.msgs) == 0 {
		t.Error("a missing root was not reported")
	}
}
