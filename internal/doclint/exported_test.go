package doclint_test

import (
	"testing"

	"github.com/simon-lentz/yammm/internal/doclint"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

func TestAssertNoDanglingLinks_ReportsABracketedUnexportedName(t *testing.T) {
	t.Parallel()
	root := writeModule(t, map[string]string{
		"a/a.go": "// Package a uses [helper], s[helper] and [unknown].\npackage a\n\nimport \"m/b\"\n\n" +
			"// T uses [*T.size], [b.hidden] and [T.Size].\n//\n//\t[helper] in code\ntype T struct {\n" +
			"\t// Size uses [other].\n\tSize int\n\t// size uses [helper].\n\tsize int\n}\n\n" +
			"// I is an interface.\ntype I interface {\n\t// M uses [helper].\n\tM()\n}\n\n" +
			"// helper uses [other].\nfunc helper() { _ = b.X }\n\n" +
			"// Exported and grouped.\nconst (\n\t// C uses [helper].\n\tC = 1\n\t// other uses [helper].\n\tother = 2\n)\n",
		"a/a_test.go": "package a\n\n// X uses [helper].\ntype X int\n",
		"b/b.go":      "package b\n\n// X is exported.\nvar X int\n\nvar hidden int\n",
	})
	r := &recorder{}
	doclint.AssertNoDanglingLinks(r, root)
	yammmtest.Diff(t, []string{
		"a/a.go:1:1: go doc shows [helper] with its brackets, since the name is unexported",
		"a/a.go:6:1: go doc shows [*T.size] with its brackets, since the name is unexported",
		"a/a.go:6:1: go doc shows [b.hidden] with its brackets, since the name is unexported",
		"a/a.go:10:2: go doc shows [other] with its brackets, since the name is unexported",
		"a/a.go:18:2: go doc shows [helper] with its brackets, since the name is unexported",
		"a/a.go:27:2: go doc shows [helper] with its brackets, since the name is unexported",
	}, relativeReports(root, r.msgs))
}
