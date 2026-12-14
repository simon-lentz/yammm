package schema_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/source"
	"github.com/simon-lentz/yammm/schema"
)

// syntheticRootSources holds an entry that imports its dependency module-style, which both import guards
// reject without a synthetic root.
func syntheticRootSources() map[string][]byte {
	return map[string][]byte{
		"a/b/x.yammm": []byte(`schema "core"

type Region {
	code String primary
}
`),
		"main.yammm": []byte(`schema "app"

import "a/b/x" as core

type County {
	fips String primary
	--> IN_REGION (one) core.Region
}
`),
	}
}

func firstError(result diag.Result) string {
	var b strings.Builder
	for _, issue := range slices.Collect(result.Issues()) {
		b.WriteString(issue.Message())
		b.WriteString("; ")
	}
	return b.String()
}

func typeIDByName(t *testing.T, s schema.Schema) map[string]schema.TypeID {
	t.Helper()
	out := map[string]schema.TypeID{}
	for cs := range s.Closure() {
		for ty := range cs.Types() {
			out[ty.Name()] = ty.ID()
		}
	}
	return out
}

// StructuralHash is path-independent, so it agrees across the two loads while every SchemaPath differs.
func TestWithSyntheticRoot_SameSchemaDifferentIdentities(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	disk, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(ctx, syntheticRootSources(), "main.yammm", schema.WithModuleRoot("/project"), schema.WithWarnings(warn))
	})
	if diagtest.Err(res) != nil {
		t.Fatalf("module-root load: %s", firstError(res))
	}
	embedded, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(ctx, syntheticRootSources(), "main.yammm",
			schema.WithSourcesOnly(true), schema.WithSyntheticRoot("embedded://app"), schema.WithWarnings(warn))
	})
	if diagtest.Err(res) != nil {
		t.Fatalf("synthetic-root load: %s", firstError(res))
	}

	if got, want := schema.StructuralHash(embedded), schema.StructuralHash(disk); got != want {
		t.Errorf("StructuralHash differs across roots: got %s, want %s", got, want)
	}

	diskIDs, embeddedIDs := typeIDByName(t, disk), typeIDByName(t, embedded)
	if len(embeddedIDs) != len(diskIDs) {
		t.Fatalf("closure type counts differ: synthetic %d, module-root %d", len(embeddedIDs), len(diskIDs))
	}
	for name, embeddedID := range embeddedIDs {
		diskID, ok := diskIDs[name]
		if !ok {
			t.Fatalf("type %q absent from the module-root load", name)
		}
		if embeddedID.SchemaPath().String() == diskID.SchemaPath().String() {
			t.Errorf("type %q kept its schema path across roots: %s", name, embeddedID.SchemaPath())
		}
		if !strings.HasPrefix(embeddedID.SchemaPath().String(), "embedded://app/") {
			t.Errorf("type %q is not under the synthetic root: %s", name, embeddedID.SchemaPath())
		}
	}
}

// A consumer's persisted snapshots are keyed to the derived string byte for byte, so a change of
// normalization would re-key every one.
func TestWithSyntheticRoot_DerivedIdentityIsExact(t *testing.T) {
	t.Parallel()

	s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(t.Context(), syntheticRootSources(), "main.yammm",
			schema.WithSourcesOnly(true), schema.WithSyntheticRoot("embedded://root"), schema.WithWarnings(warn))
	})
	if diagtest.Err(res) != nil {
		t.Fatalf("load: %s", firstError(res))
	}

	if got, want := s.SourceID().String(), "embedded://root/main.yammm"; got != want {
		t.Errorf("entry identity = %q, want %q", got, want)
	}
	ids := typeIDByName(t, s)
	if got, want := ids["Region"].SchemaPath().String(), "embedded://root/a/b/x.yammm"; got != want {
		t.Errorf("imported identity = %q, want %q", got, want)
	}
}

func TestWithSyntheticRoot_ModuleStyleImportResolves(t *testing.T) {
	t.Parallel()

	s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(t.Context(), syntheticRootSources(), "main.yammm",
			schema.WithSourcesOnly(true), schema.WithSyntheticRoot("embedded://app"), schema.WithWarnings(warn))
	})
	if diagtest.Err(res) != nil {
		t.Fatalf("load: %s", firstError(res))
	}
	if len(slices.Collect(s.Imports())) != 1 {
		t.Fatalf("expected one import, got %d", len(slices.Collect(s.Imports())))
	}
	if slices.Collect(s.Imports())[0].Schema().IsZero() {
		t.Error("the import resolved to no schema")
	}
}

