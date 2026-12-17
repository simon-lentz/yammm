package doclint_test

import (
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/simon-lentz/yammm/internal/doclint"
)

func TestAssertMarkdownLinksResolve(t *testing.T) {
	t.Parallel()
	root := writeModule(t, map[string]string{
		"docs/a.md": "# The `Code` & [Link](b.md) heading\n\n## Twice\n\n## Twice\n\n" +
			"[file](b.md) [dir](../docs) [root](..) [absolute](/docs/b.md) [own](#twice-1) [other](b.md#b-title) [code](#the-code--link-heading)\n" + // line 7
			"[web](https://example.com/x) [mail](mailto:a@example.com) [host](//example.com/x) `[span](gone.md)`\n" +
			"[gone](gone.md) ![image](gone.png) [case](#Twice) [fragment](b.md#gone) [reference][r]\n" +
			"[outside](../../x.md) [bad](%zz)\n\n[![](gone.svg)](b.md)\n\n[r]: gone/r.md\n",
		"docs/b.md":          "# B title\n\n[source](../code.go#L3)\n",
		"docs/testdata/c.md": "[gone](gone.md)\n",
		"code.go":            "package m\n",
	})
	r := &recorder{}
	checked := doclint.AssertMarkdownLinksResolve(r, root)
	want := []string{
		`docs/a.md:9: link "gone.md" names docs/gone.md, which the tree does not hold`,
		`docs/a.md:9: link "gone.png" names docs/gone.png, which the tree does not hold`,
		`docs/a.md:9: link "#Twice" names no heading of docs/a.md`,
		`docs/a.md:9: link "b.md#gone" names no heading of docs/b.md`,
		`docs/a.md:9: link "gone/r.md" names docs/gone/r.md, which the tree does not hold`,
		`docs/a.md:10: link "../../x.md" names ../x.md, which the tree does not hold`,
		`docs/a.md:10: link "%zz": parse "%zz": invalid URL escape "%zz"`,
		`docs/a.md:12: link "gone.svg" names docs/gone.svg, which the tree does not hold`,
	}
	if diff := cmp.Diff(want, r.msgs); diff != "" {
		t.Errorf("reports (-want +got):\n%s", diff)
	}
	if checked != 17 {
		t.Errorf("resolved %d links, want 17", checked)
	}
}

func TestAssertMarkdownLinksResolve_ReportsAMissingRoot(t *testing.T) {
	t.Parallel()
	r := &recorder{}
	if n := doclint.AssertMarkdownLinksResolve(r, filepath.Join(t.TempDir(), "absent")); n != 0 || len(r.msgs) != 1 {
		t.Errorf("a missing root gave %d and %q, want one report", n, r.msgs)
	}
}
