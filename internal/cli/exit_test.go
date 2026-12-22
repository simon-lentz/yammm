package cli_test

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/clicode"
	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/neo4j"
	"github.com/simon-lentz/yammm/schema"
)

func TestExit(t *testing.T) {
	t.Parallel()
	require.NoError(t, cli.Exit(cli.ExitOK))
	for code, text := range map[int]string{
		cli.ExitValidation: "validation errors found",
		cli.ExitUsage:      "usage error",
		cli.ExitRuntime:    "runtime error",
	} {
		err := cli.Exit(code)
		require.EqualError(t, err, text)
		assert.Equal(t, code, cli.ExitForError(err))
	}
	for _, code := range []int{-1, 4, 256} {
		assert.Panics(t, func() { _ = cli.Exit(code) }, code)
	}
}

func TestUsageAndRuntime_ClassifyOnlyAnUnclassifiedError(t *testing.T) {
	t.Parallel()
	cause := errors.New("resolve path: no such file")
	for code, classify := range map[int]func(error) error{cli.ExitUsage: cli.Usage, cli.ExitRuntime: cli.Runtime} {
		require.NoError(t, classify(nil))
		err := classify(cause)
		require.ErrorIs(t, err, cause)
		require.EqualError(t, err, cause.Error())
		assert.Equal(t, code, cli.ExitForError(err))
		for _, classified := range []error{
			cli.Validationf("a.yammm: unformatted"),
			cli.Exit(cli.ExitValidation),
			fmt.Errorf("ctx: %w", cli.Validationf("a.yammm: unformatted")),
			cli.JoinExitErrors(cli.Validationf("a"), cli.Runtimef("b")),
		} {
			assert.Same(t, classified, classify(classified))
		}
	}
}

func TestConstructors_CarryCodeAndMessage(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		err  error
		code int
		text string
	}{
		{cli.Usagef("flag --%s applies only to --to %s", "package", "go"), cli.ExitUsage, "flag --package applies only to --to go"},
		{cli.Runtimef("fetch constraints: %v", errors.New("boom")), cli.ExitRuntime, "fetch constraints: boom"},
		{cli.Validationf("%s: %v", "a.yammm", errors.New("bad syntax")), cli.ExitValidation, "a.yammm: bad syntax"},
	} {
		assert.Equal(t, c.code, cli.ExitForError(c.err))
		assert.EqualError(t, c.err, c.text)
	}
}

func TestExitForError(t *testing.T) {
	t.Parallel()
	_, statErr := os.Stat(filepath.Join(t.TempDir(), "absent"))
	require.Error(t, statErr)
	for _, c := range []struct {
		name string
		err  error
		want int
	}{
		{"nil is success", nil, cli.ExitOK},
		{"a bare signal keeps its own code", cli.Exit(cli.ExitValidation), cli.ExitValidation},
		{"a usage failure that wraps a path error keeps its code", cli.Usage(statErr), cli.ExitUsage},
		{"a path error is a runtime failure", statErr, cli.ExitRuntime},
		{"the not-exist sentinel is a runtime failure", fs.ErrNotExist, cli.ExitRuntime},
		{"the permission sentinel is a runtime failure", fs.ErrPermission, cli.ExitRuntime},
		{"a resolution into bytes that are not UTF-8 is a runtime failure", fmt.Errorf("resolve: %w", location.ErrInvalidUTF8Path), cli.ExitRuntime},
		{"a failure the command did not classify is a runtime failure", errors.New("invalid output format"), cli.ExitRuntime},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, c.want, cli.ExitForError(c.err))
		})
	}
}

