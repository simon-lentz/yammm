// Package check is the yammm check command.
package check

import (
	"github.com/spf13/cobra"

	"github.com/simon-lentz/yammm/internal/cli"
)

func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "check <schema.yammm> <data-file> [data-file...]",
		Short: "Validate data against a schema",
		Long:  "Validate JSON data against a yammm schema: every instance, primary-key uniqueness, and every required association's target. A missing target of an optional association is not reported. A data file is a JSON object that maps each type name to an array of instances, such as {\"Person\": [{\"id\": \"p1\"}]}. Several data files are one document, as snapshot save reads them. Nothing is written.",
		Args:  cobra.MinimumNArgs(2),
		RunE:  cli.WithDiagnostics(run),
	}

	cli.RegisterModuleRootFlag(cmd)
	return cmd
}

func run(cmd *cobra.Command, args []string, sink *cli.DiagnosticSink) error {
	dataPaths := args[1:]
	if err := cli.CheckDataOperands(dataPaths...); err != nil {
		return err
	}

	s, err := cli.LoadSchema(cmd, sink, args[0])
	if err != nil {
		return err
	}

	if _, err := cli.AssembleGraph(cmd, sink, s, dataPaths, nil); err != nil {
		return err
	}

	return cli.Exit(cli.ExitForResult(sink.Result()))
}
