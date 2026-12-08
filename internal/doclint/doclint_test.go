package doclint_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/doclint"
)

// recorder is a [doclint.TB] that captures failures instead of reporting them,
// so the gate's failure path can be exercised. A gate is only worth having if
// it fails when it should, and every rule below is checked in both directions.
type recorder struct{ msgs []string }

func (r *recorder) Helper() {}

func (r *recorder) Errorf(format string, args ...any) {
	r.msgs = append(r.msgs, fmt.Sprintf(format, args...))
}

func (r *recorder) reports(substr string) bool {
	return slices.ContainsFunc(r.msgs, func(m string) bool {
		return strings.Contains(m, substr)
	})
}

// runGate runs the gate over a copy of testdata/fixture restored as a module of
// its own, so the gate runs its real entry point, go.mod read included, rather
// than a path that only tests exercise. A run that resolved no link fails, so a
// test asserting that a report is absent cannot pass with nothing read.
func runGate(t *testing.T) (*recorder, int) {
	t.Helper()
	r := &recorder{}
	checked := doclint.AssertNoDanglingLinks(r, materialize(t, "fixture"))
	if checked == 0 {
		t.Fatalf("the gate resolved no link in the fixture: %v", r.msgs)
	}
	return r, checked
}

func TestAssertNoDanglingLinks_CleanPackageIsSilent(t *testing.T) {
	t.Parallel()
	r, checked := runGate(t)
	for _, m := range r.msgs {
		if strings.Contains(m, filepath.FromSlash("/clean/")) {
			t.Errorf("clean fixture reported: %s", m)
		}
	}
	if checked == 0 {
		t.Error("the gate resolved no links, so it asserts nothing")
	}
}

// One case per shape a link can take, so no single resolution path can regress
// unnoticed.
func TestAssertNoDanglingLinks_ReportsEveryDanglingShape(t *testing.T) {
	t.Parallel()
	r, _ := runGate(t)
	for _, want := range []string{
		"[Removed]",            // package-level name
		"[Gadget.Vanished]",    // member of a declared type
		"[TestGadget_Deleted]", // regression anchor whose test is gone
		"clean.Absent",         // qualified at an in-module package
		"[doclintfixture/moved] resolves to nothing (the module has no package doclintfixture/moved)",        // a package under the module's path that does not exist
		"[doclintfixture/moved.Gadget] resolves to nothing (the module has no package doclintfixture/moved)", // a name in one
	} {
		if !r.reports(want) {
			t.Errorf("no report naming %s; got %v", want, r.msgs)
		}
	}
}

// A path that extends the module's path without a slash names another module.
func TestAssertNoDanglingLinks_SkipsAModuleThatSharesThePathPrefix(t *testing.T) {
	t.Parallel()
	r, _ := runGate(t)
	if r.reports("doclintfixturemore") {
		t.Errorf("a link into another module was resolved against this one: %v", r.msgs)
	}
}

// The directory, not the package, is the resolution unit: the anchor lives in
// a doc comment of package clean and the test it names lives in package
// clean_test.
func TestAssertNoDanglingLinks_ResolvesAcrossTestFiles(t *testing.T) {
	t.Parallel()
	r, _ := runGate(t)
	if r.reports("TestWidget_Builds") {
		t.Error("an anchor naming a live test in an external test package was reported")
	}
}

// godoc renders a bracketed lowercase name as literal text rather than
// linkifying it, so it is out of this gate's scope by construction.
func TestAssertNoDanglingLinks_IgnoresLowercaseNames(t *testing.T) {
	t.Parallel()
	r, _ := runGate(t)
	if r.reports("[helper]") {
		t.Error("a bracketed lowercase name was treated as a link")
	}
}

// The file's own import wins over a same-named in-module package, the
// referencing package itself included. Without
// import-first, json.Marshal would be looked for in the fixture json package,
// which does not have it, and reported.
func TestAssertNoDanglingLinks_ResolvesPackageNamesAgainstImportsFirst(t *testing.T) {
	t.Parallel()
	r, _ := runGate(t)
	if r.reports("json.Marshal") {
		t.Error("json.Marshal resolved against the fixture package instead of the file's encoding/json import")
	}
	if r.reports("path.Join") {
		t.Error("path.Join resolved against the referencing package's own name instead of the file's path import")
	}
}

// With no import to go on, a unique in-module package of that name is the
// fallback. Without it the text would not become a link at all, and the missing
// symbol would go unreported.
func TestAssertNoDanglingLinks_FallsBackToAUniqueInModulePackageName(t *testing.T) {
	t.Parallel()
	r, _ := runGate(t)
	if !r.reports("json.Absent") {
		t.Errorf("the unique-in-module-name fallback did not resolve json; got %v", r.msgs)
	}
}

