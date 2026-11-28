package schema_test

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/schema"
)

const sandboxedZone = "schema \"dep\"\n\ntype Zone {\n\tcode String primary\n}\n"

// importerOf returns a schema named name that imports each path and relates a
// type to the type each import must supply.
func importerOf(name string, imports ...[2]string) string {
	var b strings.Builder
	b.WriteString("schema \"" + name + "\"\n\n")
	for i, imp := range imports {
		b.WriteString("import \"" + imp[0] + "\" as i" + string(rune('a'+i)) + "\n")
	}
	b.WriteString("\ntype Site" + name + " {\n\tid String primary\n")
	for i, imp := range imports {
		b.WriteString("\t--> IN_" + string(rune('A'+i)) + " (one) i" + string(rune('a'+i)) + "." + imp[1] + "\n")
	}
	b.WriteString("}\n")
	return b.String()
}

// sandboxTree writes files under a new directory and returns the directory as
// the kernel spells it. A key ending in "->" names a symbolic link whose
// target is the value, with "<B>" standing for the directory; the test is
// skipped where the host makes no link.
func sandboxTree(t *testing.T, files map[string]string) string {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		content := files[name]
		link, isLink := strings.CutSuffix(name, "->")
		p := filepath.Join(base, filepath.FromSlash(link))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if !isLink {
			if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			continue
		}
		target := strings.ReplaceAll(content, "<B>", base)
		if err := os.Symlink(filepath.FromSlash(target), p); err != nil {
			t.Skipf("the host makes no symbolic link: %v", err)
		}
	}
	return base
}

// wantEscapeAlone fails unless the load returned no schema and an
// E_PATH_ESCAPE, and none of the codes in refused.
func wantEscapeAlone(t *testing.T, s schema.Schema, res diag.Result, refused ...diag.Code) {
	t.Helper()
	if !s.IsZero() || !res.HasCode(diag.E_PATH_ESCAPE) {
		t.Fatalf("schema loaded = %v, codes = %v; want no schema and E_PATH_ESCAPE", !s.IsZero(), issueCodes(res))
	}
	for _, code := range refused {
		if res.HasCode(code) {
			t.Errorf("codes = %v; an import the sandbox refuses draws no %s", issueCodes(res), code)
		}
	}
}

// TestLoad_ALinkTheSandboxRefusesIsRefusedInEitherOrder holds one import path
// to one answer. Each row links to a file inside the module root by a link the
// sandbox refuses, and the load reaches the file by its own path too, before
// the link or after it.
func TestLoad_ALinkTheSandboxRefusesIsRefusedInEitherOrder(t *testing.T) {
	t.Parallel()
	rows := []struct {
		name, link, target, viaLink, direct string
		marker                              bool
	}{
		{"an absolute link to a file", "r/abs.yammm->", "<B>/r/real/dep.yammm", "./abs", "./real/dep", false},
		{"a relative link that leaves the root and comes back", "r/re.yammm->", "../r/real/dep.yammm", "./re", "./real/dep", false},
		{"a module-style import through an absolute directory link", "r/vendor->", "<B>/r/real", "vendor/dep", "real/dep", true},
	}
	for _, row := range rows {
		for _, linkFirst := range []bool{false, true} {
			name := row.name + ", the file first"
			if linkFirst {
				name = row.name + ", the link first"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				imports := [][2]string{{row.direct, "Zone"}, {"./mid", "Sitemid"}}
				if linkFirst {
					slices.Reverse(imports)
				}
				files := map[string]string{
					"r/main.yammm":     importerOf("main", imports...),
					"r/mid.yammm":      importerOf("mid", [2]string{row.viaLink, "Zone"}),
					"r/real/dep.yammm": sandboxedZone,
					row.link:           row.target,
				}
				if row.marker {
					files["r/yammm.mod"] = ""
				}
				base := sandboxTree(t, files)
				s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
					return schema.Load(t.Context(), filepath.Join(base, "r", "main.yammm"), schema.WithWarnings(warn))
				})
				wantEscapeAlone(t, s, res)
			})
		}
	}
}

