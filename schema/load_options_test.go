package schema_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/loadopt"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

// The refusal comes before anything is read, whatever the option's value, and carries no diagnostic code.
func TestLoad_RefusesAnOptionItDoesNotTake(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "main.yammm")
	const src = "schema \"s\"\n\ntype T {\n\tid String primary\n}\n"
	require.NoError(t, os.WriteFile(path, []byte(src), 0o600))
	absent := filepath.Join(dir, "absent.yammm")
	sources := map[string][]byte{"main.yammm": []byte(src)}
	var captured schema.Sources
	takes := func(diag.Issue) {}

	type load func(opts ...schema.Option) (schema.Schema, error)
	loadFile := func(p string) load {
		return func(opts ...schema.Option) (schema.Schema, error) { return schema.Load(t.Context(), p, opts...) }
	}
	loadString := func(opts ...schema.Option) (schema.Schema, error) {
		return schema.LoadString(t.Context(), src, "s.yammm", opts...)
	}
	loadSources := func(opts ...schema.Option) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(t.Context(), sources, "main.yammm", opts...)
	}

	refused := []struct {
		name string
		load load
		opts []schema.Option
		want string
	}{
		{
			"Load WithSourcesOnly(true)", loadFile(absent),
			[]schema.Option{schema.WithSourcesOnly(true)},
			"schema.Load does not take the WithSourcesOnly option",
		},
		{
			"Load WithSourcesOnly(false)", loadFile(path),
			[]schema.Option{schema.WithSourcesOnly(false)},
			"schema.Load does not take the WithSourcesOnly option",
		},
		{
			"Load WithSyntheticRoot", loadFile(absent),
			[]schema.Option{schema.WithSyntheticRoot("embedded://app")},
			"schema.Load does not take the WithSyntheticRoot option",
		},
		{
			"LoadString WithModuleRoot", loadString,
			[]schema.Option{schema.WithModuleRoot(dir)},
			"schema.LoadString does not take the WithModuleRoot option",
		},
		{
			"LoadString WithModuleRoot empty", loadString,
			[]schema.Option{schema.WithModuleRoot("")},
			"schema.LoadString does not take the WithModuleRoot option",
		},
		{
			"LoadString WithImportsAllowed(true)", loadString,
			[]schema.Option{loadopt.WithImportsAllowed[schema.Option](true)},
			"schema.LoadString does not take the WithImportsAllowed option",
		},
		{
			"LoadString WithImportsAllowed(false)", loadString,
			[]schema.Option{loadopt.WithImportsAllowed[schema.Option](false)},
			"schema.LoadString does not take the WithImportsAllowed option",
		},
		{
			"LoadString WithSourcesOnly", loadString,
			[]schema.Option{schema.WithSourcesOnly(false)},
			"schema.LoadString does not take the WithSourcesOnly option",
		},
		{
			"LoadString WithSyntheticRoot", loadString,
			[]schema.Option{schema.WithSyntheticRoot("embedded://app")},
			"schema.LoadString does not take the WithSyntheticRoot option",
		},
		{
			"the first refused option is named", loadString,
			[]schema.Option{schema.WithWarnings(takes), loadopt.WithImportsAllowed[schema.Option](false), schema.WithModuleRoot(dir)},
			"schema.LoadString does not take the WithImportsAllowed option",
		},
		{
			"LoadSourcesWithEntry WithSyntheticRoot with WithModuleRoot", loadSources,
			[]schema.Option{schema.WithSyntheticRoot("embedded://app"), schema.WithModuleRoot("/project")},
			"schema.LoadSourcesWithEntry does not take the WithSyntheticRoot option with WithModuleRoot: the synthetic root stands in for the module root",
		},
		{
			"LoadSourcesWithEntry WithModuleRoot empty with WithSyntheticRoot", loadSources,
			[]schema.Option{schema.WithModuleRoot(""), schema.WithSyntheticRoot("embedded://app")},
			"schema.LoadSourcesWithEntry does not take the WithSyntheticRoot option with WithModuleRoot: the synthetic root stands in for the module root",
		},
	}
	for _, row := range refused {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			s, err := row.load(row.opts...)
			require.EqualError(t, err, row.want)
			assert.True(t, s.IsZero(), "a refused load returned a schema")
			_, ok := errors.AsType[*diag.ResultError](err)
			assert.False(t, ok, "the refusal carries diagnostics")
			assert.NotErrorIs(t, err, diag.E_LOAD_IO_FAILURE)
		})
	}

	taken := []struct {
		name string
		load load
		opts []schema.Option
	}{
		{"Load", loadFile(path), []schema.Option{
			schema.WithModuleRoot(dir), loadopt.WithImportsAllowed[schema.Option](false), loadopt.CaptureSources[schema.Option](&captured), schema.WithWarnings(takes),
		}},
		{"LoadString", loadString, []schema.Option{loadopt.CaptureSources[schema.Option](&captured), schema.WithWarnings(takes)}},
		{"LoadSourcesWithEntry with a module root", loadSources, []schema.Option{
			schema.WithModuleRoot(dir), schema.WithSourcesOnly(true), loadopt.WithImportsAllowed[schema.Option](false),
			loadopt.CaptureSources[schema.Option](&captured), schema.WithWarnings(takes),
		}},
		{"LoadSourcesWithEntry with a synthetic root", loadSources, []schema.Option{
			schema.WithSyntheticRoot("embedded://app"), schema.WithSourcesOnly(false), loadopt.WithImportsAllowed[schema.Option](true),
			loadopt.CaptureSources[schema.Option](&captured), schema.WithWarnings(takes),
		}},
	}
	for _, row := range taken {
		t.Run("takes/"+row.name, func(t *testing.T) {
			s, err := row.load(row.opts...)
			require.NoError(t, err)
			assert.False(t, s.IsZero())
		})
	}
}

