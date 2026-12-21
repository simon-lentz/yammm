package doclint

import (
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/internal/gittree"
)

// CodeCitations counts the code names [AssertCitedCodesExist] read, by where they were written.
type CodeCitations struct {
	Comments int
	Markdown int
	Shell    int
}

// CodeRules is what [AssertCitedCodesExist] checks citations against.
type CodeRules struct {
	Codes []string
	// Exclude holds path.Match patterns over slash-separated paths from the root.
	Exclude []string
	// Placeholders holds names that stand for no code by design, such as one an example passes to
	// diagnostic.NewCode.
	Placeholders []string
}

// AssertCitedCodesExist reports every diagnostic code name cited under root that names no code in rules, and
// returns how many it read. The package documentation states what it reads. It also reports an exclusion that
// matches no file the gate reads, and a placeholder that is registered or cited nowhere.
func AssertCitedCodesExist(t TB, root string, rules CodeRules) CodeCitations {
	t.Helper()
	var n CodeCitations
	for _, p := range rules.Exclude {
		if _, err := path.Match(p, ""); err != nil {
			t.Errorf("exclusion %q is not a valid pattern: %v", p, err)
			return n
		}
	}
	files, err := gittree.Files(root)
	if err != nil {
		t.Errorf("listing the paths of %s: %v", root, err)
		return n
	}
	registry := newCodeSet(rules.Codes)
	placeholderNames := sortedUnique(rules.Placeholders)
	placeholders := make(map[string]bool, len(placeholderNames))
	for _, p := range placeholderNames {
		placeholders[p] = false
		if registry.has(p) {
			t.Errorf("placeholder %s is a registered code; cite it as one", p)
		}
	}
	excluded := make(map[string]bool)
	fset := token.NewFileSet()
	for _, rel := range files {
		if slices.Contains(strings.Split(rel, "/"), "testdata") {
			continue
		}
		isGo, isMarkdown, isShell := strings.HasSuffix(rel, ".go"), isMarkdownFile(rel), strings.HasSuffix(rel, ".sh")
		if !isGo && !isMarkdown && !isShell {
			continue
		}
		if matched := matchingPatterns(rules.Exclude, rel); len(matched) > 0 {
			for _, p := range matched {
				excluded[p] = true
			}
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Errorf("reading %s: %v", rel, err)
			continue
		}
		var cites []codeCitation
		switch {
		case isGo:
			cites, err = goCommentCitations(fset, rel, data)
		case isMarkdown:
			cites = citationsIn(string(data), 1)
		default:
			cites = shellCitations(data)
		}
		if err != nil {
			t.Errorf("%v", err)
			continue
		}
		for _, c := range cites {
			switch {
			case isGo:
				n.Comments++
			case isMarkdown:
				n.Markdown++
			default:
				n.Shell++
			}
			_, placeholder := placeholders[c.name]
			if placeholder {
				placeholders[c.name] = true
			}
			if !placeholder && !registry.has(c.name) {
				t.Errorf("%s:%d: cites the diagnostic code %s, which %s", rel, c.line, c.name, registry.miss(c.name))
			}
		}
	}
	for _, p := range sortedUnique(rules.Exclude) {
		if !excluded[p] {
			t.Errorf("exclusion %q matches no tracked Go, Markdown or shell file", p)
		}
	}
	for _, p := range placeholderNames {
		if !placeholders[p] {
			t.Errorf("placeholder %s is cited nowhere", p)
		}
	}
	return n
}

func sortedUnique(names []string) []string {
	return slices.Compact(slices.Sorted(slices.Values(names)))
}

// matchingPatterns returns every pattern that matches, so an exclusion shadowed by another still counts as
// used.
func matchingPatterns(patterns []string, rel string) []string {
	var matched []string
	for _, p := range patterns {
		if ok, err := path.Match(p, rel); err == nil && ok {
			matched = append(matched, p)
		}
	}
	return matched
}