// "./dep" from "main.yammm" is "dep.yammm", and so is "../dep" from "sub/main.yammm".
func TestWithSyntheticRoot_RelativeImportResolvesByKey(t *testing.T) {
	t.Parallel()

	dep := []byte("schema \"core\"\n\ntype Region {\n\tcode String primary\n}\n")
	main := func(imp string) []byte {
		return []byte("schema \"app\"\n\nimport \"" + imp + "\" as core\n\n" +
			"type County {\n\tfips String primary\n\t--> IN_REGION (one) core.Region\n}\n")
	}
	for _, tc := range []struct {
		name, entry, imp, depKey, wantID string
	}{
		{"sibling", "main.yammm", "./dep", "dep.yammm", "embedded://app/dep.yammm"},
		{"parent", "sub/main.yammm", "../dep", "dep.yammm", "embedded://app/dep.yammm"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sources := map[string][]byte{tc.depKey: dep, tc.entry: main(tc.imp)}
			s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.LoadSourcesWithEntry(t.Context(), sources, tc.entry,
					schema.WithSourcesOnly(true), schema.WithSyntheticRoot("embedded://app"), schema.WithWarnings(warn))
			})
			if diagtest.Err(res) != nil {
				t.Fatalf("load: %s", firstError(res))
			}
			if got := slices.Collect(s.Imports())[0].ResolvedSourceID().String(); got != tc.wantID {
				t.Errorf("import resolved to %q, want %q", got, tc.wantID)
			}
		})
	}
}

// Each of these keys cleans to ".", which is the root itself and not a source.
func TestWithSyntheticRoot_KeyResolvingToRootIsError(t *testing.T) {
	t.Parallel()

	for _, key := range []string{"", ".", "./", "a/.."} {
		t.Run("key="+key, func(t *testing.T) {
			t.Parallel()
			sources := map[string][]byte{key: []byte("schema \"s\"\n\ntype T {\n\tid String primary\n}\n")}
			_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.LoadSourcesWithEntry(t.Context(), sources, key,
					schema.WithSourcesOnly(true), schema.WithSyntheticRoot("embedded://app"), schema.WithWarnings(warn))
			})
			if diagtest.Err(res) == nil {
				t.Fatalf("expected key %q to be rejected", key)
			}
			if msg := firstError(res); !strings.Contains(msg, "resolves to the synthetic root itself") {
				t.Errorf("expected the root-itself error, got: %s", msg)
			}
		})
	}
}

// A key that looks absolute only once cleaned or in NFC is refused as its normalized spelling is.
func TestWithSyntheticRoot_AbsoluteKeyIsError(t *testing.T) {
	t.Parallel()

	for _, key := range []string{"/abs/main.yammm", "C:/main.yammm", "./C:/main.yammm", "a/../C:/main.yammm", "\u212a:/main.yammm"} {
		sources := map[string][]byte{key: []byte("schema \"s\"\n\ntype T {\n\tid String primary\n}\n")}
		_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
			return schema.LoadSourcesWithEntry(t.Context(), sources, key,
				schema.WithSourcesOnly(true), schema.WithSyntheticRoot("embedded://app"), schema.WithWarnings(warn))
		})
		if diagtest.Err(res) == nil {
			t.Errorf("expected the key %q to be rejected", key)
			continue
		}
		if msg := firstError(res); !strings.Contains(msg, "must be relative to the synthetic root") {
			t.Errorf("key %q: expected the relative-key error, got: %s", key, msg)
		}
	}
}

// A key names a file, and each of these names a directory above the root.
func TestWithSyntheticRoot_KeyNamingADirectoryAboveTheRootIsError(t *testing.T) {
	t.Parallel()

	for _, key := range []string{"..", "../..", "a/../..", "../x/.."} {
		sources := map[string][]byte{key: []byte("schema \"s\"\n\ntype T {\n\tid String primary\n}\n")}
		_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
			return schema.LoadSourcesWithEntry(t.Context(), sources, key,
				schema.WithSourcesOnly(true), schema.WithSyntheticRoot("embedded://app"), schema.WithWarnings(warn))
		})
		if msg := firstError(res); !strings.Contains(msg, "names a directory above the synthetic root") {
			t.Errorf("key %q: expected the directory error, got: %s", key, msg)
		}
	}
}

