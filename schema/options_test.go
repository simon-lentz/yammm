package schema_test

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/internal/module"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

// The refusal comes before anything is read, whatever the option's value, and carries no diagnostic code.
func TestLoad_RefusesAnOptionItDoesNotTake(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "main.yammm")
	src := sSchema
	require.NoError(t, os.WriteFile(path, []byte(src), 0o600))
	absent := filepath.Join(dir, "absent.yammm")
	sources := map[string][]byte{"main.yammm": []byte(src)}
	var captured schema.Sources
	takes := func(diagnostic.Issue) {}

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
			"LoadString WithOverlay", loadString,
			[]schema.Option{schema.WithOverlay(nil)},
			"schema.LoadString does not take the WithOverlay option",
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
			[]schema.Option{schema.WithWarnings(takes), schema.WithOverlay(sources), schema.WithModuleRoot(dir)},
			"schema.LoadString does not take the WithOverlay option",
		},
		{
			"LoadSourcesWithEntry WithOverlay", loadSources,
			[]schema.Option{schema.WithOverlay(sources)},
			"schema.LoadSourcesWithEntry does not take the WithOverlay option",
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
			_, ok := errors.AsType[*diagnostic.ResultError](err)
			assert.False(t, ok, "the refusal carries diagnostics")
			assert.NotErrorIs(t, err, schema.E_LOAD_IO_FAILURE)
		})
	}

	taken := []struct {
		name string
		load load
		opts []schema.Option
	}{
		{"Load", loadFile(path), []schema.Option{
			schema.WithModuleRoot(dir), schema.WithOverlay(nil), schema.WithSourcesTo(&captured), schema.WithWarnings(takes),
		}},
		{"LoadString", loadString, []schema.Option{schema.WithSourcesTo(&captured), schema.WithWarnings(takes)}},
		{"LoadSourcesWithEntry with a module root", loadSources, []schema.Option{
			schema.WithModuleRoot(dir), schema.WithSourcesOnly(true), schema.WithSourcesTo(&captured), schema.WithWarnings(takes),
		}},
		{"LoadSourcesWithEntry with a synthetic root", loadSources, []schema.Option{
			schema.WithSyntheticRoot("embedded://app"), schema.WithSourcesOnly(false), schema.WithSourcesTo(&captured), schema.WithWarnings(takes),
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
	src.WriteString(mainOrphanHead)
	for i := range 5 {
		fmt.Fprintf(&src, "\tn%d Integer[-_, 5]\n", i)
	}
	src.WriteString("}")

	var lines []int
	s, err := schema.LoadString(t.Context(), src.String(), "main.yammm",
		schema.WithWarnings(func(issue diagnostic.Issue) {
			assert.Equal(t, diagnostic.Warning, issue.Severity())
			assert.Equal(t, schema.E_INVALID_CONSTRAINT, issue.Code())
			lines = append(lines, issue.Span().Start.Line)
		}))
	assert.True(t, s.IsZero(), "a schema with an error loaded")
	assert.Equal(t, []int{3, 4, 5, 6, 7}, lines)
	re, ok := errors.AsType[*diagnostic.ResultError](err)
	require.True(t, ok, "err = %v; want a *diagnostic.ResultError", err)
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

// The option skips the filesystem fallback, so an import outside the pre-registered set fails even when a
// matching file exists on disk.
func TestWithSourcesOnly(t *testing.T) {
	t.Parallel()
	entry := map[string][]byte{"sub/entry.yammm": []byte(moduleEntrySchema)}

	t.Run("a miss fails instead of reading disk", func(t *testing.T) {
		t.Parallel()
		root, _ := writeModuleTree(t)
		_, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
			return schema.LoadSourcesWithEntry(t.Context(), entry, "sub/entry.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot(root), schema.WithWarnings(warn))
		})
		require.Error(t, diagnostictest.Err(res))
		assert.Contains(t, diagnostictest.Err(res).Error(), "not among the pre-registered sources")
	})

	for name, opts := range map[string][]schema.Option{"absent": nil, "false": {schema.WithSourcesOnly(false)}} {
		t.Run(name+" reads the disk", func(t *testing.T) {
			t.Parallel()
			root, _ := writeModuleTree(t)
			s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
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
			"lib/dep.yammm":   []byte(moduleDepSchema),
		}
		s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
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

	depSrc := []byte(moduleDepSchema)
	for name, importDecl := range map[string]string{
		"module-style import": `import "lib/dep" as dep`,
		"relative import":     `import "./dep" as dep`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			entrySrc := []byte("schema \"entry\"\n\n" + importDecl + "\n\ntype Thing {\n\tid String primary\n\t--> USES (one) dep.Part\n}\n")
			s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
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

func TestWithSourcesTo_KeepsAFailedLoadsSources(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := filepath.Join(dir, "bad.yammm")
	const content = "schema \"bad\"\n\ntype T {\n\tid String primary\n\tname Strin\n}\n"
	writeHostPathFile(t, p, content)

	var captured schema.Sources
	s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), p, schema.WithModuleRoot(dir), schema.WithSourcesTo(&captured), schema.WithWarnings(warn))
	})
	require.True(t, s.IsZero())
	require.Error(t, diagnostictest.Err(res))
	issue, ok := firstIssue(res, schema.E_UNKNOWN_TYPE)
	require.True(t, ok && issue.HasSpan(), "no spanned E_UNKNOWN_TYPE in %v", res)
	require.False(t, captured.IsZero(), "the load stored no sources")
	got, ok := captured.Content(issue.Span())
	assert.True(t, ok)
	assert.Equal(t, content, string(got))
}

// A warning can reach another goroutine, which renders it with the source's text while the load still runs.
func TestWithSourcesTo_TheSourcesAreReadWhileTheLoadRuns(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	at := func(name string) string { return filepath.Join(dir, name) }
	writeHostPathFile(t, at("warns.yammm"), "schema \"warns\"\nabstract type A {\n\tseen Timestamp required @writeOnce\n}\n"+
		"type B extends A {\n\tid String primary\n\tseen Timestamp required\n}\n")
	var entry strings.Builder
	entry.WriteString("schema \"entry\"\nimport \"./warns\"\n")
	const later = 50
	for i := range later {
		name := "s" + strconv.Itoa(i)
		writeHostPathFile(t, at(name+".yammm"), "schema \""+name+"\"\n")
		entry.WriteString("import \"./" + name + "\"\n")
	}
	writeHostPathFile(t, at("entry.yammm"), entry.String())

	var captured schema.Sources
	var readers sync.WaitGroup
	loaded := make(chan struct{})
	_, err := schema.Load(t.Context(), at("entry.yammm"), schema.WithModuleRoot(dir), schema.WithSourcesTo(&captured),
		schema.WithWarnings(func(issue diagnostic.Issue) {
			reading := make(chan struct{})
			readers.Go(func() {
				for first := true; ; first = false {
					_, ok := captured.Content(issue.Span())
					assert.True(t, ok)
					assert.NotEmpty(t, captured.SourceIDs())
					assert.NotEmpty(t, maps.Collect(captured.Reads()))
					assert.NotEmpty(t, captured.ModuleRoot())
					if first {
						close(reading)
					}
					select {
					case <-loaded:
						return
					default:
					}
				}
			})
			<-reading
		}))
	close(loaded)
	readers.Wait()
	require.NoError(t, err)
	assert.Len(t, captured.SourceIDs(), later+2)
}

func TestWithSourcesTo_AFailedLoadLeavesItsOwnEmptySources(t *testing.T) {
	t.Parallel()
	rows := map[string]func(t *testing.T, dir string, captured *schema.Sources, warn func(diagnostic.Issue)) (schema.Schema, error){
		"a directory named as the entry": func(t *testing.T, dir string, captured *schema.Sources, warn func(diagnostic.Issue)) (schema.Schema, error) {
			t.Helper()
			p := filepath.Join(dir, "dir.yammm")
			require.NoError(t, os.Mkdir(p, 0o750))
			return schema.Load(t.Context(), p, schema.WithModuleRoot(dir), schema.WithSourcesTo(captured), schema.WithWarnings(warn))
		},
		"a missing entry": func(t *testing.T, dir string, captured *schema.Sources, warn func(diagnostic.Issue)) (schema.Schema, error) {
			t.Helper()
			return schema.Load(t.Context(), filepath.Join(dir, "missing.yammm"), schema.WithModuleRoot(dir), schema.WithSourcesTo(captured), schema.WithWarnings(warn))
		},
		"an empty sources map": func(t *testing.T, dir string, captured *schema.Sources, warn func(diagnostic.Issue)) (schema.Schema, error) {
			t.Helper()
			return schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{}, "main.yammm", schema.WithSourcesTo(captured), schema.WithModuleRoot(dir), schema.WithWarnings(warn))
		},
	}
	for name, load := range rows {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			var captured schema.Sources
			loadOneSource(t, dir, &captured)
			s, res := diagnostictest.Capture(t, func(warn func(diagnostic.Issue)) (schema.Schema, error) { return load(t, dir, &captured, warn) })
			assert.True(t, s.IsZero())
			assert.True(t, res.HasFatal(), "%v", res)
			require.False(t, captured.IsZero(), "the failed load stored no sources")
			assert.Empty(t, captured.SourceIDs())
		})
	}
}

