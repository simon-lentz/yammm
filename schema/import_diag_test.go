package schema_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/internal/module"
	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/schema"
)

func resolutionIssue(t *testing.T, res diagnostic.Result, code diagnostic.Code) (diagnostic.Issue, map[string]string) {
	t.Helper()
	for issue := range res.Issues() {
		if issue.Code() != code {
			continue
		}
		details := map[string]string{}
		for _, d := range issue.Details() {
			details[d.Key] = d.Value
		}
		return issue, details
	}
	require.Failf(t, "missing issue", "no %s issue in %v", code, res)
	return diagnostic.Issue{}, nil
}

// assertProvenance checks the detail keys, which serve --json and library callers, and the message, which
// serves the text renderer and the plugin hook: neither prints details.
func assertProvenance(t *testing.T, issue diagnostic.Issue, details map[string]string, wantRoot, wantOrigin, wantMessagePart string) {
	t.Helper()
	assert.Contains(t, details, diagnostic.DetailKeyModuleRoot)
	assert.Equal(t, wantRoot, details[diagnostic.DetailKeyModuleRoot])
	assert.Contains(t, details, diagnostic.DetailKeyModuleRootOrigin)
	assert.Equal(t, wantOrigin, details[diagnostic.DetailKeyModuleRootOrigin])
	assert.Contains(t, issue.Message(), wantMessagePart)
}

// The entry imports a module-style path that does not exist, so every root arrangement reaches the same
// failure.
func writeBrokenImportTree(t *testing.T) (root, entry string) {
	t.Helper()
	root = t.TempDir()
	sub := filepath.Join(root, "sub")
	require.NoError(t, os.MkdirAll(sub, 0o750))
	entry = filepath.Join(sub, "entry.yammm")
	src := "schema \"entry\"\n\nimport \"lib/missing\" as m\n\ntype T {\n\tid String primary\n\t--> USES (one) m.P\n}\n"
	require.NoError(t, os.WriteFile(entry, []byte(src), 0o600))
	return root, entry
}

func TestImportResolveProvenance_Default(t *testing.T) {
	t.Parallel()
	schematest.RequireNoModuleRoot(t)

	_, entry := writeBrokenImportTree(t)

	_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), entry, schema.WithWarnings(warn))
	})
	issue, details := resolutionIssue(t, res, schema.E_IMPORT_RESOLVE)
	assertProvenance(t, issue, details,
		rootIdentity(t, filepath.Dir(entry)), diagnostic.ModuleRootDefault, "defaulted to the entry schema's directory")

	assert.Contains(t, issue.Message(), module.Marker, "the remedy names the marker")
}

func TestImportResolveProvenance_Discovered(t *testing.T) {
	t.Parallel()
	schematest.RequireNoModuleRoot(t)

	root, entry := writeBrokenImportTree(t)
	writeMarker(t, root, "")

	_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), entry, schema.WithWarnings(warn))
	})
	issue, details := resolutionIssue(t, res, schema.E_IMPORT_RESOLVE)
	id := rootIdentity(t, root)
	assertProvenance(t, issue, details, id, diagnostic.ModuleRootDiscovered,
		"; module root "+id+", discovered from "+id+"/"+module.Marker)
	assert.True(t, strings.HasSuffix(issue.Message(), id+"/"+module.Marker), "message %q does not end with its marker", issue.Message())
}

func TestImportResolveProvenance_Explicit(t *testing.T) {
	t.Parallel()
	schematest.RequireNoModuleRoot(t)

	root, entry := writeBrokenImportTree(t)

	_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), entry, schema.WithModuleRoot(root), schema.WithWarnings(warn))
	})
	issue, details := resolutionIssue(t, res, schema.E_IMPORT_RESOLVE)
	assertProvenance(t, issue, details, rootIdentity(t, root), diagnostic.ModuleRootExplicit, "given explicitly")
}

