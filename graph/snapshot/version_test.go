package snapshot_test

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/schema"
)

func TestReaders_RefuseEveryVersionButTheOneWritten(t *testing.T) {
	t.Parallel()
	doc, s := textDocument(t)
	h, err := snapshot.ReadHeader(t.Context(), strings.NewReader(doc))
	require.NoError(t, err)
	require.Equal(t, 4, h.Version, "the version Marshal writes")

	for _, v := range []int{0, 1, 2, 3, 5, 99} {
		t.Run("v"+strconv.Itoa(v), func(t *testing.T) {
			t.Parallel()
			bad := []byte(editOnce(t, doc, `"version":4`, `"version":`+strconv.Itoa(v)))
			results := map[string]diagnostic.Result{}
			for _, r := range wholeDocumentReaders {
				results[r.name] = r.read(t, bad, s)
			}
			for _, r := range headerReaders {
				h, res := r.read(t, bad)
				assert.Nil(t, h, "%s: the header of a refused document", r.name)
				results[r.name] = res
			}
			for name, res := range results {
				assertOnlyUnsupportedVersion(t, res, v, name)
			}
		})
	}
}

// A version 1 document's body has another shape, and the version alone refuses it.
func TestUnmarshal_RefusesAnOldShapeForItsVersionAlone(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "test")
	doc := fmt.Sprintf(`{"yammm_snapshot":{"version":1,"schema_name":"test","schema_source":"test://test.yammm","schema_hash":%q,"schema_hash_algorithm":1,"integrity_hash":"","features":[]},"types":["Person"],"instances":{"Person":[{"key":["p1"],"properties":{"id":"p1","name":"Alice"},"provenance":null}]},"diagnostics":{"duplicates":[],"unresolved":[{"source_type":"Person","source_key":["p1"],"relation":"EMPLOYER","target_type":"Company","target_key":["c99"],"required":true,"reason":"target_missing"}]}}`, schema.StructuralHash(s))
	loaded, res := loadIssues(t, doc, s)
	assert.True(t, loaded.IsZero(), "a refused document yields no snapshot")
	assertOnlyUnsupportedVersion(t, res, 1, "Unmarshal")
}

func assertOnlyUnsupportedVersion(t *testing.T, res diagnostic.Result, v int, reader string) {
	t.Helper()
	issues := slices.Collect(res.Issues())
	require.Len(t, issues, 1, "%s: %s", reader, res)
	iss := issues[0]
	assert.Equal(t, snapshot.E_SNAPSHOT_UNSUPPORTED_VERSION, iss.Code(), reader)
	assert.Equal(t, diagnostic.Error, iss.Severity(), reader)
	assert.Equal(t, fmt.Sprintf("unsupported snapshot format version %d (supported: 4)", v), iss.Message(), reader)
	got, ok := detailOf(res, snapshot.E_SNAPSHOT_UNSUPPORTED_VERSION, diagnostic.DetailKeyVersion)
	assert.True(t, ok, "%s: no version detail", reader)
	assert.Equal(t, strconv.Itoa(v), got, reader)
}
