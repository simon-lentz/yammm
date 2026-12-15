package cli

import (
	"os"
	"runtime/debug"

	"github.com/spf13/cobra"
)

// WithDiagnostics adapts a command that diagnoses to cobra's RunE and closes the sink with the command's
// error, so no return path leaves a diagnostic unwritten. A failure the command did not classify exits 3, and
// so do a failed write of the [Stdout] it writes to and an interrupt or termination signal ([CaughtSignal]). A
// panic is an E_INTERNAL issue.
func WithDiagnostics(run func(*cobra.Command, []string, *DiagnosticSink) error) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) (err error) {
		format := FormatText
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			format = FormatJSON
		}
		noColor, _ := cmd.Flags().GetBool("no-color")
		// cobra's writer can be a buffer, so the terminal test reads the process stream.
		sink := NewDiagnosticSink(cmd.ErrOrStderr(), format, noColor, isTTY(os.Stderr.Fd()))
		sink.stdout, _ = cmd.OutOrStdout().(*Stdout)
		ctx, stop := trapSignals(cmd.Context())
		cmd.SetContext(ctx)
		// The trap is released before the sink writes, so a signal then takes its default action.
		defer func() {
			if r := recover(); r != nil {
				stack := debug.Stack()
				stop()
				err = sink.closePanic(r, stack)
			}
		}()
		err = Runtime(run(cmd, args, sink))
		stop()
		// A command that reads no context runs to its end, so the signal is judged after it returns.
		if failure := signalFailure(ctx); failure != nil {
			err = JoinExitErrors(err, failure)
		}
		return sink.Close(err)
	}
}

// RequireSubcommand is the RunE of a command that only groups others. Without a RunE, cobra prints help and
// exits 0.
func RequireSubcommand(cmd *cobra.Command, _ []string) error {
	return Usagef("%q requires a subcommand; run %q to list them", cmd.CommandPath(), cmd.CommandPath()+" --help")
}
