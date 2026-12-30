package doclint_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/doclint"
	"github.com/simon-lentz/yammm/internal/gittree"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

func codeRules() doclint.CodeRules {
	return doclint.CodeRules{
		Codes:        []string{"E_KNOWN", "E_KNOWN_ONE", "W_KNOWN_WARNING"},
		Placeholders: []string{"E_EXAMPLE_CODE"},
	}
}

func TestAssertCitedCodesExist_ReportsEveryUnregisteredName(t *testing.T) {
	t.Parallel()
	r := &recorder{}
	n := doclint.AssertCitedCodesExist(r, materialize(t, "codefixture"), codeRules())
	yammmtest.Diff(t, []string{
		"README.md:3: cites the diagnostic code E_DOC_GONE, which is not a registered code",
		"README.md:4: cites the diagnostic code E_EM_GONE, which is not a registered code",
		"README.md:4: cites the diagnostic code E_STRONG_GONE, which is not a registered code",
		"README.md:5: cites the diagnostic code E_ESCAPED_GONE, which is not a registered code",
		"README.md:6: cites the diagnostic code E_PLURAL_GONE, which is not a registered code",
		"README.md:6: cites the diagnostic code E_BOGUS2, which is not a registered code",
		"README.md:7: cites the diagnostic code E_OPEN_GONE, which is not a registered code",
		"README.md:9: cites the diagnostic code E_AB, which is not a registered code",
		"README.md:9: cites the diagnostic code E_ODD, which is not a registered code",
		"cited/cited.go:4: cites the diagnostic code E_VANISHED, which is not a registered code",
		"cited/cited.go:4: cites the diagnostic code E_GONE_, which is the prefix of no registered code",
		"cited/cited.go:9: cites the diagnostic code E_TRAILING_GONE, which is not a registered code",
		"cited/tagged.go:5: cites the diagnostic code E_TAGGED_GONE, which is not a registered code",
	}, r.msgs)
	yammmtest.Diff(t, doclint.CodeCitations{Comments: 8, Markdown: 14}, n)
}

func TestAssertCitedCodesExist_ReportsStalePlaceholders(t *testing.T) {
	t.Parallel()
	rules := codeRules()
	rules.Placeholders = append(rules.Placeholders, "E_UNCITED_Z", "E_KNOWN", "E_UNCITED_A", "E_UNCITED_Z", "E_KNOWN")
	r := &recorder{}
	doclint.AssertCitedCodesExist(r, materialize(t, "codefixture"), rules)
	var got []string
	for _, m := range r.msgs {
		if !strings.Contains(m, ": cites the diagnostic code ") {
			got = append(got, m)
		}
	}
	yammmtest.Diff(t, []string{
		"placeholder E_KNOWN is a registered code; cite it as one",
		"placeholder E_UNCITED_A is cited nowhere",
		"placeholder E_UNCITED_Z is cited nowhere",
	}, got)
}

func TestAssertCitedCodesExist_ReadsTheFilesOnDisk(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name  string
		files map[string]string
		// link reads the files through a link to their directory.
		link  bool
		want  []string
		count doclint.CodeCitations
	}{
		{
			name: "shell comments",
			files: map[string]string{"hook.sh": "#!/usr/bin/env -S bash E_SHEBANG_GONE\n# Reports E_SHELL_GONE and E_KNOWN.\n" +
				"  # indented: W_INDENTED_GONE\n#! a later line: E_BANG_GONE\n\t# tabbed: E_TABBED_GONE\n" +
				"echo E_COMMAND_GONE # trailing: E_TRAILING_SHELL_GONE\n"},
			want: []string{
				"hook.sh:2: cites the diagnostic code E_SHELL_GONE, which is not a registered code",
				"hook.sh:3: cites the diagnostic code W_INDENTED_GONE, which is not a registered code",
				"hook.sh:4: cites the diagnostic code E_BANG_GONE, which is not a registered code",
				"hook.sh:5: cites the diagnostic code E_TABBED_GONE, which is not a registered code",
			},
			count: doclint.CodeCitations{Shell: 5},
		},
		{
			name: "every Markdown spelling",
			files: map[string]string{
				"a.markdown": "E_GONE\n", "B.MD": "E_GONE\n", "c.Markdown": "E_GONE\n", "d.mdx": "E_GONE\n",
			},
			want: []string{
				"B.MD:1: cites the diagnostic code E_GONE, which is not a registered code",
				"a.markdown:1: cites the diagnostic code E_GONE, which is not a registered code",
				"c.Markdown:1: cites the diagnostic code E_GONE, which is not a registered code",
			},
			count: doclint.CodeCitations{Markdown: 3},
		},
		{
			name:  "a root that is a link",
			files: map[string]string{"docs/a.md": "E_GONE\n"},
			link:  true,
			want:  []string{"docs/a.md:1: cites the diagnostic code E_GONE, which is not a registered code"},
			count: doclint.CodeCitations{Markdown: 1},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			for name, body := range tt.files {
				gittree.WriteFile(t, root, name, []byte(body))
			}
			if tt.link {
				link := filepath.Join(t.TempDir(), "link")
				if err := os.Symlink(root, link); err != nil {
					t.Skipf("this host makes no symbolic link: %v", err)
				}
				root = link
			}
			r := &recorder{}
			n := doclint.AssertCitedCodesExist(r, root, doclint.CodeRules{Codes: []string{"E_KNOWN"}})
			yammmtest.Diff(t, tt.want, r.msgs)
			yammmtest.Diff(t, tt.count, n)
		})
	}
}

// The root is below the repository's top. A tracked file the gate cannot parse or read is reported, and an
// untracked file and one above the root are not read.
func TestAssertCitedCodesExist_ReadsTheTrackedTreeBelowTheRepositoryTop(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for name, body := range map[string]string{
		"top.md":           "E_TOP_GONE\n",
		"sub/tracked.md":   "E_TRACKED_GONE\n",
		"sub/untracked.md": "E_UNTRACKED_GONE\n",
		"sub/broken.go":    "package broken\n\nfunc {\n",
		"sub/gone.md":      "E_KNOWN\n",
	} {
		gittree.WriteFile(t, dir, name, []byte(body))
	}
	gittree.Index(t, dir, "top.md", "sub/tracked.md", "sub/broken.go", "sub/gone.md")
	require.NoError(t, os.Remove(filepath.Join(dir, "sub", "gone.md")))
	r := &recorder{}
	n := doclint.AssertCitedCodesExist(r, filepath.Join(dir, "sub"), doclint.CodeRules{Codes: []string{"E_KNOWN"}})
	require.Len(t, r.msgs, 3)
	assert.True(t, strings.HasPrefix(r.msgs[0], "parsing broken.go: "), r.msgs[0])
	assert.True(t, strings.HasPrefix(r.msgs[1], "reading gone.md: "), r.msgs[1])
	assert.Equal(t, "tracked.md:1: cites the diagnostic code E_TRACKED_GONE, which is not a registered code", r.msgs[2])
	yammmtest.Diff(t, doclint.CodeCitations{Markdown: 1}, n)
}