func TestWithWarnings_DeliversEachWarningInOrderAndNeverInTheError(t *testing.T) {
	t.Parallel()
	var src strings.Builder
	src.WriteString("schema \"main\"\ntype Orphan {\n")
	for i := range 5 {
		fmt.Fprintf(&src, "\tn%d Integer[-_, 5]\n", i)
	}
	src.WriteString("}")

	var lines []int
	s, err := schema.LoadString(t.Context(), src.String(), "main.yammm",
		schema.WithWarnings(func(issue diag.Issue) {
			assert.Equal(t, diag.Warning, issue.Severity())
			assert.Equal(t, diag.E_INVALID_CONSTRAINT, issue.Code())
			lines = append(lines, issue.Span().Start.Line)
		}))
	assert.True(t, s.IsZero(), "a schema with an error loaded")
	assert.Equal(t, []int{3, 4, 5, 6, 7}, lines)
	re, ok := errors.AsType[*diag.ResultError](err)
	require.True(t, ok, "err = %v; want a *diag.ResultError", err)
	assert.Equal(t, []string{`E_NO_PRIMARY_KEY@2:1 concrete type "Orphan" has no primary key; declare a 'primary' property or inherit one from a parent type`}, issueLines(re.Result))
}

func TestWithWarnings_NilDiscards(t *testing.T) {
	t.Parallel()
	const src = "schema \"main\"\ntype T {\n\tid String primary\n\tn Integer[-_, 5]\n}"
	for name, opts := range map[string][]schema.Option{
		"nil":    {schema.WithWarnings(nil)},
		"absent": nil,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, err := schema.LoadString(t.Context(), src, "main.yammm", opts...)
			require.NoError(t, err)
			assert.False(t, s.IsZero())
		})
	}
}

// The control for the false arm: the import is processed, so it fails to resolve rather than being refused.
func TestWithImportsAllowed_TrueIsTheDefault(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	key := filepath.Join(tmpDir, "test.yammm")
	sources := map[string][]byte{key: []byte("schema \"test\"\n\nimport \"foo\" as f\n\ntype Bar {\n\tid String primary\n}")}
	for name, opts := range map[string][]schema.Option{
		"absent": {schema.WithModuleRoot(tmpDir)},
		"true":   {loadopt.WithImportsAllowed[schema.Option](true), schema.WithModuleRoot(tmpDir)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := schema.LoadSourcesWithEntry(t.Context(), sources, key, opts...)
			require.NotErrorIs(t, err, diag.E_IMPORT_NOT_ALLOWED)
			require.ErrorIs(t, err, diag.E_IMPORT_RESOLVE)
		})
	}
}