// An unreadable file reaches some commands as a diagnostic and some as an error, so the two rules must agree.
func TestExitForResult(t *testing.T) {
	t.Parallel()
	full := diagnostic.NewCollector(1)
	full.Collect(diagnostic.NewIssue(diagnostic.Error, instance.E_TYPE_MISMATCH, "kept").Build())
	full.Collect(diagnostic.NewIssue(diagnostic.Error, diagnostic.E_INTERNAL, "dropped").Build())
	require.False(t, full.Result().HasCode(diagnostic.E_INTERNAL))
	for _, c := range []struct {
		name   string
		result diagnostic.Result
		want   int
	}{
		{"a clean result", diagnostic.Result{}, cli.ExitOK},
		{"a warning", oneIssue(diagnostic.Warning, schema.W_ANNOTATION_SHADOWED, "boom"), cli.ExitOK},
		{"an ordinary error", oneIssue(diagnostic.Error, instance.E_MISSING_REQUIRED, "boom"), cli.ExitValidation},
		{"a schema load I/O failure", oneIssue(diagnostic.Error, schema.E_LOAD_IO_FAILURE, "boom"), cli.ExitRuntime},
		{"a schema load I/O failure at Warning severity", oneIssue(diagnostic.Warning, schema.E_LOAD_IO_FAILURE, "boom"), cli.ExitRuntime},
		{"a snapshot I/O failure", oneIssue(diagnostic.Error, snapshot.E_SNAPSHOT_IO, "boom"), cli.ExitRuntime},
		{"a database answer the diff cannot plan from", oneIssue(diagnostic.Error, neo4j.E_NEO4J_INVALID_REMOTE_OBJECT, "boom"), cli.ExitRuntime},
		{"an internal fault", oneIssue(diagnostic.Error, diagnostic.E_INTERNAL, "boom"), cli.ExitRuntime},
		{"a cancelled context", oneIssue(diagnostic.Error, diagnostic.E_CONTEXT_CANCELLED, "boom"), cli.ExitRuntime},
		{"a runtime code a full collector dropped", full.Result(), cli.ExitRuntime},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, c.want, cli.ExitForResult(c.result))
		})
	}
}

func TestReportError(t *testing.T) {
	t.Parallel()
	_, refusal := neo4j.CoerceParams(map[string]any{"v": 2.5}, neo4j.ParamTypes{"v": schematest.Constraint(t, "Integer")})
	for _, c := range []struct {
		name string
		err  error
		want string
	}{
		{"nil writes nothing", nil, ""},
		{"a bare exit signal writes nothing", cli.Exit(cli.ExitValidation), ""},
		{"a classifier keeps a bare signal bare", cli.Runtime(cli.Exit(cli.ExitValidation)), ""},
		{"two bare signals join to a bare signal", cli.JoinExitErrors(cli.Exit(cli.ExitValidation), nil, cli.Exit(cli.ExitValidation)), ""},
		{
			"a carried message is prefixed once",
			cli.Usagef("--check and --write are mutually exclusive"),
			"error: --check and --write are mutually exclusive\n",
		},
		{
			"a plain error prints, so cobra's own failures are not silent",
			errors.New(`unknown command "nosuch"`),
			"error: unknown command \"nosuch\"\n",
		},
		{
			"every joined message gets its own line and prefix",
			cli.JoinExitErrors(cli.Validationf("first"), cli.Validationf("second")),
			"error: first\nerror: second\n",
		},
		{
			"each line of one failure gets its own prefix",
			errors.Join(errors.New("first"), errors.New("second")),
			"error: first\nerror: second\n",
		},
		{"a trailing newline ends a message and starts no empty one", cli.Usagef("one line\n"), "error: one line\n"},
		{
			"a bare exit signal in a join adds no line",
			cli.JoinExitErrors(cli.Exit(cli.ExitValidation), errors.New("b.yammm: unreadable")),
			"error: b.yammm: unreadable\n",
		},
		{
			"a failure with no text is reported under its exit code",
			cli.JoinExitErrors(errors.New(""), fmt.Errorf("%.0w%.0w", errors.New("a"), errors.New("b")), cli.Validationf("\n\n"), errors.New("c")),
			"error: runtime error\nerror: runtime error\nerror: validation errors found\nerror: c\n",
		},
		{
			"a failure with no text is reported under the code it exits with",
			cli.Validationf("%w", cli.Runtimef("")),
			"error: validation errors found\n",
		},
		{
			"a text of only white space is no text, and a line of it writes no line",
			cli.JoinExitErrors(cli.Validationf(" \r\n"), errors.New("a\n\r\nb")),
			"error: validation errors found\nerror: a\nerror: b\n",
		},
		{
			"a line keeps its own trailing white space",
			errors.New("unknown flag: --format \nnext\t"),
			"error: unknown flag: --format \nerror: next\t\n",
		},
		{"white space beyond space, tab and carriage return is text", errors.New("\u00a0"), "error: \u00a0\n"},
		{
			"an empty line inside a failure writes no line",
			fmt.Errorf("ctx: %w", cli.JoinExitErrors(cli.Validationf("a\n"), cli.Validationf("b"))),
			"error: ctx: a\nerror: b\n",
		},
		{
			"a bare exit signal inside another error's join is part of that one failure",
			errors.Join(cli.Exit(cli.ExitValidation), errors.New("b")),
			"error: validation errors found\nerror: b\n",
		},
		{
			"an error that wraps several causes under one message is one failure",
			fmt.Errorf("type %q: %w: %w", "Grid", errors.New("refused"), errors.New("class")),
			"error: type \"Grid\": refused: class\n",
		},
		{
			"a control in a line shows as the glyph a terminal is shown for it",
			errors.New("bad \x1b[31mred\x1b[0m\x00\nnext\u202e\x7f"),
			"error: bad \u241b[31mred\u241b[0m\u2400\nerror: next\ufffd\u2421\n",
		},
		{
			"a refusal that wraps its cause and its class is one failure",
			cli.Validationf("generate node queries: %w", refusal),
			"error: generate node queries: param \"v\": expected integer, got float 2.5\n",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var reported strings.Builder
			cli.ReportError(&reported, c.err)
			assert.Equal(t, c.want, reported.String())
		})
	}
}

