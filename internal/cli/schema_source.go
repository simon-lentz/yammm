package cli

import (
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/simon-lentz/yammm/internal/hostpath"
	"github.com/simon-lentz/yammm/internal/moduleroot"
	"github.com/simon-lentz/yammm/schema"
)

// RegisterModuleRootFlag adds --module-root. Every command that loads a schema takes it, so one schema cannot
// load under one command and fail under another.
func RegisterModuleRootFlag(cmd *cobra.Command) {
	cmd.Flags().String("module-root", "", "root directory for module-style imports (default: the nearest ancestor holding yammm.mod, else the schema's directory)")
}

// LoadSchema loads the schema file operand path under cmd's --module-root and hands its diagnostics to sink.
// The error carries the exit code the load earns.
func LoadSchema(cmd *cobra.Command, sink *DiagnosticSink, path string) (schema.Schema, error) {
	abs, err := schemaOperand(path)
	if err != nil {
		return schema.Schema{}, err
	}
	root, opts, err := moduleRootOptions(cmd, sink)
	if err != nil {
		return schema.Schema{}, err
	}
	s, loadErr := schema.Load(cmd.Context(), abs, opts...)
	// A later failure renders in the wrapper, so the sink learns the load's sources now.
	sink.SetSource(sink.capturedSources(), diagRootFor(s, root, abs))
	return s, sink.addSchemaLoad(loadErr)
}

// diagRootFor returns the host path rendered locations are relativized against: a completed load's ModuleRoot
// unless it is a synthetic scheme string, else the root the loader would have used ([moduleroot.Resolve]).
func diagRootFor(s schema.Schema, explicitRoot, absSchemaPath string) string {
	if !s.IsZero() {
		if root := s.ModuleRoot(); root != "" && filepath.IsAbs(root) {
			return root
		}
	}
	file := filepath.Clean(absSchemaPath)
	if resolved, err := hostpath.Resolve(absSchemaPath); err == nil {
		file = resolved
	}
	root, _, err := moduleroot.Resolve(explicitRoot, file)
	if err != nil {
		// The load already reported the discovery error.
		root = filepath.Dir(file)
	}
	if resolved, err := hostpath.Resolve(root); err == nil {
		return resolved
	}
	return filepath.Clean(root)
}

// moduleRootOptions returns --module-root as an absolute root and the load options for it, the sink's among
// them. An unset flag yields "" and no root option, so the loader discovers the root.
func moduleRootOptions(cmd *cobra.Command, sink *DiagnosticSink) (string, []schema.Option, error) {
	root, _ := cmd.Flags().GetString("module-root")
	if !cmd.Flags().Changed("module-root") {
		return "", sink.schemaLoadOptions(), nil
	}
	if err := CheckSourceOperand("module root", root); err != nil {
		return "", nil, err
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", nil, Runtimef("resolve module root %q: %v", root, err)
	}
	return abs, append(sink.schemaLoadOptions(), schema.WithModuleRoot(abs)), nil
}

// schemaOperand returns the absolute path of a schema operand, refusing one [CheckSourceOperand] refuses.
// An operand that names a directory keeps its trailing separator, so the loader refuses it.
func schemaOperand(path string) (string, error) {
	if err := CheckSourceOperand("schema file", path); err != nil {
		return "", err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", Runtimef("resolve schema file %q: %v", path, err)
	}
	return hostpath.DirectoryForm(path, abs), nil
}
