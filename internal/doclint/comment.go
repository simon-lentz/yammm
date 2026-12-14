package doclint

import (
	"go/ast"
	"go/doc/comment"
	"go/token"
	"regexp"
	"slices"
	"strings"
)

// AssertDocCommentsRender reports every doc comment under root that go doc does not show as written, and
// returns how many it read. The package documentation states the shapes it reports.
func AssertDocCommentsRender(t TB, root string) (checked int) {
	t.Helper()
	m, err := Load(root)
	if err != nil {
		t.Errorf("loading %s: %v", root, err)
		return 0
	}
	parser := &comment.Parser{}
	for _, p := range m.Packages {
		for _, f := range p.files {
			if isTestFile(p.fset.Position(f.Package).Filename) {
				continue
			}
			for _, g := range docGroups(f) {
				checked++
				for _, what := range literalMarkup(parser, g.Text()) {
					t.Errorf("%s: doc comment uses %s, which go/doc/comment renders literally",
						p.fset.Position(g.Pos()), what)
				}
			}
			for _, d := range detachedDocs(p.fset, f) {
				t.Errorf("%s: a blank line separates this comment block from %s, so go/doc shows no documentation for it",
					p.fset.Position(d.comment.Pos()), d.name)
			}
			for _, sd := range stackedDocs(f) {
				t.Errorf("%s: this doc comment opens by naming %s, not %s, so it documents the wrong declaration",
					p.fset.Position(sd.doc.Pos()), sd.names, sd.attachedTo)
			}
		}
	}
	return checked
}

// emphasisPattern matches word-bounded asterisk and underscore emphasis, which go/doc prints as typed.
var emphasisPattern = regexp.MustCompile(`(^|[\s(\[])(\*\*?[^\s*][^*]*\*\*?|_[^\s_][^_]*_)($|[\s.,;:!?)\]])`)

// literalMarkup returns the markup that go/doc renders literally. It reads the parsed comment, so a code
// block, where the characters are meant, is left alone.
func literalMarkup(parser *comment.Parser, doc string) []string {
	var out []string
	seen := make(map[string]bool)
	report := func(what string) {
		if !seen[what] {
			seen[what] = true
			out = append(out, what)
		}
	}
	for _, block := range parser.Parse(doc).Content {
		for _, line := range plainLines(block) {
			if emphasisPattern.MatchString(line) {
				report("* or _ emphasis")
			}
			if strings.HasPrefix(strings.TrimSpace(line), "```") {
				report("a ``` fence")
			}
		}
	}
	return out
}

// plainLines returns a block's plain text, one line per source line, and nothing for a code block.
func plainLines(block comment.Block) []string {
	var texts []comment.Text
	switch b := block.(type) {
	case *comment.Paragraph:
		texts = b.Text
	case *comment.Heading:
		texts = b.Text
	case *comment.List:
		for _, item := range b.Items {
			for _, inner := range item.Content {
				texts = append(texts, plainTextOf(inner)...)
			}
		}
	case *comment.Code:
		return nil
	}
	var sb strings.Builder
	for _, t := range texts {
		if plain, ok := t.(comment.Plain); ok {
			sb.WriteString(string(plain))
		}
	}
	return strings.Split(sb.String(), "\n")
}

func plainTextOf(block comment.Block) []comment.Text {
	if p, ok := block.(*comment.Paragraph); ok {
		return p.Text
	}
	return nil
}

// docGroups returns every comment group attached to a declaration of f, the package doc included.
func docGroups(f *ast.File) []*ast.CommentGroup {
	var out []*ast.CommentGroup
	add := func(g *ast.CommentGroup) {
		if g != nil {
			out = append(out, g)
		}
	}
	add(f.Doc)
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.GenDecl:
			add(n.Doc)
		case *ast.FuncDecl:
			add(n.Doc)
		case *ast.TypeSpec:
			add(n.Doc)
		case *ast.ValueSpec:
			add(n.Doc)
		case *ast.Field:
			add(n.Doc)
		}
		return true
	})
	return out
}

// stacked is a doc comment attached to one declaration and opening with the name of another in the same file.
type stacked struct {
	doc        *ast.CommentGroup
	names      string // the declaration the text names
	attachedTo string // the declaration the parser attached it to
}

// stackedDocs returns the doc comments of f that open with the name of another declaration of f. Unexported
// ones count: go doc -u renders them.
func stackedDocs(f *ast.File) []stacked {
	declared := make(map[string]bool)
	for _, d := range f.Decls {
		for _, n := range declaredNames(d) {
			declared[n] = true
		}
	}
	var out []stacked
	for _, d := range f.Decls {
		doc := declDoc(d)
		text := docText(doc)
		if text == "" {
			continue
		}
		names := declaredNames(d)
		first, _, _ := strings.Cut(text, " ")
		if first == "" || slices.Contains(names, first) || !declared[first] {
			continue
		}
		out = append(out, stacked{doc: doc, names: first, attachedTo: strings.Join(names, ", ")})
	}
	return out
}

