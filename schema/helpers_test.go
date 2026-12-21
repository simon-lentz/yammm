package schema_test

import (
	"fmt"
	"iter"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

// loadNoErr loads a schema that must complete without errors, and returns the result so a test can read its
// warnings.
func loadNoErr(t *testing.T, source string) (schema.Schema, diagnostic.Result) {
	t.Helper()
	s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadString(t.Context(), source, "main.yammm", schema.WithWarnings(warn))
	})
	require.NoError(t, diagnostictest.Err(res))
	require.False(t, s.IsZero(), "schema returned nil despite no errors")
	return s, res
}

func schemaType(t *testing.T, s schema.Schema, name string) schema.Type {
	t.Helper()
	ty, ok := s.Type(name)
	require.True(t, ok, "schema has no type %q", name)
	return ty
}

func typeProperty(t *testing.T, ty schema.Type, prop string) schema.Property {
	t.Helper()
	p, ok := ty.Property(prop)
	require.True(t, ok, "type %q has no property %q", ty.Name(), prop)
	return p
}

// place returns span's start as line:column.
func place(span location.Span) string {
	return fmt.Sprintf("%d:%d", span.Start.Line, span.Start.Column)
}

// issueLines returns each issue as its code, place and message, then each related message and place.
func issueLines(res diagnostic.Result) []string {
	var lines []string
	for issue := range res.Issues() {
		parts := []string{fmt.Sprintf("%s@%s %s", issue.Code(), place(issue.Span()), issue.Message())}
		for _, r := range issue.Related() {
			parts = append(parts, r.Message+"@"+place(r.Span))
		}
		lines = append(lines, strings.Join(parts, "; "))
	}
	return lines
}

// loadWithLib loads main beside lib, which main can import from "./lib". Each is the text after its schema
// line.
func loadWithLib(t *testing.T, main, lib string) (schema.Schema, diagnostic.Result) {
	t.Helper()
	return diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
			"main.yammm": []byte("schema \"main\"\n" + main),
			"lib.yammm":  []byte("schema \"lib\"\n" + lib),
		}, "main.yammm", schema.WithModuleRoot(t.TempDir()), schema.WithWarnings(warn))
	})
}

func codeCounts(res diagnostic.Result) map[diagnostic.Code]int {
	counts := make(map[diagnostic.Code]int)
	for issue := range res.Issues() {
		counts[issue.Code()]++
	}
	return counts
}

// wantCounts asserts an exact issue count for every code in want, and that the result holds no other issue.
func wantCounts(t *testing.T, res diagnostic.Result, want map[diagnostic.Code]int) {
	t.Helper()
	counts := codeCounts(res)
	total := 0
	for code, n := range want {
		total += n
		assert.Equal(t, n, counts[code], "%s %v", code, res)
	}
	assert.Equal(t, total, res.Len(), "%v", res)
}

func loadSourcesErr(t *testing.T, sources map[string][]byte) diagnostic.Result {
	t.Helper()
	s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(t.Context(), sources, "main.yammm", schema.WithModuleRoot(t.TempDir()), schema.WithWarnings(warn))
	})
	require.True(t, s.IsZero(), "load should fail")
	require.Error(t, diagnostictest.Err(res))
	return res
}

// issuesOf loads body under a schema line and returns every issue.
func issuesOf(t *testing.T, body string) diagnostic.Result {
	t.Helper()
	s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadString(t.Context(), "schema \"s\"\n"+body, "s.yammm", schema.WithWarnings(warn))
	})
	assert.Equal(t, diagnostictest.Err(res) != nil, s.IsZero(), "a load returns a schema or an error")
	return res
}

// requireOK logs every collected issue before it fails, so a load failure is diagnosable.
func requireOK(t *testing.T, result diagnostic.Result) {
	t.Helper()
	if diagnostictest.Err(result) != nil {
		for _, issue := range slices.Collect(result.Issues()) {
			t.Logf("Unexpected issue: %v", issue)
		}
	}
	assert.NoError(t, diagnostictest.Err(result), "Unexpected errors: %v", result)
}

func loadOK(t *testing.T, source string) schema.Schema {
	t.Helper()
	s, _ := loadNoErr(t, source)
	return s
}

