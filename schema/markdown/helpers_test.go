package markdown

import (
	"bytes"
	"errors"
	"fmt"
	"html"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yuin/goldmark/ast"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"

	"github.com/simon-lentz/yammm/internal/anchor"
	"github.com/simon-lentz/yammm/internal/gfm"
	"github.com/simon-lentz/yammm/internal/moduleroot"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

func loadTestdata(t *testing.T, name string) schema.Schema {
	t.Helper()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)
	path, err := filepath.Abs(filepath.Join("testdata", name+".yammm"))
	require.NoError(t, err)
	s, err := schema.Load(t.Context(), path)
	require.NoError(t, err)
	return s
}

func loadSchema(t *testing.T, src string) schema.Schema {
	t.Helper()
	s, err := schema.LoadString(t.Context(), src, "test.yammm")
	require.NoError(t, err)
	return s
}

// loadSources loads a schema of several sources whose entry is entry.yammm.
func loadSources(t *testing.T, sources map[string]string) schema.Schema {
	t.Helper()
	m := make(map[string][]byte, len(sources))
	for name, src := range sources {
		m[name] = []byte(src)
	}
	s, err := schema.LoadSourcesWithEntry(t.Context(), m, "entry.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("."))
	require.NoError(t, err)
	return s
}

// marshal returns the document Marshal writes for s. It fails tb when a second generator writes other bytes,
// or when readBack finds that GitHub reads the document otherwise than the generator wrote it.
func marshal(tb testing.TB, s schema.Schema, opts ...Option) string {
	tb.Helper()
	out, err := Marshal(s, opts...)
	require.NoError(tb, err)
	cfg := config{classDiagram: true, classMembers: true}
	for _, o := range opts {
		o(&cfg)
	}
	g := newGenerator(s, cfg)
	again, err := g.marshal()
	require.NoError(tb, err)
	require.Equal(tb, string(out), string(again))
	readBack(tb, g, out)
	return string(out)
}

// assertLines checks that doc holds each of want as a whole line.
func assertLines(t *testing.T, doc string, want ...string) {
	t.Helper()
	for _, w := range want {
		assert.Contains(t, "\n"+doc, "\n"+w+"\n")
	}
}

// section returns the part of doc from the heading "### name" to the next heading of level 2 or 3.
func section(t *testing.T, doc, name string) string {
	t.Helper()
	_, rest, ok := strings.Cut(doc, "\n### "+name+"\n")
	require.True(t, ok, "the document has no section %q:\n%s", name, doc)
	end := len(rest)
	for _, next := range []string{"\n\n## ", "\n\n### "} {
		if i := strings.Index(rest, next); i >= 0 {
			end = min(end, i+1)
		}
	}
	return "### " + name + "\n" + rest[:end]
}

// docPositions names every place a schema holds a doc comment that Marshal writes.
var docPositions = []string{"schema", "type", "relation", "invariant", "property", "edge", "datatype", "imported"}

// schemaWithDocs returns the sources of a schema that holds docs[position] as the doc comment at each
// position, with a type, a table and a heading after every one of them. Each line of a doc stands under the
// first line's text.
func schemaWithDocs(docs map[string]string) map[string]string {
	d := func(position string) string {
		doc, ok := docs[position]
		if !ok {
			return ""
		}
		return "/* " + underText.Replace(doc) + " */\n"
	}
	entry := d("schema") + "schema \"t\"\n\nimport \"far.yammm\" as far\n\n" +
		d("datatype") + "type Code = String[1, 5]\n\n" +
		d("type") + "type A {\n" +
		d("property") + "\tid String primary\n\tage Integer required\n\tcode Code\n" +
		d("relation") + "\t--> TO (one) B {\n" + d("edge") + "\t\tsince Date\n\t}\n" +
		"\t--> AT (one) far.F\n" +
		d("invariant") + "\t! \"adults only\" age >= 18\n}\n\n" +
		"type B {\n\tid String primary\n}\n"
	far := d("imported") + "schema \"far\"\n\ntype F {\n\tid String primary\n}\n"
	return map[string]string{"entry.yammm": entry, "far.yammm": far}
}

// underText starts each line after a line end at column 3, where the text after "/* " starts.
var underText = strings.NewReplacer("\r\n", "\r\n   ", "\r", "\r   ", "\n", "\n   ")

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
	md := gfm.New()
	root := md.Parser().Parse(text.NewReader(src))
	last, ok := root.LastChild().(*ast.Paragraph)
	assert.True(tb, ok && string(last.Lines().Value(src)) == sentinel, "the document ends inside an open block")
	var alloc anchor.Allocator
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
			got := alloc.Allocate(text)
			if i := len(headings); i < len(g.headings) && g.headings[i].outline >= 0 {
				want := g.outline[g.headings[i].outline]
				assert.True(tb, n.Parent() == root && n.Level == want.level, "heading %q is read at level %d inside %s, want level %d at the top", text, n.Level, n.Parent().Kind(), want.level)
				assert.Equal(tb, want.anchor, got, "the anchor of heading %q", text)
			}
			headings = append(headings, text)
			anchors[got] = true
			return ast.WalkSkipChildren, nil
		case *ast.Link:
			if anchor, ok := strings.CutPrefix(string(n.Destination), "#"); ok {
				links = append(links, anchor)
			}
			assert.False(tb, characterReference.Match(n.Destination), "the link to %q decodes a character reference", n.Destination)
		case *ast.Image:
			tb.Errorf("the document holds an image of %q", n.Destination)
		case *ast.RawHTML:
			tag := string(n.Segments.Value(src))
			assert.Contains(tb, ownHTML, tag, "the document holds raw HTML the generator does not write")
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
		assert.True(tb, anchors[anchor], "the link to #%s names no heading", anchor)
	}
	written := make([]string, len(g.headings))
	for i, h := range g.headings {
		written[i] = h.text
	}
	assert.Equal(tb, written, headings, "the headings the document reads")
	assert.Equal(tb, writtenTableRows(tb, doc), rows, "the rows of each table the document reads")
	if g.cfg.classDiagram {
		assert.Len(tb, diagrams, 1, "the class diagrams the document reads")
	} else {
		assert.Empty(tb, diagrams, "the class diagrams the document reads")
	}
	for _, body := range diagrams {
		assert.NoError(tb, checkDiagram(body))
	}
}

