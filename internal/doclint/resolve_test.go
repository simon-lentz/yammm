package doclint_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/doclint"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

func TestAssertNoDanglingLinks_ReportsEveryLinkThatNamesNothing(t *testing.T) {
	t.Parallel()
	root := materialize(t, "fixture")
	r := &recorder{}
	checked := doclint.AssertNoDanglingLinks(r, root)
	yammmtest.Diff(t, []string{
		"rotten/rotten.go:7:1: doc link [Removed] resolves to nothing",
		"rotten/rotten.go:7:1: doc link [Gadget.Vanished] resolves to nothing",
		`rotten/rotten.go:7:1: doc link [doclintfixture/clean.Absent] resolves to nothing (looked for "Absent" in doclintfixture/clean)`,
		"rotten/rotten.go:7:1: doc link [TestGadget_Deleted] resolves to nothing",
		`rotten/rotten.go:7:1: doc link [doclintfixture/json.Absent] resolves to nothing (looked for "Absent" in doclintfixture/json)`,
		"rotten/rotten.go:16:1: doc link [doclintfixture/moved] resolves to nothing (the module has no package doclintfixture/moved)",
		"rotten/rotten.go:16:1: doc link [doclintfixture/moved.Gadget] resolves to nothing (the module has no package doclintfixture/moved)",
		"tagged/tagged.go:5:1: doc link [TagOnly] resolves to nothing",
		`twin/first/twin.go:1:1: doc link [doclintfixture/twin/first.Absent] resolves to nothing (looked for "Absent" in doclintfixture/twin/first)`,
	}, relativeReports(root, r.msgs))
	assert.Equal(t, 17, checked)
}

func TestAssertNoDanglingLinks_ReadsTheModuleLayout(t *testing.T) {
	t.Parallel()
	root := materialize(t, "layoutfixture")
	r := &recorder{}
	checked := doclint.AssertNoDanglingLinks(r, root)
	yammmtest.Diff(t, []string{
		`doc/doc.go:1:1: doc link [example.com/lp/winonly.Ignored] resolves to nothing (looked for "Ignored" in example.com/lp/winonly)`,
		"doc/doc.go:1:1: doc link [example.com/lp] resolves to nothing (the module has no package example.com/lp)",
		"doc/doc.go:1:1: doc link [example.com/lp/gone] resolves to nothing (the module has no package example.com/lp/gone)",
		"doc/doc.go:1:1: doc link [example.com/lp/v1/gone] resolves to nothing (the module has no package example.com/lp/v1/gone)",
		`doc/doc.go:1:1: doc link [example.com/lp/v4/pkg.Absent] resolves to nothing (looked for "Absent" in example.com/lp/v4/pkg)`,
		"doc/doc.go:1:1: doc link [example.com/lp/v4/gone] resolves to nothing (the module has no package example.com/lp/v4/gone)",
	}, relativeReports(root, r.msgs))
	assert.Equal(t, 8, checked)
}
