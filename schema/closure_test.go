package schema_test

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/schema"
)

// loadClosureFixture loads a diamond: entry imports a and b, and both import base.
func loadClosureFixture(t *testing.T) schema.Schema {
	t.Helper()
	sources := map[string][]byte{
		"entry.yammm": []byte(diamondEntrySchema),
		"a.yammm":     []byte(testdataSchema("closure/a")),
		"b.yammm":     []byte(testdataSchema("closure/b")),
		"base.yammm":  []byte(testdataSchema("closure/base")),
	}
	s, err := schema.LoadSourcesWithEntry(t.Context(), sources, "entry.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("."))
	require.NoError(t, err)
	return s
}

func TestClosure_DiamondOrderAndDedup(t *testing.T) {
	s := loadClosureFixture(t)

	closure := slices.Collect(s.Closure())
	names := make([]string, 0, len(closure))
	for _, sc := range closure {
		names = append(names, sc.Name())
	}
	// Entry first, then direct imports in declaration order, then transitive imports breadth-first.
	want := []string{"entry", "a", "b", "base"}
	assert.Equal(t, want, names)
}

func TestClosure_NoImports(t *testing.T) {
	s, err := schema.LoadString(t.Context(), `schema "solo"

type Only {
	id String primary
}
`, "test.yammm")
	require.NoError(t, err)

	closure := slices.Collect(s.Closure())
	require.Len(t, closure, 1)
	assert.True(t, closure[0] == s, "an import-free closure holds the schema itself") //nolint:testifylint // == on a record handle compares identity; assert.Equal compares content
}

func TestTypeByID(t *testing.T) {
	s := loadClosureFixture(t)

	t.Run("local type", func(t *testing.T) {
		root, ok := s.Type("Root")
		require.True(t, ok, "type Root missing")
		got, ok := s.TypeByID(root.ID())
		require.True(t, ok, "TypeByID missed a local type")
		assert.True(t, got == root, "TypeByID returns the identical Type") //nolint:testifylint // == on a record handle compares identity; assert.Equal compares content
	})

	t.Run("transitively imported type", func(t *testing.T) {
		var base schema.Schema
		for sc := range s.Closure() {
			if sc.Name() == "base" {
				base = sc
			}
		}
		require.False(t, base.IsZero(), "base schema missing from closure")
		ground, ok := base.Type("Ground")
		require.True(t, ok, "type Ground missing")

		got, ok := s.TypeByID(ground.ID())
		require.True(t, ok, "TypeByID missed a transitively imported type")
		assert.True(t, got == ground, "TypeByID returns the identical Type") //nolint:testifylint // == on a record handle compares identity; assert.Equal compares content
	})

	t.Run("zero TypeID misses", func(t *testing.T) {
		_, ok := s.TypeByID(schema.TypeID{})
		assert.False(t, ok, "zero TypeID must miss")
	})

	t.Run("unknown TypeID misses", func(t *testing.T) {
		ghost := schemaType(t, loadOK(t, "schema \"g\"\ntype Ghost {\n\tid String primary\n}\n"), "Ghost")
		_, ok := s.TypeByID(ghost.ID())
		assert.False(t, ok, "a TypeID from another load misses")
	})
}

func TestDeepDiamond_EveryWalkVisitsAMemberOnce(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	key := filepath.Join(dir, "next.yammm")
	sources := deepDiamond(dir)
	sources[key] = []byte("schema \"next\"\n\nimport \"./a0\" as t\n\ntype K {\n\tid String primary\n}\n")
	_, err := schema.LoadSourcesWithEntry(t.Context(), sources, key, schema.WithSourcesOnly(true), schema.WithModuleRoot(dir))
	require.NoError(t, err)
}

func deepDiamond(dir string) map[string][]byte {
	sources := map[string][]byte{}
	for i := range deepDiamondDepth {
		for _, side := range []string{"a", "b"} {
			name := fmt.Sprintf("%s%d", side, i)
			var sb strings.Builder
			fmt.Fprintf(&sb, "schema %q\n\n", name)
			if i+1 < deepDiamondDepth {
				fmt.Fprintf(&sb, "import \"./a%d\" as x\nimport \"./b%d\" as y\n\n", i+1, i+1)
			}
			fmt.Fprintf(&sb, "type T%s {\n\tid String primary\n}\n", name)
			sources[filepath.Join(dir, name+".yammm")] = []byte(sb.String())
		}
	}
	return sources
}
