package doclint

import (
	"errors"
	"fmt"
	"go/ast"
	"go/doc/comment"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/internal/gfm"
	"github.com/simon-lentz/yammm/internal/gittree"
)

// SnippetRules is what [AssertSnippetsCompile] adds to a snippet that does not compile alone.
type SnippetRules struct {
	// Imports holds the packages outside the module that a snippet names without importing them.
	Imports []string
	// Decls is Go source that declares each name the snippets use and do not declare, one name a declaration,
	// as in "var ctx context.Context".
	Decls string
}

// SnippetCount counts the snippets [AssertSnippetsCompile] checked.
type SnippetCount struct {
	Fences    int
	DocBlocks int
}

// AssertSnippetsCompile type-checks the Go snippets of the module's Markdown and of its public packages' docs,
// and returns how many it checked. The package documentation states what a snippet is. It also reports an
// import and a declaration of rules that no snippet uses. The working directory must be in the module.
func AssertSnippetsCompile(t TB, root string, rules SnippetRules) SnippetCount {
	t.Helper()
	var n SnippetCount
	m, err := Load(root)
	if err != nil {
		t.Errorf("loading %s: %v", root, err)
		return n
	}
	c, err := newSnippetChecker(m, rules)
	if err != nil {
		t.Errorf("reading the snippet rules: %v", err)
		return n
	}
	fences, err := markdownFences(root)
	if err != nil {
		t.Errorf("reading the Markdown of %s: %v", root, err)
		return n
	}
	for _, s := range fences {
		n.Fences++
		p, err := parseSnippet(s)
		if err != nil {
			t.Errorf("the go fence does not parse: %v", err)
			continue
		}
		for _, problem := range c.check(s, p) {
			t.Errorf("%s", problem)
		}
	}
	for _, s := range m.docBlocks() {
		p, err := parseSnippet(s)
		if err != nil {
			continue
		}
		n.DocBlocks++
		for _, problem := range c.check(s, p) {
			t.Errorf("%s", problem)
		}
	}
	for _, name := range c.unused() {
		t.Errorf("the snippet rules state %s, which no snippet uses", name)
	}
	return n
}

// snippet is Go source in a document, at the 1-based line of the file where its text starts.
type snippet struct {
	file string
	line int
	text string
}

// source returns the snippet's text behind a line directive, so a position in it is the document's.
func (s snippet) source() string { return fmt.Sprintf("//line %s:%d\n%s", s.file, s.line, s.text) }

func markdownFences(root string) ([]snippet, error) {
	files, err := gittree.Files(root)
	if err != nil {
		return nil, fmt.Errorf("listing the files: %w", err)
	}
	var out []snippet
	for _, rel := range files {
		if !isMarkdownFile(rel) || slices.Contains(strings.Split(rel, "/"), "testdata") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", rel, err)
		}
		for _, b := range gfm.Parse(data).FencedBlocks() {
			if b.Language() == "go" {
				out = append(out, snippet{file: rel, line: b.Open + 2, text: b.Text()})
			}
		}
	}
	return out, nil
}

// docBlocks returns every code block that go doc shows for a package outside internal.
func (m *Module) docBlocks() []snippet {
	var out []snippet
	for _, pkg := range m.Packages {
		if pkg.internal() {
			continue
		}
		for _, f := range pkg.files {
			name := filepath.Base(pkg.fset.Position(f.Package).Filename)
			if isTestFile(name) {
				continue
			}
			for _, g := range exportedDocs(f) {
				lines := commentLines(pkg.fset, g)
				for _, block := range (&comment.Parser{}).Parse(g.Text()).Content {
					code, ok := block.(*comment.Code)
					if !ok {
						continue
					}
					first, _, _ := strings.Cut(code.Text, "\n")
					i := slices.IndexFunc(lines, func(l commentLine) bool { return l.text == strings.TrimSpace(first) })
					lines = lines[max(i, 0):]
					out = append(out, snippet{file: path.Join(pkg.Dir, name), line: lines[0].line, text: code.Text})
				}
			}
		}
	}
	return out
}

type commentLine struct {
	line int
	text string
}

// commentLines returns g's lines without their comment markers and surrounding space.
func commentLines(fset *token.FileSet, g *ast.CommentGroup) []commentLine {
	var out []commentLine
	for _, c := range g.List {
		start := fset.Position(c.Pos()).Line
		for i, l := range strings.Split(c.Text, "\n") {
			out = append(out, commentLine{line: start + i, text: strings.TrimSpace(strings.TrimPrefix(l, "//"))})
		}
	}
	return out
}

// parsedSnippet is a snippet's syntax, and the text around it that makes the snippet a file. A snippet with
// its own package clause has none.
type parsedSnippet struct {
	file          *ast.File
	before, after string
}