func TestFailureResult(t *testing.T) {
	t.Parallel()
	for _, err := range []error{
		nil, cli.Exit(cli.ExitValidation), cli.JoinExitErrors(cli.Exit(cli.ExitRuntime)), cli.Runtime(cli.Exit(cli.ExitValidation)),
	} {
		result, ok := cli.FailureResult(err)
		assert.False(t, ok, "%v", err)
		assert.Zero(t, result.Len(), "%v", err)
	}
	for _, c := range []struct {
		name string
		err  error
		exit string
		want []string // the messages
	}{
		{"no text", errors.New(""), "3", []string{"runtime error"}},
		{"blank lines at the end", errors.New("boom\n \n"), "3", []string{"boom"}},
		{"a trailing space", errors.New("unknown flag: --format "), "3", []string{"unknown flag: --format "}},
		{"no text with a code", cli.Validationf("%s", ""), "1", []string{"validation errors found"}},
		{"a wrapped failure with no text", fmt.Errorf("%w", cli.Validationf("%s", "")), "1", []string{"validation errors found"}},
		{"two causes with no text", fmt.Errorf("%.0w%.0w", errors.New("a"), errors.New("b")), "3", []string{"runtime error"}},
		{"two failures with no text", cli.JoinExitErrors(errors.New(""), cli.Usagef("%s", "")), "2", []string{"runtime error", "usage error"}},
		{
			"two failures and a bare signal",
			cli.JoinExitErrors(cli.Validationf("a.yammm: unformatted\n"), cli.Exit(cli.ExitValidation), cli.Runtimef("open b.yammm: denied")),
			"3",
			[]string{"a.yammm: unformatted", "open b.yammm: denied"},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			result, ok := cli.FailureResult(c.err)
			assert.True(t, ok)
			var want []diagnostic.Issue
			for _, message := range c.want {
				want = append(want, diagnostic.NewIssue(diagnostic.Error, clicode.CommandFailed, message).WithDetail("exit_code", c.exit).Build())
			}
			assert.Equal(t, want, slices.Collect(result.Issues()))
		})
	}
}

// The codes do not rank by number: a usage error outranks an I/O failure, which outranks a refusal.
func TestJoinExitErrors(t *testing.T) {
	t.Parallel()
	require.NoError(t, cli.JoinExitErrors(nil, nil))
	assert.Equal(t, cli.Exit(cli.ExitValidation), cli.JoinExitErrors(cli.Exit(cli.ExitValidation), nil, cli.Exit(cli.ExitValidation)))

	refused := cli.Validationf("a.yammm is unformatted")
	denied := cli.Runtimef("open b.yammm: denied")
	misused := cli.Usagef("--check and --write are mutually exclusive")
	for _, c := range []struct {
		errs []error
		want int
		text string
	}{
		{[]error{refused, denied}, cli.ExitRuntime, "a.yammm is unformatted\nopen b.yammm: denied"},
		{[]error{denied, refused}, cli.ExitRuntime, "open b.yammm: denied\na.yammm is unformatted"},
		{[]error{denied, misused}, cli.ExitUsage, "open b.yammm: denied\n--check and --write are mutually exclusive"},
	} {
		err := cli.JoinExitErrors(c.errs...)
		require.EqualError(t, err, c.text)
		assert.Equal(t, c.want, cli.ExitForError(err), c.text)
		for _, cause := range c.errs {
			require.ErrorIs(t, err, cause)
		}
	}
}

