package doclint

import (
	"fmt"
	"go/ast"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	mdast "github.com/yuin/goldmark/ast"

	"github.com/simon-lentz/yammm/internal/gfm"
	"github.com/simon-lentz/yammm/internal/gittree"
)

// QualifiedNameCount counts the names [AssertQualifiedNamesExist] resolved.
type QualifiedNameCount struct {
	Markdown int
	Comments int
}

// AssertQualifiedNamesExist reports each qualified Go name, in a code span of the module's Markdown or in a Go
// comment, that the module does not declare, and returns how many it resolved. The package documentation
// states which names it reads.
func AssertQualifiedNamesExist(t TB, root string) QualifiedNameCount {
	t.Helper()
	var n QualifiedNameCount
	m, err := Load(root)
	if err != nil {
		t.Errorf("loading %s: %v", root, err)
		return n
	}
	files, err := gittree.Files(root)
	if err != nil {
		t.Errorf("listing the paths of %s: %v", root, err)
		return n
	}
	for _, rel := range files {
		if !isMarkdownFile(rel) || slices.Contains(strings.Split(rel, "/"), "testdata") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Errorf("reading %s: %v", rel, err)
			continue
		}
		spans, err := codeSpans(gfm.Parse(data))
		if err != nil {
			t.Errorf("reading %s: %v", rel, err)
			continue
		}
		for _, s := range spans {
			for _, q := range qualifiedNames(s.text) {
				owners := m.owners(q, nil)
				if len(owners) == 0 {
					continue
				}
				n.Markdown++
				if !declared(owners, q) {
					t.Errorf("%s:%d: `%s` names nothing the module declares", rel, s.line, q)
				}
			}
		}
	}
	for _, pkg := range m.Packages {
		for _, f := range pkg.files {
			imports := importsOf(f)
			for _, g := range f.Comments {
				for _, q := range qualifiedNames(g.Text()) {
					if ast.IsExported(q.first) {
						continue
					}
					owners := m.owners(q, imports)
					if len(owners) == 0 {
						continue
					}
					n.Comments++
					if !declared(owners, q) {
						t.Errorf("%s: %s names nothing the module declares", pkg.fset.Position(g.Pos()), q)
					}
				}
			}
		}
	}
	return n
}

// qualifiedName is first.name, or first.name.member. Its first part is a type when exported, or a package.
type qualifiedName struct{ first, name, member string }

func (q qualifiedName) String() string {
	if q.member == "" {
		return q.first + "." + q.name
	}
	return q.first + "." + q.name + "." + q.member
}

var qualifiedPattern = regexp.MustCompile(`(?:^|[^\w./$])([A-Za-z]\w*)\.([A-Z]\w*)(?:\.([A-Z]\w*))?`)

func qualifiedNames(text string) []qualifiedName {
	var out []qualifiedName
	for _, match := range qualifiedPattern.FindAllStringSubmatch(text, -1) {
		out = append(out, qualifiedName{first: match[1], name: match[2], member: match[3]})
	}
	return out
}

// owners returns the packages that can declare q: each package called q.first, or each public one that
// declares that name. An import that binds q.first decides alone, and a package outside the module is none.
func (m *Module) owners(q qualifiedName, imports map[string]string) []*Package {
	if p, ok := imports[q.first]; ok {
		if pkg, ok := m.byImport[p]; ok {
			return []*Package{pkg}
		}
		return nil
	}
	if !ast.IsExported(q.first) {
		return m.byName[q.first]
	}
	var out []*Package
	for _, p := range m.Packages {
		if _, ok := p.names[q.first]; ok && !p.internal() {
			out = append(out, p)
		}
	}
	return out
}

func declared(owners []*Package, q qualifiedName) bool {
	name := q.name
	if ast.IsExported(q.first) {
		name = q.first + "." + q.name
	} else if q.member != "" {
		name += "." + q.member
	}
	return slices.ContainsFunc(owners, func(p *Package) bool {
		_, inBuild := p.names[name]
		_, otherBuild := p.otherBuildNames[name]
		return inBuild || otherBuild
	})
}

// codeSpan is the text of a Markdown code span, at the 1-based line where it starts.
type codeSpan struct {
	line int
	text string
}

func codeSpans(d *gfm.Document) ([]codeSpan, error) {
	var out []codeSpan
	err := mdast.Walk(d.Root, func(n mdast.Node, entering bool) (mdast.WalkStatus, error) {
		if span, ok := n.(*mdast.CodeSpan); ok && entering {
			if s, ok := readCodeSpan(d, span); ok {
				out = append(out, s)
			}
			return mdast.WalkSkipChildren, nil
		}
		return mdast.WalkContinue, nil
	})
	if err != nil {
		return nil, fmt.Errorf("walking its Markdown: %w", err)
	}
	return out, nil
}

// readCodeSpan returns false for a span that opens on no text.
func readCodeSpan(d *gfm.Document, n *mdast.CodeSpan) (codeSpan, bool) {
	first, ok := n.FirstChild().(*mdast.Text)
	if !ok {
		return codeSpan{}, false
	}
	var b strings.Builder
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		if t, ok := c.(*mdast.Text); ok {
			b.Write(t.Segment.Value(d.Source))
		}
	}
	return codeSpan{line: d.Line(first.Segment.Start) + 1, text: strings.ReplaceAll(b.String(), "\n", " ")}, true
}
