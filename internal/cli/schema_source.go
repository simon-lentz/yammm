package cli

import (
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/simon-lentz/yammm/schema"
)

// RegisterModuleRootFlag adds --module-root. Every command that loads a schema takes it, so one schema cannot
// load under one command and fail under another.
func RegisterModuleRootFlag(cmd *cobra.Command) {
	cmd.Flags().String("module-root", "", "root directory for module-style imports (default: the nearest ancestor holding a yammm.mod file, which can be empty, else the schema's directory)")
}

// LoadSchema loads the schema file operand path under cmd's --module-root and hands its diagnostics to sink,
// which name the operand as typed. The error carries the exit code the load earns.
func LoadSchema(cmd *cobra.Command, sink *DiagnosticSink, path string) (schema.Schema, error) {
	if err := CheckSourceOperand("schema file", path); err != nil {
		return schema.Schema{}, err
	}
	opts, err := moduleRootOptions(cmd, sink)
	if err != nil {
		return schema.Schema{}, err
	}
	s, loadErr := schema.Load(cmd.Context(), path, opts...)
	// A later failure renders in the wrapper, so the sink learns the load's sources now.
	sink.SetSource(sink.captured, sink.captured.ModuleRoot())
	return s, sink.addSchemaLoad(loadErr)
}

// moduleRootOptions returns the load options for --module-root, the sink's among them. An unset flag gives no
// root option, so the loader finds the root.
func moduleRootOptions(cmd *cobra.Command, sink *DiagnosticSink) ([]schema.Option, error) {
	root, _ := cmd.Flags().GetString("module-root")
	if !cmd.Flags().Changed("module-root") {
		return sink.schemaLoadOptions(), nil
	}
	if err := CheckSourceOperand("module root", root); err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, Runtimef("resolve module root %q: %v", root, err)
	}
	return append(sink.schemaLoadOptions(), schema.WithModuleRoot(abs)), nil
}
