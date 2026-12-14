package doclint

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/simon-lentz/yammm/internal/gittree"
)

// Package is one directory's Go files and every name they declare. The directory is the unit, so a name that
// package foo_test declares resolves for a link written in foo.
type Package struct {
	// Dir is the slash-separated path from the walk root, "." for the root.
	Dir        string
	ImportPath string
	// Name is the package clause of the non-test files, or of a test file when the directory holds only
	// tests.
	Name string

	fset  *token.FileSet
	files []*ast.File
	names map[string]struct{}
	// docs holds the package doc of each non-test file, save one whose build constraint is "ignore".
	docs []packageDoc
	// otherBuildNames holds the names of a directory whose every non-test file the pinned context excludes.
	otherBuildNames map[string]struct{}
}

type packageDoc struct {
	file string
	text string
}

// Module is every package under the walk root, indexed by import path and by package name.
type Module struct {
	Path     string
	Packages []*Package

	root     string
	byImport map[string]*Package
	byName   map[string][]*Package
	// nested holds the slash-separated directories under root that carry their own go.mod. None of them is
	// loaded.
	nested []string
	// tracked holds every .go file of the tree, slash-separated and relative to root.
	tracked map[string]bool
	// trackedDirs holds every directory above a file of the tree, and modDirs each one below root that holds
	// a go.mod.
	trackedDirs map[string]bool
	modDirs     map[string]bool
}

// Load parses the module's Go files under root, a root that is a link at its target. The package
// documentation states which files it reads. A file that does not parse is an error, since a gate that drops
// the file it cannot read reports a clean run over nothing.
func Load(root string) (*Module, error) {
	modPath, err := modulePath(root)
	if err != nil {
		return nil, err
	}
	m := &Module{
		Path:     modPath,
		root:     root,
		byImport: make(map[string]*Package),
		byName:   make(map[string][]*Package),
	}
	fset := token.NewFileSet()
	if err := m.readTree(root); err != nil {
		return nil, err
	}
	tracked := m.tracked
	// WalkDir does not follow a root that is a link.
	if info, err := os.Lstat(root); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		if root, err = filepath.EvalSymlinks(root); err != nil {
			return nil, fmt.Errorf("reading %s: %w", m.root, err)
		}
	}

	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		if p != root && (skipDir(d.Name()) || filepath.Base(filepath.Dir(p)) == "vendor" && filepath.Dir(p) != root) {
			return fs.SkipDir
		}
		if p != root {
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return fmt.Errorf("relativizing %s: %w", p, err)
			}
			if rel = filepath.ToSlash(rel); m.modDirs[rel] {
				m.nested = append(m.nested, rel)
				return fs.SkipDir
			}
		}
		pkg, found, err := loadDir(fset, root, p, tracked)
		if err != nil {
			return err
		}
		if found {
			m.Packages = append(m.Packages, pkg)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walking %s: %w", root, err)
	}

	for _, pkg := range m.Packages {
		pkg.ImportPath = modPath
		if pkg.Dir != "." {
			pkg.ImportPath = path.Join(modPath, pkg.Dir)
		}
		m.byImport[pkg.ImportPath] = pkg
		m.byName[pkg.Name] = append(m.byName[pkg.Name], pkg)
	}
	return m, nil
}

func skipDir(name string) bool {
	if name == "testdata" || name == "node_modules" {
		return true
	}
	return strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")
}

// modulePath reads the module directive textually, so the module takes no dependency on golang.org/x/mod.
func modulePath(root string) (string, error) {
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return "", fmt.Errorf("reading go.mod: %w", err)
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), "module ")
		if !ok {
			continue
		}
		return strings.TrimSpace(rest), nil
	}
	return "", fmt.Errorf("no module directive in %s", filepath.Join(root, "go.mod"))
}

// buildContext pins GOOS and GOARCH, so the verdict does not depend on the host.
func buildContext() build.Context {
	ctx := build.Default
	ctx.GOOS, ctx.GOARCH = "linux", "amd64"
	return ctx
}

func isTestFile(name string) bool { return strings.HasSuffix(name, "_test.go") }

// readTree records the .go files, the directories and the nested modules of the tree [gittree.Files] reads at
// root.
func (m *Module) readTree(root string) error {
	files, err := gittree.Files(root)
	if err != nil {
		return fmt.Errorf("listing the Go files: %w", err)
	}
	m.tracked = make(map[string]bool)
	m.trackedDirs = make(map[string]bool)
	m.modDirs = make(map[string]bool)
	for _, rel := range files {
		if strings.HasSuffix(rel, ".go") {
			m.tracked[rel] = true
		}
		dir := path.Dir(rel)
		if path.Base(rel) == "go.mod" && dir != "." {
			m.modDirs[dir] = true
		}
		for ; dir != "."; dir = path.Dir(dir) {
			m.trackedDirs[dir] = true
		}
	}
	return nil
}

