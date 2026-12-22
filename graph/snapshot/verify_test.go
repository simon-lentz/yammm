package snapshot_test

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

// visibility says which surfaces can see a defect from what they read.
type visibility int

const (
	// fromShape: every surface that holds the whole document sees the defect, so ReadHeader and ScanDir are
	// left out.
	fromShape visibility = iota
	// fromBody: the defect needs the body decoded, so UpdateMetadata does not see it.
	fromBody
)

func swapSections(t *testing.T, data []byte) []byte {
	t.Helper()
	is, ie := sectionRange(t, data, "instances")
	ds, de := sectionRange(t, data, "diagnostics")
	out := append([]byte{}, data[:is]...)
	out = append(out, data[ds:de]...)
	out = append(out, data[is:ie]...)
	return append(out, data[de:]...)
}

// A rule added to one reading surface and not to its twins fails here.
func TestParity_EverySurfaceAgrees(t *testing.T) {
	s := loadSchema(t, "test_comp")
	clean := v3Doc(t)

	cases := []struct {
		name string
		seen visibility
		edit func(*testing.T, []byte) []byte
	}{
		{"instances absent", fromShape, func(t *testing.T, d []byte) []byte {
			t.Helper()
			return dropSection(t, d, "instances")
		}},
		{"instances null", fromShape, func(t *testing.T, d []byte) []byte {
			t.Helper()
			return nullSection(t, d, "instances")
		}},
		{"diagnostics absent", fromShape, func(t *testing.T, d []byte) []byte {
			t.Helper()
			return dropSection(t, d, "diagnostics")
		}},
		{"diagnostics null", fromShape, func(t *testing.T, d []byte) []byte {
			t.Helper()
			return nullSection(t, d, "diagnostics")
		}},
		{"sections out of order", fromShape, swapSections},
		{"instances key repeated", fromShape, func(t *testing.T, d []byte) []byte {
			t.Helper()
			is, ie := sectionRange(t, d, "instances")
			return spliceAfter(t, d, string(d[is:ie]))
		}},
		{"a fifth top-level key", fromShape, func(t *testing.T, d []byte) []byte {
			t.Helper()
			return spliceAfter(t, d, `,"extra":1`)
		}},
		{"two groups claim one row", fromBody, func(t *testing.T, d []byte) []byte {
			t.Helper()
			out := editOnce(t, d, `{"type":1,"items"`, `{"type":0,"items"`)
			return out
		}},
		{"missing only the final brace", fromShape, func(t *testing.T, d []byte) []byte {
			t.Helper()
			return d[:len(d)-1]
		}},
		{"truncated mid-body", fromShape, func(t *testing.T, d []byte) []byte {
			t.Helper()
			// json.Decoder.More reports false at end of input too, so a scan of the keys alone misses a
			// truncation.
			return d[:len(d)-24]
		}},
		{"trailing bytes after the object", fromShape, func(t *testing.T, d []byte) []byte {
			t.Helper()
			return append(append([]byte{}, d...), []byte(`{"second":1}`)...)
		}},
		{"a group row out of range", fromBody, func(t *testing.T, d []byte) []byte {
			t.Helper()
			out := editOnce(t, d, `{"type":1,"items"`, `{"type":99,"items"`)
			return out
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			edited := tc.edit(t, clean)
			require.NotEqual(t, string(clean), string(edited), "edit is vacuous: the document is unchanged")

			doc := rehashDocument(t, edited)
			_, load := loadIssues(t, doc, s)
			_, stat := statIssues(t, doc)
			results := map[string]diagnostic.Result{"Load": load, "Verify": verifyIssues(t, doc, s), "Stat": stat}
			if tc.seen == fromShape {
				_, results["UpdateMetadata"] = updateIssues(t, edited, yammmtest.ReplaceMetadata(nil))
			}
			for surface, res := range results {
				assert.NotZero(t, failureCount(res), "%s accepted the document", surface)
			}
		})
	}
}

// Without it the corpus above would pass on a surface that refuses everything.
func TestParity_EverySurfaceAcceptsAWellFormedDocument(t *testing.T) {
	ctx := t.Context()
	s := loadSchema(t, "test_comp")
	clean := v3Doc(t)

	_, err := snapshot.Unmarshal(ctx, rehashDocument(t, clean), s)
	assert.NoError(t, err)
	assert.NoError(t, snapshot.Verify(ctx, rehashDocument(t, clean), s))
	info, err := snapshot.Stat(ctx, rehashDocument(t, clean))
	require.NoError(t, err)
	assert.NotEmpty(t, info)
	out, err := snapshot.UpdateMetadata(ctx, clean, yammmtest.ReplaceMetadata(map[string]string{"k": "v"}))
	require.NoError(t, err)
	assert.NotEmpty(t, out)
	header, err := snapshot.ReadHeader(ctx, bytes.NewReader(clean))
	require.NoError(t, err)
	assert.NotEmpty(t, header)
}