func TestImportResolveProvenance_Synthetic(t *testing.T) {
	t.Parallel()

	sources := map[string][]byte{
		"assets/main.yammm": []byte("schema \"main\"\n\nimport \"assets/missing\" as m\n\ntype T {\n\tid String primary\n\t--> USES (one) m.P\n}\n"),
	}
	_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(t.Context(), sources, "assets/main.yammm",
			schema.WithSyntheticRoot("embedded://app"), schema.WithSourcesOnly(true), schema.WithWarnings(warn))
	})
	issue, details := resolutionIssue(t, res, schema.E_IMPORT_RESOLVE)
	assertProvenance(t, issue, details, "embedded://app", diagnostic.ModuleRootSynthetic, "synthetic root")
}

// An in-memory load with an empty root and no synthetic root has no directory to default to.
func TestImportResolveProvenance_None(t *testing.T) {
	t.Parallel()

	sources := map[string][]byte{
		"/main.yammm": []byte("schema \"main\"\n\nimport \"lib/missing\" as m\n\ntype T {\n\tid String primary\n\t--> USES (one) m.P\n}\n"),
	}
	_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(t.Context(), sources, "/main.yammm", schema.WithWarnings(warn))
	})
	issue, details := resolutionIssue(t, res, schema.E_IMPORT_RESOLVE)
	assertProvenance(t, issue, details, "", diagnostic.ModuleRootNone, "no module root in play")
}

func TestPathEscapeProvenance(t *testing.T) {
	t.Parallel()
	schematest.RequireNoModuleRoot(t)

	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	require.NoError(t, os.MkdirAll(sub, 0o750))
	entry := filepath.Join(sub, "entry.yammm")
	src := "schema \"entry\"\n\nimport \"../../outside/dep\" as d\n\ntype T {\n\tid String primary\n\t--> USES (one) d.P\n}\n"
	require.NoError(t, os.WriteFile(entry, []byte(src), 0o600))

	_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), entry, schema.WithModuleRoot(root), schema.WithWarnings(warn))
	})
	issue, details := resolutionIssue(t, res, schema.E_PATH_ESCAPE)
	assertProvenance(t, issue, details, rootIdentity(t, root), diagnostic.ModuleRootExplicit, "given explicitly")

	assert.Equal(t, "d", details[diagnostic.DetailKeyAlias])
	assert.Equal(t, "../../outside/dep", details[diagnostic.DetailKeyImportPath])
}

func TestImportCycleProvenance(t *testing.T) {
	t.Parallel()
	schematest.RequireNoModuleRoot(t)

	root := t.TempDir()
	a := filepath.Join(root, "a.yammm")
	b := filepath.Join(root, "b.yammm")
	require.NoError(t, os.WriteFile(a, []byte("schema \"a\"\n\nimport \"b\" as b\n\ntype A {\n\tid String primary\n\t--> USES (one) b.B\n}\n"), 0o600))
	require.NoError(t, os.WriteFile(b, []byte("schema \"b\"\n\nimport \"a\" as a\n\ntype B {\n\tid String primary\n\t--> USES (one) a.A\n}\n"), 0o600))

	_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), a, schema.WithModuleRoot(root), schema.WithWarnings(warn))
	})
	issue, details := resolutionIssue(t, res, schema.E_IMPORT_CYCLE)
	assertProvenance(t, issue, details, rootIdentity(t, root), diagnostic.ModuleRootExplicit, "given explicitly")
}

// The message offers a wider module root exactly where one ends the failure.
func TestLoad_AWiderRootIsOfferedWhereItHelps(t *testing.T) {
	t.Parallel()
	schematest.RequireNoModuleRoot(t)
	for _, tc := range []struct {
		importPath string
		code       diagnostic.Code
		helps      bool
	}{
		{"main", schema.E_IMPORT_CYCLE, true},
		{"./main", schema.E_IMPORT_CYCLE, false},
		{"dep", schema.E_IMPORT_RESOLVE, true},
		{"./dep", schema.E_IMPORT_RESOLVE, false},
		{"../dep", schema.E_PATH_ESCAPE, true},
		{"sub/../../dep", schema.E_PATH_ESCAPE, false},
		{"/dep", schema.E_PATH_ESCAPE, false},
		{"linked", schema.E_PATH_ESCAPE, true},
		{"./linked", schema.E_PATH_ESCAPE, false},
	} {
		t.Run(tc.importPath, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			entry := filepath.Join(root, "sub", "main.yammm")
			writeHostPathFile(t, filepath.Join(root, "main.yammm"), "schema \"outer\"\n")
			writeHostPathFile(t, filepath.Join(root, "dep.yammm"), "schema \"dep\"\n")
			writeHostPathFile(t, filepath.Join(root, "linked.yammm"), "schema \"linked\"\n")
			writeHostPathFile(t, entry, "schema \"main\"\n\nimport \""+tc.importPath+"\" as d\n")
			if strings.Contains(tc.importPath, "linked") {
				if err := os.Symlink(filepath.Join(root, "linked.yammm"), filepath.Join(root, "sub", "linked.yammm")); err != nil {
					t.Skip("symlinks not supported: " + err.Error())
				}
			}
			load := func(opts ...schema.Option) diagnostic.Result {
				_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
					return schema.Load(t.Context(), entry, append(opts, schema.WithWarnings(warn))...)
				})
				return res
			}
			issue, _ := resolutionIssue(t, load(), tc.code)
			assert.Equal(t, tc.helps, strings.Contains(issue.Message(), "would widen resolution"), issue.Message())
			assert.Equal(t, tc.helps, diagnostictest.Err(load(schema.WithModuleRoot(root))) == nil)
		})
	}
}