// TestLoad_ARefusedLinkIsAnEscapeWhateverTheLoadHolds puts the link's target in
// each table a load keeps before the link is imported: a source still loading,
// one whose compile failed, and one already imported by the same file.
func TestLoad_ARefusedLinkIsAnEscapeWhateverTheLoadHolds(t *testing.T) {
	t.Parallel()
	rows := []struct {
		name    string
		files   map[string]string
		entry   string
		root    string
		refused []diag.Code
	}{
		{"the entry, still loading", map[string]string{
			"e/main.yammm":   importerOf("main", [2]string{"m", "Sitem"}),
			"r/m.yammm":      importerOf("m", [2]string{"./back", "Sitemain"}),
			"r/back.yammm->": "../e/main.yammm",
		}, "e/main.yammm", "r", []diag.Code{diag.E_IMPORT_CYCLE}},
		{"a source whose compile failed", map[string]string{
			"r/main.yammm":     importerOf("main", [2]string{"./real/dep", "Zone"}, [2]string{"./mid", "Sitemid"}),
			"r/mid.yammm":      importerOf("mid", [2]string{"./abs", "Zone"}),
			"r/real/dep.yammm": "schema \"dep\"\n\ntype Zone {\n\tcode Nope primary\n}\n",
			"r/abs.yammm->":    "<B>/r/real/dep.yammm",
		}, "r/main.yammm", "", nil},
		{"a source the same file imports by its own path", map[string]string{
			"r/main.yammm":     importerOf("main", [2]string{"./real/dep", "Zone"}, [2]string{"./abs", "Zone"}),
			"r/real/dep.yammm": sandboxedZone,
			"r/abs.yammm->":    "<B>/r/real/dep.yammm",
		}, "r/main.yammm", "", []diag.Code{diag.E_DUPLICATE_IMPORT}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			base := sandboxTree(t, row.files)
			s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				opts := []schema.Option{schema.WithWarnings(warn)}
				if row.root != "" {
					opts = append(opts, schema.WithModuleRoot(filepath.Join(base, row.root)))
				}
				return schema.Load(t.Context(), filepath.Join(base, filepath.FromSlash(row.entry)), opts...)
			})
			wantEscapeAlone(t, s, res, row.refused...)
		})
	}
}

// TestLoadSourcesWithEntry_ASourceOutsideTheRootSatisfiesNoImport gives a load
// an in-memory source under an absolute key outside the module root. No import
// path reaches it: through a link, by climbing out of the root, or by naming
// its absolute path. The row that names an absolute path inside the root is
// refused as the sandbox refuses every absolute path.
func TestLoadSourcesWithEntry_ASourceOutsideTheRootSatisfiesNoImport(t *testing.T) {
	t.Parallel()
	rows := []struct {
		name, importPath, key string
		files                 map[string]string
	}{
		{"through a directory link that leaves the root", "./lnk/dep", "outside/dep.yammm", map[string]string{"r/lnk->": "../outside", "outside/keep": ""}},
		{"through a file link that leaves the root", "./lnk", "outside/dep.yammm", map[string]string{"r/lnk.yammm->": "../outside/dep.yammm", "outside/keep": ""}},
		{"through a link whose target is on disk", "./lnk/dep", "outside/dep.yammm", map[string]string{"r/lnk->": "../outside", "outside/dep.yammm": "schema \"ondisk\"\n"}},
		{"by climbing out of the root", "../outside/dep", "outside/dep.yammm", map[string]string{"r/keep": ""}},
		{"by climbing out of a root that is not on disk", "../outside/dep", "outside/dep.yammm", map[string]string{"keep": ""}},
	}
	for _, row := range rows {
		for _, sourcesOnly := range []bool{false, true} {
			name := row.name
			if sourcesOnly {
				name += ", sources only"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				base := sandboxTree(t, row.files)
				root := filepath.Join(base, "r")
				entry := filepath.Join(root, "main.yammm")
				sources := map[string][]byte{
					entry: []byte(importerOf("main", [2]string{row.importPath, "Zone"})),
					filepath.Join(base, filepath.FromSlash(row.key)): []byte(sandboxedZone),
				}
				s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
					return schema.LoadSourcesWithEntry(t.Context(), sources, entry,
						schema.WithModuleRoot(root), schema.WithSourcesOnly(sourcesOnly), schema.WithWarnings(warn))
				})
				wantEscapeAlone(t, s, res)
			})
		}
	}
}