func TestWithSourcesTo_LoadStringStoresTheString(t *testing.T) {
	t.Parallel()
	want := yammmtest.Must(location.NewSourceID("string://main.yammm"))
	for _, row := range []struct {
		name, source string
		loads        bool
	}{
		{"a string that loads", mainTypeSchema, true},
		{"a string that fails to parse", "schema \"main\"\n\ntype T {\n", false},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			var captured schema.Sources
			s, err := schema.LoadString(t.Context(), row.source, "main.yammm", schema.WithSourcesTo(&captured))
			assert.Equal(t, row.loads, !s.IsZero() && err == nil, "%v", err)
			require.False(t, captured.IsZero(), "the load stored no sources")
			assert.Equal(t, []location.SourceID{want}, captured.SourceIDs())
			got, ok := captured.ContentBySource(want)
			assert.True(t, ok)
			assert.Equal(t, row.source, string(got))
		})
	}
}

// loadOneSource leaves the sources of a load of one file in dst, so a later load through dst does not start
// from empty ones.
func loadOneSource(t *testing.T, dir string, dst *schema.Sources) {
	t.Helper()
	p := filepath.Join(dir, "ok.yammm")
	writeHostPathFile(t, p, okSchema)
	id, _, err := location.ResolveSourcePath(p)
	require.NoError(t, err)
	s, err := schema.Load(t.Context(), p, schema.WithModuleRoot(dir), schema.WithSourcesTo(dst))
	require.NoError(t, err)
	require.False(t, s.IsZero())
	require.Equal(t, []location.SourceID{id}, dst.SourceIDs())
}

