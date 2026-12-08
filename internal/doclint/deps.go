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
	// depArrow introduces the import list in a package doc's Dependencies
	// block. It is the ONE spelling the gate reads; an ASCII variant is a row
	// the gate does not see, under a heading that says it does.
	depArrow = "──imports──▶"
	// depHeading is the section a dependency claim lives under. A file carrying
	// it owes at least one depArrow row.
	depHeading = "# Dependencies"
)

// AssertDependencyLines reports every dependency ROW in the module that
// disagrees with the imports of the package its subject names, and returns how
// many rows it read and how many package docs carry a "# Dependencies" heading
// or a row. It reads the package doc of every non-test file the go command
// reads under some build: whatever its build constraints save "ignore", and
// never one whose name starts with "_" or ".".
//
// A row's subject names a package, which need not be the one whose doc
// carries it: a doc.go can tabulate a whole family, one row per sibling, and
// each row is read against that sibling's own imports. A directory whose
// only Go file is doc.go imports nothing itself, which says nothing about the
// rows it publishes, so there is no doc-only skip.
//
// A heading with no row this gate can read is an ERROR: it is prose where the
// module states a machine-checked claim everywhere else, and the gate that
// cannot read it reports nothing about it. The one spelling is [depArrow].
//
// Both counts are returned rather than asserted internally so the caller keeps
// its own floor visible, and so it can require that every heading was read.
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

// checkClaim reports each row of claim that disagrees with its subject's
// imports and returns how many rows it read.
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

// packageForSubject resolves a row's subject to a package: the module-relative
// directory it spells, or the doc's own directory for a row that names it.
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

// nonStdImports returns the non-test imports outside the standard library of
// the Go files in dir, whatever their build constraints save the bare
// "ignore", since a row states what a directory imports on every host. It
// reads only the files tracked holds, keyed by rel, dir's path from the root,
// as [Load] does. An in-module path is spelled relative to the module, any
// other in full.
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
			// The module prefix is tested before the dot rule, so a module path
			// with no dot is not classified as standard library.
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

// isSourceFile reports whether name is a Go file go/build would read for a
// package's imports: not a test, and not a name it hides by its prefix.
func isSourceFile(name string) bool {
	return strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") && !hiddenByPrefix(name)
}

// hiddenByPrefix reports whether the go command ignores a file named name
// under every build: one that starts with "_" or ".".
func hiddenByPrefix(name string) bool {
	return strings.HasPrefix(name, "_") || strings.HasPrefix(name, ".")
}

// isIgnored reports whether f carries the bare build constraint "ignore", the
// convention for a generator no host builds into its package.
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

// depRow is one arrow line: the package its subject names, and the import paths
// the line claims for it.
type depRow struct {
	subject string
	paths   []string
}

// depClaim is the rows one file's package doc publishes.
type depClaim struct {
	file string
	rows []depRow
}

// dependencyClaims returns the rows of each package doc in the directory that
// carries a row or a # Dependencies heading. A test file's doc is not read: a
// row describes a directory's non-test imports.
func (p *Package) dependencyClaims() []depClaim {
	var claims []depClaim
	for _, d := range p.docs {
		rows := dependencyRowsIn(d.text)
		// Rows are the claim, and a heading is how a file announces it carries
		// them. Either alone is enough to read the file: a family table under
		// another heading owes its rows just the same, and a heading with no
		// row is an error of its own.
		if len(rows) == 0 && !strings.Contains(d.text, depHeading) {
			continue
		}
		claims = append(claims, depClaim{file: d.file, rows: rows})
	}
	return claims
}

// dependencyRowsIn returns one row per arrow line in a doc comment, in the
// order written, merging the paths of two rows naming one subject.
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

// depLogicalLines joins a dependency list wrapped across several comment lines
// into one line, so each arrow is read with its whole list. A wrapped line ends
// with a comma and its continuation is indented.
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

// depFields splits a dependency list into import paths. The separators are the
// comma of a plain list and the plus of the parenthesised "stdlib + x" form;
// "stdlib" and "only" are how those forms say "and the standard library", which
// names no import path.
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

// notIn returns the elements of from that in does not hold.
func notIn(from, in []string) []string {
	var out []string
	for _, v := range from {
		if !slices.Contains(in, v) {
			out = append(out, v)
		}
	}
	return out
}
