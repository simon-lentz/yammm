package doclint

import (
	"go/ast"
	"go/token"
	"regexp"
	"slices"
	"strings"
)

// internal reports whether the package is in a directory named internal or below one.
func (p *Package) internal() bool {
	return slices.Contains(strings.Split(p.Dir, "/"), "internal")
}

// exportedDocs returns the comment groups of f that go doc shows: the package doc, and the doc of each
// exported declaration, field and interface method.
func exportedDocs(f *ast.File) []*ast.CommentGroup {
	var out []*ast.CommentGroup
	add := func(g *ast.CommentGroup) {
		if g != nil {
			out = append(out, g)
		}
	}
	add(f.Doc)
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			if d.Name.IsExported() && (d.Recv == nil || ast.IsExported(recvTypeName(d.Recv.List[0].Type))) {
				add(d.Doc)
			}
		case *ast.GenDecl:
			if slices.ContainsFunc(declaredNames(d), ast.IsExported) {
				add(d.Doc)
			}
			for _, spec := range d.Specs {
				if !ast.IsExported(specName(spec)) {
					continue
				}
				add(specDoc(spec))
				if t, ok := spec.(*ast.TypeSpec); ok {
					for _, field := range members(t.Type) {
						if slices.ContainsFunc(field.Names, (*ast.Ident).IsExported) {
							add(field.Doc)
						}
					}
				}
			}
		}
	}
	return out
}

// members returns a struct's fields or an interface's methods.
func members(t ast.Expr) []*ast.Field {
	switch t := t.(type) {
	case *ast.StructType:
		return t.Fields.List
	case *ast.InterfaceType:
		return t.Methods.List
	}
	return nil
}

// bracketedName matches a bracketed name whose last part opens in lower case. The index in s[i] follows a
// word, so it is none.
var bracketedName = regexp.MustCompile(`(?:^|[^\w\])])\[(\*?(?:\w+\.)*[a-z_]\w*)\]`)

// literalName is a bracketed name that go doc shows with its brackets.
type literalName struct {
	pos  token.Position
	name string
}

// literalNames returns the bracketed names, in the docs that go doc shows, whose declaration is unexported.
func (m *Module) literalNames() []literalName {
	var out []literalName
	for _, pkg := range m.Packages {
		for _, f := range pkg.files {
			if isTestFile(pkg.fset.Position(f.Package).Filename) {
				continue
			}
			imports := importsOf(f)
			parser := m.parserFor(pkg, imports)
			for _, g := range exportedDocs(f) {
				for _, block := range parser.Parse(g.Text()).Content {
					for _, line := range plainLines(block) {
						for _, match := range bracketedName.FindAllStringSubmatch(line, -1) {
							if m.declares(pkg, imports, strings.TrimPrefix(match[1], "*")) {
								out = append(out, literalName{pos: pkg.fset.Position(g.Pos()), name: match[1]})
							}
						}
					}
				}
			}
		}
	}
	return out
}

// declares reports whether name, as a file of pkg with these imports writes it, is declared in pkg or in the
// package its first part names.
func (m *Module) declares(pkg *Package, imports map[string]string, name string) bool {
	if _, ok := pkg.names[name]; ok {
		return true
	}
	first, rest, _ := strings.Cut(name, ".")
	return slices.ContainsFunc(m.owners(qualifiedName{first: first}, imports), func(p *Package) bool {
		_, ok := p.names[rest]
		return ok
	})
}
