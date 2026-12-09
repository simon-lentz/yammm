package schema_test

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The completer's message helpers name a type as completer.typeRef does, so a
// type of another schema reads as the source writes it, never by its bare name.
// The package is type-checked from source and every argument of a helper call
// that is a schema.Type's Name() is refused.
func TestCompleterMessages_NameATypeByTypeRef(t *testing.T) {
	t.Parallel()
	helpers := map[string]bool{
		"errorf": true, "errorfRelated": true, "invariantErrorf": true,
		"annotationErrorf": true, "annotationErrorWithRelated": true,
	}

	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var files []*ast.File
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(".", name), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	info := &types.Info{Types: make(map[ast.Expr]types.TypeAndValue)}
	conf := types.Config{Importer: importer.ForCompiler(fset, "source", nil)}
	pkg, err := conf.Check("github.com/simon-lentz/yammm/schema", fset, files, info)
	if err != nil {
		t.Fatal(err)
	}
	typeT := pkg.Scope().Lookup("Type").Type()
	completer := types.NewPointer(pkg.Scope().Lookup("completer").Type())

	calls := 0
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || !helpers[sel.Sel.Name] || !types.Identical(info.TypeOf(sel.X), completer) {
				return true
			}
			calls++
			for _, arg := range call.Args {
				named, ok := arg.(*ast.CallExpr)
				if !ok || len(named.Args) != 0 {
					continue
				}
				if s, ok := named.Fun.(*ast.SelectorExpr); ok && s.Sel.Name == "Name" && types.Identical(info.TypeOf(s.X), typeT) {
					t.Errorf("%s: a message names a type by its bare Name(); pass c.typeRef", fset.Position(named.Pos()))
				}
			}
			return true
		})
	}
	if calls < 100 {
		t.Fatalf("found %d calls to the message helpers, want the package's hundreds: the scan read the wrong package", calls)
	}
}