// The pre-registered key and the import-resolved candidate are spelled differently and must land on one
// identity.
func TestWithSyntheticRoot_DotSlashKeyMatchesBareKey(t *testing.T) {
	t.Parallel()

	src := syntheticRootSources()
	dotted := map[string][]byte{
		"./a/b/x.yammm": src["a/b/x.yammm"],
		"./main.yammm":  src["main.yammm"],
	}
	s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(t.Context(), dotted, "./main.yammm",
			schema.WithSourcesOnly(true), schema.WithSyntheticRoot("embedded://root"), schema.WithWarnings(warn))
	})
	if diagtest.Err(res) != nil {
		t.Fatalf("load: %s", firstError(res))
	}
	if got, want := s.SourceID().String(), "embedded://root/main.yammm"; got != want {
		t.Errorf("entry identity = %q, want %q", got, want)
	}
	if got, want := typeIDByName(t, s)["Region"].SchemaPath().String(), "embedded://root/a/b/x.yammm"; got != want {
		t.Errorf("imported identity = %q, want %q", got, want)
	}
}

// schema/gogen writes a key outside the root for an entry that sits outside the module root. The identity
// keeps the "..", because the joined string is never cleaned.
func TestWithSyntheticRoot_KeyEscapingRootResolves(t *testing.T) {
	t.Parallel()

	src := syntheticRootSources()
	sources := map[string][]byte{
		"a/b/x.yammm":   src["a/b/x.yammm"],
		"../main.yammm": src["main.yammm"],
	}
	s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(t.Context(), sources, "../main.yammm",
			schema.WithSourcesOnly(true), schema.WithSyntheticRoot("embedded://root"), schema.WithWarnings(warn))
	})
	if diagtest.Err(res) != nil {
		t.Fatalf("load: %s", firstError(res))
	}
	if got, want := s.SourceID().String(), "embedded://root/../main.yammm"; got != want {
		t.Errorf("entry identity = %q, want %q", got, want)
	}
	if len(slices.Collect(s.Imports())) != 1 || slices.Collect(s.Imports())[0].Schema().IsZero() {
		t.Error("the module-style import did not resolve from an escaping entry key")
	}
}

// A consumer that adds a slash or capitalizes the scheme must not re-key its snapshots.
func TestWithSyntheticRoot_NormalizedRootMintsOneIdentity(t *testing.T) {
	t.Parallel()

	for root, want := range map[string]string{
		"embedded://root":          "embedded://root/main.yammm",
		"embedded://root/":         "embedded://root/main.yammm",
		"embedded://root///":       "embedded://root/main.yammm",
		"embedded://root/.":        "embedded://root/main.yammm",
		"EMBEDDED://root":          "embedded://root/main.yammm",
		"embedded://root/sub":      "embedded://root/sub/main.yammm",
		"embedded://root/sub///":   "embedded://root/sub/main.yammm",
		"embedded://root//sub":     "embedded://root/sub/main.yammm",
		"embedded://root/./sub":    "embedded://root/sub/main.yammm",
		"embedded://root/sub/x/..": "embedded://root/sub/main.yammm",
		"Embedded://root/sub":      "embedded://root/sub/main.yammm",
		"embedded://cafe\u0301":    "embedded://caf\u00e9/main.yammm",
		"embedded://caf\u00e9":     "embedded://caf\u00e9/main.yammm",
	} {
		t.Run("root="+root, func(t *testing.T) {
			t.Parallel()
			s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.LoadSourcesWithEntry(t.Context(), syntheticRootSources(), "main.yammm",
					schema.WithSourcesOnly(true), schema.WithSyntheticRoot(root), schema.WithWarnings(warn))
			})
			if diagtest.Err(res) != nil {
				t.Fatalf("load: %s", firstError(res))
			}
			if got := s.SourceID().String(); got != want {
				t.Errorf("entry identity = %q, want %q", got, want)
			}
		})
	}
}

