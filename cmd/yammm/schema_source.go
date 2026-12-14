package main

import (
	"path/filepath"

	"github.com/simon-lentz/yammm/internal/hostpath"
	"github.com/simon-lentz/yammm/internal/moduleroot"

	"github.com/simon-lentz/yammm/cmd/yammm/internal/cli"
	"github.com/simon-lentz/yammm/schema"
)

// bindSchemaSource points the sink at a load's sources and root, as soon as the load returns, since a later
// failure renders in the wrapper. explicitRoot is the value of --module-root, which may be empty.
func bindSchemaSource(sink *cli.DiagnosticSink, s schema.Schema, explicitRoot, absSchemaPath string) {
	sink.SetSource(sink.CapturedSources(), diagRootFor(s, explicitRoot, absSchemaPath))
}

// reportSchemaLoad hands a schema load's diagnostics to the sink and returns the exit they earn. The sink
// holds a successful load's warnings, so the caller renders none.
func reportSchemaLoad(sink *cli.DiagnosticSink, s schema.Schema, explicitRoot, absSchemaPath string, err error) error {
	bindSchemaSource(sink, s, explicitRoot, absSchemaPath)
	return sink.AddSchemaLoad(err)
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