// A package's own name qualifies a link to its own declarations, as go/doc
// reads it, after the file's imports: the twin fixture's name is shared, so no
// unique-name fallback resolves it.
func TestAssertNoDanglingLinks_ResolvesAPackagesOwnName(t *testing.T) {
	t.Parallel()
	r, _ := runGate(t)
	if !r.reports("twin/first.Absent") {
		t.Errorf("a self-qualified link that names nothing was not reported: %v", r.msgs)
	}
	if r.reports("Present") {
		t.Errorf("a self-qualified link that names a declaration was reported: %v", r.msgs)
	}
}

// A whole-package link carries no symbol, so finding the package is the whole
// of resolving it.
func TestAssertNoDanglingLinks_AcceptsWholePackageLinks(t *testing.T) {
	t.Parallel()
	r, _ := runGate(t)
	if r.reports("[doclintfixture/rotten]") {
		t.Error("a link naming a package that exists was reported")
	}
}

// The gate reads the tracked tree: a name only an untracked file declares
// resolves nothing. Reading the filesystem gave a local run a verdict CI could
// not reproduce, because the file exists on one machine and in no checkout. The
// module sits below the repository's top, so the gate must name the tracked
// paths from its root, as git lists them there, never from the top.
//
// Not parallel: it builds its own repository (isolateFromEnclosingRepository).
func TestAssertNoDanglingLinks_ReadsTheTrackedTreeOnly(t *testing.T) {
	isolateFromEnclosingRepository(t)
	dir := t.TempDir()
	root := filepath.Join(dir, "mod")
	if err := os.Mkdir(root, 0o750); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"go.mod":       "module example.com/tracked\n\ngo 1.26\n",
		"held.go":      "package tracked\n\n// Held links [Untracked].\nfunc Held() {}\n",
		"untracked.go": "package tracked\n\n// Untracked is declared by a file no checkout holds.\nfunc Untracked() {}\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "mod/go.mod", "mod/held.go"}} {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	r := &recorder{}
	if checked := doclint.AssertNoDanglingLinks(r, root); checked == 0 {
		t.Error("the gate resolved no links, so it asserts nothing")
	}
	if !r.reports("[Untracked]") {
		t.Errorf("a link to a name only an untracked file declares was not reported; got %v", r.msgs)
	}
}

// A module boundary is a tracked go.mod: an untracked one below the root is no
// checkout's, so the package beside it is still read.
//
// Not parallel: it builds its own repository (isolateFromEnclosingRepository).
func TestAssertNoDanglingLinks_AnUntrackedGoModMovesNoBoundary(t *testing.T) {
	isolateFromEnclosingRepository(t)
	dir := t.TempDir()
	root := filepath.Join(dir, "mod")
	if err := os.MkdirAll(filepath.Join(root, "inner"), 0o750); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"go.mod":         "module example.com/bounded\n\ngo 1.26\n",
		"outer.go":       "package bounded\n\n// Outer is here so the root is a package.\nfunc Outer() {}\n",
		"inner/inner.go": "package inner\n\n// Inner links [Vanished].\nfunc Inner() {}\n",
		"inner/go.mod":   "module example.com/bounded/inner\n\ngo 1.26\n",
	} {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(name)), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "mod/go.mod", "mod/outer.go", "mod/inner/inner.go"}} {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	r := &recorder{}
	doclint.AssertNoDanglingLinks(r, root)
	if !r.reports("[Vanished]") {
		t.Errorf("a package beside an untracked go.mod was not read; got %v", r.msgs)
	}
}