// Without an authority, "embedded://" and "embedded:" would both join main.yammm as "embedded:/main.yammm". A
// root with no scheme, such as ".", reads as a directory.
func TestWithSyntheticRoot_RootNamesAnAuthority(t *testing.T) {
	t.Parallel()

	for _, root := range []string{
		"embedded://", "embedded:///", "embedded:///app", "embedded:", "embedded:app",
		".", "app", "C:app", "://app", "1x://app", "em bedded://app", "C://app",
		`embedded://app\sub`, `embedded://a\pp`, "embedded://app/..", "embedded://app/../x", "embedded://app/sub/../../x",
	} {
		t.Run("root="+root, func(t *testing.T) {
			t.Parallel()
			if _, msg := loadUnderRoot(t, root); !strings.HasPrefix(msg, refusedRoot(root)) {
				t.Errorf("root %q: %q, want it refused by its form", root, msg)
			}
		})
	}
	for _, root := range []string{"embedded://app", "x-y.z+1://app", "test://unit/fixtures"} {
		if _, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
			return schema.LoadSourcesWithEntry(t.Context(), syntheticRootSources(), "main.yammm",
				schema.WithSourcesOnly(true), schema.WithSyntheticRoot(root), schema.WithWarnings(warn))
		}); diagtest.Err(res) != nil {
			t.Errorf("root %q: %s", root, firstError(res))
		}
	}
}

// Windows would read a\b.yammm as a/b.yammm and every other host as one file name.
func TestWithSyntheticRoot_BackslashKeyIsRefusedOnEveryHost(t *testing.T) {
	t.Parallel()

	src := syntheticRootSources()
	for _, tc := range []struct{ name, entry, dep string }{
		{"the entry", `sub\main.yammm`, "a/b/x.yammm"},
		{"an imported source's key", "main.yammm", `a\b/x.yammm`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sources := map[string][]byte{tc.entry: src["main.yammm"], tc.dep: src["a/b/x.yammm"]}
			_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.LoadSourcesWithEntry(t.Context(), sources, tc.entry,
					schema.WithSourcesOnly(true), schema.WithSyntheticRoot("embedded://app"), schema.WithWarnings(warn))
			})
			if diagtest.Err(res) == nil {
				t.Fatal("expected a key holding a backslash to be rejected")
			}
			if msg := firstError(res); !strings.Contains(msg, "holds a backslash") || !strings.Contains(msg, "under synthetic root embedded://app") {
				t.Errorf("expected the backslash error under the root, got: %s", msg)
			}
		})
	}
}

// An absolute-looking root would collide with file-backed identities.
func TestWithSyntheticRoot_InvalidRoot(t *testing.T) {
	t.Parallel()

	for _, root := range []string{"", "/", "/embedded", "C:/embedded"} {
		t.Run("root="+root, func(t *testing.T) {
			t.Parallel()
			if _, msg := loadUnderRoot(t, root); !strings.HasPrefix(msg, refusedRoot(root)) {
				t.Errorf("root %q: %q, want it refused by its form", root, msg)
			}
		})
	}
}

func TestWithSyntheticRoot_IsHermeticByItself(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "a", "b"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a", "b", "x.yammm"), syntheticRootSources()["a/b/x.yammm"], 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	for name, opts := range map[string][]schema.Option{
		"the root alone":            {schema.WithSyntheticRoot("embedded://app")},
		"the root and sources-only": {schema.WithSourcesOnly(true), schema.WithSyntheticRoot("embedded://app")},
	} {
		t.Run(name, func(t *testing.T) {
			s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.LoadSourcesWithEntry(t.Context(), syntheticRootSources(), "main.yammm", append([]schema.Option{schema.WithWarnings(warn)}, opts...)...)
			})
			if s.IsZero() || (diagtest.Err(res) != nil) {
				t.Fatalf("the load failed: %s", firstError(res))
			}
			entryOnly := map[string][]byte{"main.yammm": syntheticRootSources()["main.yammm"]}
			_, res = diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.LoadSourcesWithEntry(t.Context(), entryOnly, "main.yammm", append([]schema.Option{schema.WithWarnings(warn)}, opts...)...)
			})
			const want = `cannot read import "a/b/x": not among the pre-registered sources; synthetic root embedded://app; `
			if !res.HasCode(diag.E_IMPORT_RESOLVE) || firstError(res) != want {
				t.Errorf("an import the sources do not hold drew %q; want E_IMPORT_RESOLVE %q", firstError(res), want)
			}
		})
	}
}