func TestWithSourcesTo_NilStoresNothing(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := filepath.Join(dir, "ok.yammm")
	writeHostPathFile(t, p, okSchema)
	s, err := schema.Load(t.Context(), p, schema.WithModuleRoot(dir), schema.WithSourcesTo(nil))
	require.NoError(t, err)
	assert.False(t, s.IsZero())
}

// The entry and an import are each read from the overlay in place of their files, and neither needs a file.
func TestWithOverlay_StandsInForTheFiles(t *testing.T) {
	t.Parallel()
	const overlaid = "schema \"overlaid\"\n\nimport \"./dep\" as d\n\ntype A {\n\tid String primary\n\t--> TO (one) d.Part\n}\n"
	const plain, dep = "schema \"plain\"\n", "schema \"dep\"\n\ntype Part {\n\tid String primary\n}\n"
	const broken = "NOT A SCHEMA"
	for name, row := range map[string]struct {
		disk, overlay map[string]string
		want          string
	}{
		"no overlay":                    {disk: map[string]string{"main.yammm": plain}, want: "plain"},
		"an overlay of another file":    {disk: map[string]string{"main.yammm": plain}, overlay: map[string]string{"other.yammm": broken}, want: "plain"},
		"the entry over its file":       {disk: map[string]string{"main.yammm": broken, "dep.yammm": dep}, overlay: map[string]string{"main.yammm": overlaid}, want: "overlaid"},
		"an import over its file":       {disk: map[string]string{"main.yammm": overlaid, "dep.yammm": broken}, overlay: map[string]string{"dep.yammm": dep}, want: "overlaid"},
		"a load with no file on disk":   {overlay: map[string]string{"main.yammm": overlaid, "dep.yammm": dep}, want: "overlaid"},
		"a directory that is not there": {overlay: map[string]string{"new/main.yammm": plain}, want: "plain"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			for file, text := range row.disk {
				writeHostPathFile(t, filepath.Join(dir, file), text)
			}
			entry := filepath.Join(dir, "main.yammm")
			files := make(map[string][]byte)
			for file, text := range row.overlay {
				files[filepath.Join(dir, filepath.FromSlash(file))] = []byte(text)
				if strings.HasPrefix(file, "new/") {
					entry = filepath.Join(dir, filepath.FromSlash(file))
				}
			}
			s, err := schema.Load(t.Context(), entry, schema.WithOverlay(files))
			require.NoError(t, err)
			assert.Equal(t, row.want, s.Name())
		})
	}
}

