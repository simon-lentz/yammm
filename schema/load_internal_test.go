package schema

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/cases"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/location"
)

// A file-backed identity the loader never read has no bytes known to name a file.
func TestResolveImportToRelative_UnrecordedImporterIsAnError(t *testing.T) {
	t.Parallel()

	sid, err := location.SourceIDFromPath(filepath.Join(t.TempDir(), "main.yammm"))
	require.NoError(t, err)
	l := newLoader(newLoadConfig(nil), "", "", diag.ModuleRootNone)
	_, err = l.resolveImportToRelative(sid, "./dep")
	assert.ErrorIs(t, err, errNoHostPath)
}

// The fault is the loader's, never the author's E_IMPORT_RESOLVE, and the import binds its alias as failed.
func TestLoadImport_UnrecordedImporterIsInternal(t *testing.T) {
	t.Parallel()

	sid, err := location.SourceIDFromPath(filepath.Join(t.TempDir(), "main.yammm"))
	require.NoError(t, err)
	var warnings []diag.Issue
	l := newLoader(newLoadConfig([]Option{WithWarnings(func(issue diag.Issue) { warnings = append(warnings, issue) })}), "", "", diag.ModuleRootNone)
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

	var issues []diag.Issue
	for issue := range l.collector.Result().Issues() {
		issues = append(issues, issue)
	}
	require.Len(t, issues, 1)
	require.Empty(t, warnings)
	got := issues[0]
	assert.Equal(t, diag.E_INTERNAL, got.Code())
	assert.Equal(t, diag.Fatal, got.Severity())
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
