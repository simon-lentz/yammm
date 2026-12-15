package markdown

import (
	"bytes"
	"context"
	"fmt"
	"html"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/moduleroot"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/stretchr/testify/require"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
)

func loadTestdata(t *testing.T, name string) schema.Schema {
	t.Helper()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)
	path, err := filepath.Abs(filepath.Join("testdata", name+".yammm"))
	if err != nil {
		t.Fatalf("abs path: %v", err)
	}
	s, loadErr := schema.Load(context.Background(), path)
	if loadErr != nil {
		t.Fatalf("load %s: %v", name, loadErr)
	}
	return s
}

func TestMarshal_Golden(t *testing.T) {
	cases := []struct {
		name string
		opts []Option
	}{
		{name: "scalars"},
		{name: "named"},
		{name: "relations"},
		{name: "edge_props"},
		{name: "inheritance"},
		{name: "abstract"},
		{name: "imports/main"},
		{name: "invariants"},
		{name: "docs"},
		{name: "escaping"},
		{name: "no_diagram", opts: []Option{WithClassDiagram(false)}},
		{name: "no_members", opts: []Option{WithClassMembers(false)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := marshalRead(t, loadTestdata(t, tc.name), tc.opts...)
			yammmtest.Golden(t, tc.name+".md", got)
		})
	}
}

func TestMarshal_Deterministic(t *testing.T) {
	t.Parallel()

	s := loadTestdata(t, "imports/main")
	first, err := Marshal(s)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	for range 3 {
		next, err := Marshal(s)
		if err != nil {
			t.Fatalf("Marshal: %v", err)
		}
		if !bytes.Equal(first, next) {
			t.Fatal("repeated Marshal produced different bytes")
		}
	}
}

func TestMarshal_ClassDiagramOption(t *testing.T) {
	t.Parallel()

	s := loadTestdata(t, "relations")
	withDiagram, err := Marshal(s)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if !strings.Contains(string(withDiagram), "## Class Diagram") ||
		!strings.Contains(string(withDiagram), "```mermaid") {
		t.Errorf("default output lacks the class-diagram section:\n%s", withDiagram)
	}

	without, err := Marshal(s, WithClassDiagram(false))
	if err != nil {
		t.Fatalf("Marshal(WithClassDiagram(false)): %v", err)
	}
	if strings.Contains(string(without), "## Class Diagram") ||
		strings.Contains(string(without), "```mermaid") {
		t.Errorf("WithClassDiagram(false) output still contains the diagram section:\n%s", without)
	}
}

func TestMarshal_ClassMembersOption(t *testing.T) {
	t.Parallel()

	s := loadTestdata(t, "no_members")
	withMembers, err := Marshal(s)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if !strings.Contains(string(withMembers), "        code String\n") {
		t.Errorf("default output lacks the member line:\n%s", withMembers)
	}

	without, err := Marshal(s, WithClassMembers(false))
	if err != nil {
		t.Fatalf("Marshal(WithClassMembers(false)): %v", err)
	}
	got := string(without)
	for _, want := range []string{
		"## Class Diagram", "```mermaid",
		"    class Entity {\n        <<Abstract>>\n    }\n",
		"    class Part {\n        <<Part>>\n    }\n",
		"    class Landmark\n",
		"    Entity <|-- Landmark\n",
		"    Landmark --> Landmark : NEAR (many)\n",
		"    Landmark *-- Part : PARTS (many)\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("WithClassMembers(false) output lacks %q:\n%s", want, got)
		}
	}
	for _, absent := range []string{"        code String\n", "        id UUID\n", "        label String\n"} {
		if strings.Contains(got, absent) {
			t.Errorf("WithClassMembers(false) output still carries the member line %q:\n%s", absent, got)
		}
	}
}

