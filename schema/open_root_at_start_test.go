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

// Under loadopt.OpenRootAtStart a load of sources refuses a root that is not a
// directory, for a schema that imports nothing, with Load's own Fatal. Without
// it a root that is a file or lies under one is still refused, and a missing
// root is opened at the first import, so a load that imports nothing passes
// under it. A directory root loads either way.
func TestLoadSourcesWithEntry_OpenRootAtStartRefusesTheRootAsLoadDoes(t *testing.T) {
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
		_, got := schema.LoadSourcesWithEntry(t.Context(), sources, entry, schema.WithModuleRoot(root), loadopt.OpenRootAtStart[schema.Option]())
		if got == nil || got.Error() != want.Error() {
			t.Errorf("under the root %q the load returned %v, want Load's %v", root, got, want)
		}
		var re *diag.ResultError
		if !errors.As(got, &re) || !re.Result.HasFatal() {
			t.Errorf("under the root %q the refusal %v is no Fatal", root, got)
		}
		_, err := schema.LoadSourcesWithEntry(t.Context(), sources, entry, schema.WithModuleRoot(root))
		if row.loads && err != nil {
			t.Errorf("without the option the root %q failed a load that imports nothing: %v", root, err)
		}
		if !row.loads && (err == nil || err.Error() != want.Error()) {
			t.Errorf("without the option the root %q gave %v, want Load's %v", root, err, want)
		}
	}
	if _, err := schema.LoadSourcesWithEntry(t.Context(), sources, entry, schema.WithModuleRoot(dir), loadopt.OpenRootAtStart[schema.Option]()); err != nil {
		t.Errorf("a directory root failed: %v", err)
	}
}

// Load, which always opens an explicit root at start, refuses the option.
func TestLoad_RefusesOpenRootAtStart(t *testing.T) {
	t.Parallel()
	entry := filepath.Join(t.TempDir(), "solo.yammm")
	if err := os.WriteFile(entry, []byte(soloSchema), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := schema.Load(t.Context(), entry, loadopt.OpenRootAtStart[schema.Option]())
	if want := "schema.Load does not take the OpenRootAtStart option"; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("Load with OpenRootAtStart = %v, want an error holding %q", err, want)
	}
}

// With no module root the option has no root to open, and the load goes on.
func TestLoadSourcesWithEntry_OpenRootAtStartWithNoRootLoads(t *testing.T) {
	t.Parallel()
	entry := filepath.Join(t.TempDir(), "solo.yammm")
	s, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{entry: []byte(soloSchema)}, entry, loadopt.OpenRootAtStart[schema.Option]())
	if err != nil || s.IsZero() {
		t.Errorf("LoadSourcesWithEntry with OpenRootAtStart and no root = %v, want the schema", err)
	}
}
