package snapshot_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
)

// headerDoc returns a signed document whose header carries the given version and features literal.
func headerDoc(t *testing.T, s schema.Schema, version int, featuresJSON string) []byte {
	t.Helper()
	return rehashDocument(t, fmt.Appendf(nil,
		`{"yammm_snapshot":{"version":%d,"schema_name":"test","schema_hash":%q,"schema_hash_algorithm":%d,"integrity_hash":"","features":%s},"types":[{"schema":"test","name":"Person"}],"instances":[{"type":0,"items":[{"key":["p1"],"properties":{"id":"p1","name":"Alice"},"provenance":null}]}],"diagnostics":{"duplicates":[],"unresolved":[]}}`,
		version, schema.StructuralHash(s), schema.StructuralHashVersion, featuresJSON))
}

func headerVersion(t *testing.T, data []byte) int {
	t.Helper()
	var doc struct {
		Header struct {
			Version int `json:"version"`
		} `json:"yammm_snapshot"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("unmarshal output document: %v", err)
	}
	return doc.Header.Version
}

// A body written under another version must not be relabelled.
func TestUpdateMetadata_PreservesInputVersion(t *testing.T) {
	ctx := context.Background()
	s := testSchema(t)

	data := headerDoc(t, s, 4, `[]`)

	out, err := snapshot.UpdateMetadata(ctx, data, map[string]string{"phase": "link"})
	if err != nil {
		t.Fatalf("UpdateMetadata on a readable document: %v", err)
	}
	if got := headerVersion(t, out); got != 4 {
		t.Errorf("output version = %d, want 4 — the fast path must write the version it read", got)
	}
}

// decodeHeader returns a nil error for an out-of-range version and puts the refusal in its collector.
func TestUpdateMetadata_RefusesUnsupportedVersion(t *testing.T) {
	ctx := context.Background()
	s := testSchema(t)

	for _, version := range []int{2, 99} {
		data := headerDoc(t, s, version, `[]`)
		_, res := diagtest.Issues(t, func() ([]byte, error) {
			return snapshot.UpdateMetadata(ctx, data, map[string]string{"phase": "link"})
		})
		if diagtest.Err(res) == nil {
			t.Fatalf("UpdateMetadata accepted version %d", version)
		}
		if !hasCode(res, diag.E_SNAPSHOT_UNSUPPORTED_VERSION) {
			t.Errorf("version %d: want %s, got %v", version, diag.E_SNAPSHOT_UNSUPPORTED_VERSION, res)
		}
	}
}

func TestUpdateMetadata_RefusesNullFeatures(t *testing.T) {
	ctx := context.Background()
	s := testSchema(t)
	data := headerDoc(t, s, 4, `null`)

	_, res := diagtest.Issues(t, func() ([]byte, error) {
		return snapshot.UpdateMetadata(ctx, data, map[string]string{"phase": "link"})
	})
	if diagtest.Err(res) == nil {
		t.Fatal("UpdateMetadata accepted a null features field")
	}
	if !hasCode(res, diag.E_SNAPSHOT_MALFORMED) {
		t.Errorf("want %s, got %v", diag.E_SNAPSHOT_MALFORMED, res)
	}
}

func TestUpdateMetadata_RefusesUnrecognizedFeature(t *testing.T) {
	ctx := context.Background()
	s := testSchema(t)
	data := headerDoc(t, s, 4, `["nonexistent_feature"]`)

	_, res := diagtest.Issues(t, func() ([]byte, error) {
		return snapshot.UpdateMetadata(ctx, data, map[string]string{"phase": "link"})
	})
	if diagtest.Err(res) == nil {
		t.Fatal("UpdateMetadata accepted an unrecognized feature")
	}
	if !hasCode(res, diag.E_SNAPSHOT_UNSUPPORTED_FEATURE) {
		t.Errorf("want %s, got %v", diag.E_SNAPSHOT_UNSUPPORTED_FEATURE, res)
	}
}

func TestUpdateMetadata_RefusesUnknownHashAlgorithm(t *testing.T) {
	// UpdateMetadata signs a body it does not read, so it refuses a schema hash it cannot check. A
	// header-only read stays classifiable.
	ctx := context.Background()
	s := testSchema(t)
	data := fmt.Appendf(nil,
		`{"yammm_snapshot":{"version":4,"schema_name":"test","schema_hash":%q,"schema_hash_algorithm":99,"integrity_hash":"","features":[]},"types":[{"schema":"test","name":"Person"}],"instances":[{"type":0,"items":[{"key":["p1"],"properties":{"id":"p1","name":"Alice"},"provenance":null}]}],"diagnostics":{"duplicates":[],"unresolved":[]}}`,
		schema.StructuralHash(s))

	out, err := snapshot.UpdateMetadata(ctx, data, map[string]string{"phase": "link"})
	if !errors.Is(err, diag.E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM) || err == nil {
		t.Errorf("an unrecognized hash algorithm must refuse the relabel with an Error: %v", err)
	}
	if out != nil {
		t.Error("a refused relabel returned output bytes")
	}

	header, readErr := snapshot.ReadHeader(ctx, bytes.NewReader(data))
	if readErr != nil {
		t.Errorf("a header-only read must stay classifiable: %v", readErr)
	}
	if header == nil || header.SchemaHashMatches(s) {
		t.Error("a header under an unknown algorithm must not match any schema")
	}
}
