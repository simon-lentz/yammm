package doclint

import (
	"go/ast"
	"go/doc/comment"
	"strings"
)

type Link struct {
	// Pos is "file:line" of the comment group holding the link.
	Pos string
	// Text is the link as written between the brackets.
	Text string
	// ImportPath is empty for the referencing package.
	ImportPath string
	// Recv is the receiver or owning type, empty for a package-level name.
	Recv string
	// Name is empty for a whole-package link.
	Name string
}

// Dangling returns every link in m that names nothing, in walk order, and how many links it resolved. A link
// outside the module is neither resolved nor counted.
func (m *Module) Dangling() (dangling []Link, checked int) {
	for _, pkg := range m.Packages {
		for _, f := range pkg.files {
			imports := importsOf(f)
			parser := m.parserFor(pkg, imports)
			for _, cg := range f.Comments {
				for _, link := range m.links(pkg, parser, cg) {
					target, inModule := m.resolve(pkg, link)
					if !inModule {
						continue
					}
					checked++
					if target == nil || !resolves(target, link) {
						dangling = append(dangling, link)
					}
				}
			}
		}
	}
	return dangling, checked
}

// resolves reports whether a link names something in target. A link with no Name is the package itself.
func resolves(target *Package, l Link) bool {
	if l.Name == "" {
		return true
	}
	if _, found := target.names[key(l)]; found {
		return true
	}
	_, found := target.otherBuildNames[key(l)]
	return found
}

func key(l Link) string {
	if l.Recv == "" {
		return l.Name
	}
	return l.Recv + "." + l.Name
}

// resolve returns the package a link names, and false when its path is outside the module. A path under the
// module that no package holds returns nil and true.
func (m *Module) resolve(from *Package, l Link) (pkg *Package, inModule bool) {
	if l.ImportPath == "" {
		return from, true
	}
	if pkg, ok := m.byImport[l.ImportPath]; ok {
		return pkg, true
	}
	return nil, m.contains(l.ImportPath)
}

// contains reports whether importPath is under the module's path and in no other module. A directory with its
// own go.mod is another, and so is a major-version element that names no directory here.
func (m *Module) contains(importPath string) bool {
	rest, ok := strings.CutPrefix(importPath, m.Path)
	if !ok || (rest != "" && !strings.HasPrefix(rest, "/")) {
		return false
	}
	rel := strings.TrimPrefix(rest, "/")
	for _, n := range m.nested {
		if rel == n || strings.HasPrefix(rel, n+"/") {
			return false
		}
	}
	first, _, _ := strings.Cut(rel, "/")
	if isMajorVersion(first) {
		return m.trackedDirs[first]
	}
	return true
}

// isMajorVersion reports whether elem is v and a number of 2 or more, without a leading zero.
func isMajorVersion(elem string) bool {
	digits, ok := strings.CutPrefix(elem, "v")
	if !ok || digits == "" || digits[0] == '0' || digits == "1" {
		return false
	}
	return strings.Trim(digits, "0123456789") == ""
}

// parserFor binds a comment parser to one file's imports, which come first, since an in-module package can
// share a standard package's name. LookupSym accepts every name but the empty one, since the parser emits no
// node for a refused one.
func (m *Module) parserFor(pkg *Package, imports map[string]string) *comment.Parser {
	return &comment.Parser{
		LookupSym: func(_, name string) bool { return name != "" },
		LookupPackage: func(name string) (string, bool) {
			if p, ok := imports[name]; ok {
				return p, true
			}
			if name == pkg.Name {
				return pkg.ImportPath, true
			}
			if pkgs := m.byName[name]; len(pkgs) == 1 {
				return pkgs[0].ImportPath, true
			}
			return "", false
		},
	}
}

func (m *Module) links(pkg *Package, p *comment.Parser, cg *ast.CommentGroup) []Link {
	pos := pkg.fset.Position(cg.Pos())
	doc := p.Parse(cg.Text())
	var out []Link
	for _, block := range doc.Content {
		out = appendBlockLinks(out, block, pos.String())
	}
	return out
}

func appendBlockLinks(out []Link, b comment.Block, pos string) []Link {
	switch t := b.(type) {
	case *comment.Paragraph:
		return appendTextLinks(out, t.Text, pos)
	case *comment.Heading:
		return appendTextLinks(out, t.Text, pos)
	case *comment.List:
		for _, item := range t.Items {
			for _, inner := range item.Content {
				out = appendBlockLinks(out, inner, pos)
			}
		}
	}
	return out
}

func appendTextLinks(out []Link, texts []comment.Text, pos string) []Link {
	for _, t := range texts {
		switch v := t.(type) {
		case *comment.DocLink:
			out = append(out, Link{
				Pos:        pos,
				Text:       linkText(v),
				ImportPath: v.ImportPath,
				Recv:       v.Recv,
				Name:       v.Name,
			})
		case *comment.Link:
			out = appendTextLinks(out, v.Text, pos)
		}
	}
	return out
}

// linkText returns a link as it was written.
func linkText(l *comment.DocLink) string {
	var b strings.Builder
	if l.ImportPath != "" {
		b.WriteString(l.ImportPath)
		if l.Name == "" {
			return b.String()
		}
		b.WriteByte('.')
	}
	if l.Recv != "" {
		b.WriteString(l.Recv)
		b.WriteByte('.')
	}
	b.WriteString(l.Name)
	return b.String()
}
