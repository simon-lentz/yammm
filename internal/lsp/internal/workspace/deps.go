package workspace

import (
	"log/slog"

	"github.com/simon-lentz/yammm/location"
)

// depGraph tracks forward and reverse import dependencies between entry files,
// an import named by its identity.
//
// All fields are protected by Workspace.mu (external lock).
// Callers must hold Workspace.mu before calling any method.
type depGraph struct {
	// Forward dependencies: entry URI -> set of imported identities
	importsByEntry map[string]map[location.SourceID]struct{}

	// Reverse dependencies: imported identity -> set of entry URIs that import it
	reverseDeps map[location.SourceID]map[string]struct{}
}

// updateDependencies updates the dependency tracking for an entry file.
// imports holds the identity of every file in the import closure.
// This uses an atomic update algorithm: remove old edges, add new edges, store new set.
//
// Must be called with Workspace.mu held.
func (dg *depGraph) updateDependencies(entryURI string, imports []location.SourceID, logger *slog.Logger) {
	importedIDs := make(map[location.SourceID]struct{}, len(imports))
	for _, id := range imports {
		importedIDs[id] = struct{}{}
	}

	// Step 1: Remove old edges from reverse deps
	if oldImports, ok := dg.importsByEntry[entryURI]; ok {
		for importID := range oldImports {
			if entries, exists := dg.reverseDeps[importID]; exists {
				delete(entries, entryURI)
				// Clean up empty reverse dep entries
				if len(entries) == 0 {
					delete(dg.reverseDeps, importID)
				}
			}
		}
	}

	// Step 2: Add new edges to reverse deps
	for importID := range importedIDs {
		if dg.reverseDeps[importID] == nil {
			dg.reverseDeps[importID] = make(map[string]struct{})
		}
		dg.reverseDeps[importID][entryURI] = struct{}{}
	}

	// Step 3: Store new import set (or delete if empty)
	if len(importedIDs) == 0 {
		delete(dg.importsByEntry, entryURI)
	} else {
		dg.importsByEntry[entryURI] = importedIDs
	}

	logger.Debug(
		"updated dependencies",
		slog.String("entry", entryURI),
		slog.Int("imports", len(importedIDs)),
	)
}

// reverseDependents returns a copy of the set of entry URIs that import
// the source id. Returns nil if there are no dependents.
//
// Must be called with Workspace.mu held (at least RLock).
func (dg *depGraph) reverseDependents(id location.SourceID) map[string]struct{} {
	entries := dg.reverseDeps[id]
	if len(entries) == 0 {
		return nil
	}
	result := make(map[string]struct{}, len(entries))
	for k := range entries {
		result[k] = struct{}{}
	}
	return result
}
