package gogen_test

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/moduleroot"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/gogen"
)

// fixtures names each schema under testdata that holds a golden.
//
//nolint:gochecknoglobals // a constant list
var fixtures = []string{
	"composite_pk", "edge_datatype", "edge_where_collision", "full", "graph", "graph_collision", "inheritance",
	"inherited_edge", "initialisms", "inline_enum_list", "named", "relations", "reserved_name", "scalars",
	"shared_edge", "temporal", "temporal_edge", "temporal_list",
	"imports/collision_main", "imports/contested_main", "imports/diamond_main", "imports/entry_shadow_main",
	"imports/inherit_main", "imports/main", "imports/qualified_name_main", "imports/rel_main",
	"imports/tagform_collision_main", "imports/temporal_main", "labels", "library", "modroot/entry",
}

// loadFixture loads testdata/name.yammm. The entry of modroot lies below its module root.
func loadFixture(t *testing.T, name string) schema.Schema {
	t.Helper()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)
	if name == "modroot/entry" {
		root := filepath.Join("testdata", "modroot")
		s, err := schema.Load(t.Context(), filepath.Join(root, "a", "b", "entry.yammm"), schema.WithModuleRoot(root))
		require.NoError(t, err)
		return s
	}
	s, err := schema.Load(t.Context(), filepath.Join("testdata", filepath.FromSlash(name)+".yammm"))
	require.NoError(t, err)
	return s
}

func loadString(t *testing.T, src string) schema.Schema {
	t.Helper()
	s, err := schema.LoadString(t.Context(), src, "gen.yammm")
	require.NoError(t, err)
	return s
}

// loadSources loads the sources from memory, main.yammm as the entry.
func loadSources(t *testing.T, sources map[string]string) schema.Schema {
	t.Helper()
	s, err := schema.LoadSourcesWithEntry(t.Context(), contents(sources), "main.yammm",
		schema.WithSourcesOnly(true), schema.WithModuleRoot("."))
	require.NoError(t, err)
	return s
}

func contents(sources map[string]string) map[string][]byte {
	out := make(map[string][]byte, len(sources))
	for name, text := range sources {
		out[name] = []byte(text)
	}
	return out
}

// documentedCar returns a schema whose type carries typeDoc and whose second property carries propertyDoc, each as the
// whole text between the comment's marks. An empty one writes no comment.
func documentedCar(typeDoc, propertyDoc string) string {
	comment := func(indent, doc string) string {
		if doc == "" {
			return ""
		}
		return indent + "/*" + doc + "*/\n"
	}
	return "schema \"g\"\n\n" + comment("", typeDoc) + "type Car {\n\tid String primary\n" + comment("\t", propertyDoc) + "\tname String\n}\n"
}

// consumerModule returns a module with no requirements, for a test to compile generated files in as a consumer does.
func consumerModule(t *testing.T) string {
	t.Helper()
	module := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(module, "go.mod"), []byte("module probe\n\ngo 1.26\n"), 0o600))
	return module
}

func runGo(t *testing.T, module string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", args...)
	cmd.Dir = module
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=mod")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", out)
}

func marshal(t *testing.T, s schema.Schema, opts ...gogen.Option) []byte {
	t.Helper()
	src, err := gogen.Marshal(s, opts...)
	require.NoError(t, err)
	return src
}

func parseGenerated(t *testing.T, src []byte) *ast.File {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "gen.go", src, parser.ParseComments|parser.SkipObjectResolution)
	require.NoError(t, err)
	return f
}

// assertOutline holds a schema's generated declarations to want, one declaration on each line.
func assertOutline(t *testing.T, s schema.Schema, want string, opts ...gogen.Option) {
	t.Helper()
	assert.Equal(t, strings.TrimSpace(want), outline(t, marshal(t, s, opts...)))
}

// outline writes each import, type, constant and method of src on a line, in file order, and a struct's field as its name,
// its type and its json tag. It leaves out Graph, the embedded store, the Date codec's helpers and the methods that
// return a property map.
func outline(t *testing.T, src []byte) string {
	t.Helper()
	var lines []string
	for _, decl := range parseGenerated(t, src).Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Recv != nil && d.Name.Name != "RawProperties" && d.Name.Name != "raw" {
				lines = append(lines, fmt.Sprintf("func (%s) %s", types.ExprString(d.Recv.List[0].Type), d.Name))
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				if line := outlineOf(t, spec); line != "" {
					lines = append(lines, line)
				}
			}
		}
	}
	return strings.Join(lines, "\n")
}