// declaredNames returns every name a declaration publishes, exported or not, a method's included.
func declaredNames(d ast.Decl) []string {
	switch d := d.(type) {
	case *ast.FuncDecl:
		return []string{d.Name.Name}
	case *ast.GenDecl:
		var out []string
		for _, s := range d.Specs {
			switch s := s.(type) {
			case *ast.TypeSpec:
				out = append(out, s.Name.Name)
			case *ast.ValueSpec:
				for _, n := range s.Names {
					out = append(out, n.Name)
				}
			}
		}
		return out
	}
	return nil
}

type detached struct {
	comment *ast.CommentGroup
	name    string
}

// detachedDocs returns the comment blocks that a blank line separates from the exported declaration, spec or
// field whose name they open with. A comment in that gap that opens otherwise is a note.
func detachedDocs(fset *token.FileSet, f *ast.File) []detached {
	var out []detached
	check := func(name string, doc *ast.CommentGroup, after, before token.Pos) {
		if name == "" || !ast.IsExported(name) || docText(doc) != "" {
			return
		}
		g := detachedGroupBefore(fset, f, after, before)
		if g == nil || !beginsWithName(g.Text(), name) {
			return
		}
		out = append(out, detached{comment: g, name: name})
	}

	check(packageDocName, f.Doc, f.FileStart, f.Package)

	prevEnd := f.Name.End()
	for _, d := range f.Decls {
		name, _ := exportedDeclName(d)
		check(name, declDoc(d), prevEnd, d.Pos())
		if gd, ok := d.(*ast.GenDecl); ok {
			// Only a parenthesised block has a gap before a spec. Struct fields are scanned either way.
			specEnd := gd.Lparen
			for _, spec := range gd.Specs {
				if gd.Lparen.IsValid() {
					check(specName(spec), specDoc(spec), specEnd, spec.Pos())
					specEnd = spec.End()
				}
				checkStructFields(fset, f, spec, &out)
			}
		}
		prevEnd = d.End()
	}
	return out
}

// packageDocName stands for the package in a report, since its doc has no identifier.
const packageDocName = "the package"

func checkStructFields(fset *token.FileSet, f *ast.File, spec ast.Spec, out *[]detached) {
	ts, ok := spec.(*ast.TypeSpec)
	if !ok {
		return
	}
	st, ok := ts.Type.(*ast.StructType)
	if !ok || st.Fields == nil {
		return
	}
	prev := st.Fields.Opening
	for _, field := range st.Fields.List {
		for _, id := range field.Names {
			if !id.IsExported() || docText(field.Doc) != "" {
				continue
			}
			if g := detachedGroupBefore(fset, f, prev, field.Pos()); g != nil && beginsWithName(g.Text(), id.Name) {
				*out = append(*out, detached{comment: g, name: ts.Name.Name + "." + id.Name})
			}
		}
		prev = field.End()
	}
}

// docText returns a group's rendered text, which is empty for a group of directives alone.
func docText(g *ast.CommentGroup) string {
	if g == nil {
		return ""
	}
	return strings.TrimSpace(g.Text())
}

// beginsWithName reports whether a comment's first word is name, as a Go doc comment's is.
func beginsWithName(text, name string) bool {
	if name == packageDocName {
		return strings.HasPrefix(strings.TrimSpace(text), "Package ")
	}
	first, _, _ := strings.Cut(strings.TrimSpace(text), " ")
	return first == name
}

func specName(spec ast.Spec) string {
	switch s := spec.(type) {
	case *ast.TypeSpec:
		return s.Name.Name
	case *ast.ValueSpec:
		for _, n := range s.Names {
			if n.IsExported() {
				return n.Name
			}
		}
	}
	return ""
}

func specDoc(spec ast.Spec) *ast.CommentGroup {
	switch s := spec.(type) {
	case *ast.TypeSpec:
		return s.Doc
	case *ast.ValueSpec:
		return s.Doc
	}
	return nil
}

// detachedGroupBefore returns the last comment block between after and before, when a blank line separates it
// from before.
func detachedGroupBefore(fset *token.FileSet, f *ast.File, after, before token.Pos) *ast.CommentGroup {
	var found *ast.CommentGroup
	for _, g := range f.Comments {
		if g.Pos() >= after && g.End() < before {
			found = g
		}
	}
	if found == nil {
		return nil
	}
	if fset.Position(found.End()).Line+1 >= fset.Position(before).Line {
		return nil
	}
	return found
}

func declDoc(d ast.Decl) *ast.CommentGroup {
	switch d := d.(type) {
	case *ast.GenDecl:
		return d.Doc
	case *ast.FuncDecl:
		return d.Doc
	}
	return nil
}

func exportedDeclName(d ast.Decl) (string, bool) {
	switch d := d.(type) {
	case *ast.FuncDecl:
		if d.Name.IsExported() {
			return d.Name.Name, true
		}
	case *ast.GenDecl:
		for _, s := range d.Specs {
			switch s := s.(type) {
			case *ast.TypeSpec:
				if s.Name.IsExported() {
					return s.Name.Name, true
				}
			case *ast.ValueSpec:
				for _, n := range s.Names {
					if n.IsExported() {
						return n.Name, true
					}
				}
			}
		}
	}
	return "", false
}
