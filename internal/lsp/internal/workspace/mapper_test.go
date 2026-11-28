package workspace

import (
	"testing"

	"github.com/simon-lentz/yammm/internal/lsp/internal/protocol"

	"github.com/simon-lentz/yammm/internal/lsp/internal/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/internal/docstate"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestMapper() uriMapper {
	return uriMapper{
		publishedByEntry: make(map[string]map[string]struct{}),
	}
}

func TestMapper_clearEntryPublications(t *testing.T) {
	t.Parallel()
	m := newTestMapper()

	entryURI := "file:///entry.yammm"
	pubURIs := map[string]struct{}{
		"file:///a.yammm": {},
		"file:///b.yammm": {},
	}
	m.publishedByEntry[entryURI] = pubURIs

	result := m.clearEntryPublications(entryURI)

	assert.Equal(t, pubURIs, result)
	_, exists := m.publishedByEntry[entryURI]
	assert.False(t, exists, "entry should be removed from publishedByEntry")
}

func TestMapper_clearEntryPublications_noPriorPublications(t *testing.T) {
	t.Parallel()
	m := newTestMapper()

	result := m.clearEntryPublications("file:///nonexistent.yammm")
	assert.Nil(t, result)
}

func TestMapper_uriStillPublishedByOthers(t *testing.T) {
	t.Parallel()
	m := newTestMapper()

	m.publishedByEntry["file:///entry1.yammm"] = map[string]struct{}{
		"file:///shared.yammm": {},
	}
	m.publishedByEntry["file:///entry2.yammm"] = map[string]struct{}{
		"file:///shared.yammm": {},
	}

	assert.True(t, m.uriStillPublishedByOthers("file:///shared.yammm"))
	assert.False(t, m.uriStillPublishedByOthers("file:///unique.yammm"))
}

func TestMapper_uriStillPublishedByOthers_empty(t *testing.T) {
	t.Parallel()
	m := newTestMapper()
	assert.False(t, m.uriStillPublishedByOthers("file:///any.yammm"))
}

func TestMapper_computePublicationPlan_groupsDiagsByURI(t *testing.T) {
	t.Parallel()
	m := newTestMapper()

	entryURI := "file:///entry.yammm"
	snapshot := &analysis.Snapshot{
		LSPDiagnostics: []analysis.URIDiagnostic{
			{URI: "file:///a.yammm", Diagnostic: protocol.Diagnostic{Message: "err1"}},
			{URI: "file:///a.yammm", Diagnostic: protocol.Diagnostic{Message: "err2"}},
			{URI: "file:///b.yammm", Diagnostic: protocol.Diagnostic{Message: "err3"}},
		},
	}

	open := map[string]*docstate.Document{
		"file:///a.yammm": {URI: "file:///a.yammm", Version: 1},
		"file:///b.yammm": {URI: "file:///b.yammm", Version: 1},
	}

	diagsByURI, staleURIs, versionsByURI := m.computePublicationPlan(entryURI, snapshot, open)

	assert.Len(t, diagsByURI["file:///a.yammm"], 2)
	assert.Len(t, diagsByURI["file:///b.yammm"], 1)
	assert.Empty(t, staleURIs)
	assert.NotNil(t, versionsByURI["file:///a.yammm"])
	assert.NotNil(t, versionsByURI["file:///b.yammm"])
}

func TestMapper_computePublicationPlan_tracksStaleURIs(t *testing.T) {
	t.Parallel()
	m := newTestMapper()

	entryURI := "file:///entry.yammm"

	// First publication includes a.yammm and b.yammm
	m.publishedByEntry[entryURI] = map[string]struct{}{
		"file:///a.yammm": {},
		"file:///b.yammm": {},
	}

	// Second publication only includes a.yammm
	snapshot := &analysis.Snapshot{
		LSPDiagnostics: []analysis.URIDiagnostic{
			{URI: "file:///a.yammm", Diagnostic: protocol.Diagnostic{Message: "err1"}},
		},
	}

	open := map[string]*docstate.Document{
		"file:///a.yammm": {URI: "file:///a.yammm", Version: 1},
		"file:///b.yammm": {URI: "file:///b.yammm", Version: 1},
	}

	_, staleURIs, versionsByURI := m.computePublicationPlan(entryURI, snapshot, open)

	assert.Contains(t, staleURIs, "file:///b.yammm")
	assert.NotNil(t, versionsByURI["file:///b.yammm"], "stale URI should include version")
}

func TestMapper_computePublicationPlan_keepsRelatedInfoAsAnalysed(t *testing.T) {
	t.Parallel()
	m := newTestMapper()

	entryURI := "file:///entry.yammm"
	snapshot := &analysis.Snapshot{
		LSPDiagnostics: []analysis.URIDiagnostic{
			{
				URI: "file:///a.yammm",
				Diagnostic: protocol.Diagnostic{
					Message: "err with related",
					RelatedInformation: []protocol.DiagnosticRelatedInformation{
						{
							Location: protocol.Location{
								URI:   "file:///b.yammm",
								Range: protocol.Range{},
							},
							Message: "related here",
						},
					},
				},
			},
		},
	}

	open := map[string]*docstate.Document{
		"file:///a.yammm": {URI: "file:///a.yammm", Version: 1},
		"file:///b.yammm": {URI: "file:///b.yammm", Version: 1},
	}

	diagsByURI, _, _ := m.computePublicationPlan(entryURI, snapshot, open)

	diags := diagsByURI["file:///a.yammm"]
	require.Len(t, diags, 1)
	require.Len(t, diags[0].RelatedInformation, 1)
	assert.Equal(t, "file:///b.yammm", diags[0].RelatedInformation[0].Location.URI)
}
