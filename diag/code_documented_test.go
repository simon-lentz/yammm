package diag_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/gittree"
	"github.com/simon-lentz/yammm/internal/raceskip"

	// These register their own codes with diag when imported.
	_ "github.com/simon-lentz/yammm/internal/clicode"
	_ "github.com/simon-lentz/yammm/neo4j"
	_ "github.com/simon-lentz/yammm/schema/cypher"
	_ "github.com/simon-lentz/yammm/snapshot"
)

const diagnosticsRefPath = "../claude-plugin/skills/yammm/references/diagnostics.md"

const specRefPath = "../docs/SPEC.md"

// The other direction, a documented name that is no registered code, is [TestModuleCitesRegisteredCodes]'s.
func TestRegisteredCodesDocumented(t *testing.T) {
	// The documents are read on one goroutine, and the detector multiplies each read.
	raceskip.Skip(t)
	for _, oracle := range []struct{ name, path string }{
		{"diagnostics.md", diagnosticsRefPath},
		{"SPEC.md", specRefPath},
	} {
		content, err := os.ReadFile(oracle.path)
		if os.IsNotExist(err) {
			t.Errorf("%s not found at %s; the gate has no oracle", oracle.name, oracle.path)
			continue
		}
		if err != nil {
			t.Fatalf("read %s: %v", oracle.name, err)
		}

		text := string(content)
		for _, c := range diag.AllCodes() {
			if !documents(text, c.String()) {
				t.Errorf("registered code %s is not documented in %s", c, oracle.name)
			}
		}
	}

	t.Logf("verified %d registered codes against both oracles", len(diag.AllCodes()))
}

// documents reports whether text names code as a whole word. One code can be a substring of another.
func documents(text, code string) bool {
	return regexp.MustCompile(`\b` + regexp.QuoteMeta(code) + `\b`).MatchString(text)
}

func TestDocuments(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		text string
		want bool
	}{
		{"| `E_UNRESOLVED_REQUIRED` | a required association |", true},
		{"E_UNRESOLVED_REQUIRED.", true},
		{"| `E_UNRESOLVED_REQUIRED_COMPOSITION` | a required part |", false},
		{"XE_UNRESOLVED_REQUIRED", false},
	} {
		if got := documents(c.text, "E_UNRESOLVED_REQUIRED"); got != c.want {
			t.Errorf("documents(%q) = %v, want %v", c.text, got, c.want)
		}
	}
}

// Each exported E_* or W_* variable of the module holds the code of its own name, declared or re-exported. The
// codes the source declares are the registered ones, so this package's tests link every package that holds one.
func TestCodeVariablesHoldTheirOwnNames(t *testing.T) {
	t.Parallel()
	declared, reexported := codeVariables(t, "..")

	var names []string
	for variable, code := range declared {
		names = append(names, code)
		if _, name, _ := strings.Cut(variable, "."); isCodeVariable(name) {
			assert.Equal(t, name, code, "the code %s holds", variable)
		}
	}
	for variable, source := range reexported {
		_, name, _ := strings.Cut(variable, ".")
		assert.Equal(t, name, declared[source], "the code %s takes from %s", variable, source)
	}

	var registered []string
	for _, c := range diag.AllCodes() {
		registered = append(registered, c.String())
	}
	slices.Sort(names)
	assert.Equal(t, registered, names, "the registered codes and the declared ones")
}

// codeVariables reads the package-level variables of the module's source under root, named package.Variable:
// the code each NewCode call declares, and the variable each other E_* or W_* variable takes its code from.
func codeVariables(t *testing.T, root string) (declared, reexported map[string]string) {
	t.Helper()
	files, err := gittree.Files(root)
	require.NoError(t, err)
	declared, reexported = make(map[string]string), make(map[string]string)
	fset := token.NewFileSet()
	for _, rel := range files {
		if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") || strings.Contains(rel, "testdata/") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(root, filepath.FromSlash(rel)), nil, parser.SkipObjectResolution)
		require.NoError(t, err)
		for _, d := range f.Decls {
			decl, ok := d.(*ast.GenDecl)
			if !ok || decl.Tok != token.VAR {
				continue
			}
			for _, s := range decl.Specs {
				spec, ok := s.(*ast.ValueSpec)
				if !ok || len(spec.Names) != 1 || len(spec.Values) != 1 {
					continue
				}
				variable := f.Name.Name + "." + spec.Names[0].Name
				if code, ok := newCodeArgument(spec.Values[0]); ok {
					declared[variable] = code
				} else if isCodeVariable(spec.Names[0].Name) {
					reexported[variable] = selectorText(spec.Values[0])
				}
			}
		}
	}
	return declared, reexported
}

func isCodeVariable(name string) bool {
	return strings.HasPrefix(name, "E_") || strings.HasPrefix(name, "W_")
}

// newCodeArgument returns the string a NewCode or diag.NewCode call takes.
func newCodeArgument(e ast.Expr) (string, bool) {
	call, ok := e.(*ast.CallExpr)
	if !ok || len(call.Args) != 1 {
		return "", false
	}
	if id, ok := call.Fun.(*ast.Ident); (!ok || id.Name != "NewCode") && selectorText(call.Fun) != "diag.NewCode" {
		return "", false
	}
	lit, ok := call.Args[0].(*ast.BasicLit)
	if !ok {
		return "", false
	}
	code, err := strconv.Unquote(lit.Value)
	return code, err == nil
}

// selectorText returns pkg.Name for that selector, and "" for any other expression.
func selectorText(e ast.Expr) string {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	if pkg, ok := sel.X.(*ast.Ident); ok {
		return pkg.Name + "." + sel.Sel.Name
	}
	return ""
}