func outlineOf(t *testing.T, spec ast.Spec) string {
	t.Helper()
	switch s := spec.(type) {
	case *ast.ImportSpec:
		return "import " + s.Path.Value
	case *ast.ValueSpec:
		if name := s.Names[0].Name; name == "serializedSources" || name == "SerializedEntry" || name == "SchemaHash" {
			return ""
		}
		if s.Type == nil {
			return fmt.Sprintf("const %s = %s", s.Names[0], types.ExprString(s.Values[0]))
		}
		return fmt.Sprintf("const %s %s = %s", s.Names[0], types.ExprString(s.Type), types.ExprString(s.Values[0]))
	case *ast.TypeSpec:
		st, ok := s.Type.(*ast.StructType)
		if !ok {
			return fmt.Sprintf("type %s %s", s.Name, types.ExprString(s.Type))
		}
		if s.Name.Name == "Graph" {
			return ""
		}
		var fields []string
		for _, f := range structFields(t, st) {
			fields = append(fields, strings.TrimSpace(fmt.Sprintf("%s %s %s", f.name, types.ExprString(f.typ), f.tag)))
		}
		return fmt.Sprintf("type %s struct{ %s }", s.Name, strings.Join(fields, "; "))
	}
	return ""
}

// field is one field of a generated struct. An embedded field has no name and no tag.
type field struct {
	name, tag string
	typ       ast.Expr
}

func structFields(t *testing.T, st *ast.StructType) []field {
	t.Helper()
	var out []field
	for _, f := range st.Fields.List {
		next := field{typ: f.Type}
		if len(f.Names) > 0 {
			next.name = f.Names[0].Name
		}
		if f.Tag != nil {
			tag, err := strconv.Unquote(f.Tag.Value)
			require.NoError(t, err)
			next.tag = strconv.Quote(reflect.StructTag(tag).Get("json"))
		}
		out = append(out, next)
	}
	return out
}

// store is the embedded store of a generated file, as a consumer compiles it.
type store struct {
	sources     map[string][]byte
	entry, hash string
}

func storeOf(t *testing.T, src []byte) store {
	t.Helper()
	out := store{sources: map[string][]byte{}}
	text := func(e ast.Expr) string {
		s, err := strconv.Unquote(e.(*ast.BasicLit).Value)
		require.NoError(t, err)
		return s
	}
	ast.Inspect(parseGenerated(t, src), func(n ast.Node) bool {
		spec, ok := n.(*ast.ValueSpec)
		if !ok || len(spec.Values) != 1 {
			return true
		}
		switch spec.Names[0].Name {
		case "serializedSources":
			for _, e := range spec.Values[0].(*ast.CompositeLit).Elts {
				kv := e.(*ast.KeyValueExpr)
				require.NotContains(t, out.sources, text(kv.Key))
				out.sources[text(kv.Key)] = []byte(text(kv.Value))
			}
		case "SerializedEntry":
			out.entry = text(spec.Values[0])
		case "SchemaHash":
			out.hash = text(spec.Values[0])
		}
		return true
	})
	require.NotEmpty(t, out.sources)
	return out
}

// consumerRoot is a root no generated file names, so a re-load under it depends on the emitted keys alone.
const consumerRoot = "embedded://consumer"

// reload loads the store of src by the recipe the file prints, under consumerRoot, and holds it to s's hash.
func reload(t *testing.T, src []byte, s schema.Schema) store {
	t.Helper()
	st := storeOf(t, src)
	got, err := schema.LoadSourcesWithEntry(t.Context(), st.sources, st.entry, schema.WithSyntheticRoot(consumerRoot))
	require.NoError(t, err)
	assert.Equal(t, schema.StructuralHash(s), schema.StructuralHash(got))
	assert.Equal(t, schema.StructuralHash(s), st.hash)
	for member := range got.Closure() {
		assert.Contains(t, member.SourceID().String(), consumerRoot+"/")
	}
	return st
}

func assertGofmtLeaves(t *testing.T, src []byte) {
	t.Helper()
	formatted, err := format.Source(src)
	require.NoError(t, err)
	assert.True(t, bytes.Equal(formatted, src), "gofmt rewrites the generated file:\n got %q\nwant %q", formatted, src)
}
