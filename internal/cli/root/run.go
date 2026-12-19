// Package root holds the yammm command tree and runs a command line of it.
package root

import (
	"context"
	"io"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/simon-lentz/yammm/internal/cli"
)

// Run executes the command line args, which holds no program name, until ctx ends, and returns the exit code.
// It writes a failure no command's sink wrote, as a document under --json.
func Run(ctx context.Context, version string, args []string, stdout, stderr io.Writer) int {
	cmd := newRootCmd(version) //nolint:contextcheck // cmd holds ctx
	cmd.SetContext(ctx)
	// cobra reads nil arguments as the process's own.
	cmd.SetArgs(append([]string{}, args...))
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	found, err := executeC(cmd)
	if failure, ok := cli.FailureResult(err); ok && jsonRequested(found, args) {
		_ = cli.RenderResult(stderr, cli.NewRenderer(cli.FormatJSON, false, true, nil, ""), cli.FormatJSON, failure)
	} else {
		cli.ReportError(stderr, err)
	}
	return cli.ExitForError(err)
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