func TestDuplicateImport_DetailsNameBothDeclarations(t *testing.T) {
	t.Parallel()
	sources := map[string][]byte{
		"main.yammm": []byte("schema \"main\"\nimport \"./dep\" as a\nimport \"./dep\" as b\ntype T {\n    id String primary\n}\n"),
		"dep.yammm":  []byte("schema \"dep\"\n"),
	}
	_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(t.Context(), sources, "main.yammm",
			schema.WithSyntheticRoot("embedded://app"), schema.WithSourcesOnly(true), schema.WithWarnings(warn))
	})
	_, details := resolutionIssue(t, res, schema.E_DUPLICATE_IMPORT)
	assert.Equal(t, map[string]string{
		diagnostic.DetailKeyImportPath: "./dep", diagnostic.DetailKeyFirstLine: "2", diagnostic.DetailKeyDuplicateLine: "3",
		diagnostic.DetailKeyFirstAlias: "a", diagnostic.DetailKeyDuplicateAlias: "b",
	}, details)
	assert.Equal(t, []string{`E_DUPLICATE_IMPORT@3:1 schema "embedded://app/dep.yammm" imported multiple times; first imported here as "a"@2:1`}, issueLines(res))
}

// The message names the file both declarations reach.
func TestDuplicateImport_ThePathDetailIsThePathAsWritten(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "dep.yammm"), []byte(depSchema), 0o600))
	entry := filepath.Join(root, "main.yammm")
	writeHostPathFile(t, entry, "schema \"main\"\n\nimport \"./dep\" as a\nimport \"./dep.yammm\" as b\n\ntype T {\n\tid String primary\n}\n")
	_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), entry, schema.WithModuleRoot(root), schema.WithWarnings(warn))
	})
	found := false
	for issue := range res.Issues() {
		if issue.Code() != schema.E_DUPLICATE_IMPORT {
			continue
		}
		found = true
		for _, d := range issue.Details() {
			if d.Key == diagnostic.DetailKeyImportPath {
				assert.Equal(t, "./dep.yammm", d.Value, "the second declaration's path as written")
			}
		}
	}
	require.True(t, found, "no E_DUPLICATE_IMPORT: %v", diagnostictest.Err(res))
}

// The details and the related note name the alias only of the declaration that has one.
func TestLoad_ADuplicateNamesTheAliasOnlyOfADeclarationThatHasOne(t *testing.T) {
	t.Parallel()
	a := aThingSchema
	tests := map[string]struct {
		imports string
		details map[string]string
		related string
	}{
		"the first declaration has none": {
			imports: duplicateImportUnaliased,
			details: map[string]string{diagnostic.DetailKeyDuplicateAlias: "a"},
			related: "first imported here",
		},
		"the duplicate has none": {
			imports: duplicateImportAliased,
			details: map[string]string{diagnostic.DetailKeyFirstAlias: "x"},
			related: "first imported here as \"x\"",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			main := "schema \"main\"\n" + tt.imports + "\n" + typeT
			dir := writeSchemaDir(t, map[string]string{"a.yammm": a, "main.yammm": main, "yammm.mod": ""})
			_, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), filepath.Join(dir, "main.yammm"), schema.WithWarnings(warn))
			})
			var dup diagnostic.Issue
			for iss := range result.Issues() {
				if iss.Code() == schema.E_DUPLICATE_IMPORT {
					dup = iss
				}
			}
			require.Equal(t, schema.E_DUPLICATE_IMPORT, dup.Code(), "no E_DUPLICATE_IMPORT")
			got := map[string]string{}
			for _, d := range dup.Details() {
				if d.Key == diagnostic.DetailKeyFirstAlias || d.Key == diagnostic.DetailKeyDuplicateAlias {
					got[d.Key] = d.Value
				}
			}
			assert.Equal(t, tt.details, got)
			rel := dup.Related()
			if assert.Len(t, rel, 1) {
				assert.Equal(t, tt.related, rel[0].Message)
			}
		})
	}
}