// characterReference is a character reference CommonMark reads, after an even run of backslashes.
var characterReference = regexp.MustCompile(`(^|[^\\])(\\\\)*&(#[0-9]{1,7}|#[xX][0-9a-fA-F]{1,6}|[A-Za-z][A-Za-z0-9]{0,31});`)

// readText reports a character reference outside a <code> element, and a dollar GitHub could read as math: any
// but one alone in a <span> element.
func readText(tb testing.TB, n *ast.Text, src []byte, inCodeTag bool) {
	tb.Helper()
	v := n.Segment.Value(src)
	assert.False(tb, !inCodeTag && characterReference.Match(v), "the text %q holds a character reference", v)
	if !bytes.Contains(v, []byte("$")) {
		return
	}
	prev, isPrev := n.PreviousSibling().(*ast.RawHTML)
	next, isNext := n.NextSibling().(*ast.RawHTML)
	spanned := string(v) == "$" && isPrev && isNext && string(prev.Segments.Value(src)) == "<span>" && string(next.Segments.Value(src)) == "</span>"
	assert.True(tb, spanned, "the text %q holds a dollar GitHub can read as math", v)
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
		} else {
			assert.Equal(tb, cells, n, "the pipes of the table row %q against its header's", line)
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

// jsSpace is the set a JavaScript regular expression's \s matches, which is how Mermaid's lexer reads white
// space.
const jsSpace = "\t\n\v\f\r \u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff"

// The line forms the emitter writes, a subset of Mermaid's class-diagram grammar from 10.1.0 on and stricter
// than it.
var (
	mermaidEntity     = regexp.MustCompile(`#\w+;`)
	mermaidNumeric    = regexp.MustCompile(`^\d+$`)
	diagramClassLine  = regexp.MustCompile(`^    class [A-Za-z0-9_]+(\["[^"]*"\])?( \{)?$`)
	diagramEdgeLine   = regexp.MustCompile(`^    [A-Za-z0-9_]+ (<\|--|-->|\*--) [A-Za-z0-9_]+( : [^:;]+)?$`)
	diagramMemberLine = regexp.MustCompile(`^        [^{}]+$`)
	// Mermaid's direction rule reads white space across line breaks, so the keyword can start a later line.
	directionFrom = regexp.MustCompile(`^[^\n]*direction[` + jsSpace + `]+(TB|BT|RL|LR)`)
)

// encodeEntities replaces each entity code as Mermaid's render does before it parses a diagram. No
// placeholder holds white space or joins letters around it.
func encodeEntities(body string) string {
	return mermaidEntity.ReplaceAllStringFunc(body, func(code string) string {
		inner := code[1 : len(code)-1]
		if mermaidNumeric.MatchString(inner) {
			return "ﬂ°°" + inner + "¶ß"
		}
		return "ﬂ°" + inner + "¶ß"
	})
}

// checkDiagram reports a line of the diagram's body that is no form the emitter writes, or a class body left
// open. It also refuses "%%", which Mermaid's render reads as a directive or a comment, and a direction
// statement outside a class body.
func checkDiagram(body string) error {
	encoded := strings.TrimSuffix(encodeEntities(body), "\n")
	lines := strings.Split(encoded, "\n")
	written := strings.Split(strings.TrimSuffix(body, "\n"), "\n")
	if len(lines) < 2 || lines[0] != "classDiagram" || lines[1] != "    direction TB" {
		return errors.New("the class diagram does not open with its header lines")
	}
	inClass := false
	at := len(lines[0]) + 1 + len(lines[1]) + 1
	for i, line := range lines[2:] {
		ok := false
		switch {
		case strings.Contains(line, "%%"), !inClass && directionFrom.MatchString(encoded[at:]):
		case inClass && line == "    }":
			inClass, ok = false, true
		case inClass:
			ok = diagramMemberLine.MatchString(line)
		case diagramClassLine.MatchString(line):
			inClass, ok = strings.HasSuffix(line, " {"), true
		default:
			ok = diagramEdgeLine.MatchString(line)
		}
		if !ok {
			return fmt.Errorf("class diagram line %q is not a form the emitter writes", written[i+2])
		}
		at += len(line) + 1
	}
	if inClass {
		return errors.New("the class diagram leaves a class body open")
	}
	return nil
}