// loadDir parses dir's tracked Go files, and reports false when it holds none.
func loadDir(fset *token.FileSet, root, dir string, tracked map[string]bool) (pkg *Package, found bool, err error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, false, fmt.Errorf("reading %s: %w", dir, err)
	}
	rel, err := filepath.Rel(root, dir)
	if err != nil {
		return nil, false, fmt.Errorf("relativizing %s: %w", dir, err)
	}
	rel = filepath.ToSlash(rel)
	bctx := buildContext()
	pkg = &Package{fset: fset, names: make(map[string]struct{})}
	var testName, otherName string
	var inBuild bool
	otherNames := make(map[string]struct{})
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || hiddenByPrefix(e.Name()) {
			continue
		}
		full := filepath.Join(dir, e.Name())
		if !tracked[path.Join(rel, e.Name())] {
			continue
		}
		if !isTestFile(e.Name()) {
			included, err := bctx.MatchFile(dir, e.Name())
			if err != nil {
				return nil, false, fmt.Errorf("reading the build constraints of %s: %w", full, err)
			}
			if !included {
				f, err := parser.ParseFile(fset, full, nil, parser.ParseComments|parser.SkipObjectResolution)
				if err != nil {
					return nil, false, fmt.Errorf("parsing %s: %w", full, err)
				}
				if !isIgnored(f) {
					collectNames(f, otherNames)
					otherName = f.Name.Name
					pkg.addDoc(full, f)
				}
				continue
			}
			inBuild = true
		}
		f, err := parser.ParseFile(fset, full, nil, parser.ParseComments)
		if err != nil {
			return nil, false, fmt.Errorf("parsing %s: %w", full, err)
		}
		pkg.files = append(pkg.files, f)
		collectNames(f, pkg.names)
		if !isTestFile(e.Name()) {
			pkg.addDoc(full, f)
		}
		name := f.Name.Name
		if strings.HasSuffix(name, "_test") || strings.HasSuffix(e.Name(), "_test.go") {
			if testName == "" {
				testName = strings.TrimSuffix(name, "_test")
			}
			continue
		}
		pkg.Name = name
	}
	if !inBuild && otherName != "" {
		pkg.otherBuildNames = otherNames
		if pkg.Name == "" {
			pkg.Name = otherName
		}
	}
	if len(pkg.files) == 0 && pkg.otherBuildNames == nil {
		return nil, false, nil
	}
	if pkg.Name == "" {
		pkg.Name = testName
	}

	pkg.Dir = rel
	return pkg, true, nil
}

func (p *Package) addDoc(file string, f *ast.File) {
	if f.Doc != nil {
		p.docs = append(p.docs, packageDoc{file: file, text: f.Doc.Text()})
	}
}

// collectNames adds every name f declares: package-level identifiers bare, and fields and methods as
// "Type.Name".
func collectNames(f *ast.File, names map[string]struct{}) {
	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Recv == nil || len(d.Recv.List) == 0 {
				names[d.Name.Name] = struct{}{}
				continue
			}
			if recv := recvTypeName(d.Recv.List[0].Type); recv != "" {
				names[recv+"."+d.Name.Name] = struct{}{}
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					names[s.Name.Name] = struct{}{}
					collectMembers(s.Name.Name, s.Type, names)
				case *ast.ValueSpec:
					for _, id := range s.Names {
						names[id.Name] = struct{}{}
					}
				}
			}
		}
	}
}

// collectMembers adds a struct's fields or an interface's methods as "owner.Name". An embedded field has its
// type's name, as go doc addresses it.
func collectMembers(owner string, t ast.Expr, names map[string]struct{}) {
	var fields *ast.FieldList
	switch tt := t.(type) {
	case *ast.StructType:
		fields = tt.Fields
	case *ast.InterfaceType:
		fields = tt.Methods
	default:
		return
	}
	if fields == nil {
		return
	}
	for _, f := range fields.List {
		if len(f.Names) == 0 {
			if embedded := recvTypeName(f.Type); embedded != "" {
				names[owner+"."+embedded] = struct{}{}
			}
			continue
		}
		for _, id := range f.Names {
			names[owner+"."+id.Name] = struct{}{}
		}
	}
}

// recvTypeName returns a receiver's or embedded field's bare type name, without pointers and type parameters.
func recvTypeName(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.StarExpr:
		return recvTypeName(t.X)
	case *ast.IndexExpr:
		return recvTypeName(t.X)
	case *ast.IndexListExpr:
		return recvTypeName(t.X)
	case *ast.SelectorExpr:
		return t.Sel.Name
	default:
		return ""
	}
}

func importsOf(f *ast.File) map[string]string {
	out := make(map[string]string, len(f.Imports))
	for _, spec := range f.Imports {
		p, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		name := path.Base(p)
		if spec.Name != nil {
			if spec.Name.Name == "_" || spec.Name.Name == "." {
				continue
			}
			name = spec.Name.Name
		}
		out[name] = p
	}
	return out
}

// hiddenByPrefix reports whether the go command ignores a file of that name under every build.
func hiddenByPrefix(name string) bool {
	return strings.HasPrefix(name, "_") || strings.HasPrefix(name, ".")
}

// isIgnored reports whether f carries the bare build constraint "ignore".
func isIgnored(f *ast.File) bool {
	for _, group := range f.Comments {
		if group.Pos() > f.Package {
			return false
		}
		for _, c := range group.List {
			if expr, err := constraint.Parse(c.Text); err == nil {
				tag, ok := expr.(*constraint.TagExpr)
				return ok && tag.Tag == "ignore"
			}
		}
	}
	return false
}
