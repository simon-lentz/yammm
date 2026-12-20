package docs_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/internal/moduleroot"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/neo4j"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

const probeSchema = `schema "Probe"

type Document {
  content_hash String primary
  state        String @index
}
`

func loadProbeSchema(t *testing.T, ctx context.Context) schema.Schema {
	t.Helper()
	s, loadErr := schema.LoadString(ctx, probeSchema, "probe.yammm")
	if err := loadErr; err != nil {
		t.Fatalf("loading probe schema: %v", err)
	}
	return s
}

// TestDocumentedInSyncPredicate holds the in-sync test that API.md and adapters.md show.
func TestDocumentedInSyncPredicate(t *testing.T) {
	t.Parallel()
	plan, err := neo4j.Diff(cypher.Config{}, loadProbeSchema(t, t.Context()), nil, nil)
	if err != nil {
		t.Fatalf("planning: %v", err)
	}
	if d := plan.Indexes; len(d.Drift) == 0 && len(d.Create) == 0 && len(d.Drop) == 0 && len(d.Unverified) == 0 {
		t.Error("the in-sync predicate reports an empty database as in sync")
	}
}

func TestDocumentedRemoteIndexSurface(t *testing.T) {
	ri := neo4j.RemoteIndex{
		Name:             "Probe__Document_state_idx",
		Type:             "RANGE",
		EntityType:       "NODE",
		LabelsOrTypes:    []string{"Probe__Document"},
		Properties:       []string{"state"},
		Options:          nil,
		State:            "",
		OwningConstraint: "",
	}

	// A hand-built record reports no state, and must not read as drift.
	if !ri.IsOnline() {
		t.Error("IsOnline is false for an unreported state")
	}
	if _, ok := ri.VectorDimensions(); ok {
		t.Error("VectorDimensions reported a dimension for a range index")
	}
	if _, ok := ri.VectorSimilarity(); ok {
		t.Error("VectorSimilarity reported a function for a range index")
	}
}

// A server that lacks a column refuses the query.
func TestDocumentedIntrospectionQueries(t *testing.T) {
	if got, want := neo4j.ShowConstraints, "SHOW CONSTRAINTS YIELD name, type, entityType, labelsOrTypes, properties, propertyType, createStatement"; got != want {
		t.Errorf("ShowConstraints = %q, documented as %q", got, want)
	}

	indexQuery := neo4j.ShowIndexes
	for _, column := range []string{
		"name", "type", "entityType", "labelsOrTypes",
		"properties", "options", "state", "owningConstraint",
	} {
		if !strings.Contains(indexQuery, column) {
			t.Errorf("ShowIndexes omits the documented column %q: %s", column, indexQuery)
		}
	}
	// A filter on constraint-backing or LOOKUP indexes would hide the rows that block a create.
	if strings.Contains(indexQuery, "WHERE") {
		t.Errorf("ShowIndexes filters the rows API.md documents as every index: %s", indexQuery)
	}
	if strings.Contains(indexQuery, "owningConstraint IS NULL") {
		t.Errorf("ShowIndexes filters out constraint-backing indexes, "+
			"which the documented diff behavior depends on receiving: %s", indexQuery)
	}
}

// TestDocumentedSchemaIdentity pins the hash version and the digest's shape that SPEC.md states.
func TestDocumentedSchemaIdentity(t *testing.T) {
	t.Parallel()
	if schema.StructuralHashVersion != 4 {
		t.Errorf("StructuralHashVersion is %d; the documented value is 4", schema.StructuralHashVersion)
	}
	h := schema.StructuralHash(loadProbeSchema(t, t.Context()))
	hex, ok := strings.CutPrefix(h, "sha256:")
	if !ok || len(hex) != 64 {
		t.Errorf("StructuralHash returned %q; the documented shape is sha256:<64 hex>", h)
	}
}

func TestDocumentedKeyFunctions(t *testing.T) {
	t.Parallel()
	if got := graph.FormatKey("vin-123"); got != `["vin-123"]` {
		t.Errorf("FormatKey returned %q; the documented canonical form is [\"vin-123\"]", got)
	}
	if got := graph.FormatKey("us", 12345); got != `["us",12345]` {
		t.Errorf("FormatKey returned %q; the documented form is [\"us\",12345]", got)
	}
	parts, err := graph.ParseKey(`["us","ca"]`)
	if err != nil {
		t.Fatalf("ParseKey: %v", err)
	}
	if len(parts) != 2 || parts[0] != "us" || parts[1] != "ca" {
		t.Errorf("ParseKey returned %v; the documented round trip is [us ca]", parts)
	}
}

// TestDocumentedModuleRootDiscovery pins what API.md's "Module root discovery" states of a malformed marker,
// and its five origin values.
func TestDocumentedModuleRootDiscovery(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "yammm.mod"), []byte("module example.com/thing\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(dir, "main.yammm")
	if err := os.WriteFile(entry, []byte("schema \"s\"\n\ntype A {\n\tid String primary\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := schema.Load(t.Context(), entry)
	if !errors.Is(err, schema.E_LOAD_MODULE_ROOT_MALFORMED) {
		t.Fatalf("Load under a malformed marker = %v, want E_LOAD_MODULE_ROOT_MALFORMED", err)
	}
	re, _ := errors.AsType[*diag.ResultError](err)
	root, err := location.SourceIDFromPath(dir)
	if err != nil {
		t.Fatal(err)
	}
	if re.Result.Len() == 0 {
		t.Fatal("the load's ResultError holds no issue")
	}
	for issue := range re.Result.Issues() {
		details := map[string]string{}
		for _, d := range issue.Details() {
			details[d.Key] = d.Value
		}
		if got := details[diag.DetailKeyModuleRoot]; got != root.String() {
			t.Errorf("module_root = %q, want the marker's directory %q", got, root)
		}
		if got := details[diag.DetailKeyModuleRootOrigin]; got != diag.ModuleRootDiscovered {
			t.Errorf("module_root_origin = %q, want %q", got, diag.ModuleRootDiscovered)
		}
	}

	for _, origin := range []string{
		diag.ModuleRootExplicit, diag.ModuleRootDiscovered,
		diag.ModuleRootSynthetic, diag.ModuleRootDefault, diag.ModuleRootNone,
	} {
		if origin == "" {
			t.Error("an origin value the section enumerates is empty")
		}
	}
}