// parseSnippet reads s as a file, as a file's declarations, or as the body of a function that returns an error.
// Its error is the last reading's.
func parseSnippet(s snippet) (parsedSnippet, error) {
	var err error
	for _, p := range []parsedSnippet{
		{},
		{before: "package p\n"},
		{before: "package p\nfunc _() error {\n", after: "\nreturn nil\n}\n"},
	} {
		if p.file, err = parser.ParseFile(token.NewFileSet(), "", p.before+s.source()+p.after, 0); err == nil {
			return p, nil
		}
	}
	return parsedSnippet{}, err //nolint:wrapcheck // it holds the document's name and line
}

// snippetChecker type-checks snippets against one module.
type snippetChecker struct {
	importer types.Importer
	// imports maps a package's name to its path, the rules' imports before the module's packages.
	imports map[string]string
	decls   map[string]snippetDecl
	// used holds each name the rules state, and whether a snippet uses it.
	used map[string]bool
}

// snippetDecl is one declaration of the rules, and the names it leaves unresolved.
type snippetDecl struct {
	source string
	needs  []string
}

func newSnippetChecker(m *Module, rules SnippetRules) (*snippetChecker, error) {
	c := &snippetChecker{
		// The struct hides ImportFrom, which would resolve an import from the directory of the document.
		importer: struct{ types.Importer }{importer.ForCompiler(token.NewFileSet(), "source", nil)},
		imports:  make(map[string]string),
		decls:    make(map[string]snippetDecl),
		used:     make(map[string]bool),
	}
	for _, p := range m.Packages {
		if !p.internal() && p.Name != "main" {
			c.imports[p.Name] = p.ImportPath
		}
	}
	for _, p := range rules.Imports {
		c.imports[path.Base(p)] = p
		c.used[path.Base(p)] = false
	}
	const clause = "package p\n"
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", clause+rules.Decls, parser.SkipObjectResolution)
	if err != nil {
		return nil, fmt.Errorf("parsing the declarations: %w", err)
	}
	for _, d := range f.Decls {
		names := declaredNames(d)
		if len(names) != 1 {
			return nil, fmt.Errorf("one declaration declares %q, want one name", names)
		}
		from, to := fset.Position(d.Pos()).Offset-len(clause), fset.Position(d.End()).Offset-len(clause)
		decl := snippetDecl{source: rules.Decls[from:to]}
		alone, err := parser.ParseFile(token.NewFileSet(), "", clause+decl.source, 0)
		if err != nil {
			return nil, fmt.Errorf("parsing the declaration of %s: %w", names[0], err)
		}
		for _, id := range alone.Unresolved {
			decl.needs = append(decl.needs, id.Name)
		}
		c.decls[names[0]] = decl
		c.used[names[0]] = false
	}
	return c, nil
}

// check returns each error the type checker finds in s, at its line of the document. An unused variable is
// none, since a snippet can stop before it uses what it makes.
func (c *snippetChecker) check(s snippet, p parsedSnippet) []string {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", c.source(s, p), parser.SkipObjectResolution)
	if err != nil {
		return []string{fmt.Sprintf("%s:%d: %v", s.file, s.line, err)}
	}
	var problems []string
	conf := types.Config{Importer: c.importer, Error: func(err error) {
		line, msg := s.line, err.Error()
		if e, ok := errors.AsType[types.Error](err); ok {
			msg = e.Msg
			// A fault in the rules' declarations has no file name, since they come before the line directive.
			if at := fset.Position(e.Pos); at.Filename != "" {
				line = at.Line
			}
		}
		if !strings.HasPrefix(msg, "declared and not used") {
			problems = append(problems, fmt.Sprintf("%s:%d: the Go snippet does not compile: %s", s.file, line, msg))
		}
	}}
	_, _ = conf.Check("p", fset, []*ast.File{f}, nil) //nolint:errcheck // conf.Error receives each error
	return problems
}

// source returns the file that holds s, with the imports and declarations that s leaves out.
func (c *snippetChecker) source(s snippet, p parsedSnippet) string {
	if p.before == "" {
		return s.source()
	}
	var imports, decls strings.Builder
	added := make(map[string]bool)
	var add func(name string)
	add = func(name string) {
		if added[name] {
			return
		}
		added[name] = true
		if _, ok := c.used[name]; ok {
			c.used[name] = true
		}
		if d, ok := c.decls[name]; ok {
			decls.WriteString(d.source + "\n")
			for _, n := range d.needs {
				add(n)
			}
		} else if importPath, ok := c.imports[name]; ok {
			fmt.Fprintf(&imports, "import %s %q\n", name, importPath)
		}
	}
	// The parser leaves a name the snippet imports itself unresolved.
	for name := range importsOf(p.file) {
		added[name] = true
	}
	for _, id := range p.file.Unresolved {
		add(id.Name)
	}
	clause, rest, _ := strings.Cut(p.before, "\n")
	return clause + "\n" + imports.String() + decls.String() + rest + s.source() + p.after
}

// unused returns the names the rules state that no checked snippet uses.
func (c *snippetChecker) unused() []string {
	var out []string
	for name, used := range c.used {
		if !used {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}