// Entry "County" and imported "co.Unty" both slug to "county".
func TestMarshal_SlugCollisionTakesGitHubSuffix(t *testing.T) {
	t.Parallel()

	s := loadSources(t, map[string][]byte{
		"entry.yammm": []byte(`schema "geo"

import "co.yammm" as co

type County {
	id String primary
	--> PAIRED (one) co.Unty
}
`),
		"co.yammm": []byte(`schema "co"

type Unty {
	id String primary
}
`),
	})

	out, err := Marshal(s)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	doc := string(out)
	if !strings.Contains(doc, "[co.Unty](#county-1)") {
		t.Errorf("link to co.Unty does not target #county-1:\n%s", doc)
	}
}

func marshalString(t *testing.T, src string) string {
	t.Helper()
	return string(marshalRead(t, loadSchema(t, src)))
}

// marshalRead runs the generator Marshal runs, and fails t where readBack finds the document is not read as the
// generator wrote it.
func marshalRead(tb testing.TB, s schema.Schema, opts ...Option) []byte {
	tb.Helper()
	cfg := config{classDiagram: true, classMembers: true}
	for _, o := range opts {
		o(&cfg)
	}
	g := newGenerator(s, cfg)
	out, err := g.marshal()
	require.NoError(tb, err)
	readBack(tb, g, out)
	return out
}

// newParser returns a reader of CommonMark with GitHub's extensions, which is how GitHub reads a committed
// document's blocks.
func newParser() goldmark.Markdown {
	return goldmark.New(goldmark.WithExtensions(extension.GFM))
}

// sentinel is a paragraph appended after a blank line. A block still open at the end of the text takes it as
// content.
const sentinel = "yammm-end-of-text"

// ownHTML are the tags the generator writes.
var ownHTML = []string{"<code>", "</code>", "<br>", "<span>", "</span>"}

// tag is an HTML tag the renderer writes. It writes a literal "<" as "&lt;".
var tag = regexp.MustCompile(`<[^>]*>`)

// tableRow is a line the generator writes as a table row, at the margin or under a bullet.
var tableRow = regexp.MustCompile(`^(    )?\|.*\|$`)

