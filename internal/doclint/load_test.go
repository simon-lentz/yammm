package doclint_test

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/doclint"
	"github.com/simon-lentz/yammm/internal/gittree"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

// The module sits below the repository's top, so the gate must name tracked paths from its root. An
// untracked go.mod bounds no module, and an untracked v3 directory holds no major version of this one.
func TestAssertNoDanglingLinks_ReadsTheTrackedTreeOnly(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	root := filepath.Join(dir, "mod")
	for name, body := range map[string]string{
		"go.mod":         "module example.com/tracked\n\ngo 1.26\n",
		"held.go":        "package tracked\n\n// Held links [Untracked] and [example.com/tracked/v3/gone].\nfunc Held() {}\n",
		"untracked.go":   "package tracked\n\n// Untracked is declared by a file no checkout holds.\nfunc Untracked() {}\n",
		"inner/go.mod":   "module example.com/tracked/inner\n\ngo 1.26\n",
		"inner/inner.go": "package inner\n\n// Inner links [Vanished].\nfunc Inner() {}\n",
		"v3/v3.go":       "package v3\n\n// V3 is declared by a file no checkout holds.\nfunc V3() {}\n",
	} {
		gittree.WriteFile(t, root, name, []byte(body))
	}
	gittree.Index(t, dir, "mod/go.mod", "mod/held.go", "mod/inner/inner.go")
	r := &recorder{}
	checked := doclint.AssertNoDanglingLinks(r, root)
	yammmtest.Diff(t, []string{
		"held.go:3:1: doc link [Untracked] resolves to nothing",
		"inner/inner.go:3:1: doc link [Vanished] resolves to nothing",
	}, relativeReports(root, r.msgs))
	assert.Equal(t, 2, checked)
}

func TestAssertNoDanglingLinks_ReadsThePackagesTheGoCommandLists(t *testing.T) {
	t.Parallel()
	// go build compiles each of these directories by path alone.
	for _, dir := range []string{"_d", "testdata/d", "vendor/d", "sub/vendor/d", "sub/vendor/d/e", "node_modules/d"} {
		t.Run(dir, func(t *testing.T) {
			t.Parallel()
			link := "example.com/hidden/" + dir + ".D"
			root := writeModule(t, map[string]string{
				"go.mod":      "module example.com/hidden\n",
				"top.go":      "package hidden\n\n// Top links [" + link + "].\nfunc Top() {}\n",
				dir + "/d.go": "package d\n\n// D links [Missing].\nfunc D() {}\n",
				"sub/sub.go":  "package sub\n",
			})
			r := &recorder{}
			doclint.AssertNoDanglingLinks(r, root)
			yammmtest.Diff(t, []string{
				"top.go:3:1: doc link [" + link + "] resolves to nothing (the module has no package example.com/hidden/" + dir + ")",
			}, relativeReports(root, r.msgs))
		})
	}
	// The go command lists cmd/vendor and a module's own vendor.
	for _, dir := range []string{"vendor", "cmd/vendor"} {
		t.Run(dir, func(t *testing.T) {
			t.Parallel()
			root := writeModule(t, map[string]string{
				"go.mod":      "module example.com/m\n",
				"top.go":      "package m\n\n// Top links [example.com/m/" + dir + ".V].\nfunc Top() {}\n",
				dir + "/v.go": "package vendor\n\n// V links [example.com/m.Missing].\nfunc V() {}\n",
			})
			r := &recorder{}
			doclint.AssertNoDanglingLinks(r, root)
			yammmtest.Diff(t, []string{
				dir + "/v.go:3:1: doc link [example.com/m.Missing] resolves to nothing (looked for \"Missing\" in example.com/m)",
			}, relativeReports(root, r.msgs))
		})
	}
}

// A member is named by its type's bare name, whatever the receiver's or embedded field's form. A file the
// build excludes declares the names of a directory the build reads none of.
func TestAssertNoDanglingLinks_ResolvesTheNamesEachDeclarationGives(t *testing.T) {
	t.Parallel()
	root := writeModule(t, map[string]string{
		"go.mod": "module example.com/m\n",
		"m.go": "package m\n\nimport \"io\"\n\n" +
			"// M links [Box.Get], [Pair.Swap], [Holder.Reader], [Holder.Box], [Holder.Missing] and [example.com/m/win.W].\nfunc M() {}\n\n" +
			"type Box[T any] struct{ v T }\n\nfunc (b Box[T]) Get() T { return b.v }\n\n" +
			"type Pair[K, V any] struct{}\n\nfunc (*Pair[K, V]) Swap() {}\n\n" +
			"type Holder struct {\n\tio.Reader\n\t*Box[int]\n}\n",
		"win/w_windows.go": "package win\n\n// W runs on windows.\nfunc W() {}\n",
	})
	r := &recorder{}
	checked := doclint.AssertNoDanglingLinks(r, root)
	yammmtest.Diff(t, []string{"m.go:5:1: doc link [Holder.Missing] resolves to nothing"}, relativeReports(root, r.msgs))
	assert.Equal(t, 6, checked)
}

// The gate reads the same files on every host, and reads a test file under any build constraint.
func TestAssertNoDanglingLinks_ReadsTheLinuxAmd64Build(t *testing.T) {
	t.Parallel()
	root := writeModule(t, map[string]string{
		"m.go":         "package m\n\n// M links [OnLinux], [OnDarwin], [OnWindows], [OnArm64] and [TestTagged].\nfunc M() {}\n",
		"m_linux.go":   "package m\n\nfunc OnLinux() {}\n",
		"m_darwin.go":  "package m\n\nfunc OnDarwin() {}\n",
		"m_windows.go": "package m\n\nfunc OnWindows() {}\n",
		"m_arm64.go":   "package m\n\nfunc OnArm64() {}\n",
		"m_test.go":    "//go:build integration\n\npackage m\n\nfunc TestTagged() {}\n",
	})
	r := &recorder{}
	checked := doclint.AssertNoDanglingLinks(r, root)
	yammmtest.Diff(t, []string{
		"m.go:3:1: doc link [OnDarwin] resolves to nothing",
		"m.go:3:1: doc link [OnWindows] resolves to nothing",
		"m.go:3:1: doc link [OnArm64] resolves to nothing",
	}, relativeReports(root, r.msgs))
	assert.Equal(t, 5, checked)
}