// "The option was not given" and "the option was given a bad value" must stay apart.
func TestWithSyntheticRoot_EmptyRootIsNotSilentlyIgnored(t *testing.T) {
	t.Parallel()

	_, err := schema.LoadSourcesWithEntry(t.Context(), syntheticRootSources(), "main.yammm",
		schema.WithSourcesOnly(true), schema.WithSyntheticRoot(""))
	if err == nil {
		t.Fatal("expected an empty synthetic root to be rejected")
	}
}

// A load registers the imported source under exactly the key the function returns, and where the function
// refuses, the load refuses too.
func TestSyntheticImportKey_IsTheLoadersLookup(t *testing.T) {
	t.Parallel()

	const root = "embedded://app"
	dep := []byte("schema \"core\"\n\ntype Region {\n\tcode String primary\n}\n")
	for _, tc := range []struct {
		name, importer, imp, want string
	}{
		{"module-style", "main.yammm", "dep", "dep.yammm"},
		{"module-style with the extension", "main.yammm", "lib/dep.yammm", "lib/dep.yammm"},
		{"module-style from a nested importer", "a/b/main.yammm", "lib/dep", "lib/dep.yammm"},
		{"a sibling", "a/b/main.yammm", "./dep", "a/b/dep.yammm"},
		{"a parent", "a/b/main.yammm", "../dep", "a/dep.yammm"},
		{"above the root", "a/main.yammm", "../../dep", ""},
		{"from an importer above the root", "../x/main.yammm", "./dep", ""},
		{"cleaned", "main.yammm", "lib/./x/../dep", "lib/dep.yammm"},
		{"a decomposed name", "main.yammm", "café/dep", "café/dep.yammm"},
		{"a backslash", "main.yammm", `lib\dep`, ""},
		{"a path whose last segment is a dot dot", "a/main.yammm", "./x.yammm/..", ""},
		{"an importer key that names a directory", "sub/main.yammm/", "./dep", ""},
		{"an importer key with a dot segment", "sub/./main.yammm", "../dep", "dep.yammm"},
		{"an importer key holding a backslash", `sub\main.yammm`, "./dep", ""},
		{"an absolute importer key", "/abs/main.yammm", "./dep", ""},
		{"an importer key that cleans to a drive", "./C:/main.yammm", "./dep", ""},
		{"an import NFC turns into a drive", "main.yammm", "\u212a:/x", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := source.SyntheticImportKey(tc.importer, tc.imp)
			if tc.want == "" {
				if err == nil {
					t.Fatalf("SyntheticImportKey = %q, want an error", got)
				}
			} else if err != nil || got != tc.want {
				t.Fatalf("SyntheticImportKey = (%q, %v), want %q", got, err, tc.want)
			}

			main := []byte("schema \"app\"\n\nimport \"" + strings.ReplaceAll(tc.imp, `\`, `\\`) + "\" as core\n\n" +
				"type County {\n\tfips String primary\n\t--> IN_REGION (one) core.Region\n}\n")
			sources := map[string][]byte{tc.importer: main}
			if tc.want != "" {
				sources[tc.want] = dep
			} else {
				sources[tc.imp+".yammm"] = dep
			}
			s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.LoadSourcesWithEntry(t.Context(), sources, tc.importer,
					schema.WithSourcesOnly(true), schema.WithSyntheticRoot(root), schema.WithWarnings(warn))
			})
			if tc.want == "" {
				if diagtest.Err(res) == nil {
					t.Fatal("the loader accepted an import SyntheticImportKey refuses")
				}
				return
			}
			if diagtest.Err(res) != nil {
				t.Fatalf("load: %s", firstError(res))
			}
			if id := slices.Collect(s.Imports())[0].ResolvedSourceID().String(); id != root+"/"+tc.want {
				t.Errorf("the loader resolved %q to %q, want %q", tc.imp, id, root+"/"+tc.want)
			}
		})
	}
}

// The key is judged once cleaned and in NFC, whatever the sources hold at it.
func TestWithSyntheticRoot_AnImportAboveTheRootEscapes(t *testing.T) {
	t.Parallel()
	dep := []byte("schema \"core\"\n\ntype Region {\n\tcode String primary\n}\n")
	for _, tc := range []struct{ name, entry, imp, depKey string }{
		{"from the root", "main.yammm", "../dep", "../dep.yammm"},
		{"through a subdirectory", "a/main.yammm", "../../dep", "../dep.yammm"},
		{"module-style, climbing by text", "main.yammm", "a/../../dep", "../dep.yammm"},
		{"from an importer above the root", "../x/main.yammm", "./dep", "../x/dep.yammm"},
		{"absolute", "main.yammm", "/dep", "dep.yammm"},
		{"absolute, holding a format character", "main.yammm", "/de\u200bp", "dep.yammm"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			main := []byte("schema \"app\"\n\nimport \"" + tc.imp + "\" as core\n\ntype County {\n\tfips String primary\n\t--> IN_REGION (one) core.Region\n}\n")
			s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{tc.depKey: dep, tc.entry: main}, tc.entry,
					schema.WithSyntheticRoot("embedded://app"), schema.WithWarnings(warn))
			})
			if !s.IsZero() {
				t.Fatal("an import above the synthetic root loaded")
			}
			wantCounts(t, res, map[diag.Code]int{diag.E_PATH_ESCAPE: 1})
			for issue := range res.Issues() {
				if issue.Span().Start.Line != 3 || !strings.Contains(issue.Message(), "escapes the synthetic root") {
					t.Errorf("%q at line %d, want the synthetic root's escape at the declaration, line 3", issue.Message(), issue.Span().Start.Line)
				}
			}
		})
	}
}

// A colon is refused in an import path on every host, so the path is E_IMPORT_RESOLVE on its text before any
// root judges where it leads.
func TestWithSyntheticRoot_ADriveSpellingIsRefusedOnItsText(t *testing.T) {
	t.Parallel()
	dep := []byte("schema \"core\"\n\ntype Region {\n\tcode String primary\n}\n")
	for _, imp := range []string{"C:/dep", "./C:/dep", "\u212a:/dep"} {
		t.Run(imp, func(t *testing.T) {
			t.Parallel()
			main := []byte("schema \"app\"\n\nimport \"" + imp + "\" as core\n\ntype County {\n\tfips String primary\n\t--> IN_REGION (one) core.Region\n}\n")
			s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{"dep.yammm": dep, "main.yammm": main}, "main.yammm",
					schema.WithSyntheticRoot("embedded://app"), schema.WithWarnings(warn))
			})
			if !s.IsZero() {
				t.Fatal("an import spelling a drive loaded")
			}
			wantCounts(t, res, map[diag.Code]int{diag.E_IMPORT_RESOLVE: 1})
			for issue := range res.Issues() {
				if issue.Span().Start.Line != 3 || !strings.Contains(issue.Message(), "which Windows refuses in a file name") {
					t.Errorf("%q at line %d, want the character rule at the declaration, line 3", issue.Message(), issue.Span().Start.Line)
				}
			}
		})
	}
}

// "..x" is a name, not a climb.
func TestWithSyntheticRoot_ANameThatBeginsWithTwoDotsStaysUnderTheRoot(t *testing.T) {
	t.Parallel()
	dep := []byte("schema \"core\"\n\ntype Region {\n\tcode String primary\n}\n")
	for _, imp := range []string{"..x/dep", "./..x/dep"} {
		t.Run(imp, func(t *testing.T) {
			t.Parallel()
			main := []byte("schema \"app\"\n\nimport \"" + imp + "\" as core\n\ntype County {\n\tfips String primary\n\t--> IN_REGION (one) core.Region\n}\n")
			s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{"..x/dep.yammm": dep, "main.yammm": main}, "main.yammm",
					schema.WithSyntheticRoot("embedded://app"), schema.WithWarnings(warn))
			})
			if s.IsZero() || res.Len() != 0 {
				t.Fatalf("import %q drew %v; want it loaded", imp, issueCodes(res))
			}
		})
	}
}
