package schema_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/moduleroot"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

func resolutionIssue(t *testing.T, res diag.Result, code diag.Code) (diag.Issue, map[string]string) {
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
	return diag.Issue{}, nil
}

// assertProvenance checks the detail keys, which serve --json and library callers, and the message, which
// serves the text renderer and the plugin hook: neither prints details.
func assertProvenance(t *testing.T, issue diag.Issue, details map[string]string, wantRoot, wantOrigin, wantMessagePart string) {
	t.Helper()
	assert.Contains(t, details, diag.DetailKeyModuleRoot)
	assert.Equal(t, wantRoot, details[diag.DetailKeyModuleRoot])
	assert.Contains(t, details, diag.DetailKeyModuleRootOrigin)
	assert.Equal(t, wantOrigin, details[diag.DetailKeyModuleRootOrigin])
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
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)

	_, entry := writeBrokenImportTree(t)

	_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), entry, schema.WithWarnings(warn))
	})
	issue, details := resolutionIssue(t, res, diag.E_IMPORT_RESOLVE)
	assertProvenance(t, issue, details,
		rootIdentity(t, filepath.Dir(entry)), diag.ModuleRootDefault, "defaulted to the entry schema's directory")

	assert.Contains(t, issue.Message(), moduleroot.Marker, "the remedy names the marker")
}

func TestImportResolveProvenance_Discovered(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)

	root, entry := writeBrokenImportTree(t)
	writeMarker(t, root, "")

	_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), entry, schema.WithWarnings(warn))
	})
	issue, details := resolutionIssue(t, res, diag.E_IMPORT_RESOLVE)
	id := rootIdentity(t, root)
	assertProvenance(t, issue, details, id, diag.ModuleRootDiscovered,
		"; module root "+id+", discovered from "+id+"/"+moduleroot.Marker)
	assert.True(t, strings.HasSuffix(issue.Message(), id+"/"+moduleroot.Marker), "message %q does not end with its marker", issue.Message())
}

func TestImportResolveProvenance_Explicit(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)

	root, entry := writeBrokenImportTree(t)

	_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), entry, schema.WithModuleRoot(root), schema.WithWarnings(warn))
	})
	issue, details := resolutionIssue(t, res, diag.E_IMPORT_RESOLVE)
	assertProvenance(t, issue, details, rootIdentity(t, root), diag.ModuleRootExplicit, "given explicitly")
}

func TestImportResolveProvenance_Synthetic(t *testing.T) {
	t.Parallel()

	sources := map[string][]byte{
		"assets/main.yammm": []byte("schema \"main\"\n\nimport \"assets/missing\" as m\n\ntype T {\n\tid String primary\n\t--> USES (one) m.P\n}\n"),
	}
	_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(t.Context(), sources, "assets/main.yammm",
			schema.WithSyntheticRoot("embedded://app"), schema.WithSourcesOnly(true), schema.WithWarnings(warn))
	})
	issue, details := resolutionIssue(t, res, diag.E_IMPORT_RESOLVE)
	assertProvenance(t, issue, details, "embedded://app", diag.ModuleRootSynthetic, "synthetic root")
}

// An in-memory load with an empty root and no synthetic root has no directory to default to.
func TestImportResolveProvenance_None(t *testing.T) {
	t.Parallel()

	sources := map[string][]byte{
		"/main.yammm": []byte("schema \"main\"\n\nimport \"lib/missing\" as m\n\ntype T {\n\tid String primary\n\t--> USES (one) m.P\n}\n"),
	}
	_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(t.Context(), sources, "/main.yammm", schema.WithWarnings(warn))
	})
	issue, details := resolutionIssue(t, res, diag.E_IMPORT_RESOLVE)
	assertProvenance(t, issue, details, "", diag.ModuleRootNone, "no module root in play")
}

func TestPathEscapeProvenance(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)

	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	require.NoError(t, os.MkdirAll(sub, 0o750))
	entry := filepath.Join(sub, "entry.yammm")
	src := "schema \"entry\"\n\nimport \"../../outside/dep\" as d\n\ntype T {\n\tid String primary\n\t--> USES (one) d.P\n}\n"
	require.NoError(t, os.WriteFile(entry, []byte(src), 0o600))

	_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), entry, schema.WithModuleRoot(root), schema.WithWarnings(warn))
	})
	issue, details := resolutionIssue(t, res, diag.E_PATH_ESCAPE)
	assertProvenance(t, issue, details, rootIdentity(t, root), diag.ModuleRootExplicit, "given explicitly")

	assert.Equal(t, "d", details[diag.DetailKeyAlias])
	assert.Equal(t, "../../outside/dep", details[diag.DetailKeyImportPath])
}

func TestImportCycleProvenance(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)

	root := t.TempDir()
	a := filepath.Join(root, "a.yammm")
	b := filepath.Join(root, "b.yammm")
	require.NoError(t, os.WriteFile(a, []byte("schema \"a\"\n\nimport \"b\" as b\n\ntype A {\n\tid String primary\n\t--> USES (one) b.B\n}\n"), 0o600))
	require.NoError(t, os.WriteFile(b, []byte("schema \"b\"\n\nimport \"a\" as a\n\ntype B {\n\tid String primary\n\t--> USES (one) a.A\n}\n"), 0o600))

	_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), a, schema.WithModuleRoot(root), schema.WithWarnings(warn))
	})
	issue, details := resolutionIssue(t, res, diag.E_IMPORT_CYCLE)
	assertProvenance(t, issue, details, rootIdentity(t, root), diag.ModuleRootExplicit, "given explicitly")
}

func TestDuplicateImport_DetailsNameBothDeclarations(t *testing.T) {
	t.Parallel()
	sources := map[string][]byte{
		"main.yammm": []byte("schema \"main\"\nimport \"./dep\" as a\nimport \"./dep\" as b\ntype T {\n    id String primary\n}\n"),
		"dep.yammm":  []byte("schema \"dep\"\n"),
	}
	_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(t.Context(), sources, "main.yammm",
			schema.WithSyntheticRoot("embedded://app"), schema.WithSourcesOnly(true), schema.WithWarnings(warn))
	})
	_, details := resolutionIssue(t, res, diag.E_DUPLICATE_IMPORT)
	assert.Equal(t, map[string]string{
		diag.DetailKeyImportPath: "./dep", diag.DetailKeyFirstLine: "2", diag.DetailKeyDuplicateLine: "3",
		diag.DetailKeyFirstAlias: "a", diag.DetailKeyDuplicateAlias: "b",
	}, details)
	assert.Equal(t, []string{`E_DUPLICATE_IMPORT@3:1 schema "embedded://app/dep.yammm" imported multiple times; first imported here as "a"@2:1`}, issueLines(res))
}