// readBack reads doc as GitHub does and reports each way it differs from what g wrote. It checks open blocks,
// headings and their levels, anchor links, raw HTML, table rows and the class diagram.
func readBack(tb testing.TB, g *generator, doc []byte) {
	tb.Helper()
	src := append(slices.Clip(doc), "\n\n"+sentinel...)
	md := newParser()
	root := md.Parser().Parse(text.NewReader(src))
	if last, ok := root.LastChild().(*ast.Paragraph); !ok || string(last.Lines().Value(src)) != sentinel {
		tb.Errorf("the document ends inside an open block")
	}
	var alloc anchorAllocator
	anchors := map[string]bool{}
	var headings []string
	var rows []int
	var diagrams, links []string
	inCodeTag := false
	err := ast.Walk(root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := n.(type) {
		case *ast.Heading:
			var b bytes.Buffer
			for c := n.FirstChild(); c != nil; c = c.NextSibling() {
				if err := md.Renderer().Render(&b, src, c); err != nil {
					return ast.WalkStop, err
				}
			}
			text := html.UnescapeString(tag.ReplaceAllString(b.String(), ""))
			anchor := alloc.allocate(text)
			if i := len(headings); i < len(g.headings) && g.headings[i].outline >= 0 {
				want := g.outline[g.headings[i].outline]
				if n.Parent() != root || n.Level != want.level {
					tb.Errorf("heading %q is read at level %d inside %s, want level %d at the top", text, n.Level, n.Parent().Kind(), want.level)
				}
				if anchor != want.anchor {
					tb.Errorf("heading %q takes #%s, want #%s", text, anchor, want.anchor)
				}
			}
			headings = append(headings, text)
			anchors[anchor] = true
			return ast.WalkSkipChildren, nil
		case *ast.Link:
			if anchor, ok := strings.CutPrefix(string(n.Destination), "#"); ok {
				links = append(links, anchor)
			}
			if characterReference.Match(n.Destination) {
				tb.Errorf("the link to %q decodes a character reference", n.Destination)
			}
		case *ast.Image:
			tb.Errorf("the document holds an image of %q", n.Destination)
		case *ast.RawHTML:
			tag := string(n.Segments.Value(src))
			if !slices.Contains(ownHTML, tag) {
				tb.Errorf("the document holds the raw HTML %q", tag)
			}
			inCodeTag = tag == "<code>" || inCodeTag && tag != "</code>"
		case *ast.CodeSpan:
			return ast.WalkSkipChildren, nil
		case *ast.Text:
			readText(tb, n, src, inCodeTag)
		case *extast.Strikethrough:
			tb.Errorf("the document holds a strikethrough")
		case *ast.AutoLink:
			tb.Errorf("the document holds an autolink of %q", n.URL(src))
		case *ast.Blockquote:
			tb.Errorf("the document holds a block quote")
		case *ast.HTMLBlock:
			tb.Errorf("the document holds an HTML block: %q", n.Lines().Value(src))
		case *extast.Table:
			rows = append(rows, n.ChildCount())
		case *ast.FencedCodeBlock:
			if string(n.Language(src)) == "mermaid" {
				diagrams = append(diagrams, string(n.Lines().Value(src)))
			}
		}
		return ast.WalkContinue, nil
	})
	require.NoError(tb, err)
	for _, anchor := range links {
		if !anchors[anchor] {
			tb.Errorf("the link to #%s names no heading", anchor)
		}
	}
	written := make([]string, len(g.headings))
	for i, h := range g.headings {
		written[i] = h.text
	}
	if !slices.Equal(headings, written) {
		tb.Errorf("the document reads the headings %q, want %q", headings, written)
	}
	if want := writtenTableRows(tb, doc); !slices.Equal(rows, want) {
		tb.Errorf("the document reads tables of %v rows, want %v", rows, want)
	}
	if g.cfg.classDiagram != (len(diagrams) == 1) {
		tb.Errorf("the document reads %d class diagrams", len(diagrams))
	}
	for _, body := range diagrams {
		if err := checkDiagram(body); err != nil {
			tb.Error(err)
		}
	}
}

// characterReference is a character reference CommonMark reads, after an even run of backslashes.
var characterReference = regexp.MustCompile(`(^|[^\\])(\\\\)*&(#[0-9]{1,7}|#[xX][0-9a-fA-F]{1,6}|[A-Za-z][A-Za-z0-9]{0,31});`)

// readText reports a character reference outside a <code> element, and a dollar GitHub could read as math: any
// but one alone in a <span> element.
func readText(tb testing.TB, n *ast.Text, src []byte, inCodeTag bool) {
	tb.Helper()
	v := n.Segment.Value(src)
	if !inCodeTag && characterReference.Match(v) {
		tb.Errorf("the text %q holds a character reference", v)
	}
	if !bytes.Contains(v, []byte("$")) {
		return
	}
	prev, isPrev := n.PreviousSibling().(*ast.RawHTML)
	next, isNext := n.NextSibling().(*ast.RawHTML)
	if string(v) != "$" || !isPrev || !isNext || string(prev.Segments.Value(src)) != "<span>" || string(next.Segments.Value(src)) != "</span>" {
		tb.Errorf("the text %q holds a dollar GitHub can read as math", v)
	}
}

// writtenTableRows returns the rows of each table doc holds, the delimiter row not counted, and reports a row
// whose unescaped pipes are not its header's. A lone pipe-bound line is a paragraph, since a table holds two.
func writtenTableRows(tb testing.TB, doc []byte) []int {
	tb.Helper()
	var counts []int
	run, cells := 0, 0
	for line := range strings.Lines(string(doc) + "\n") {
		line = strings.TrimSuffix(line, "\n")
		if !tableRow.MatchString(line) {
			if run > 1 {
				counts = append(counts, run-1)
			}
			run = 0
			continue
		}
		n := unescapedPipes(line)
		if run == 0 {
			cells = n
		} else if n != cells {
			tb.Errorf("the table row %q has %d pipes, its header %d", line, n, cells)
		}
		run++
	}
	return counts
}

