package doclint

import (
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

const (
	// depArrow opens the import list of a dependency row, in the one spelling the gate reads.
	depArrow   = "──imports──▶"
	depHeading = "# Dependencies"
)

// AssertDependencyLines reports every dependency row in the module that disagrees with the imports of the
// package its subject names, and each "# Dependencies" heading with no row. It returns how many rows it read,
// and how many package docs carry a heading or a row, so a caller can require that every heading was read.
func AssertDependencyLines(t TB, root string) (checked, headings int) {
	t.Helper()
	m, err := Load(root)
	if err != nil {
		t.Errorf("loading %s: %v", root, err)
		return 0, 0
	}
	for _, p := range m.Packages {
		for _, claim := range p.dependencyClaims() {
			headings++
			checked += m.checkClaim(t, root, p, claim)
		}
	}
	return checked, headings
}

func (m *Module) checkClaim(t TB, root string, p *Package, claim depClaim) (checked int) {
	t.Helper()
	file, rows := claim.file, claim.rows
	if len(rows) == 0 {
		t.Errorf("%s: a # Dependencies heading with no %s row; the gate reads rows, so this claim is unchecked", file, depArrow)
		return 0
	}
	for _, row := range rows {
		checked++
		subject, ok := m.packageForSubject(row.subject, p.Dir)
		if !ok {
			t.Errorf("%s: the dependency row names %q, which is no package in this module", file, row.subject)
			continue
		}
		actual, err := nonStdImports(filepath.Join(root, filepath.FromSlash(subject.Dir)), subject.Dir, m.Path, m.tracked)
		if err != nil {
			t.Errorf("%s: %v", file, err)
			continue
		}
		for _, extra := range notIn(row.paths, actual) {
			t.Errorf("%s: the %s row names %s, which that directory does not import", file, row.subject, extra)
		}
		for _, absent := range notIn(actual, row.paths) {
			t.Errorf("%s: %s imports %s, which its dependency row does not name", file, row.subject, absent)
		}
	}
	return checked
}

// packageForSubject returns the package at the module-relative directory subject spells.
func (m *Module) packageForSubject(subject, own string) (*Package, bool) {
	if subject == own {
		for _, p := range m.Packages {
			if p.Dir == own {
				return p, true
			}
		}
	}
	for _, p := range m.Packages {
		if p.Dir == subject {
			return p, true
		}
	}
	return nil, false
}

// nonStdImports returns the imports outside the standard library of dir's tracked non-test files, whatever
// their build constraints save "ignore". An in-module path is relative to the module.
func nonStdImports(dir, rel, modulePath string, tracked map[string]bool) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("reading imports of %s: %w", dir, err)
	}
	fset := token.NewFileSet()
	var out []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !isSourceFile(name) {
			continue
		}
		if !tracked[path.Join(rel, name)] {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.ImportsOnly|parser.ParseComments)
		if err != nil {
			return nil, fmt.Errorf("reading imports of %s: %w", dir, err)
		}
		if isIgnored(f) {
			continue
		}
		for _, spec := range f.Imports {
			ip, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return nil, fmt.Errorf("reading imports of %s: %s: %w", dir, name, err)
			}
			// A module path with no dot in it would read as standard library below.
			rel, inModule := strings.CutPrefix(ip, modulePath+"/")
			if !inModule {
				// A standard-library path has no dot in its first element.
				if first, _, _ := strings.Cut(ip, "/"); !strings.Contains(first, ".") {
					continue
				}
				rel = ip
			}
			out = append(out, rel)
		}
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

func isSourceFile(name string) bool {
	return strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") && !hiddenByPrefix(name)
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

type depRow struct {
	subject string
	paths   []string
}

type depClaim struct {
	file string
	rows []depRow
}

// dependencyClaims returns the rows of each non-test package doc that carries a row or a # Dependencies
// heading.
func (p *Package) dependencyClaims() []depClaim {
	var claims []depClaim
	for _, d := range p.docs {
		rows := dependencyRowsIn(d.text)
		if len(rows) == 0 && !strings.Contains(d.text, depHeading) {
			continue
		}
		claims = append(claims, depClaim{file: d.file, rows: rows})
	}
	return claims
}

// dependencyRowsIn returns the rows of a doc in the order written, merging two rows of one subject.
func dependencyRowsIn(doc string) []depRow {
	var rows []depRow
	index := make(map[string]int)
	for _, line := range depLogicalLines(doc) {
		before, after, found := strings.Cut(line, depArrow)
		if !found {
			continue
		}
		subject := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(before), "//"))
		i, seen := index[subject]
		if !seen {
			index[subject] = len(rows)
			rows = append(rows, depRow{subject: subject})
			i = len(rows) - 1
		}
		rows[i].paths = append(rows[i].paths, depFields(after)...)
	}
	for i := range rows {
		slices.Sort(rows[i].paths)
		rows[i].paths = slices.Compact(rows[i].paths)
	}
	return rows
}

// depLogicalLines joins a wrapped dependency list into one line. A wrapped line ends with a comma, and its
// continuation is indented.
func depLogicalLines(doc string) []string {
	var out []string
	for line := range strings.SplitSeq(doc, "\n") {
		if n := len(out); n > 0 && isIndented(line) &&
			strings.Contains(out[n-1], depArrow) &&
			strings.HasSuffix(strings.TrimSpace(out[n-1]), ",") {
			out[n-1] += " " + line
			continue
		}
		out = append(out, line)
	}
	return out
}

func isIndented(line string) bool {
	return line != "" && (line[0] == '\t' || line[0] == ' ')
}

// depFields splits a dependency list into import paths. In the form "(stdlib + x)", "stdlib" and "only" name
// no path.
func depFields(list string) []string {
	list = strings.NewReplacer("(", " ", ")", " ").Replace(list)
	fields := strings.FieldsFunc(list, func(r rune) bool {
		return r == ',' || r == '+' || unicode.IsSpace(r)
	})
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if f == "stdlib" || f == "only" {
			continue
		}
		out = append(out, f)
	}
	return out
}

func notIn(from, in []string) []string {
	var out []string
	for _, v := range from {
		if !slices.Contains(in, v) {
			out = append(out, v)
		}
	}
	return out
}
