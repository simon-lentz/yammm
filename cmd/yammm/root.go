package main

import (
	"os"
	"runtime/debug"
	"strings"

	"github.com/spf13/cobra"

	"github.com/simon-lentz/yammm/cmd/yammm/internal/cli"
)

func newRootCmd(version string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "yammm",
		Short: "Schema validation DSL for graph-based data infrastructure",
		Long: `yammm is a schema validation DSL for graph-based data infrastructure.

A command that succeeds prints its payload and its diagnostics, and nothing else.

Global flags:
  --json      Write diagnostics as one JSON document on stderr, a clean run
              included, and write "snapshot info"'s payload as JSON on
              stdout. A "help", "completion" or --version that succeeds
              writes no document.
  --no-color  Disable ANSI color in diagnostic output.

yammm --version prints the version; the flag is the program's alone.`,
		Version:       version,
		SilenceErrors: true,
		SilenceUsage:  true,
	}

	cmd.PersistentFlags().Bool("json", false, "write diagnostics, and snapshot info's payload, as JSON")
	cmd.PersistentFlags().Bool("no-color", false, "disable ANSI color output")
	// Defined here so cobra's version flag takes no -v shorthand.
	cmd.Flags().Bool("version", false, "print the version")

	cmd.AddCommand(
		newValidateCmd(),
		newFmtCmd(),
		newCheckCmd(),
		newNeo4jCmd(),
		newGenCmd(),
		newSnapshotCmd(),
	)

	return cmd
}

// initHelpAndCompletion adds cobra's help and completion commands to root and makes each refuse what it
// cannot answer, where cobra exits 0. It returns the help path's refusal, and root's streams must be set
// first, since a shell command binds its output when it is created.
func initHelpAndCompletion(root *cobra.Command) (helpRefusal func() error) {
	root.InitDefaultHelpCmd()
	root.InitDefaultCompletionCmd()
	for _, c := range root.Commands() {
		switch c.Name() {
		case "help":
			show := c.Run
			c.RunE = func(c *cobra.Command, args []string) error {
				if _, rest, err := c.Root().Find(args); err != nil || len(rest) > 0 {
					return cli.Usagef("unknown help topic %q; run %q to list the commands", strings.Join(args, " "), c.Root().Name()+" --help")
				}
				show(c, args)
				return nil
			}
		case "completion":
			c.RunE = requireSubcommand
			// A shell's script fails only as its write fails, which is no usage error.
			for _, shell := range c.Commands() {
				write := shell.RunE
				shell.RunE = func(c *cobra.Command, args []string) error { return cli.Runtime(write(c, args)) }
			}
		}
	}

	initHelpFlags(root)
	root.InitDefaultVersionFlag()

	var refused error
	help := root.HelpFunc()
	root.SetHelpFunc(func(c *cobra.Command, args []string) {
		if err := unknownSubcommand(c); err != nil {
			refused = err
			return
		}
		help(c, args)
	})
	flagError := root.FlagErrorFunc()
	root.SetFlagErrorFunc(func(c *cobra.Command, err error) error {
		if unknown := unknownSubcommand(c); unknown != nil {
			return unknown
		}
		return flagError(c, err)
	})
	return func() error { return refused }
}

// initHelpFlags adds the help flag to c and every command under it. cobra adds it only to the command it
// runs, so "yammm neo4j --help diff" would read "diff" as the value of an unknown --help.
func initHelpFlags(c *cobra.Command) {
	c.InitDefaultHelpFlag()
	for _, sub := range c.Commands() {
		initHelpFlags(sub)
	}
}

// unknownSubcommand refuses the first word c's flags left when c holds subcommands. cobra answers --help
// before it judges a command's words, so "yammm neo4j bogus --help" would print help at exit 0.
func unknownSubcommand(c *cobra.Command) error {
	if !c.HasSubCommands() {
		return nil
	}
	return cobra.NoArgs(c, c.Flags().Args())
}

// withDiagnostics adapts a command that diagnoses to cobra's RunE and closes the sink with the command's
// error, so no return path leaves a diagnostic unwritten. A failure the command did not classify exits 3, and
// a panic is an E_INTERNAL issue.
func withDiagnostics(run func(*cobra.Command, []string, *cli.DiagnosticSink) error) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) (err error) {
		format := cli.FormatText
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			format = cli.FormatJSON
		}
		noColor, _ := cmd.Flags().GetBool("no-color")
		// cobra's writer can be a buffer, so the terminal test reads the process stream.
		sink := cli.NewDiagnosticSink(cmd.ErrOrStderr(), format, noColor, cli.IsTTY(os.Stderr.Fd()))
		defer func() {
			if r := recover(); r != nil {
				err = sink.ClosePanic(r, debug.Stack())
			}
		}()
		return sink.Close(cli.Runtime(run(cmd, args, sink)))
	}
}

// requireSubcommand is the RunE of a command that only groups others. Without a RunE, cobra prints help and
// exits 0.
func requireSubcommand(cmd *cobra.Command, _ []string) error {
	return cli.Usagef("%q requires a subcommand; run %q to list them", cmd.CommandPath(), cmd.CommandPath()+" --help")
}