// Load finds the root from the entry's path, whichever source the entry's text comes from.
func TestWithOverlay_LoadFindsTheModuleRoot(t *testing.T) {
	t.Parallel()
	root, entry := writeModuleTree(t)
	writeHostPathFile(t, filepath.Join(root, module.Marker), "")
	var loaded schema.Sources
	s, err := schema.Load(t.Context(), entry, schema.WithOverlay(map[string][]byte{entry: []byte(moduleEntrySchema)}), schema.WithSourcesTo(&loaded))
	require.NoError(t, err)
	assert.Equal(t, yammmtest.Must(filepath.EvalSymlinks(root)), s.ModuleRoot())
	assert.Equal(t, s.ModuleRoot(), loaded.ModuleRoot())
}

func TestWithOverlay_ARelativeKeyResolvesAsLoadsPathDoes(t *testing.T) {
	t.Chdir(t.TempDir())
	require.NoError(t, os.Mkdir("sub", 0o750))
	overlay := schema.WithOverlay(map[string][]byte{"./sub/main.yammm": []byte(okSchema)})
	for name, opts := range map[string][]schema.Option{
		"no module root":          {overlay},
		"an explicit module root": {overlay, schema.WithModuleRoot("sub")},
	} {
		s, err := schema.Load(t.Context(), "sub/main.yammm", opts...)
		require.NoError(t, err, name)
		assert.False(t, s.IsZero(), name)
	}
}

func TestWithOverlay_KeepsTheMapAsItWasGiven(t *testing.T) {
	t.Parallel()
	entry := filepath.Join(t.TempDir(), "main.yammm")
	files := map[string][]byte{entry: []byte(okSchema)}
	overlay := schema.WithOverlay(files)
	delete(files, entry)
	s, err := schema.Load(t.Context(), entry, overlay)
	require.NoError(t, err)
	assert.False(t, s.IsZero())
}

