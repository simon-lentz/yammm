package main

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/simon-lentz/yammm/internal/cli"
)

// commandFuncs calls visit with each function of the commands' production files and its package's name. It
// refuses a file that imports the cli package under another name.
func commandFuncs(t *testing.T, visit func(fset *token.FileSet, pkg string, fn *ast.FuncDecl)) {
	t.Helper()
	var files []string
	for _, pattern := range []string{
		"*.go", "../../internal/cli/*/*.go",
		// The steps the commands share. The rest of the package is what those steps are built from.
		"../../internal/cli/command.go", "../../internal/cli/cypher.go", "../../internal/cli/pipeline.go", "../../internal/cli/schema_source.go",
	} {
		matched, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		if len(matched) == 0 {
			t.Fatalf("no file matches %s", pattern)
		}
		files = append(files, matched...)
	}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			if imp.Path.Value == `"github.com/simon-lentz/yammm/internal/cli"` && imp.Name != nil {
				t.Errorf("%s imports the cli package as %s; import it as cli", fset.Position(imp.Pos()), imp.Name.Name)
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
// refusal with 1. The sites below answer an outcome that is not a result.
func TestExitCodes_NamedOnlyWhereNoResultDecides(t *testing.T) {
	allowed := map[string]map[string]int{
		"ExitValidation": {"diffExit": 1},
		"ExitRuntime":    {"diffExit": 1},
	}
	got := map[string]map[string]int{"ExitValidation": {}, "ExitRuntime": {}}
	commandFuncs(t, func(fset *token.FileSet, pkg string, fn *ast.FuncDecl) {
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			// Inside cli the names carry no qualifier, and none of these sites is there.
			if id, ok := n.(*ast.Ident); ok && pkg == "cli" && (id.Name == "Exit" || allowed[id.Name] != nil) {
				t.Errorf("%s: %s names %s; a shared step returns its failure and the command picks the exit", fset.Position(n.Pos()), fn.Name.Name, id.Name)
			}
			if call, ok := n.(*ast.CallExpr); ok && isSelector(call.Fun, "cli", "Exit") && !namedExitCode(call.Args) {
				t.Errorf("%s: %s passes cli.Exit a code that is not cli.ExitForResult's, diffExit's or a named one",
					fset.Position(call.Pos()), fn.Name.Name)
			}
			for code := range allowed {
				if !isSelector(n, "cli", code) {
					continue
				}
				got[code][fn.Name.Name]++
				if got[code][fn.Name.Name] > allowed[code][fn.Name.Name] {
					t.Errorf("%s: %s names cli.%s; answer a diag.Result with cli.ExitForResult",
						fset.Position(n.Pos()), fn.Name.Name, code)
				}
			}
			return true
		})
	})
	for code, fns := range allowed {
		for fn, want := range fns {
			if got[code][fn] != want {
				t.Errorf("%s names cli.%s %d times, want %d: the allowance is stale", fn, code, got[code][fn], want)
			}
		}
	}
}

// namedExitCode reports whether args is one code these tests let [cli.Exit] take.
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
	commandFuncs(t, func(fset *token.FileSet, _ string, fn *ast.FuncDecl) {
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			ret, ok := n.(*ast.ReturnStmt)
			if !ok {
				return true
			}
			for _, res := range ret.Results {
				call, ok := res.(*ast.CallExpr)
				if !ok {
					continue
				}
				if isSelector(call.Fun, "fmt", "Errorf") || isSelector(call.Fun, "errors", "New") {
					t.Errorf("%s: %s returns an unclassified error; return cli.Usagef, cli.Runtimef or cli.Validationf",
						fset.Position(call.Pos()), fn.Name.Name)
				}
			}
			return true
		})
	})
}

// A failure a command returns unclassified exits 3, so cobra's own refusals reach 2 only through executeC.
func TestExitCodes_CobraRefusalsAreUsage(t *testing.T) {
	t.Parallel()
	var walk func(c *cobra.Command)
	var lines [][]string
	walk = func(c *cobra.Command) {
		path := strings.Fields(c.CommandPath())[1:]
		lines = append(lines, append(slices.Clone(path), "--no-such-flag"))
		if c.HasSubCommands() {
			lines = append(lines, append(slices.Clone(path), "no-such-command"))
		}
		many := slices.Repeat([]string{"x"}, 20)
		if c.Args != nil && c.Args(c, many) != nil {
			lines = append(lines, append(slices.Clone(path), many...))
		}
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	root := newRootCmd("test")
	initHelpAndCompletion(root)
	walk(root)
	for _, args := range lines {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			t.Parallel()
			if code, _, stderr := executeCmdOutput(t, args...); code != cli.ExitUsage {
				t.Errorf("exit %d, want %d: %s", code, cli.ExitUsage, stderr)
			}
		})
	}
}