func TestLoad_TwoUnresolvableImports_BothReported(t *testing.T) {
	t.Parallel()
	res := loadSourcesErr(t, map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./ghost_one" as g1
import "./ghost_two" as g2
type Thing { id String primary }`),
	})

	wantCounts(t, res, map[diagnostic.Code]int{
		schema.E_IMPORT_RESOLVE: 2,
	})
}

// Declarations are checked in source order, so the later one is always the one blamed.
func TestLoad_SameFileTwoSpellings_SingleDuplicateReport(t *testing.T) {
	t.Parallel()
	res := loadSourcesErr(t, map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./a" as x
import "./a.yammm" as y
type Thing { id String primary }`),
		"a.yammm": []byte(`schema "a"`),
	})

	wantCounts(t, res, map[diagnostic.Code]int{
		schema.E_DUPLICATE_IMPORT: 1,
	})

	for issue := range res.Issues() {
		if issue.Code() != schema.E_DUPLICATE_IMPORT {
			continue
		}
		assert.Equal(t, 3, issue.Span().Start.Line, "the later declaration, whatever the map order")
		details := make(map[string]string)
		for _, d := range issue.Details() {
			details[d.Key] = d.Value
		}
		assert.Equal(t, "x", details[diagnostic.DetailKeyFirstAlias], "the earlier declaration is the kept one")
		assert.Equal(t, "y", details[diagnostic.DetailKeyDuplicateAlias], "the later declaration is the duplicate")
	}
}

// A compile failure keeps its resolved SourceID, so the duplicate check sees the collision in the same pass.
func TestLoad_SameBrokenFileTwoSpellings_DuplicateStillReported(t *testing.T) {
	t.Parallel()
	res := loadSourcesErr(t, map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./d" as d1
import "./d.yammm" as d2
type Thing { id String primary }`),
		"d.yammm": []byte(brokenSchema),
	})

	wantCounts(t, res, map[diagnostic.Code]int{
		schema.E_NO_PRIMARY_KEY:   1, // d.yammm's own defect, reported once
		schema.E_UPSTREAM_FAIL:    2, // one per importing declaration
		schema.E_DUPLICATE_IMPORT: 1, // the two spellings name the same file
	})
}

func TestImportPath_TwoSpellingsOfOneFileAreADuplicateImport(t *testing.T) {
	dir := t.TempDir()
	writeHostPathFile(t, filepath.Join(dir, "common.yammm"), "schema \"common\"\n\ntype Base {\n\tid UUID primary\n}\n")
	writeHostPathFile(t, filepath.Join(dir, "main.yammm"), "schema \"main\"\n\nimport \"./common\" as a\nimport \"./common.yammm\" as b\n\ntype Person {\n\tname String primary\n}\n")
	s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), filepath.Join(dir, "main.yammm"), schema.WithModuleRoot(dir), schema.WithWarnings(warn))
	})
	require.True(t, s.IsZero(), "schema should be zero when duplicate imports are detected")

	found := false
	for issue := range res.Issues() {
		if issue.Code() == schema.E_DUPLICATE_IMPORT {
			found = true
			assert.Contains(t, issue.Message(), "imported multiple times")
			assert.Contains(t, issue.Message(), "common.yammm")
		}
	}
	assert.True(t, found, "should emit E_DUPLICATE_IMPORT when two imports resolve to the same schema")
}
