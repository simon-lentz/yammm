package snapshot

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/internal/cli"
)

func newVerifyCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "verify <schema.yammm> <snapshot.ys>",
		Short: "Validate a snapshot file against a schema",
		Long: `Validate a .ys file without materialising the snapshot.
Checks schema compatibility, structural integrity, and edge references.
No snapshot is built, and --revalidate builds each root instance to run it
through the validator. The file is read whole, so peak memory scales with the
document's size.

Exit code 0 if valid, warnings included. Exit code 1 if the schema or the
snapshot draws an error. Exit code 2 for a usage error. Exit code 3 when a file
cannot be read, the run is cancelled, or for an internal fault.
Warnings are rendered to stderr.`,
		Args: cobra.ExactArgs(2),
		RunE: cli.WithDiagnostics(runVerify),
	}

	cmd.Flags().Bool("skip-integrity-check", false, "skip integrity hash verification (for hand-edited files)")
	cmd.Flags().Bool("revalidate", false, "run root instances back through the validator and report findings as warnings")

	cli.RegisterModuleRootFlag(cmd)
	return cmd
}

func runVerify(cmd *cobra.Command, args []string, sink *cli.DiagnosticSink) error {
	skipIntegrity, _ := cmd.Flags().GetBool("skip-integrity-check")
	revalidate, _ := cmd.Flags().GetBool("revalidate")

	snapshotPath := args[1]

	if err := cli.CheckSourceOperand("schema file", args[0]); err != nil {
		return err
	}
	if err := cli.CheckOperand("snapshot file", snapshotPath); err != nil {
		return err
	}
	s, err := cli.LoadSchema(cmd, sink, args[0])
	if err != nil {
		return err
	}

	data, err := cli.ReadFile(cmd.Context(), snapshotPath)
	if err != nil {
		return sink.AddSnapshotRead(snapshotPath, fmt.Errorf("read snapshot file: %w", err))
	}

	opts := []snapshot.Option{
		snapshot.WithIntegrityCheck(!skipIntegrity),
		sink.SnapshotWarnings(),
	}
	if revalidate {
		opts = append(opts, snapshot.WithRevalidation(diagnostic.Warning))
	}

	// The exit answers for everything the sink holds, the schema load's warnings among it.
	verifyErr := sink.AddSnapshotRead(snapshotPath, snapshot.Verify(cmd.Context(), data, s, opts...))
	return cli.JoinExitErrors(verifyErr, cli.Exit(cli.ExitForResult(sink.Result())))
}
