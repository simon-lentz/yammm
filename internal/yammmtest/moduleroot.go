package yammmtest

import (
	"os"
	"testing"
)

// ModuleRootFinder is the shape of the module-root discovery walk. It is a parameter because importing schema
// here would close an import cycle in the test binaries of diagnostic, internal/parse and internal/source.
type ModuleRootFinder func(dir string) (root string, found bool, err error)

// RequireNoModuleRoot fails the test when a module-root marker sits above the temp root or the working
// directory, and names the marker. Such a marker silently widens the sandbox of every disk load under it. A
// test that plants a marker calls this before planting it, or not at all.
func RequireNoModuleRoot(tb testing.TB, find ModuleRootFinder) {
	tb.Helper()

	chains := map[string]string{"temp directory": tb.TempDir()}
	if wd, err := os.Getwd(); err == nil {
		chains["package directory"] = wd
	}

	for name, dir := range chains {
		root, found, err := find(dir)
		switch {
		case err != nil:
			tb.Fatalf("a malformed module-root marker sits above this test's %s (%s): %v; "+
				"remove it — discovery would fail every disk load here", name, dir, err)
		case found:
			tb.Fatalf("a module-root marker in %s sits above this test's %s (%s); "+
				"remove it — it widens every disk load's sandbox and moves the root this test asserts",
				root, name, dir)
		}
	}
}
