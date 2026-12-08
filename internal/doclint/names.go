package doclint

import (
	"go/ast"
	"regexp"
	"strings"
	"unicode"

	"github.com/simon-lentz/yammm/internal/gittree"
)

// AssertProcessFreeNames reports every path under root, and every Test, Fuzz,
// Benchmark and Example function in the module, whose name carries a process
// reference. It returns how many paths and test functions it read, so the
// caller can hold a floor. The package documentation states the vocabulary.
func AssertProcessFreeNames(t TB, root string) (paths, tests int) {
	t.Helper()
	files, err := gittree.Files(root)
	if err != nil {
		t.Errorf("listing the paths of %s: %v", root, err)
		return 0, 0
	}
	for _, rel := range files {
		paths++
		for seg := range strings.SplitSeq(rel, "/") {
			if tok := processToken(seg); tok != "" {
				t.Errorf("%s: the name %q carries the process reference %q; name it for what it holds", rel, seg, tok)
				break
			}
		}
	}

	m, err := Load(root)
	if err != nil {
		t.Errorf("loading %s: %v", root, err)
		return paths, 0
	}
	for _, pkg := range m.Packages {
		for _, f := range pkg.files {
			if !isTestFile(pkg.fset.Position(f.Package).Filename) {
				continue
			}
			for _, decl := range f.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Recv != nil || !isTestFunc(fn.Name.Name) {
					continue
				}
				tests++
				if tok := processToken(fn.Name.Name); tok != "" {
					t.Errorf("%s: %s carries the process reference %q; name it for what it pins", pkg.fset.Position(fn.Pos()), fn.Name.Name, tok)
				}
			}
		}
	}
	return paths, tests
}

// isTestFunc reports whether name is a function the go test runner calls.
func isTestFunc(name string) bool {
	for _, prefix := range []string{"Test", "Fuzz", "Benchmark", "Example"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

var (
	// processWords match with an optional plural "s" or "es".
	processWords = map[string]bool{
		"residue": true, "slate": true, "tranche": true,
		"fixpass": true, "fixdiff": true, "gatefix": true,
	}
	stageWords = map[string]bool{
		"tier": true, "group": true, "round": true, "unit": true, "step": true, "phase": true,
		"wave": true, "pass": true, "batch": true, "stage": true, "sweep": true, "clause": true,
		"contract": true,
	}
	numberedStage = regexp.MustCompile(`^(tier|group|round|unit|step|phase|wave|pass|batch|stage|sweep|clause|contract)[0-9]+[a-z]?$`)
	rowID         = regexp.MustCompile(`^[a-z][0-9]+[a-z]?$`)
	// A version (v2), constant time (o1) and the standard terms the package
	// doc lists share the row-identifier shape.
	legitimateRowShape = regexp.MustCompile(`^(v[0-9]+|o1|k8s|i18n|l10n|a11y|e2e|x509|p256|p384|p521|s3|h2|h3)$`)
	number             = regexp.MustCompile(`^[0-9]+[a-z]?$`)
	letter             = regexp.MustCompile(`^[a-z]$`)
)

// processToken returns the first word of name that is a process reference, or
// "" when there is none.
func processToken(name string) string {
	ws := words(name)
	for i, w := range ws {
		next := ""
		if i+1 < len(ws) {
			next = ws[i+1]
		}
		switch {
		case isProcessWord(w), numberedStage.MatchString(w):
			return w
		case rowID.MatchString(w) && !legitimateRowShape.MatchString(w):
			return w
		case letter.MatchString(w) && number.MatchString(next) && !legitimateRowShape.MatchString(w+next):
			return w + "_" + next
		case w == "gate" && (next == "fix" || next == "fixes"),
			w == "fix" && (next == "pass" || next == "passes" || next == "diff" || next == "diffs"),
			stageWords[w] && number.MatchString(next):
			return w + "_" + next
		}
	}
	return ""
}

// isProcessWord reports whether w is one of processWords, or one with a
// plural ending.
func isProcessWord(w string) bool {
	if processWords[w] {
		return true
	}
	for _, suffix := range []string{"es", "s"} {
		if stem, ok := strings.CutSuffix(w, suffix); ok && processWords[stem] {
			return true
		}
	}
	return false
}

// words splits name into lowercase words at every non-alphanumeric rune and at
// camel-case boundaries. A digit run stays on the word before it, and an
// all-lowercase run such as a hexadecimal hash is one word. A capital after a
// digit ends the word when the two make a listed term (E2E, K8SClient) and
// stays on it when it ends the part (H2C), so a listed term reads the same in
// capitals as in lower case.
func words(name string) []string {
	var out []string
	parts := strings.FieldsFunc(name, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	for _, part := range parts {
		rs := []rune(part)
		start := 0
		for i := 1; i < len(rs); i++ {
			prev, cur := rs[i-1], rs[i]
			if !unicode.IsUpper(cur) {
				continue
			}
			nextLower := i+1 < len(rs) && unicode.IsLower(rs[i+1])
			if unicode.IsDigit(prev) {
				if w := strings.ToLower(string(rs[start : i+1])); legitimateRowShape.MatchString(w) {
					out = append(out, w)
					start = i + 1
					continue
				}
				if i == len(rs)-1 {
					continue
				}
			}
			if i == start {
				continue
			}
			if unicode.IsLower(prev) || unicode.IsDigit(prev) || (unicode.IsUpper(prev) && nextLower) {
				out = append(out, strings.ToLower(string(rs[start:i])))
				start = i
			}
		}
		if start < len(rs) {
			out = append(out, strings.ToLower(string(rs[start:])))
		}
	}
	return out
}