// commandFuncs calls visit with each function of the commands' production files and its package's name. It
// refuses a file that imports the cli package under another name.
func commandFuncs(t *testing.T, visit func(fset *token.FileSet, pkg string, fn *ast.FuncDecl)) {
	t.Helper()
	// The files named are the steps the commands share. The rest of the package is what those steps are built from.
	files := []string{"command.go", "cypher.go", "pipeline.go", "schema_source.go"}
	for _, pattern := range []string{"*/*.go", "../../cmd/yammm/*.go"} {
		matched, err := filepath.Glob(pattern)
		require.NoError(t, err)
		require.NotEmpty(t, matched, pattern)
		files = append(files, matched...)
	}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		require.NoError(t, err)
		for _, imp := range f.Imports {
			if imp.Path.Value == `"github.com/simon-lentz/yammm/internal/cli"` {
				assert.Nil(t, imp.Name, "%s: import the cli package as cli", fset.Position(imp.Pos()))
			}
		}
		for _, decl := range f.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Body != nil {
				visit(fset, f.Name.Name, fn)
			}
		}
	}
}

// isSelector reports whether n is pkg.name.
func isSelector(n ast.Node, pkg, name string) bool {
	sel, ok := n.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != name {
		return false
	}
	x, ok := sel.X.(*ast.Ident)
	return ok && x.Name == pkg
}

// A hard-coded code is wrong for a failed result: [cli.ExitForResult] answers an I/O code with 3 and a
// refusal with 1. Only diffExit answers an outcome that is not a result.
func TestExitCodes_NamedOnlyWhereNoResultDecides(t *testing.T) {
	t.Parallel()
	type site struct{ fn, code string }
	got := map[site]int{}
	commandFuncs(t, func(fset *token.FileSet, pkg string, fn *ast.FuncDecl) {
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			// Inside cli the names carry no qualifier, and a shared step returns its failure for the command to judge.
			if id, ok := n.(*ast.Ident); ok && pkg == "cli" {
				assert.NotContains(t, []string{"Exit", "ExitValidation", "ExitRuntime"}, id.Name, "%s: %s", fset.Position(n.Pos()), fn.Name.Name)
			}
			if call, ok := n.(*ast.CallExpr); ok && isSelector(call.Fun, "cli", "Exit") {
				assert.True(t, namedExitCode(call.Args), "%s: %s passes cli.Exit a code that is not cli.ExitForResult's, diffExit's or a named one",
					fset.Position(call.Pos()), fn.Name.Name)
			}
			for _, code := range []string{"ExitValidation", "ExitRuntime"} {
				if isSelector(n, "cli", code) {
					got[site{fn.Name.Name, code}]++
				}
			}
			return true
		})
	})
	assert.Equal(t, map[site]int{{"diffExit", "ExitValidation"}: 1, {"diffExit", "ExitRuntime"}: 1}, got)
}

// namedExitCode reports whether args is one code a command may pass to [cli.Exit].
func namedExitCode(args []ast.Expr) bool {
	if len(args) != 1 {
		return false
	}
	switch arg := args[0].(type) {
	case *ast.CallExpr:
		id, ok := arg.Fun.(*ast.Ident)
		return isSelector(arg.Fun, "cli", "ExitForResult") || ok && id.Name == "diffExit"
	case *ast.SelectorExpr:
		return isSelector(arg, "cli", "ExitValidation") || isSelector(arg, "cli", "ExitRuntime")
	}
	return false
}

// An error that carries no exit code exits 3, so a usage refusal returned bare would miss exit 2.
func TestExitCodes_EveryReturnedErrorIsClassified(t *testing.T) {
	t.Parallel()
	commandFuncs(t, func(fset *token.FileSet, _ string, fn *ast.FuncDecl) {
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			ret, ok := n.(*ast.ReturnStmt)
			if !ok {
				return true
			}
			for _, res := range ret.Results {
				if call, ok := res.(*ast.CallExpr); ok {
					bare := isSelector(call.Fun, "fmt", "Errorf") || isSelector(call.Fun, "errors", "New")
					assert.False(t, bare, "%s: %s returns an unclassified error; return cli.Usagef, cli.Runtimef or cli.Validationf",
						fset.Position(call.Pos()), fn.Name.Name)
				}
			}
			return true
		})
	})
}
