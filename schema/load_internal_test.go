package schema

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/cases"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/location"
)

// A file-backed identity the loader never read has no bytes known to name a file.
func TestResolveImportToRelative_UnrecordedImporterIsAnError(t *testing.T) {
	t.Parallel()

	sid, err := location.SourceIDFromPath(filepath.Join(t.TempDir(), "main.yammm"))
	require.NoError(t, err)
	l := newLoader(newLoadConfig(nil), "", "", diagnostic.ModuleRootNone)
	_, err = l.resolveImportToRelative(sid, "./dep")
	assert.ErrorIs(t, err, errNoHostPath)
}

// The fault is the loader's, never the author's E_IMPORT_RESOLVE, and the import binds its alias as failed.
func TestLoadImport_UnrecordedImporterIsInternal(t *testing.T) {
	t.Parallel()

	sid, err := location.SourceIDFromPath(filepath.Join(t.TempDir(), "main.yammm"))
	require.NoError(t, err)
	var warnings []diagnostic.Issue
	l := newLoader(newLoadConfig([]Option{WithWarnings(func(issue diagnostic.Issue) { warnings = append(warnings, issue) })}), "", "", diagnostic.ModuleRootNone)
	imp := &importDecl{
		Path:  "./dep",
		Alias: "dep",
		Span: location.Span{
			Source: sid,
			Start:  location.Position{Line: 3, Column: 1, Offset: 16},
			End:    location.Position{Line: 3, Column: 22, Offset: 37},
		},
	}
	require.NoError(t, l.loadImport(t.Context(), sid, imp))

	var issues []diagnostic.Issue
	for issue := range l.collector.Result().Issues() {
		issues = append(issues, issue)
	}
	require.Len(t, issues, 1)
	require.Empty(t, warnings)
	got := issues[0]
	assert.Equal(t, diagnostic.E_INTERNAL, got.Code())
	assert.Equal(t, diagnostic.Fatal, got.Severity())
	assert.Equal(t, imp.Span, got.Span())
	assert.Contains(t, got.Message(), errNoHostPath.Error())
	b, ok := l.imports.byDecl[imp]
	assert.True(t, ok && b.failed && b.sourceID.IsZero() && l.imports.byAlias[imp.Alias] == imp,
		"binding for %q = %+v, bound %v; want a failed binding of the declaration with no SourceID", imp.Alias, b, ok)
}

// The canonical caseless match is Unicode's D145.
func TestCaselessKey_MatchesAsTheCanonicalCaselessMatchDoes(t *testing.T) {
	t.Parallel()
	fold := cases.Fold()
	for _, tt := range []struct {
		a, b  string
		match bool
	}{
		{"Ί", "ί", true},
		{"ί", "́ι", false},
		{"Ί́", "́Ί", false},
		{"ᾳ", "ᾳ", true},
		{"ᾳ", "αι", true},
		{"ι", "ι", true},
		{"SS", "ß", true},
		{"K", "k", true},
		{"Ꭰ", "ꭰ", true},
		{"café", "CAFÉ", true},
		{"ạ́", "ạ́", true},
	} {
		assert.Equal(t, tt.match, caselessKey(fold, tt.a) == caselessKey(fold, tt.b), "%+q %+q", tt.a, tt.b)
	}
}

// A source the registry already holds with other bytes is a loader fault, never the author's.
func TestLoad_ARegistryCollisionIsAnInternalFault(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	mainPath, depPath := filepath.Join(dir, "main.yammm"), filepath.Join(dir, "dep.yammm")
	mainContent := []byte("schema \"main\"\nimport \"./dep\" as dep\ntype A {\n id String primary\n}\n")
	depContent := []byte("schema \"dep\"\ntype B {\n id String primary\n}\n")
	for path, content := range map[string][]byte{mainPath: mainContent, depPath: depContent} {
		require.NoError(t, os.WriteFile(path, content, 0o600))
	}
	mainID, err := location.SourceIDFromPath(mainPath)
	require.NoError(t, err)
	depID, err := location.SourceIDFromPath(depPath)
	require.NoError(t, err)
	for name, c := range map[string]struct {
		held location.SourceID
		want string
		load func(l *loader) error
	}{
		// The message quotes the path as %q does, so a Windows path's separators read escaped.
		"a file": {held: mainID, want: "register source " + strconv.Quote(mainPath), load: func(l *loader) error {
			_, err := l.loadFile(t.Context(), mainID, mainPath, mainContent)
			return err
		}},
		"a source": {held: mainID, want: "register source " + mainID.String(), load: func(l *loader) error {
			_, err := l.loadSource(t.Context(), mainID, mainContent)
			return err
		}},
		"an import": {held: depID, want: "register import source", load: func(l *loader) error {
			_, err := l.loadFile(t.Context(), mainID, mainPath, mainContent)
			return err
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newLoader(newLoadConfig(nil), dir, "", diagnostic.ModuleRootDefault)
			defer l.Close()
			require.NoError(t, l.sourceRegistry.Register(c.held, []byte("other bytes")))
			require.NoError(t, c.load(l))
			var internal []diagnostic.Issue
			for issue := range l.collector.Result().Issues() {
				if issue.Code() == diagnostic.E_INTERNAL {
					internal = append(internal, issue)
				}
			}
			if assert.Len(t, internal, 1, "%q %s", c.want, l.collector.Result()) {
				assert.Equal(t, diagnostic.Fatal, internal[0].Severity(), "%q %s", c.want, l.collector.Result())
				assert.True(t, strings.HasPrefix(internal[0].Message(), c.want), "E_INTERNAL issues %v, want one Fatal starting %q: %s", internal, c.want, l.collector.Result())
			}
		})
	}
}
