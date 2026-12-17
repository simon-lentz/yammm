package doclint

import (
	"go/ast"
	"go/doc/comment"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/internal/gittree"
)

const (
	exportedSentences   = 4
	unexportedSentences = 2
	inlineLines         = 2
	// wordsPerUnit caps the words of each sentence or line a comment may have,
	// so a run-on sentence does not pass for a short comment.
	wordsPerUnit = 25
)

// AssertCommentLengths reports every comment under root that is longer than
// its limit, and returns how many it read. The package documentation states
// the limits and what is not read.
func AssertCommentLengths(t TB, root string) (checked int) {
	t.Helper()
	files, err := gittree.Files(root)
	if err != nil {
		t.Errorf("listing the Go files of %s: %v", root, err)
		return 0
	}
	for _, rel := range files {
		if !strings.HasSuffix(rel, ".go") || slices.ContainsFunc(strings.Split(rel, "/"), skipDir) {
			continue
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, filepath.Join(root, filepath.FromSlash(rel)), nil, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			t.Errorf("parsing %s: %v", rel, err)
			continue
		}
		if ast.IsGenerated(f) {
			continue
		}
		docs := declarationDocs(f, isTestFile(rel))
		for _, g := range f.Comments {
			text := strings.TrimSpace(g.Text())
			if g == f.Doc || text == "" || isExampleOutput(text) {
				continue
			}
			checked++
			doc, isDoc := docs[g]
			count, limit, unit, subject := lineCount(text), inlineLines, "lines", "a comment"
			words := len(strings.Fields(text))
			if isDoc {
				count, words = proseCount(text)
				limit, unit, subject = doc.sentences, "sentences", "the doc comment of "+doc.name
			}
			if count > limit || words > limit*wordsPerUnit {
				t.Errorf("%s: %s is %d %s and %d words; the limit is %d %s and %d words",
					fset.Position(g.Pos()), subject, count, unit, words, limit, unit, limit*wordsPerUnit)
			}
		}
	}
	return checked
}

// isExampleOutput reports whether text is the output an Example function
// states, which the go command compares and no one can shorten.
func isExampleOutput(text string) bool {
	lower := strings.ToLower(text)
	return strings.HasPrefix(lower, "output:") || strings.HasPrefix(lower, "unordered output:")
}

// declarationDoc is the declaration a doc comment documents and the sentences
// it may have.
type declarationDoc struct {
	name      string
	sentences int
}

// declarationDocs returns the doc comment of each declaration, field and
// interface method of f outside a function body.
func declarationDocs(f *ast.File, test bool) map[*ast.CommentGroup]declarationDoc {
	docs := make(map[*ast.CommentGroup]declarationDoc)
	add := func(g *ast.CommentGroup, names []string) {
		if g == nil || len(names) == 0 {
			return
		}
		doc := declarationDoc{name: names[0], sentences: unexportedSentences}
		if !test && slices.ContainsFunc(names, ast.IsExported) {
			doc.sentences = exportedSentences
		}
		docs[g] = doc
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.BlockStmt:
			return false
		case *ast.FuncDecl:
			add(n.Doc, declaredNames(n))
		case *ast.GenDecl:
			add(n.Doc, declaredNames(n))
		case *ast.TypeSpec:
			add(n.Doc, []string{n.Name.Name})
		case *ast.ValueSpec:
			add(n.Doc, identNames(n.Names))
		case *ast.Field:
			names := identNames(n.Names)
			if len(names) == 0 {
				names = []string{recvTypeName(n.Type)}
			}
			add(n.Doc, names)
		}
		return true
	})
	return docs
}

func identNames(ids []*ast.Ident) []string {
	names := make([]string, len(ids))
	for i, id := range ids {
		names[i] = id.Name
	}
	return names
}

// lineCount returns how many lines of text hold any.
func lineCount(text string) int {
	n := 0
	for line := range strings.Lines(text) {
		if strings.TrimSpace(line) != "" {
			n++
		}
	}
	return n
}

// sentenceEnd matches a full stop, question mark or exclamation mark that ends
// a word, and the quotes and brackets that close after it.
var sentenceEnd = regexp.MustCompile(`[.!?]["')\]]*(\s+|$)`)

// proseCount returns the sentences and the words of a doc comment. A
// paragraph, a heading and a list item each end a sentence, and a code block
// holds none.
func proseCount(doc string) (sentences, words int) {
	for _, p := range proseBlocks((&comment.Parser{}).Parse(doc).Content) {
		for _, s := range sentenceEnd.Split(p, -1) {
			if n := len(strings.Fields(s)); n > 0 {
				sentences++
				words += n
			}
		}
	}
	return sentences, words
}

func proseBlocks(blocks []comment.Block) []string {
	var out []string
	for _, b := range blocks {
		switch b := b.(type) {
		case *comment.Paragraph:
			out = append(out, proseText(b.Text))
		case *comment.Heading:
			out = append(out, proseText(b.Text))
		case *comment.List:
			for _, item := range b.Items {
				out = append(out, proseBlocks(item.Content)...)
			}
		}
	}
	return out
}

func proseText(texts []comment.Text) string {
	var sb strings.Builder
	for _, t := range texts {
		switch t := t.(type) {
		case comment.Plain:
			sb.WriteString(string(t))
		case *comment.Link:
			sb.WriteString(proseText(t.Text))
		case *comment.DocLink:
			sb.WriteString(proseText(t.Text))
		}
	}
	return sb.String()
}
