package snapshot_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/yammmtest"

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

	out, err := snapshot.UpdateMetadata(ctx, data, yammmtest.ReplaceMetadata(map[string]string{"phase": "link"}))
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
			return snapshot.UpdateMetadata(ctx, data, yammmtest.ReplaceMetadata(map[string]string{"phase": "link"}))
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
		return snapshot.UpdateMetadata(ctx, data, yammmtest.ReplaceMetadata(map[string]string{"phase": "link"}))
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
		return snapshot.UpdateMetadata(ctx, data, yammmtest.ReplaceMetadata(map[string]string{"phase": "link"}))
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

	out, err := snapshot.UpdateMetadata(ctx, data, yammmtest.ReplaceMetadata(map[string]string{"phase": "link"}))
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

// The schema name is null, the key of an undeclared member is escaped, and no value is in canonical form.
func TestUpdateMetadata_KeepsEveryOtherHeaderMemberAsWritten(t *testing.T) {
	t.Parallel()
	hash := schema.StructuralHash(testSchema(t))
	const body = `"types":[{"schema":"test","name":"Person"}],"instances":[],"diagnostics":{"duplicates":[],"unresolved":[]}}`
	stated := strings.NewReplacer("HASH", hash, "ALGORITHM", strconv.Itoa(schema.StructuralHashVersion))
	for name, c := range map[string]struct{ in, want string }{
		"compact": {
			in: `{"yammm_snapshot":{"b\u002d1" : {"x": 1.50, "y":[ ]},"attestation":{"values": false,"associations":null},"features":[ ],` +
				`"metadata":{"old":"x"},"a":"<>","integrity_hash":"","schema_hash_algorithm":ALGORITHM,"schema_hash":"HASH","created_at":"2026-01-01T12:00:00.120\u002b02:00","schema_name":null,"version":4},` + body,
			want: `{"yammm_snapshot":{"version":4,"schema_name":null,"schema_hash":"HASH","schema_hash_algorithm":ALGORITHM,"integrity_hash":"","features":[ ],` +
				`"created_at":"2026-01-01T12:00:00.120\u002b02:00","metadata":{"k":"v"},"attestation":{"values": false,"associations":null},"b\u002d1":{"x": 1.50, "y":[ ]},"a":"<>"},` + body,
		},
		"indented": {
			in: "{\n \"yammm_snapshot\": {\n  \"later\": {\n   \"x\": 1\n  },\n  \"version\": 4,\n  \"schema_hash\": \"HASH\",\n  \"schema_hash_algorithm\": ALGORITHM,\n  \"integrity_hash\": \"\",\n  \"features\": []\n }," + body,
			want: "{\n \"yammm_snapshot\": {\n  \"version\": 4,\n  \"schema_hash\": \"HASH\",\n  \"schema_hash_algorithm\": ALGORITHM,\n  \"integrity_hash\": \"\",\n  \"features\": [],\n  \"metadata\": {\n   \"k\": \"v\"\n  }," +
				"\n  \"later\": {\n   \"x\": 1\n  }\n }," + body,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			doc := rehashDocument(t, []byte(stated.Replace(c.in)))
			want := rehashDocument(t, []byte(stated.Replace(c.want)))
			out, err := snapshot.UpdateMetadata(t.Context(), doc, yammmtest.ReplaceMetadata(map[string]string{"k": "v"}))
			if err != nil {
				t.Fatalf("UpdateMetadata: %s", err)
			}
			if !bytes.Equal(out, want) {
				t.Errorf("UpdateMetadata wrote\n%s\nwant\n%s", out, want)
			}
		})
	}
}

func TestUpdateMetadata_GivesTheEditTheMetadataTheHeaderHolds(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	bare := makeSnapshotBytes(ctx, t)
	null := rehashDocument(t, bytes.Replace(bare, []byte(`"features":[]`), []byte(`"features":[],"metadata":null`), 1))
	for name, c := range map[string]struct {
		doc  []byte
		want map[string]string
	}{
		"no metadata":   {bare, map[string]string{}},
		"null metadata": {null, map[string]string{}},
		"two keys":      {makeSnapshotBytes(ctx, t, snapshot.WithMetadata(map[string]string{"a": "1", "b": "2"})), map[string]string{"a": "1", "b": "2"}},
	} {
		var got map[string]string
		out, err := snapshot.UpdateMetadata(ctx, c.doc, func(meta map[string]string) error {
			got = maps.Clone(meta)
			meta["added"] = "yes"
			delete(meta, "a")
			return nil
		})
		if err != nil || got == nil || !maps.Equal(got, c.want) {
			t.Errorf("%s: the edit received %#v beside %v, want %#v", name, got, err, c.want)
			continue
		}
		header, err := snapshot.ReadHeader(ctx, bytes.NewReader(out))
		if err != nil {
			t.Fatalf("%s: ReadHeader: %s", name, err)
		}
		delete(c.want, "a")
		c.want["added"] = "yes"
		if !maps.Equal(header.Metadata, c.want) {
			t.Errorf("%s: the update holds %v, want %v", name, header.Metadata, c.want)
		}
	}
}

func TestUpdateMetadata_ReturnsTheEditsError(t *testing.T) {
	t.Parallel()
	refusal := errors.New("no such phase")
	out, err := snapshot.UpdateMetadata(t.Context(), makeSnapshotBytes(t.Context(), t), func(map[string]string) error { return refusal })
	if out != nil || err != refusal { //nolint:errorlint // the edit's error is returned unwrapped
		t.Errorf("UpdateMetadata = (%d bytes, %v), want (nil, the edit's error)", len(out), err)
	}
}

func TestUpdateMetadata_RunsNoEditOnADocumentItRefuses(t *testing.T) {
	t.Parallel()
	s := testSchema(t)
	signed := headerDoc(t, s, 4, `[]`)
	for name, doc := range map[string][]byte{
		"no JSON":             []byte("x"),
		"an unknown version":  headerDoc(t, s, 5, `[]`),
		"a hash that differs": bytes.Replace(signed, []byte("Alice"), []byte("Alicf"), 1),
	} {
		_, err := snapshot.UpdateMetadata(t.Context(), doc, func(map[string]string) error {
			t.Errorf("%s: the edit ran", name)
			return nil
		})
		if err == nil {
			t.Errorf("%s: the document is accepted", name)
		}
	}
}
