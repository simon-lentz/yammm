package schema_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/moduleroot"
	"github.com/simon-lentz/yammm/internal/source"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

// backslashRule is the sentence errImportBackslash states to a user. The tests
// below read it, so a reworded refusal that stops naming the rule fails here.
const backslashRule = "an import path separates its segments with / and holds no backslash"

// TestImportPath_BackslashIsRefused holds every import path holding a backslash
// to one E_IMPORT_RESOLVE naming the separator rule. A backslash reaches the
// path only through an escape, so every row writes one.
func TestImportPath_BackslashIsRefused(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)

	rows := []struct {
		name       string
		importPath string
	}{
		{"a relative path", `./a\b`},
		{"a parent-relative path", `../a\b`},
		{"a module-style path", `a\b`},
		{"a leading backslash", `\a`},
		{"a trailing backslash", `./a\`},
	}

	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			entry := filepath.Join(root, "main.yammm")
			writeHostPathFile(t, entry,
				"schema \"main\"\n\nimport \""+strings.ReplaceAll(row.importPath, `\`, `\\`)+"\" as d\n\ntype T {\n\tid String primary\n}\n")

			s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), entry, schema.WithModuleRoot(root), schema.WithWarnings(warn))
			})
			if !s.IsZero() {
				t.Fatalf("import %q loaded", row.importPath)
			}
			var got []string
			named := false
			for issue := range res.Issues() {
				got = append(got, issue.Code().String()+": "+issue.Message())
				if issue.Code() == diag.E_IMPORT_RESOLVE && strings.Contains(issue.Message(), backslashRule) {
					named = true
				}
			}
			if !named {
				t.Errorf("no E_IMPORT_RESOLVE naming the separator rule; got %q", got)
			}
		})
	}
}

// TestImportPath_BackslashRefusalIsLoadBearing holds the refusal to a file the
// import would otherwise reach: on Unix a backslash is an ordinary file-name
// character, so a\b.yammm is one file and the load would succeed without the
// rule. Windows reads the same import as the path a/b.
func TestImportPath_BackslashRefusalIsLoadBearing(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a backslash is a path separator on Windows, so a\\b.yammm is not one file name")
	}
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)

	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, `a\b.yammm`),
		[]byte("schema \"dep\"\n\ntype Dep {\n\tid String primary\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(root, "main.yammm")
	writeHostPathFile(t, entry,
		"schema \"main\"\n\nimport \"./a\\\\b\" as d\n\ntype T {\n\tid String primary\n\t--> USES (one) d.Dep\n}\n")

	s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), entry, schema.WithModuleRoot(root), schema.WithWarnings(warn))
	})
	if !s.IsZero() {
		t.Fatal("the import reached the file a\\b.yammm names on this host")
	}
	named := false
	for issue := range res.Issues() {
		if issue.Code() == diag.E_IMPORT_RESOLVE && strings.Contains(issue.Message(), backslashRule) {
			named = true
		}
	}
	if !named {
		t.Errorf("the refusal did not name the separator rule: %v", res)
	}
}

// TestImportPath_ModuleStyleRequiresAModuleRoot holds the sentence a
// module-style import draws when no module root is in play. The clause after it
// names the root's provenance; this row reads the refusal itself.
func TestImportPath_ModuleStyleRequiresAModuleRoot(t *testing.T) {
	t.Parallel()

	sources := map[string][]byte{
		"/main.yammm": []byte("schema \"main\"\n\nimport \"lib/common\" as c\n\ntype T {\n\tid String primary\n}\n"),
	}
	s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(t.Context(), sources, "/main.yammm", schema.WithWarnings(warn))
	})
	if !s.IsZero() {
		t.Fatal("a module-style import resolved with no module root")
	}
	var got []string
	named := false
	for issue := range res.Issues() {
		got = append(got, issue.Code().String()+": "+issue.Message())
		if issue.Code() == diag.E_IMPORT_RESOLVE && strings.Contains(issue.Message(), "module-style imports require a module root") {
			named = true
		}
	}
	if !named {
		t.Errorf("no E_IMPORT_RESOLVE naming the module-root requirement; got %q", got)
	}
}

// writeImportRows writes each named file under root, parents included, with a
// schema body of its own.
func writeImportRows(t *testing.T, root string, names ...string) {
	t.Helper()
	for i, name := range names {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		body := "schema \"dep" + strconv.Itoa(i) + "\"\n\ntype Dep {\n\tid String primary\n}\n"
		writeHostPathFile(t, p, body)
	}
}

// TestImportPath_APathNamingNoFileIsRefused holds that a path with no file name
// draws E_IMPORT_RESOLVE though the dotfile or the sibling file the extension rule
// would reach is present.
func TestImportPath_APathNamingNoFileIsRefused(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)

	rows := []struct{ name, entry, importPath string }{
		{"empty", "main.yammm", ""},
		{"the importer's directory", "main.yammm", "./"},
		{"the importer's directory under the root", "sub/main.yammm", "./"},
		{"a parent directory", "sub/deep/main.yammm", "../"},
		{"a bare dot", "main.yammm", "."},
		{"a bare dot dot", "main.yammm", ".."},
		{"a dot segment last", "sub/main.yammm", "./a/."},
		{"a dot dot segment last", "sub/main.yammm", "./a/.."},
		{"a module-style dot dot segment last", "main.yammm", "a/.."},
		{"a path of one separator", "main.yammm", "/"},
		{"a path of separators", "main.yammm", "//"},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeImportRows(t, root, ".yammm", "..yammm", "...yammm", "sub.yammm", "sub/a.yammm", "sub/deep.yammm", "a.yammm", "a/...yammm", "sub/a/...yammm", "sub/a/..yammm")
			entry := filepath.Join(root, filepath.FromSlash(row.entry))
			writeHostPathFile(t, entry, "schema \"main\"\n\nimport \""+row.importPath+"\" as d\n\ntype T {\n\tid String primary\n}\n")

			s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), entry, schema.WithModuleRoot(root), schema.WithWarnings(warn))
			})
			if !s.IsZero() {
				t.Fatalf("import %q loaded", row.importPath)
			}
			wantCounts(t, res, map[diag.Code]int{diag.E_IMPORT_RESOLVE: 1})
			for issue := range res.Issues() {
				if !strings.Contains(issue.Message(), "ends in none") {
					t.Errorf("message = %q, want the file-name rule", issue.Message())
				}
			}
		})
	}
}

// TestImportPath_ATrailingSeparatorNamesNoFile holds that an import path ending
// in a separator ends in no file name, so it is refused at its declaration
// whatever the disk holds beside it, on disk and in memory alike.
func TestImportPath_ATrailingSeparatorNamesNoFile(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)

	for _, importPath := range []string{"sub/b/", "sub/b//", "sub/b.yammm/", "./sub/b/", "./sub/b//", "./sub/b.yammm/"} {
		t.Run(importPath, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeHostPathFile(t, filepath.Join(root, "sub", "b.yammm"), "schema \"want\"\n")
			writeHostPathFile(t, filepath.Join(root, "sub", "b", ".yammm"), "schema \"dotfile\"\n")
			main := "schema \"main\"\n\nimport \"" + importPath + "\" as d\n\ntype T {\n\tid String primary\n}\n"
			entry := filepath.Join(root, "main.yammm")
			writeHostPathFile(t, entry, main)

			for name, load := range map[string]func(warn func(diag.Issue)) (schema.Schema, error){
				"Load": func(warn func(diag.Issue)) (schema.Schema, error) {
					return schema.Load(t.Context(), entry, schema.WithModuleRoot(root), schema.WithWarnings(warn))
				},
				"in memory": func(warn func(diag.Issue)) (schema.Schema, error) {
					sources := map[string][]byte{"main.yammm": []byte(main), "sub/b.yammm": []byte("schema \"want\"\n")}
					return schema.LoadSourcesWithEntry(t.Context(), sources, "main.yammm", schema.WithSyntheticRoot("embedded://app"), schema.WithWarnings(warn))
				},
			} {
				s, res := diagtest.Capture(t, load)
				if !s.IsZero() {
					t.Fatalf("%s: import %q loaded", name, importPath)
				}
				wantCounts(t, res, map[diag.Code]int{diag.E_IMPORT_RESOLVE: 1})
				for issue := range res.Issues() {
					if issue.Span().Start.Line != 3 || !strings.Contains(issue.Message(), "ends in none") {
						t.Errorf("%s: import %q drew %q at line %d; want the refusal at its declaration, line 3", name, importPath, issue.Message(), issue.Span().Start.Line)
					}
				}
			}
		})
	}
}

// TestLoadSources_APathOfSeparatorsBindsNoSourceKey holds that the in-memory arm
// answers as the disk does, though a source sits under the key the extension rule
// would reach.
func TestLoadSources_APathOfSeparatorsBindsNoSourceKey(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for _, importPath := range []string{"/", "//", "///"} {
		sources := map[string][]byte{
			"main.yammm": []byte("schema \"main\"\n\nimport \"" + importPath + "\" as d\n\ntype T {\n\tid String primary\n}\n"),
			"/.yammm":    []byte("schema \"absolute\"\n"),
		}
		s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
			return schema.LoadSourcesWithEntry(t.Context(), sources, "main.yammm", schema.WithModuleRoot(root), schema.WithWarnings(warn))
		})
		if !s.IsZero() {
			t.Fatalf("import %q loaded", importPath)
		}
		wantCounts(t, res, map[diag.Code]int{diag.E_IMPORT_RESOLVE: 1})
	}
}

// TestSyntheticImportKey_RefusesATrailingSeparator holds the key rule to the
// loader's refusal of an import path that ends in no file name.
func TestSyntheticImportKey_RefusesATrailingSeparator(t *testing.T) {
	t.Parallel()
	for _, importPath := range []string{"sub/b/", "sub/b//", "sub/b.yammm/", "./sub/b/", "/"} {
		if key, err := source.SyntheticImportKey("m.yammm", importPath); err == nil {
			t.Errorf("SyntheticImportKey(%q) = %q; want a refusal", importPath, key)
		}
	}
}

// TestImportPath_SpellingTheRootEscapes holds that a relative path spelling the
// module root or an ancestor names the file beside that directory, above the root.
func TestImportPath_SpellingTheRootEscapes(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)

	rows := []struct{ name, importPath string }{
		{"the root", "../z"},
		{"an ancestor of the root", "../../base"},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			base := filepath.Join(t.TempDir(), "base")
			root := filepath.Join(base, "z")
			writeImportRows(t, base, "z.yammm", "../base.yammm", "z/..yammm", "z/...yammm")
			entry := filepath.Join(root, "m.yammm")
			writeHostPathFile(t, entry, "schema \"main\"\n\nimport \""+row.importPath+"\" as d\n\ntype T {\n\tid String primary\n}\n")

			s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), entry, schema.WithModuleRoot(root), schema.WithWarnings(warn))
			})
			if !s.IsZero() {
				t.Fatalf("import %q loaded", row.importPath)
			}
			wantCounts(t, res, map[diag.Code]int{diag.E_PATH_ESCAPE: 1})
		})
	}
}

// TestSyntheticImportPath_APathNamingNoFileIsRefused holds the same refusal where
// a load looks imports up by key, and in the function that states the key rule.
func TestSyntheticImportPath_APathNamingNoFileIsRefused(t *testing.T) {
	t.Parallel()
	for _, importPath := range []string{"", "./", "../", ".", "..", "./a/..", "/", "//"} {
		t.Run(importPath, func(t *testing.T) {
			t.Parallel()
			if key, err := source.SyntheticImportKey("sub/m.yammm", importPath); err == nil {
				t.Errorf("SyntheticImportKey = %q, want a refusal", key)
			}
			sources := map[string][]byte{
				"sub/m.yammm": []byte("schema \"main\"\n\nimport \"" + importPath + "\" as d\n\ntype T {\n\tid String primary\n}\n"),
				"sub.yammm":   []byte("schema \"dep\"\n"),
				"..yammm":     []byte("schema \"dot\"\n"),
				".yammm":      []byte("schema \"empty\"\n"),
			}
			s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.LoadSourcesWithEntry(t.Context(), sources, "sub/m.yammm", schema.WithSyntheticRoot("test://r"), schema.WithWarnings(warn))
			})
			if !s.IsZero() {
				t.Fatalf("import %q loaded", importPath)
			}
			wantCounts(t, res, map[diag.Code]int{diag.E_IMPORT_RESOLVE: 1})
		})
	}
}

// TestImportPath_UnderARegularFileIsNotADirectory holds an import whose path
// climbs into a regular file to one refusal on every host: Windows answers the
// open as a missing path, so the loader judges the first element above it that
// exists, and the open reads "not a directory" as Unix's own answer does.
func TestImportPath_UnderARegularFileIsNotADirectory(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)

	for _, importPath := range []string{"./plain/dep", "plain/dep", "./plain/deeper/dep"} {
		t.Run(importPath, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeHostPathFile(t, filepath.Join(root, "plain"), "not a directory\n")
			entry := filepath.Join(root, "main.yammm")
			writeHostPathFile(t, entry, "schema \"main\"\n\nimport \""+importPath+"\" as d\n\ntype T {\n\tid String primary\n}\n")
			_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), entry, schema.WithModuleRoot(root), schema.WithWarnings(warn))
			})
			var got []string
			for issue := range res.Issues() {
				got = append(got, issue.Code().String()+": "+issue.Message())
				if issue.Code() == diag.E_IMPORT_RESOLVE && strings.Contains(issue.Message(), ".yammm\": not a directory;") {
					return
				}
			}
			t.Errorf("import %q under a regular file: got %q; want an E_IMPORT_RESOLVE whose open reads \"not a directory\"", importPath, got)
		})
	}
}

// TestLoad_APathThatNamesNoFileDerivesNoAlias holds each import whose path names
// no file to its own E_IMPORT_RESOLVE: no alias is derived from such a path, so
// two of them draw no duplicate-alias report, and one beside an import whose
// alias the path would have derived leaves that import loading.
func TestLoad_APathThatNamesNoFileDerivesNoAlias(t *testing.T) {
	t.Parallel()
	for name, row := range map[string]struct {
		imports []string
		refused int
	}{
		"two ending in a separator":                  {[]string{"./a/", "./b/"}, 2},
		"two ending in a dot-dot segment":            {[]string{"./a/..", "./b/.."}, 2},
		"one beside the alias it would have derived": {[]string{"./n", "./a/"}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			var b strings.Builder
			b.WriteString("schema \"main\"\n\n")
			for _, p := range row.imports {
				b.WriteString("import \"" + p + "\"\n")
			}
			b.WriteString("\ntype M {\n\tid String primary\n}\n")
			entry := filepath.Join(dir, "main.yammm")
			writeHostPathFile(t, entry, b.String())
			for _, f := range []string{"a.yammm", "b.yammm", "n.yammm"} {
				writeHostPathFile(t, filepath.Join(dir, f), "schema \""+strings.TrimSuffix(f, ".yammm")+"\"\n")
			}
			_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), entry, schema.WithModuleRoot(dir), schema.WithWarnings(warn))
			})
			wantCounts(t, res, map[diag.Code]int{diag.E_IMPORT_RESOLVE: row.refused})
			for issue := range res.Issues() {
				for _, d := range issue.Details() {
					if d.Key == diag.DetailKeyAlias && d.Value == "" {
						t.Errorf("%s carries an empty alias detail", issue.Code())
					}
				}
			}
		})
	}
	t.Run("where no import is taken", func(t *testing.T) {
		t.Parallel()
		_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
			return schema.LoadString(t.Context(), "schema \"main\"\n\nimport \"./a/\"\nimport \"./b/\"\n\ntype M {\n\tid String primary\n}\n", "main", schema.WithWarnings(warn))
		})
		wantCounts(t, res, map[diag.Code]int{diag.E_IMPORT_NOT_ALLOWED: 1})
	})
}
