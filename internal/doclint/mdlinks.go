package doclint

import (
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/yuin/goldmark/ast"

	"github.com/simon-lentz/yammm/internal/anchor"
	"github.com/simon-lentz/yammm/internal/gfm"
	"github.com/simon-lentz/yammm/internal/gittree"
)

// AssertMarkdownLinksResolve reports each link and image of the module's Markdown that names no tracked file
// or directory, or no heading of a Markdown file, and returns how many it resolved. It does not read a link
// with a scheme or a host.
func AssertMarkdownLinksResolve(t TB, root string) (checked int) {
	t.Helper()
	files, err := gittree.Files(root)
	if err != nil {
		t.Errorf("listing the paths of %s: %v", root, err)
		return 0
	}
	docs := make(map[string]markdownDoc)
	paths := map[string]bool{".": true}
	for _, rel := range files {
		for p := rel; p != "."; p = path.Dir(p) {
			paths[p] = true
		}
		if !isMarkdownFile(rel) || slices.Contains(strings.Split(rel, "/"), "testdata") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Errorf("reading %s: %v", rel, err)
			continue
		}
		if docs[rel], err = readMarkdownDoc(data); err != nil {
			t.Errorf("reading %s: %v", rel, err)
		}
	}
	for _, rel := range files {
		for _, l := range docs[rel].links {
			u, err := url.Parse(l.dest)
			if err != nil {
				t.Errorf("%s:%d: link %q: %v", rel, l.line, l.dest, err)
				continue
			}
			if u.Scheme != "" || u.Host != "" {
				continue
			}
			checked++
			target := rel
			if strings.HasPrefix(u.Path, "/") {
				target = path.Clean("." + u.Path)
			} else if u.Path != "" {
				target = path.Join(path.Dir(rel), u.Path)
			}
			if !paths[target] {
				t.Errorf("%s:%d: link %q names %s, which the tree does not hold", rel, l.line, l.dest, target)
				continue
			}
			if doc, ok := docs[target]; ok && u.Fragment != "" && !doc.anchors[u.Fragment] {
				t.Errorf("%s:%d: link %q names no heading of %s", rel, l.line, l.dest, target)
			}
		}
	}
	return checked
}

type markdownDoc struct {
	links   []markdownLink
	anchors map[string]bool
}

// markdownLink is a link's destination, at the 1-based line where the link's text starts.
type markdownLink struct {
	line int
	dest string
}

func readMarkdownDoc(data []byte) (markdownDoc, error) {
	d := gfm.Parse(data)
	doc := markdownDoc{anchors: make(map[string]bool)}
	var anchors anchor.Allocator
	err := ast.Walk(d.Root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := n.(type) {
		case *ast.Heading:
			doc.anchors[anchors.Allocate(d.Text(n))] = true
		case *ast.Link:
			doc.links = append(doc.links, markdownLink{line: lineOf(d, n), dest: string(n.Destination)})
		case *ast.Image:
			doc.links = append(doc.links, markdownLink{line: lineOf(d, n), dest: string(n.Destination)})
		}
		return ast.WalkContinue, nil
	})
	if err != nil {
		return markdownDoc{}, fmt.Errorf("walking its Markdown: %w", err)
	}
	return doc, nil
}

// lineOf returns the 1-based line of the first text in n, or of the block that holds n.
func lineOf(d *gfm.Document, n ast.Node) int {
	for c := n; c != nil; c = c.FirstChild() {
		if t, ok := c.(*ast.Text); ok {
			return d.Line(t.Segment.Start) + 1
		}
	}
	for p := n.Parent(); p != nil; p = p.Parent() {
		if p.Type() == ast.TypeBlock && p.Lines().Len() > 0 {
			return d.Line(p.Lines().At(0).Start) + 1
		}
	}
	return 1
}
