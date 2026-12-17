package gogen

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/moduleroot"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

func loadFixture(t *testing.T, name string) schema.Schema {
	t.Helper()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)
	path, err := filepath.Abs(filepath.Join("testdata", name+".yammm"))
	if err != nil {
		t.Fatalf("abs path: %v", err)
	}
	s, loadErr := schema.Load(t.Context(), path)
	if loadErr != nil {
		t.Fatalf("load %s: %v", name, loadErr)
	}
	return s
}

// A wrong entry key is a load miss at the consumer and not a generation failure.
func TestSerializedEntry_SingleSourceMatchesSourceKey(t *testing.T) {
	t.Parallel()

	s := loadFixture(t, "scalars")
	ids := s.Sources().SourceIDs()
	if len(ids) != 1 {
		t.Fatalf("expected a single-source fixture, got %d sources", len(ids))
	}
	keys, err := resolveKeyRoot(s)
	if err != nil {
		t.Fatal(err)
	}
	want, err := keys.key(ids[0])
	if err != nil {
		t.Fatal(err)
	}

	got, err := Marshal(s)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	decl := fmt.Sprintf("const SerializedEntry = %q\n", want)
	if !strings.Contains(string(got), decl) {
		t.Errorf("emitted entry key does not match keyRoot.key; want the line %q", strings.TrimSuffix(decl, "\n"))
	}
}