// cli.WithDiagnostics must classify the failure before executeC reads it as cobra's own refusal.
func TestExitCodes_AnUnclassifiedCommandFailureIsRuntime(t *testing.T) {
	t.Parallel()
	for _, flags := range [][]string{nil, {"--json"}} {
		root := newRootCmd("test")
		root.AddCommand(&cobra.Command{
			Use: "fail",
			RunE: cli.WithDiagnostics(func(*cobra.Command, []string, *cli.DiagnosticSink) error {
				return errors.New("disk full")
			}),
		})
		var stdout, stderr bytes.Buffer
		root.SetOut(&stdout)
		root.SetErr(&stderr)
		root.SetArgs(append([]string{"fail"}, flags...))
		_, err := executeC(root)
		if code := cli.ExitForError(err); code != cli.ExitRuntime {
			t.Errorf("flags %v: exit %d, want %d", flags, code, cli.ExitRuntime)
		}
	}
}

func TestExitCodes_HelpAndCompletionRefuseWhatTheyCannotAnswer(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		args []string
		want int
		// text is what stdout holds after exit 0, or the refusal's message.
		text string
	}{
		{[]string{"help", "no-such-topic"}, cli.ExitUsage, `unknown help topic "no-such-topic"`},
		{[]string{"help", "snapshot", "no-such-topic"}, cli.ExitUsage, `unknown help topic "snapshot no-such-topic"`},
		{[]string{"help", "validate", "extra"}, cli.ExitUsage, `unknown help topic "validate extra"`},
		{[]string{"completion"}, cli.ExitUsage, `"yammm completion" requires a subcommand`},
		{[]string{"completion", "no-such-shell"}, cli.ExitUsage, `unknown command "no-such-shell"`},
		{[]string{"help"}, cli.ExitOK, "yammm is a schema validation DSL"},
		{[]string{"help", "snapshot"}, cli.ExitOK, "Build, inspect, and validate persisted graph snapshots"},
		{[]string{"help", "completion", "bash"}, cli.ExitOK, "the bash shell"},
		{[]string{"completion", "bash"}, cli.ExitOK, "bash completion"},
	} {
		t.Run(strings.Join(c.args, " "), func(t *testing.T) {
			t.Parallel()
			var stdout, stderr bytes.Buffer
			root := newRootCmd("test")
			root.SetOut(&stdout)
			root.SetErr(&stderr)
			root.SetArgs(c.args)
			_, err := executeC(root)
			if code := cli.ExitForError(err); code != c.want {
				t.Errorf("exit %d, want %d: %v", code, c.want, err)
			}
			printed, where := stdout.String(), "stdout"
			if c.want != cli.ExitOK {
				if stdout.Len() != 0 {
					t.Errorf("stdout %q after a refusal", stdout.String())
				}
				printed, where = fmt.Sprint(err), "the refusal"
			}
			if !strings.Contains(printed, c.text) {
				t.Errorf("%s %q does not hold %q", where, printed, c.text)
			}
		})
	}
}

type refusingWriter struct{}

func (refusingWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestExitCodes_ACompletionScriptThatCannotBeWrittenExitsRuntime(t *testing.T) {
	t.Parallel()
	for _, shell := range []string{"bash", "zsh", "fish", "powershell"} {
		t.Run(shell, func(t *testing.T) {
			t.Parallel()
			var stderr bytes.Buffer
			root := newRootCmd("test")
			root.SetOut(refusingWriter{})
			root.SetErr(&stderr)
			root.SetArgs([]string{"completion", shell})
			_, err := executeC(root)
			if code := cli.ExitForError(err); code != cli.ExitRuntime {
				t.Errorf("exit %d, want %d: %v", code, cli.ExitRuntime, err)
			}
			if !strings.Contains(fmt.Sprint(err), "disk full") {
				t.Errorf("the failure %q does not name the write's error", fmt.Sprint(err))
			}
		})
	}
}
