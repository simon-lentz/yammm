package schema_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/loadopt"
	"github.com/simon-lentz/yammm/schema"
)

// A root a ladder found explicit, the operator's, is opened before a source is
// read, so a root that is not a directory the load can open fails a schema that
// imports nothing, with Load's own Fatal. A plain WithModuleRoot root that is a
// file or lies under one is refused too, but a missing one loads: it may name
// the keys of sources that are not on disk, and it does so when it follows a
// found root, since the option passed last names the root and its origin. A
// directory root loads.
func TestLoadSourcesWithEntry_AnExplicitRootIsOpenedAsLoadOpensIt(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	entry := filepath.Join(dir, "solo.yammm")
	if err := os.WriteFile(entry, []byte(soloSchema), 0o600); err != nil {
		t.Fatal(err)
	}
	plain := filepath.Join(dir, "plain")
	if err := os.WriteFile(plain, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	sources := map[string][]byte{entry: []byte(soloSchema)}

	for _, row := range []struct {
		root  string
		loads bool
	}{{plain, false}, {filepath.Join(dir, "missing"), true}, {filepath.Join(plain, "sub"), false}} {
		root := row.root
		_, want := schema.Load(t.Context(), entry, schema.WithModuleRoot(root))
		if want == nil {
			t.Fatalf("Load under the root %q passed", root)
		}
		_, got := schema.LoadSourcesWithEntry(t.Context(), sources, entry, loadopt.ModuleRoot[schema.Option](root, diag.ModuleRootExplicit))
		if got == nil || got.Error() != want.Error() {
			t.Errorf("under the found explicit root %q the load returned %v, want Load's %v", root, got, want)
		}
		var re *diag.ResultError
		if !errors.As(got, &re) || !re.Result.HasFatal() {
			t.Errorf("under the found explicit root %q the refusal %v is no Fatal", root, got)
		}
		_, err := schema.LoadSourcesWithEntry(t.Context(), sources, entry, schema.WithModuleRoot(root))
		if row.loads && err != nil {
			t.Errorf("WithModuleRoot(%q) failed a load that imports nothing: %v", root, err)
		}
		if row.loads {
			found := loadopt.ModuleRoot[schema.Option](dir, diag.ModuleRootExplicit)
			if _, err := schema.LoadSourcesWithEntry(t.Context(), sources, entry, found, schema.WithModuleRoot(root)); err != nil {
				t.Errorf("WithModuleRoot(%q) after a found explicit root failed a load that imports nothing: %v", root, err)
			}
		}
		if !row.loads && (err == nil || err.Error() != want.Error()) {
			t.Errorf("WithModuleRoot(%q) gave %v, want Load's %v", root, err, want)
		}
	}
	if _, err := schema.LoadSourcesWithEntry(t.Context(), sources, entry, schema.WithModuleRoot(dir)); err != nil {
		t.Errorf("a directory root failed: %v", err)
	}
}

// A discovered or defaulted root is opened at the first import that reads from
// it, so a schema in a directory that does not exist yet, which imports
// nothing, loads.
func TestLoadSourcesWithEntry_AFoundRootIsOpenedAtItsFirstImport(t *testing.T) {
	t.Parallel()
	missing := filepath.Join(t.TempDir(), "missing")
	entry := filepath.Join(missing, "solo.yammm")
	sources := map[string][]byte{entry: []byte(soloSchema)}
	for _, origin := range []string{diag.ModuleRootDiscovered, diag.ModuleRootDefault} {
		s, err := schema.LoadSourcesWithEntry(t.Context(), sources, entry, loadopt.ModuleRoot[schema.Option](missing, origin))
		if err != nil || s.IsZero() {
			t.Errorf("a %s root that does not exist failed a load that imports nothing: %v", origin, err)
		}
	}
}

// Load runs the ladder itself, so it refuses a root found by another ladder
// rather than ignore the origin it carries.
func TestLoad_RefusesAFoundRoot(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	entry := filepath.Join(dir, "solo.yammm")
	if err := os.WriteFile(entry, []byte(soloSchema), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := schema.Load(t.Context(), entry, loadopt.ModuleRoot[schema.Option](dir, diag.ModuleRootDiscovered))
	if want := "schema.Load does not take the ModuleRoot option"; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("Load with a found root = %v, want an error holding %q", err, want)
	}
}
