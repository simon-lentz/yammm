package cli

import (
	"os"
	"runtime/debug"

	"github.com/spf13/cobra"
)

// WithDiagnostics adapts a command that diagnoses to cobra's RunE and closes the sink with the command's
// error, so no return path leaves a diagnostic unwritten. A failure the command did not classify exits 3, and
// a panic is an E_INTERNAL issue.
func WithDiagnostics(run func(*cobra.Command, []string, *DiagnosticSink) error) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) (err error) {
		format := FormatText
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			format = FormatJSON
		}
		noColor, _ := cmd.Flags().GetBool("no-color")
		// cobra's writer can be a buffer, so the terminal test reads the process stream.
		sink := NewDiagnosticSink(cmd.ErrOrStderr(), format, noColor, isTTY(os.Stderr.Fd()))
		defer func() {
			if r := recover(); r != nil {
				err = sink.closePanic(r, debug.Stack())
			}
		}()
		return sink.Close(Runtime(run(cmd, args, sink)))
	}
}

// RequireSubcommand is the RunE of a command that only groups others. Without a RunE, cobra prints help and
// exits 0.
func RequireSubcommand(cmd *cobra.Command, _ []string) error {
	return Usagef("%q requires a subcommand; run %q to list them", cmd.CommandPath(), cmd.CommandPath()+" --help")
}