func unescapedPipes(line string) int {
	n, backslashes := 0, 0
	for i := range len(line) {
		switch line[i] {
		case '\\':
			backslashes++
			continue
		case '|':
			if backslashes%2 == 0 {
				n++
			}
		}
		backslashes = 0
	}
	return n
}

// recorder is a testing.TB that records what readBack reports.
type recorder struct {
	testing.TB
	errors []string
}

func (r *recorder) Helper() {}

func (r *recorder) Errorf(format string, args ...any) {
	r.errors = append(r.errors, fmt.Sprintf(format, args...))
}

func (r *recorder) Error(args ...any) {
	r.errors = append(r.errors, fmt.Sprint(args...))
}

// Each control breaks one rule of a document that reads back clean, so readBack is shown to see the rule.
func TestReadBack_ReportsADocumentGitHubReadsOtherwise(t *testing.T) {
	t.Parallel()

	s := loadSchema(t, "schema \"s\"\ntype A {\n  id String primary\n  --> TO (one) B\n}\ntype B {\n  id String primary\n}\n")
	for _, tt := range []struct {
		name, from, to, want string
	}{
		{"clean", "", "", ""},
		{"an open fence", "### B\n", "### B\n\n```\n", "ends inside an open block"},
		{"a heading the generator did not write", "### B\n", "### B\n\n## Extra\n", "reads the headings"},
		{"an outline heading in a quote", "### B\n", "> ### B\n", "at the top"},
		{"a link to no heading", "(#b)", "(#ghost)", "#ghost names no heading"},
		{"raw HTML", "### B\n", "### B\n\nx <b>y</b>\n", "raw HTML"},
		{"a cell holding a pipe", "| `id` |", "| `i|d` |", "pipes"},
		{"a cell holding a line break", "| primary |", "| prim\nary |", "rows"},
		{"a diagram line", "        id String\n", "        id{String\n", "not a form the emitter writes"},
		{"a heading that takes another's anchor", "### A\n", "### B\n\n### A\n", "takes #b, want #a"},
		{"strikethrough", "| primary |  |", "| primary | ~~x~~ |", "strikethrough"},
		{"a www autolink", "| primary |  |", "| primary | www.x.com |", "autolink"},
		{"an email autolink", "| primary |  |", "| primary | a@x.com |", "autolink"},
		{"math", "| primary |  |", "| primary | $x$ |", "math"},
		{"an escaped dollar", "| primary |  |", "| primary | \\$x\\$ |", "math"},
		{"a character reference", "| primary |  |", "| primary | &amp; |", "character reference"},
		{"a block quote", "### B\n", "> q\n\n### B\n", "block quote"},
		{"a dollar in a span", "| primary |  |", "| primary | <span>$</span>5 |", ""},
		{"a reference in a code tag", "| primary |  |", "| primary | <code>&#36;</code> \\&amp; |", ""},
		{"math in a code tag", "| primary |  |", "| primary | <code>$x$</code> |", "math"},
		{"a reference in a link destination", "(#b)", "(#b&amp;)", "decodes a character reference"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := newTestGenerator(t, s)
			out, err := g.marshal()
			require.NoError(t, err)
			doc := strings.Replace(string(out), tt.from, tt.to, 1)
			r := &recorder{TB: t}
			readBack(r, g, []byte(doc))
			if tt.want == "" {
				require.Empty(t, r.errors)
				return
			}
			require.True(t, slices.ContainsFunc(r.errors, func(e string) bool { return strings.Contains(e, tt.want) }), "readBack reports %q, want an error naming %q", r.errors, tt.want)
		})
	}
}
