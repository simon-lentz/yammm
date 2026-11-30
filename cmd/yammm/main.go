// Package main provides the entry point for the yammm CLI.
package main

import (
	"io"
	"os"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/simon-lentz/yammm/cmd/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/buildversion"
)

// version is the ldflags-injected release version; [buildversion.Resolve]
// falls back to the build-info module version for `go install pkg@tag` builds,
// which never receive ldflags.
var version = "dev"

func main() {
	os.Exit(run())
}

// run executes the CLI and is the write site for a failure no command's sink
// closed over, and for a command's failure under text output. Under --json a
// command's sink has already folded its failure into the document, so a message
// reaching here is cobra's or help's, and it becomes a document.
func run() int {
	rootCmd := newRootCmd(buildversion.Resolve(version))
	found, err := executeC(rootCmd)
	stderr := rootCmd.ErrOrStderr()
	if failure, ok := cli.FailureResult(err); ok && jsonRequested(found, os.Args[1:]) {
		_ = cli.RenderResult(stderr, cli.NewRenderer(cli.FormatJSON, false, true, nil, ""), cli.FormatJSON, failure)
	} else {
		cli.ReportError(stderr, err)
	}
	return cli.ExitForError(err)
}

// execute runs cmd and classifies what it returns. Every error a command
// returns carries an exit code ([withDiagnostics], [initHelpAndCompletion]), so
// any other error is cobra's own — an unknown command or flag, a wrong operand
// count — and is a usage error.
func execute(cmd *cobra.Command) error {
	_, err := executeC(cmd)
	return err
}

// executeC is [execute], with the command cobra found for the arguments: cmd
// itself when it found none.
func executeC(cmd *cobra.Command) (*cobra.Command, error) {
	helpRefusal := initHelpAndCompletion(cmd)
	found, err := cmd.ExecuteC()
	if found == nil {
		found = cmd
	}
	if err != nil {
		return found, cli.Usage(err)
	}
	return found, cli.Usage(helpRefusal())
}

// jsonRequested reports whether args ask for --json, read with the flags of
// found, the command cobra found. It reads the flag itself, because cobra
// parses no flag before it fails to find a command and stops at a flag error,
// and an unknown command or flag is still owed a document. Each of found's
// flags is defined, so a flag's value that reads "--json" is that flag's value,
// and an unknown flag is skipped.
func jsonRequested(found *cobra.Command, args []string) bool {
	probe := pflag.NewFlagSet("", pflag.ContinueOnError)
	probe.SetOutput(io.Discard)
	probe.ParseErrorsAllowlist.UnknownFlags = true
	define := func(f *pflag.Flag) {
		if f.Name == "json" || probe.Lookup(f.Name) != nil {
			return
		}
		probe.VarPF(discardValue{}, f.Name, f.Shorthand, "").NoOptDefVal = f.NoOptDefVal
	}
	found.LocalFlags().VisitAll(define)
	found.InheritedFlags().VisitAll(define)
	asJSON := probe.Bool("json", false, "")
	_ = probe.Parse(args)
	return *asJSON
}

// discardValue is a flag value that keeps nothing.
type discardValue struct{}

func (discardValue) String() string   { return "" }
func (discardValue) Set(string) error { return nil }
func (discardValue) Type() string     { return "string" }