// TestLoadSourcesWithEntry_ASourceUnderTheRootSatisfiesAnImport is the other
// half of the sandbox's rule: a source the sandbox has no objection to binds
// from memory, whether or not a file is at its path, and under a root that is
// not on disk at all.
func TestLoadSourcesWithEntry_ASourceUnderTheRootSatisfiesAnImport(t *testing.T) {
	t.Parallel()
	rows := []struct {
		name, importPath, key string
		files                 map[string]string
	}{
		{"no file at its path", "./lib/dep", "r/lib/dep.yammm", map[string]string{"r/keep": ""}},
		{"a file at its path holding other bytes", "./lib/dep", "r/lib/dep.yammm", map[string]string{"r/lib/dep.yammm": "schema \"ondisk\"\n"}},
		{"through a link that stays in the root", "./lnk/dep", "r/lib/dep.yammm", map[string]string{"r/lnk->": "lib", "r/lib/keep": ""}},
		{"module-style, no file at its path", "lib/dep", "r/lib/dep.yammm", map[string]string{"r/keep": ""}},
		{"under a root that is not on disk", "./lib/dep", "r/lib/dep.yammm", map[string]string{"keep": ""}},
	}
	for _, row := range rows {
		for _, sourcesOnly := range []bool{false, true} {
			name := row.name
			if sourcesOnly {
				name += ", sources only"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				base := sandboxTree(t, row.files)
				root := filepath.Join(base, "r")
				entry := filepath.Join(root, "main.yammm")
				sources := map[string][]byte{
					entry: []byte(importerOf("main", [2]string{row.importPath, "Zone"})),
					filepath.Join(base, filepath.FromSlash(row.key)): []byte(sandboxedZone),
				}
				s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
					return schema.LoadSourcesWithEntry(t.Context(), sources, entry,
						schema.WithModuleRoot(root), schema.WithSourcesOnly(sourcesOnly), schema.WithWarnings(warn))
				})
				if s.IsZero() || res.Len() != 0 {
					t.Fatalf("import %q drew %v; want it bound from memory", row.importPath, issueCodes(res))
				}
			})
		}
	}
}

// TestLoad_AnImportThatClimbsOutOfTheRootAndBackLeavesIt judges an import's
// text against the importer's place under the root, as os.Root and a synthetic
// root judge it: a path that climbs above the root leaves it even when it comes
// back in by the root's name, under every kind of module root.
func TestLoad_AnImportThatClimbsOutOfTheRootAndBackLeavesIt(t *testing.T) {
	t.Parallel()
	for name, row := range map[string]struct{ importer, path string }{
		"from the root's top":   {"r/main.yammm", "../r/dep"},
		"from a subdirectory":   {"r/a/main.yammm", "../../r/dep"},
		"module-style, by text": {"r/main.yammm", "a/../../r/dep"},
	} {
		for _, how := range []string{"defaulted", "explicit", "sources only", "not on disk"} {
			t.Run(name+", "+how, func(t *testing.T) {
				t.Parallel()
				base := sandboxTree(t, map[string]string{
					row.importer:  importerOf("main", [2]string{row.path, "Zone"}),
					"r/dep.yammm": sandboxedZone,
					"r/yammm.mod": "",
				})
				root := filepath.Join(base, "r")
				entry := filepath.Join(base, filepath.FromSlash(row.importer))
				s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
					switch how {
					case "defaulted":
						return schema.Load(t.Context(), entry, schema.WithWarnings(warn))
					case "explicit":
						return schema.Load(t.Context(), entry, schema.WithModuleRoot(root), schema.WithWarnings(warn))
					}
					sources := map[string][]byte{
						entry:                            []byte(importerOf("main", [2]string{row.path, "Zone"})),
						filepath.Join(root, "dep.yammm"): []byte(sandboxedZone),
					}
					if how == "not on disk" {
						root = filepath.Join(base, "gone", "r")
						sources = map[string][]byte{
							filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(row.importer, "r/"))): sources[entry],
							filepath.Join(root, "dep.yammm"):                                                []byte(sandboxedZone),
						}
						entry = filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(row.importer, "r/")))
					}
					return schema.LoadSourcesWithEntry(t.Context(), sources, entry, schema.WithModuleRoot(root),
						schema.WithSourcesOnly(how == "sources only"), schema.WithWarnings(warn))
				})
				wantEscapeAlone(t, s, res)
			})
		}
	}
}

// TestLoadSourcesWithEntry_AMissUnderARootNotOnDiskSaysSo holds the miss of an
// import under a module root that is not on disk to E_IMPORT_RESOLVE naming
// why no file answers it.
func TestLoadSourcesWithEntry_AMissUnderARootNotOnDiskSaysSo(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "gone", "r")
	entry := filepath.Join(root, "main.yammm")
	s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
			entry: []byte(importerOf("main", [2]string{"./dep", "Zone"})),
		}, entry, schema.WithModuleRoot(root), schema.WithWarnings(warn))
	})
	if !s.IsZero() {
		t.Fatal("the import loaded")
	}
	wantCounts(t, res, map[diag.Code]int{diag.E_IMPORT_RESOLVE: 1})
	for issue := range res.Issues() {
		if !strings.Contains(issue.Message(), "the module root is not on disk") {
			t.Errorf("got %q; want it to say the module root is not on disk", issue.Message())
		}
	}
}
