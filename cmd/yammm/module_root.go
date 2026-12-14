package main

import (
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/simon-lentz/yammm/cmd/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/hostpath"
	"github.com/simon-lentz/yammm/schema"
)

// Every command that loads a schema takes --module-root, so one schema cannot load under `gen` and fail under
// `validate`.

func registerModuleRootFlag(cmd *cobra.Command) {
	cmd.Flags().String("module-root", "", "root directory for module-style imports (default: the nearest ancestor holding yammm.mod, else the schema's directory)")
}

// moduleRootOptions returns --module-root as an absolute root and the load options for it, the sink's among
// them. An unset flag yields "" and no root option, so the loader discovers the root.
func moduleRootOptions(cmd *cobra.Command, sink *cli.DiagnosticSink) (string, []schema.Option, error) {
	root, _ := cmd.Flags().GetString("module-root")
	if !cmd.Flags().Changed("module-root") {
		return "", sink.SchemaLoadOptions(), nil
	}
	if err := cli.CheckSourceOperand("module root", root); err != nil {
		return "", nil, err
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", nil, cli.Runtimef("resolve module root %q: %v", root, err)
	}
	return abs, append(sink.SchemaLoadOptions(), schema.WithModuleRoot(abs)), nil
}

// schemaOperand returns the absolute path of a schema operand, refusing one [cli.CheckSourceOperand] refuses.
// An operand that names a directory keeps its trailing separator, so the loader refuses it.
func schemaOperand(path string) (string, error) {
	if err := cli.CheckSourceOperand("schema file", path); err != nil {
		return "", err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", cli.Runtimef("resolve schema file %q: %v", path, err)
	}
	return hostpath.DirectoryForm(path, abs), nil
}
