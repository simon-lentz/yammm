package workspace

import (
	"log/slog"

	"github.com/simon-lentz/yammm/location"
)

// depGraph tracks the import dependencies between entry files, an import named by its identity. Callers must
// hold Workspace.mu around every method, and the read lock is enough for reverseDependents.
type depGraph struct {
	// importsByEntry maps an entry URI to the identities it imports.
	importsByEntry map[string]map[location.SourceID]struct{}

	// reverseDeps maps an imported identity to the URIs of the entries that import it.
	reverseDeps map[location.SourceID]map[string]struct{}
}

// updateDependencies replaces the dependencies of an entry. imports holds the identity of every file in its
// import closure.
func (dg *depGraph) updateDependencies(entryURI string, imports []location.SourceID, logger *slog.Logger) {
	importedIDs := make(map[location.SourceID]struct{}, len(imports))
	for _, id := range imports {
		importedIDs[id] = struct{}{}
	}

	if oldImports, ok := dg.importsByEntry[entryURI]; ok {
		for importID := range oldImports {
			if entries, exists := dg.reverseDeps[importID]; exists {
				delete(entries, entryURI)
				if len(entries) == 0 {
					delete(dg.reverseDeps, importID)
				}
			}
		}
	}

	for importID := range importedIDs {
		if dg.reverseDeps[importID] == nil {
			dg.reverseDeps[importID] = make(map[string]struct{})
		}
		dg.reverseDeps[importID][entryURI] = struct{}{}
	}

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

// reverseDependents returns a copy of the set of entry URIs that import the source id, or nil when there are
// none.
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