func TestWithImportsAllowed_FalseRejectsImports(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	key := filepath.Join(tmpDir, "test.yammm")
	sources := map[string][]byte{key: []byte("schema \"test\"\n\nimport \"./foo\" as f\n\ntype Bar {\n\tid String primary\n}")}
	s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(t.Context(), sources, key,
			loadopt.WithImportsAllowed[schema.Option](false), schema.WithModuleRoot(tmpDir), schema.WithWarnings(warn))
	})
	assert.True(t, s.IsZero())
	assert.Equal(t, []string{"E_IMPORT_NOT_ALLOWED@3:1 import declarations are not allowed in this context"}, issueLines(res))
}

// The option skips the filesystem fallback, so an import outside the pre-registered set fails even when a
// matching file exists on disk.
func TestWithSourcesOnly(t *testing.T) {
	t.Parallel()
	entry := map[string][]byte{"sub/entry.yammm": []byte("schema \"entry\"\n\nimport \"lib/dep\" as dep\n\ntype Thing {\n\tid String primary\n\t--> USES (one) dep.Part\n}\n")}

	t.Run("a miss fails instead of reading disk", func(t *testing.T) {
		t.Parallel()
		root, _ := writeModuleTree(t)
		_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
			return schema.LoadSourcesWithEntry(t.Context(), entry, "sub/entry.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot(root), schema.WithWarnings(warn))
		})
		require.Error(t, diagtest.Err(res))
		assert.Contains(t, diagtest.Err(res).Error(), "not among the pre-registered sources")
	})

	for name, opts := range map[string][]schema.Option{"absent": nil, "false": {schema.WithSourcesOnly(false)}} {
		t.Run(name+" reads the disk", func(t *testing.T) {
			t.Parallel()
			root, _ := writeModuleTree(t)
			s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.LoadSourcesWithEntry(t.Context(), entry, "sub/entry.yammm", append(opts, schema.WithModuleRoot(root), schema.WithWarnings(warn))...)
			})
			requireOK(t, res)
			assert.Equal(t, "entry", s.Name())
		})
	}

	t.Run("a complete set loads", func(t *testing.T) {
		t.Parallel()
		sources := map[string][]byte{
			"sub/entry.yammm": entry["sub/entry.yammm"],
			"lib/dep.yammm":   []byte("schema \"dep\"\n\ntype Part {\n\tpart_id String primary\n}\n"),
		}
		s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
			return schema.LoadSourcesWithEntry(t.Context(), sources, "sub/entry.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot(t.TempDir()), schema.WithWarnings(warn))
		})
		requireOK(t, res)
		assert.Equal(t, "entry", s.Name())
	})
}

// Source registration, entry selection and import lookup all derive the SourceID from the same textual
// root-relative key. A symlink-resolved registration paired with a textual lookup would miss.
func TestWithSourcesOnly_SymlinkedImportDir(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "real"), 0o750))
	if err := os.Symlink("real", filepath.Join(root, "lib")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	// The on-disk bytes are garbage, so a code path that reads them fails loudly instead of shadowing the
	// pre-registered content.
	require.NoError(t, os.WriteFile(filepath.Join(root, "real", "entry.yammm"), []byte("NOT A SCHEMA"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "real", "dep.yammm"), []byte("NOT A SCHEMA"), 0o600))

	depSrc := []byte("schema \"dep\"\n\ntype Part {\n\tpart_id String primary\n}\n")
	for name, importDecl := range map[string]string{
		"module-style import": `import "lib/dep" as dep`,
		"relative import":     `import "./dep" as dep`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			entrySrc := []byte("schema \"entry\"\n\n" + importDecl + "\n\ntype Thing {\n\tid String primary\n\t--> USES (one) dep.Part\n}\n")
			s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
					"lib/entry.yammm": entrySrc,
					"lib/dep.yammm":   depSrc,
				}, "lib/entry.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot(root), schema.WithWarnings(warn))
			})
			requireOK(t, res)
			require.False(t, s.IsZero())
			assert.Equal(t, "entry", s.Name())
		})
	}
}

func TestCaptureSources_KeepsAFailedLoadsSources(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := filepath.Join(dir, "bad.yammm")
	const content = "schema \"bad\"\n\ntype T {\n\tid String primary\n\tname Strin\n}\n"
	writeHostPathFile(t, p, content)

	var captured schema.Sources
	s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), p, schema.WithModuleRoot(dir), loadopt.CaptureSources[schema.Option](&captured), schema.WithWarnings(warn))
	})
	require.True(t, s.IsZero())
	require.Error(t, diagtest.Err(res))
	issue, ok := firstIssue(res, diag.E_UNKNOWN_TYPE)
	require.True(t, ok && issue.HasSpan(), "no spanned E_UNKNOWN_TYPE in %v", res)
	require.False(t, captured.IsZero(), "the load captured no sources")
	got, ok := captured.Content(issue.Span())
	assert.True(t, ok)
	assert.Equal(t, content, string(got))
}

