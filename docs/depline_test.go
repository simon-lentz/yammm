package docs_test

import (
	"testing"

	"github.com/simon-lentz/yammm/internal/doclint"
)

func TestModuleDependencyLines(t *testing.T) {
	t.Parallel()
	checked, headings := doclint.AssertDependencyLines(t, "..")
	// A heading with no row the gate can read is an error inside it, so more headings than rows means the
	// walk lost a file.
	if headings == 0 {
		t.Error("no # Dependencies heading was found; the walk is not reaching the package docs")
	}
	if checked < headings {
		t.Errorf("read %d rows under %d headings; every heading owes at least one row", checked, headings)
	}
	t.Logf("checked %d dependency rows under %d headings", checked, headings)
}
