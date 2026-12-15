// Package main provides the entry point for the yammm CLI.
package main

import (
	"io"
	"os"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/simon-lentz/yammm/internal/cli"
)

// version is set by ldflags. [resolveVersion] falls back to the build-info version for `go install
// pkg@tag` builds, which receive none.
var version = "dev"

func main() {
	code, sig := run()
	if sig != nil {
		cli.Raise(sig)
	}
	os.Exit(code)
}

// run executes the CLI, writes a failure no command's sink wrote, as a document under --json, and returns the
// exit code. It also returns the signal that stopped the command, for main to re-raise.
func run() (int, os.Signal) {
	rootCmd := newRootCmd(resolveVersion(version))
	found, err := executeC(rootCmd)
	stderr := rootCmd.ErrOrStderr()
	if failure, ok := cli.FailureResult(err); ok && jsonRequested(found, os.Args[1:]) {
		_ = cli.RenderResult(stderr, cli.NewRenderer(cli.FormatJSON, false, true, nil, ""), cli.FormatJSON, failure)
	} else {
		cli.ReportError(stderr, err)
	}
	// cobra gives no context to a command it found and then refused.
	if ctx := found.Context(); ctx != nil {
		if sig, ok := cli.CaughtSignal(ctx); ok {
			return cli.ExitForError(err), sig
		}
	}
	return cli.ExitForError(err), nil
}

// executeC runs cmd with its standard output checked by a [cli.Stdout], and returns the command cobra found, cmd
// itself when it found none. An error without an exit code is cobra's own: exit 3 when help, --version or a
// completion script could not be written, else a usage error.
func executeC(cmd *cobra.Command) (*cobra.Command, error) {
	stdout := cli.NewStdout(cmd.OutOrStdout())
	cmd.SetOut(stdout)
	helpRefusal := initHelpAndCompletion(cmd)
	found, err := cmd.ExecuteC()
	if found == nil {
		found = cmd
	}
	if err == nil {
		err = helpRefusal()
	}
	if _, ok := cli.ExitCode(err); !ok {
		if failed := stdout.Err(); failed != nil {
			return found, failed
		}
	}
	return found, cli.Usage(err)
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