func TestCaptureSources_AFailedLoadLeavesThisLoadsEmptyRegistry(t *testing.T) {
	t.Parallel()
	rows := map[string]func(t *testing.T, dir string, captured *schema.Sources, warn func(diag.Issue)) (schema.Schema, error){
		"a directory named as the entry": func(t *testing.T, dir string, captured *schema.Sources, warn func(diag.Issue)) (schema.Schema, error) {
			t.Helper()
			p := filepath.Join(dir, "dir.yammm")
			require.NoError(t, os.Mkdir(p, 0o750))
			return schema.Load(t.Context(), p, schema.WithModuleRoot(dir), loadopt.CaptureSources[schema.Option](captured), schema.WithWarnings(warn))
		},
		"a missing entry": func(t *testing.T, dir string, captured *schema.Sources, warn func(diag.Issue)) (schema.Schema, error) {
			t.Helper()
			return schema.Load(t.Context(), filepath.Join(dir, "missing.yammm"), schema.WithModuleRoot(dir), loadopt.CaptureSources[schema.Option](captured), schema.WithWarnings(warn))
		},
		"an empty sources map": func(t *testing.T, dir string, captured *schema.Sources, warn func(diag.Issue)) (schema.Schema, error) {
			t.Helper()
			return schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{}, "main.yammm", loadopt.CaptureSources[schema.Option](captured), schema.WithModuleRoot(dir), schema.WithWarnings(warn))
		},
	}
	for name, load := range rows {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			var captured schema.Sources
			captureOneSource(t, dir, &captured)
			s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) { return load(t, dir, &captured, warn) })
			assert.True(t, s.IsZero())
			assert.True(t, res.HasFatal(), "%v", res)
			require.False(t, captured.IsZero(), "the failed load captured no sources")
			assert.Empty(t, captured.SourceIDs())
		})
	}
}

func TestCaptureSources_LoadStringCapturesTheString(t *testing.T) {
	t.Parallel()
	want := yammmtest.Must(location.NewSourceID("string://main.yammm"))
	for _, row := range []struct {
		name, source string
		loads        bool
	}{
		{"a string that loads", "schema \"main\"\n\ntype T {\n\tid String primary\n}\n", true},
		{"a string that fails to parse", "schema \"main\"\n\ntype T {\n", false},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			var captured schema.Sources
			s, err := schema.LoadString(t.Context(), row.source, "main.yammm", loadopt.CaptureSources[schema.Option](&captured))
			assert.Equal(t, row.loads, !s.IsZero() && err == nil, "%v", err)
			require.False(t, captured.IsZero(), "the load captured no sources")
			assert.Equal(t, []location.SourceID{want}, captured.SourceIDs())
			got, ok := captured.ContentBySource(want)
			assert.True(t, ok)
			assert.Equal(t, row.source, string(got))
		})
	}
}

// captureOneSource leaves a registry of one source in dst, so a later load through dst does not start from an
// empty one.
func captureOneSource(t *testing.T, dir string, dst *schema.Sources) {
	t.Helper()
	p := filepath.Join(dir, "ok.yammm")
	writeHostPathFile(t, p, "schema \"ok\"\n\ntype T {\n\tid String primary\n}\n")
	id, _, err := location.ResolveSourcePath(p)
	require.NoError(t, err)
	s, err := schema.Load(t.Context(), p, schema.WithModuleRoot(dir), loadopt.CaptureSources[schema.Option](dst))
	require.NoError(t, err)
	require.False(t, s.IsZero())
	require.Equal(t, []location.SourceID{id}, dst.SourceIDs())
}

func TestCaptureSources_NilCapturesNothing(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := filepath.Join(dir, "ok.yammm")
	writeHostPathFile(t, p, "schema \"ok\"\n\ntype T {\n\tid String primary\n}\n")
	s, err := schema.Load(t.Context(), p, schema.WithModuleRoot(dir), loadopt.CaptureSources[schema.Option]((*schema.Sources)(nil)))
	require.NoError(t, err)
	assert.False(t, s.IsZero())
}
