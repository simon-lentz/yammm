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

// version is set by ldflags. [buildversion.Resolve] falls back to the build-info version for `go install
// pkg@tag` builds, which receive none.
var version = "dev"

func main() {
	os.Exit(run())
}

// run executes the CLI and writes a failure no command's sink wrote. Under --json that is cobra's or help's,
// and it becomes a document.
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

// executeC runs cmd and returns the command cobra found, cmd itself when it found none. Every error a command
// returns carries an exit code, so any other error is cobra's own and is a usage error.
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

// jsonRequested reports whether args ask for --json, read with found's flags, so a flag's value that reads
// "--json" does not count. cobra parses no flag before it fails to find a command, and stops at a flag error.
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