type codeCitation struct {
	name string
	line int
}

// A whole word, so no code name is read out of NODE_PROPERTY_UNIQUENESS.
var wordPattern = regexp.MustCompile(`[A-Za-z0-9_]+`)

// markdownEscapes undoes the escapes inside a name such as E\_DUPLICATE\_PK. No replacement moves a newline.
var markdownEscapes = strings.NewReplacer(`\_`, "_", `\*`, "*")

// citationsIn returns the code names in text, whose first line is line, read without emphasis underscores.
func citationsIn(text string, line int) []codeCitation {
	text = markdownEscapes.Replace(text)
	var out []codeCitation
	for _, loc := range wordPattern.FindAllStringIndex(text, -1) {
		family := loc[1] < len(text) && text[loc[1]] == '*'
		if name, ok := codeName(stripEmphasis(text[loc[0]:loc[1]], family)); ok {
			out = append(out, codeCitation{name: name, line: line + strings.Count(text[:loc[0]], "\n")})
		}
	}
	return out
}

// stripEmphasis removes the underscores that open and close word. A family name keeps its closing ones, which
// are part of it.
func stripEmphasis(word string, family bool) string {
	inner := strings.TrimLeft(word, "_")
	if family {
		return inner
	}
	return strings.TrimRight(inner, "_")
}

// codeName returns the code name word cites: the capitals, digits and underscores before any lowercase
// letter. A word that goes on in lowercase needs two characters after the prefix, since E_Known is a
// capitalized word and not a code.
func codeName(word string) (string, bool) {
	if !strings.HasPrefix(word, "E_") && !strings.HasPrefix(word, "W_") {
		return "", false
	}
	end := 2
	for end < len(word) && isCodeByte(word[end]) {
		end++
	}
	if end == 2 || word[2] < 'A' || word[2] > 'Z' {
		return "", false
	}
	if end == len(word) {
		return word, true
	}
	name := strings.TrimRight(word[:end], "_")
	if len(name) < 4 {
		return "", false
	}
	return name, true
}

func isCodeByte(c byte) bool {
	return 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '_'
}

func goCommentCitations(fset *token.FileSet, rel string, src []byte) ([]codeCitation, error) {
	f, err := parser.ParseFile(fset, rel, src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", rel, err)
	}
	var out []codeCitation
	for _, g := range f.Comments {
		for _, c := range g.List {
			out = append(out, citationsIn(c.Text, fset.Position(c.Pos()).Line)...)
		}
	}
	return out, nil
}

// shellCitations reads each line that opens on "#", a heredoc's included, except a first line's "#!".
func shellCitations(data []byte) []codeCitation {
	var out []codeCitation
	for i, l := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimLeft(l, " \t")
		if !strings.HasPrefix(trimmed, "#") || (i == 0 && strings.HasPrefix(l, "#!")) {
			continue
		}
		out = append(out, citationsIn(trimmed, i+1)...)
	}
	return out
}

func isMarkdownFile(rel string) bool {
	ext := strings.ToLower(path.Ext(rel))
	return ext == ".md" || ext == ".markdown"
}

// codeSet holds whole names, and families, whose names end in an underscore and match by prefix.
type codeSet struct {
	exact  map[string]bool
	sorted []string
}

func newCodeSet(codes []string) codeSet {
	s := codeSet{exact: make(map[string]bool, len(codes)), sorted: slices.Sorted(slices.Values(codes))}
	for _, c := range codes {
		s.exact[c] = true
	}
	return s
}

func (s codeSet) has(name string) bool {
	if !strings.HasSuffix(name, "_") {
		return s.exact[name]
	}
	i, _ := slices.BinarySearch(s.sorted, name)
	return i < len(s.sorted) && strings.HasPrefix(s.sorted[i], name)
}

func (s codeSet) miss(name string) string {
	if strings.HasSuffix(name, "_") {
		return "is the prefix of no registered code"
	}
	return "is not a registered code"
}
