package diagnostic_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/doclint"
	"github.com/simon-lentz/yammm/internal/gittree"
	"github.com/simon-lentz/yammm/internal/raceskip"

	// These register their own codes with diagnostic when imported, as the packages the other tests use do.
	_ "github.com/simon-lentz/yammm/graph/snapshot"
	_ "github.com/simon-lentz/yammm/internal/cli/snapshot"
	_ "github.com/simon-lentz/yammm/neo4j"
	_ "github.com/simon-lentz/yammm/schema/cypher"
)

func TestCode(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "E_INTERNAL", diagnostic.E_INTERNAL.String())
	assert.Equal(t, "E_INTERNAL", diagnostic.E_INTERNAL.Error())
	assert.False(t, diagnostic.E_INTERNAL.IsZero())
	assert.True(t, diagnostic.Code{}.IsZero())
}

func TestNewCode_Panics(t *testing.T) {
	t.Parallel()
	assert.PanicsWithValue(t, "diagnostic.NewCode: empty code value", func() { diagnostic.NewCode("") })
	assert.PanicsWithValue(t, "diagnostic: duplicate code E_INTERNAL", func() { diagnostic.NewCode("E_INTERNAL") })
}

func registeredCodes() []string {
	var names []string
	for _, code := range diagnostic.AllCodes() {
		names = append(names, code.String())
	}
	return names
}

// A code renamed or removed leaves its name behind in godoc and in Markdown.
func TestModuleCitesRegisteredCodes(t *testing.T) {
	t.Parallel()
	// The module is read on one goroutine, and the detector multiplies each read.
	raceskip.Skip(t)
	n := doclint.AssertCitedCodesExist(t, "..", doclint.CodeRules{
		Codes: registeredCodes(),
		Exclude: []string{
			// Trigger queries are what a user might type, not claims about yammm.
			"claude-plugin/skills/*/evals/*.md",
		},
		// NewCode's example registers a code, so it names one the package does not hold.
		Placeholders: []string{"E_MY_ERROR"},
	})
	// A walk that stops reaching the source or the documents fails.
	assert.GreaterOrEqual(t, n.Comments, 200, "the code names read in Go comments")
	assert.GreaterOrEqual(t, n.Markdown, 380, "the code names read in Markdown")
}

// The other direction, a documented name that is no registered code, is [TestModuleCitesRegisteredCodes]'s.
func TestRegisteredCodesDocumented(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"../claude-plugin/skills/yammm/references/diagnostics.md", "../docs/SPEC.md"} {
		content, err := os.ReadFile(path)
		require.NoError(t, err)
		documented := regexp.MustCompile(`\w+`).FindAllString(string(content), -1)
		slices.Sort(documented)
		for _, code := range registeredCodes() {
			_, found := slices.BinarySearch(documented, code)
			assert.True(t, found, "%s documents %s", path, code)
		}
	}
}

// A variable that declares or re-exports a code has the code's name and stands in errors.go. The codes the source
// declares are the registered ones, so this package's tests link every package that holds one.
func TestCodeVariablesHoldTheirOwnNames(t *testing.T) {
	t.Parallel()
	declared, reexported := codeVariables(t, "..")

	var names []string
	for variable, code := range declared {
		names = append(names, code)
		_, name, _ := strings.Cut(variable, ".")
		assert.Equal(t, name, code, "the code %s holds", variable)
	}
	for variable, source := range reexported {
		_, name, _ := strings.Cut(variable, ".")
		assert.Equal(t, name, declared[source], "the code %s takes from %s", variable, source)
	}

	slices.Sort(names)
	assert.Equal(t, registeredCodes(), names, "the registered codes and the declared ones")
}

// codeVariables reads the package-level variables of the module's source under root, named package.Variable:
// the code each NewCode call declares, and the variable each re-export takes its code from.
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
				source := selectorText(spec.Values[0])
				_, sourceName, _ := strings.Cut(source, ".")
				if code, ok := newCodeArgument(spec.Values[0]); ok {
					declared[variable] = code
				} else if isCodeVariable(spec.Names[0].Name) || isCodeVariable(sourceName) {
					reexported[variable] = source
				} else {
					continue
				}
				assert.Equal(t, "errors.go", path.Base(rel), "the file that holds %s", variable)
			}
		}
	}
	return declared, reexported
}

func isCodeVariable(name string) bool {
	return strings.HasPrefix(name, "E_") || strings.HasPrefix(name, "W_")
}

// newCodeArgument returns the string a NewCode or diagnostic.NewCode call takes.
func newCodeArgument(e ast.Expr) (string, bool) {
	call, ok := e.(*ast.CallExpr)
	if !ok || len(call.Args) != 1 {
		return "", false
	}
	if id, ok := call.Fun.(*ast.Ident); (!ok || id.Name != "NewCode") && selectorText(call.Fun) != "diagnostic.NewCode" {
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
