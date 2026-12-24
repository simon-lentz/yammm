// Package validate is the yammm validate command.
package validate

import (
	"github.com/spf13/cobra"

	"github.com/simon-lentz/yammm/internal/cli"
)

func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "validate <schema.yammm>",
		Short: "Validate a schema file and report diagnostics",
		Args:  cobra.ExactArgs(1),
		RunE:  cli.WithDiagnostics(run),
	}
	cli.RegisterModuleRootFlag(cmd)
	return cmd
}

func run(cmd *cobra.Command, args []string, sink *cli.DiagnosticSink) error {
	_, err := cli.LoadSchema(cmd, sink, args[0])
	return err
}
