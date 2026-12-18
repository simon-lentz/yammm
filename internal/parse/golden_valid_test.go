package parse

import (
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/gittree"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

// validGoldens is where [TestGoldenValidCorpus] writes a fixture's golden, relative to the repo root.
const validGoldens = "internal/parse/testdata/golden/valid/"

type corpusEntry struct {
	Path  string   // repo-relative, slash-separated
	Src   string   // not frozen; the fixture file is the record
	Clean bool     // no Fatal or Error diagnostic
	Codes []string // the failure codes that excluded it, when not clean
}

func TestGoldenValidCorpus(t *testing.T) {
	entries := walkCorpus(t, trackedFiles(t))
	require.GreaterOrEqual(t, len(entries), 100, "the tracked corpus is far larger, so the root is wrong")
	for _, e := range entries {
		if !e.Clean {
			continue
		}
		t.Run(e.Path, func(t *testing.T) {
			got, _ := project(e.Path, e.Src)
			yammmtest.GoldenJSON(t, filepath.Join("golden", "valid", e.Path), got)
		})
	}
}

// A golden outlives a fixture that moves, leaves the tree or stops parsing, and no other test reads it.
func TestGoldenValidCorpus_EveryGoldenHasACleanFixture(t *testing.T) {
	files := trackedFiles(t)
	clean := map[string]bool{}
	for _, e := range walkCorpus(t, files) {
		clean[e.Path] = e.Clean
	}
	var goldens int
	for _, f := range files {
		rel, ok := strings.CutPrefix(f, validGoldens)
		if !ok {
			continue
		}
		goldens++
		fixture, ok := strings.CutSuffix(rel, ".golden")
		assert.True(t, ok && clean[fixture], "%s has no clean tracked fixture", f)
	}
	require.NotZero(t, goldens, "no golden under %s, so the listing is wrong", validGoldens)
}

// Without this golden a fixture could stop parsing and silently leave the valid corpus.
func TestGoldenValidCorpusPartition(t *testing.T) {
	entries := walkCorpus(t, trackedFiles(t))
	var b strings.Builder
	clean, excluded := 0, 0
	for _, e := range entries {
		if e.Clean {
			clean++
			continue
		}
		excluded++
	}
	b.WriteString("# Golden set 1 — corpus partition\n")
	b.WriteString("# Frozen so a fixture cannot leave the clean set unnoticed.\n\n")
	b.WriteString("## clean (projection frozen under golden/valid/)\n")
	for _, e := range entries {
		if e.Clean {
			b.WriteString(e.Path + "\n")
		}
	}
	b.WriteString("\n## excluded (fails production parse by design; covered by its owning package tests)\n")
	for _, e := range entries {
		if !e.Clean {
			b.WriteString(e.Path + "\t" + strings.Join(e.Codes, ",") + "\n")
		}
	}
	yammmtest.Golden(t, filepath.Join("golden", "valid_partition"), []byte(b.String()))
	t.Logf("corpus: %d fixtures, %d clean, %d excluded", len(entries), clean, excluded)
}

// trackedFiles lists the repo's files as [gittree.Files] does: git's index in a work tree, so an untracked
// fixture stays out of the corpus.
func trackedFiles(tb testing.TB) []string {
	tb.Helper()
	files, err := gittree.Files(repoRoot(tb))
	require.NoError(tb, err)
	return files
}

// walkCorpus reads each .yammm fixture of files outside a casebook directory, whose sources are malformed by
// design, and partitions it by whether the parse reports a failure.
func walkCorpus(tb testing.TB, files []string) []corpusEntry {
	tb.Helper()
	root := repoRoot(tb)
	var out []corpusEntry
	for _, rel := range files {
		if !strings.HasSuffix(rel, ".yammm") || slices.Contains(strings.Split(path.Dir(rel), "/"), "casebook") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		require.NoError(tb, err)
		e := corpusEntry{Path: rel, Src: string(b), Clean: true}
		_, issues := project(rel, e.Src)
		for _, iss := range issues {
			if iss.Severity() == diag.Fatal || iss.Severity() == diag.Error {
				e.Clean = false
				e.Codes = append(e.Codes, iss.Code().String())
			}
		}
		sort.Strings(e.Codes)
		e.Codes = dedupeSorted(e.Codes)
		out = append(out, e)
	}
	return out
}

func dedupeSorted(s []string) []string {
	out := s[:0]
	for i, v := range s {
		if i == 0 || v != s[i-1] {
			out = append(out, v)
		}
	}
	return out
}

// repoRoot derives the checkout from this file's own path, since a working directory can be another tree.
func repoRoot(tb testing.TB) string {
	tb.Helper()
	_, self, _, ok := runtime.Caller(0)
	require.True(tb, ok, "runtime.Caller: no caller information")
	for dir := filepath.Dir(self); ; {
		if isModuleRoot(dir) {
			return dir
		}
		parent := filepath.Dir(dir)
		require.NotEqual(tb, dir, parent, "no yammm module root above %s", self)
		dir = parent
	}
}

// isModuleRoot reports whether dir holds yammm's own go.mod. Only the module path tells it from another
// module's go.mod above an exported copy.
func isModuleRoot(dir string) bool {
	content, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		return false
	}
	return strings.HasPrefix(string(content), "module github.com/simon-lentz/yammm\n")
}