// A directory the go command's ./... skips holds no package of the module, so
// a link into it dangles although go build compiles it by path: one named
// testdata, one below a directory named vendor, at any depth, and one whose
// name begins with "_"; and one named node_modules, which ./... matches.
//
// Not parallel: isolateFromEnclosingRepository sets the environment.
func TestAssertNoDanglingLinks_ADirectoryTheGoCommandSkipsHoldsNoPackage(t *testing.T) {
	for _, dir := range []string{"_d", "testdata/d", "vendor/d", "sub/vendor/d", "sub/vendor/d/e", "node_modules/d"} {
		t.Run(dir, func(t *testing.T) {
			isolateFromEnclosingRepository(t)
			root := t.TempDir()
			link := "[example.com/hidden/" + dir + ".D]"
			files := map[string]string{
				"go.mod":      "module example.com/hidden\n\ngo 1.26\n",
				"top.go":      "package hidden\n\n// Top links " + link + ".\nfunc Top() {}\n",
				dir + "/d.go": "package d\n\n// D is compiled by path alone.\nfunc D() {}\n",
				"sub/sub.go":  "package sub\n",
			}
			for name, body := range files {
				p := filepath.Join(root, filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			r := &recorder{}
			doclint.AssertNoDanglingLinks(r, root)
			if !r.reports(link) {
				t.Errorf("a link into %s resolved; got %v", dir, r.msgs)
			}
		})
	}
}

// A directory named vendor that holds code is a package, as "go list ./..."
// lists cmd/vendor and a module's own vendor: a link into it resolves, and its
// own doc comments are read.
//
// Not parallel: isolateFromEnclosingRepository sets the environment.
func TestAssertNoDanglingLinks_AVendorDirectoryThatHoldsCodeIsAPackage(t *testing.T) {
	for _, dir := range []string{"vendor", "cmd/vendor"} {
		t.Run(dir, func(t *testing.T) {
			isolateFromEnclosingRepository(t)
			root := t.TempDir()
			files := map[string]string{
				"go.mod":      "module example.com/m\n\ngo 1.26\n",
				"top.go":      "package m\n\n// Top links [example.com/m/" + dir + ".V].\nfunc Top() {}\n",
				dir + "/v.go": "package vendor\n\n// V links [example.com/m.Missing].\nfunc V() {}\n",
			}
			for name, body := range files {
				p := filepath.Join(root, filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			r := &recorder{}
			doclint.AssertNoDanglingLinks(r, root)
			if r.reports("[example.com/m/" + dir + ".V]") {
				t.Errorf("a link into %s dangled; got %v", dir, r.msgs)
			}
			if !r.reports("[example.com/m.Missing]") {
				t.Errorf("the links in %s were not read; got %v", dir, r.msgs)
			}
		})
	}
}

// A major-version element names a directory of this module only when the
// tree holds one: an untracked v3 directory on disk leaves v3 another
// module's, so a link under it is skipped.
//
// Not parallel: it builds its own repository (isolateFromEnclosingRepository).
func TestAssertNoDanglingLinks_AnUntrackedDirectoryHoldsNoMajorVersion(t *testing.T) {
	isolateFromEnclosingRepository(t)
	dir := t.TempDir()
	root := filepath.Join(dir, "mod")
	if err := os.MkdirAll(filepath.Join(root, "v3"), 0o750); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"go.mod":   "module example.com/versioned\n\ngo 1.26\n",
		"outer.go": "package versioned\n\n// Outer links [example.com/versioned/v3/gone] and [Vanished].\nfunc Outer() {}\n",
		"v3/v3.go": "package v3\n\n// V3 is declared by a file no checkout holds.\nfunc V3() {}\n",
	} {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(name)), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "mod/go.mod", "mod/outer.go"}} {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	r := &recorder{}
	doclint.AssertNoDanglingLinks(r, root)
	if !r.reports("[Vanished]") {
		t.Errorf("the gate read nothing: %v", r.msgs)
	}
	if r.reports("v3/gone") {
		t.Errorf("a link under an untracked major-version directory was resolved in this module: %v", r.msgs)
	}
}

func TestAssertNoDanglingLinks_MissingRootIsReported(t *testing.T) {
	t.Parallel()
	r := &recorder{}
	if checked := doclint.AssertNoDanglingLinks(r, "testdata/does-not-exist"); checked != 0 {
		t.Errorf("checked = %d over a missing root; want 0", checked)
	}
	if len(r.msgs) == 0 {
		t.Error("a missing root passed silently")
	}
}

// The gate reads the default build, as go doc does: a symbol declared only
// under a build tag resolves nothing in a default-build file, and a link
// written inside a tag-only file is not the default build's to check.
func TestAssertNoDanglingLinks_HonoursBuildConstraints(t *testing.T) {
	t.Parallel()
	r, _ := runGate(t)
	if !r.reports("[TagOnly]") {
		t.Errorf("a link to a tag-only declaration was not reported; got %v", r.msgs)
	}
	if r.reports("[NeverAnywhere]") {
		t.Errorf("a link inside a tag-only file was checked: %v", r.msgs)
	}
}

// A package can exist only under another build, a directory with its own
// go.mod is another module, and a major-version element names another module
// unless this one has a directory by that name.
func TestAssertNoDanglingLinks_ReadsTheModuleLayout(t *testing.T) {
	t.Parallel()
	r := &recorder{}
	doclint.AssertNoDanglingLinks(r, materialize(t, "layoutfixture"))
	for _, want := range []string{
		"[example.com/lp] resolves to nothing (the module has no package example.com/lp)",
		"[example.com/lp/gone] resolves to nothing (the module has no package example.com/lp/gone)",
		"[example.com/lp/v1/gone] resolves to nothing (the module has no package example.com/lp/v1/gone)",
		`[example.com/lp/winonly.Ignored] resolves to nothing (looked for "Ignored" in example.com/lp/winonly)`,
		`[example.com/lp/v4/pkg.Absent] resolves to nothing (looked for "Absent" in example.com/lp/v4/pkg)`,
		"[example.com/lp/v4/gone] resolves to nothing (the module has no package example.com/lp/v4/gone)",
	} {
		if !r.reports(want) {
			t.Errorf("no report %q; got %v", want, r.msgs)
		}
	}
	if len(r.msgs) != 6 {
		t.Errorf("got %d reports, want 6: %v", len(r.msgs), r.msgs)
	}
}