func TestWithOverlay_RefusesAKeyThatNamesNoOneFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.yammm")
	writeHostPathFile(t, entry, okSchema)
	twin := dir + string(filepath.Separator) + "." + string(filepath.Separator) + "main.yammm"
	for name, row := range map[string]struct {
		keys []string
		want string
	}{
		"an empty key":                  {[]string{""}, location.ErrEmptyPath.Error()},
		"a directory":                   {[]string{dir + string(filepath.Separator)}, "names a directory"},
		"two keys that name one source": {[]string{entry, twin}, "name one source"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			files := make(map[string][]byte)
			for _, key := range row.keys {
				files[key] = []byte(okSchema)
			}
			s, err := schema.Load(t.Context(), entry, schema.WithOverlay(files))
			assert.True(t, s.IsZero())
			require.ErrorIs(t, err, schema.E_LOAD_IO_FAILURE)
			assert.ErrorContains(t, err, row.want)
		})
	}
}

func TestSources_ReadsNamesEachSourceTheLoadReached(t *testing.T) {
	t.Parallel()
	dir := yammmtest.Must(filepath.EvalSymlinks(t.TempDir()))
	at := func(name string) string { return filepath.Join(dir, name) }
	writeHostPathFile(t, at("main.yammm"), "schema \"main\"\n\nimport \"./dep\" as d\nimport \"./gone\" as g\n")
	writeHostPathFile(t, at("dep.yammm"), "schema \"dep\"\n")
	writeHostPathFile(t, at("other.yammm"), "schema \"other\"\n")

	var loaded schema.Sources
	_, err := schema.Load(t.Context(), at("main.yammm"), schema.WithSourcesTo(&loaded), schema.WithOverlay(map[string][]byte{at("other.yammm"): nil}))
	require.ErrorIs(t, err, schema.E_IMPORT_RESOLVE)
	assert.Equal(t, dir, loaded.ModuleRoot())

	idOf := func(name string) location.SourceID { return yammmtest.Must(location.SourceIDFromPath(at(name))) }
	var order []location.SourceID
	got := make(map[location.SourceID]schema.SourceRead)
	for id, read := range loaded.Reads() {
		order = append(order, id)
		got[id] = read
	}
	assert.Equal(t, []location.SourceID{idOf("dep.yammm"), idOf("gone.yammm"), idOf("main.yammm")}, order)
	assert.Equal(t, map[location.SourceID]schema.SourceRead{
		idOf("main.yammm"): {HostPath: at("main.yammm")},
		idOf("dep.yammm"):  {HostPath: at("dep.yammm"), ImportHostPaths: []string{at("dep.yammm")}},
		idOf("gone.yammm"): {ImportHostPaths: []string{at("gone.yammm")}},
	}, got)

	got[idOf("dep.yammm")].ImportHostPaths[0] = "changed"
	for _, read := range loaded.Reads() {
		assert.Equal(t, []string{at("dep.yammm")}, read.ImportHostPaths, "a caller's write reached the record")
		break
	}
	for range (schema.Sources{}).Reads() {
		assert.Fail(t, "the zero Sources read a source")
	}
	assert.Empty(t, schema.Sources{}.ModuleRoot())
}

func TestSources_ReadsHoldsNoHostPathUnderASyntheticRoot(t *testing.T) {
	t.Parallel()
	const root = "embedded://app"
	var loaded schema.Sources
	_, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		"main.yammm": []byte("schema \"main\"\n\nimport \"./dep\" as d\nimport \"./gone\" as g\n"),
		"dep.yammm":  []byte("schema \"dep\"\n"),
	}, "main.yammm", schema.WithSyntheticRoot(root), schema.WithSourcesTo(&loaded))
	require.ErrorIs(t, err, schema.E_IMPORT_RESOLVE)
	assert.Equal(t, root, loaded.ModuleRoot())
	want := make(map[location.SourceID]schema.SourceRead)
	for _, key := range []string{"main.yammm", "dep.yammm", "gone.yammm"} {
		want[yammmtest.Must(location.NewSourceID(root+"/"+key))] = schema.SourceRead{}
	}
	assert.Equal(t, want, maps.Collect(loaded.Reads()))
}
