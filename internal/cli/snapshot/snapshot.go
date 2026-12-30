// Package snapshot is the yammm snapshot command: save, info, verify and update-metadata.
package snapshot

import (
	"github.com/spf13/cobra"

	"github.com/simon-lentz/yammm/internal/cli"
)

func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "snapshot",
		Short: "Snapshot persistence commands",
		Long:  "Build, inspect, and validate persisted graph snapshots (.ys files).",
		// Without a RunE cobra prints help and exits 0.
		RunE: cli.RequireSubcommand,
		// A mistyped subcommand is reported as unknown, by name.
		Args: cobra.NoArgs,
	}

	cmd.AddCommand(
		newSaveCmd(),
		newInfoCmd(),
		newVerifyCmd(),
		newUpdateMetadataCmd(),
	)

	return cmd
}