func loadErr(t *testing.T, source string) diagnostic.Result {
	t.Helper()
	s, result := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.LoadString(t.Context(), source, "test.yammm", schema.WithWarnings(warn))
	})
	require.True(t, s.IsZero(), "load should fail")
	require.Error(t, diagnostictest.Err(result), "load should produce error diagnostics")
	return result
}

func resolveImportSchema(t *testing.T, s schema.Schema, alias string) schema.Schema {
	t.Helper()
	imp, ok := s.ImportByAlias(alias)
	require.True(t, ok, "import alias %q not found on schema %q", alias, s.Name())
	resolved := imp.Schema()
	require.False(t, resolved.IsZero(), "import %q on schema %q has no resolved schema", alias, s.Name())
	return resolved
}

func writeHostPathFile(t *testing.T, p, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o750))
	require.NoError(t, os.WriteFile(p, []byte(content), 0o600))
}

func writeSchemaDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		full := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o750))
		require.NoError(t, os.WriteFile(full, []byte(content), 0o600), name)
	}
	return dir
}

func issueCodes(res diagnostic.Result) []string {
	var codes []string
	for issue := range res.Issues() {
		codes = append(codes, issue.Code().String())
	}
	return codes
}

const modelPath = "testdata/model/orders.yammm"

// loadModel loads the schema of testdata/model, whose Order holds each kind of member.
func loadModel(t *testing.T) schema.Schema {
	t.Helper()
	s, err := schema.Load(t.Context(), modelPath)
	require.NoError(t, err)
	return s
}

// modelText returns the text of [modelPath] that span covers, and checks the span's source, line and column.
func modelText(t *testing.T, s schema.Schema, span location.Span) string {
	t.Helper()
	raw, err := os.ReadFile(modelPath)
	require.NoError(t, err)
	require.Less(t, span.Start.Offset, span.End.Offset)
	src := string(raw)
	assert.Equal(t, s.SourceID(), span.Source)
	for _, pos := range []location.Position{span.Start, span.End} {
		before := src[:pos.Offset]
		assert.Equal(t, strings.Count(before, "\n")+1, pos.Line)
		assert.Equal(t, len(before)-strings.LastIndex(before, "\n"), pos.Column)
	}
	return src[span.Start.Offset:span.End.Offset]
}

func memberNames[T interface{ Name() string }](members iter.Seq[T]) []string {
	var names []string
	for m := range members {
		names = append(names, m.Name())
	}
	return names
}

// testdataSchema returns the text of testdata/schemas/<name>.yammm, a schema two or more tests share.
func testdataSchema(name string) string {
	text, err := os.ReadFile(filepath.Join("testdata", "schemas", name+".yammm"))
	if err != nil {
		panic(err)
	}
	return string(text)
}

var (
	diamondEntrySchema  = testdataSchema("closure/entry")
	mSchema             = testdataSchema("m")
	documentSchema      = testdataSchema("document")
	otherCodeItemSchema = testdataSchema("other_code_item")
	bSchema             = testdataSchema("b")
	otherCodeSchema     = testdataSchema("other_code")
	aSchema             = testdataSchema("a")
	aThingSchema        = testdataSchema("a_thing")
	brokenSchema        = testdataSchema("broken")
	sSchema             = testdataSchema("s")
	moduleEntrySchema   = testdataSchema("module_entry")
	moduleDepSchema     = testdataSchema("module_dep")
	mainTypeSchema      = testdataSchema("main")
	okSchema            = testdataSchema("ok")
	coreSchema          = testdataSchema("core")
	alphaSchema         = testdataSchema("alpha")
	bravoSchema         = testdataSchema("bravo")
	sASchema            = testdataSchema("s_a")
	helperSchema        = testdataSchema("helper")
	fSchema             = testdataSchema("f")
	indexOnIDSchema     = testdataSchema("index_on_id")
	fulltextOnIDSchema  = testdataSchema("fulltext_on_id")
	carSchema           = testdataSchema("car")
	twoKeysSchema       = testdataSchema("two_keys")
	deeplibSchema       = testdataSchema("deeplib")
)

const openTypeT = "type T {\n\tid String primary\n\t"

const typeTSpaced = "type T {\n    id String primary\n}\n"

const typeT = "type T {\n\tid String primary\n}\n"

const duplicateImportUnaliased = "import \"./a\" as one\nimport \"./a\"\n"

const duplicateImportAliased = "import \"./a\" as x\nimport \"./a\" as one\n"

const mainOrphanHead = "schema \"main\"\ntype Orphan {\n"
