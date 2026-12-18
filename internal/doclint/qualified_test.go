package doclint_test

import (
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/simon-lentz/yammm/internal/doclint"
)

func TestAssertQualifiedNamesExist(t *testing.T) {
	t.Parallel()
	root := writeModule(t, map[string]string{
		"gadget/gadget.go":  gadgetPackage + "\nfunc (Gadget) Spin() {}\n",
		"path/path.go":      "package path\n\nfunc Find() {}\n",
		"internal/in/in.go": "package in\n\ntype Hidden struct{}\n",
		"use/use.go": "package use\n\nimport \"path\"\n\n" +
			"// The standard path.Join is not m/path's, and gadget.Gone and gadget.Gadget.Gone are stale.\nvar _ = path.Join\n\n" +
			"// A comment's Gadget.Gone has no package, and gadget.Gadget.Spin exists.\nvar _ = 1\n",
		"a.md": "Read `gadget.New`, `gadget.Gadget.Spin(x)`, `Gadget.Size` and `path.Find`.\n" +
			"The names `gadget.Old`, `Gadget.Old` and `x := gadget.Gadget.Old` are stale, and so is `a\nb gadget.Older`.\n" +
			"`other.Name`, `Hidden.Gone`, `Unknown.Gone`, `$gadget.Gone`, `x.gadget.Gone` and gadget.Gone are not read.\n",
		"testdata/b.md": "`gadget.Gone`\n",
	})
	r := &recorder{}
	n := doclint.AssertQualifiedNamesExist(r, root)
	if want := (doclint.QualifiedNameCount{Markdown: 8, Comments: 3}); n != want {
		t.Errorf("count = %+v, want %+v", n, want)
	}
	want := []string{
		"a.md:2: `gadget.Old` names nothing the module declares",
		"a.md:2: `Gadget.Old` names nothing the module declares",
		"a.md:2: `gadget.Gadget.Old` names nothing the module declares",
		"a.md:2: `gadget.Older` names nothing the module declares",
		"use/use.go:5:1: gadget.Gone names nothing the module declares",
		"use/use.go:5:1: gadget.Gadget.Gone names nothing the module declares",
	}
	if diff := cmp.Diff(want, relativeReports(root, r.msgs)); diff != "" {
		t.Errorf("reports (-want +got):\n%s", diff)
	}
}

func TestAssertQualifiedNamesExist_ReportsAMissingModule(t *testing.T) {
	t.Parallel()
	r := &recorder{}
	if n := doclint.AssertQualifiedNamesExist(r, filepath.Join(t.TempDir(), "absent")); n != (doclint.QualifiedNameCount{}) || len(r.msgs) != 1 {
		t.Errorf("a missing module gave %+v and %q, want one report", n, r.msgs)
	}
}
