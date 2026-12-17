package snapshot_test

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/simon-lentz/yammm/internal/yammmtest"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
)

// A rule added to one reading surface and not to its twins is the defect these tests catch. They pin
// agreement, not a verdict.

// visibility says which surfaces can see a defect from what they read.
type visibility int

const (
	// fromShape: every surface that holds the whole document sees the defect, so ReadHeader and ScanDir are
	// left out.
	fromShape visibility = iota
	// fromBody: the defect needs the body decoded, so UpdateMetadata does not see it.
	fromBody
)

// spliceAfter inserts text before the document's final brace.
func spliceAfter(t *testing.T, data []byte, text string) []byte {
	t.Helper()
	if !bytes.HasSuffix(data, []byte("}")) {
		t.Fatalf("fixture shape changed; document does not end with a brace")
	}
	out := append([]byte{}, data[:len(data)-1]...)
	out = append(out, text...)
	return append(out, '}')
}

func swapSections(t *testing.T, data []byte) []byte {
	t.Helper()
	is, ie := sectionRange(t, data, "instances")
	ds, de := sectionRange(t, data, "diagnostics")
	out := append([]byte{}, data[:is]...)
	out = append(out, data[ds:de]...)
	out = append(out, data[is:ie]...)
	return append(out, data[de:]...)
}

func TestParity_EverySurfaceAgrees(t *testing.T) {
	ctx := context.Background()
	s := testSchemaWithComposition(t)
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
			out := bytes.Replace(d, []byte(`{"type":1,`), []byte(`{"type":0,`), 1)
			if bytes.Equal(out, d) {
				t.Fatalf("fixture shape changed; no second group to re-point:\n%s", d)
			}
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
			out := bytes.Replace(d, []byte(`{"type":1,"items"`), []byte(`{"type":99,"items"`), 1)
			if bytes.Equal(out, d) {
				t.Fatalf("fixture shape changed; no group row to re-point:\n%s", d)
			}
			return out
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			edited := tc.edit(t, clean)
			if bytes.Equal(edited, clean) {
				t.Fatalf("edit is vacuous: the document is unchanged")
			}

			verdicts := map[string]bool{
				"Load": refusedBy(t, func() diag.Result {
					_, r := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
						return snapshot.Unmarshal(ctx, rehashDocument(t, edited), s, snapshot.WithWarnings(warn))
					})
					return r
				}),
				"Verify": refusedBy(t, func() diag.Result {
					return diagtest.CaptureErr(t, func(warn func(diag.Issue)) error {
						return snapshot.Verify(ctx, rehashDocument(t, edited), s, snapshot.WithWarnings(warn))
					})
				}),
				"Info": refusedBy(t, func() diag.Result {
					_, r := diagtest.Issues(t, func() (*snapshot.Info, error) {
						return snapshot.Stat(ctx, rehashDocument(t, edited))
					})
					return r
				}),
			}
			if tc.seen == fromShape {
				verdicts["UpdateMetadata"] = refusedBy(t, func() diag.Result {
					_, r := diagtest.Issues(t, func() ([]byte, error) {
						return snapshot.UpdateMetadata(ctx, edited, yammmtest.ReplaceMetadata(nil))
					})
					return r
				})
			}

			var accepted []string
			for name, refused := range verdicts {
				if !refused {
					accepted = append(accepted, name)
				}
			}
			if len(accepted) > 0 {
				t.Errorf("surfaces disagree: %v accepted a document the others refuse — a rule reached one path and not its twin", accepted)
			}
		})
	}
}

// Without it the corpus above would pass on a surface that refuses everything.
func TestParity_EverySurfaceAcceptsAWellFormedDocument(t *testing.T) {
	ctx := context.Background()
	s := testSchemaWithComposition(t)
	clean := v3Doc(t)

	if _, err := snapshot.Unmarshal(ctx, rehashDocument(t, clean), s); err != nil {
		t.Errorf("Load refused a well-formed document: %v", err)
	}
	if err := snapshot.Verify(ctx, rehashDocument(t, clean), s); err != nil {
		t.Errorf("Verify refused a well-formed document: %v", err)
	}
	if info, err := snapshot.Stat(ctx, rehashDocument(t, clean)); err != nil || info == nil {
		t.Errorf("Info refused a well-formed document: %v", err)
	}
	if out, err := snapshot.UpdateMetadata(ctx, clean, yammmtest.ReplaceMetadata(map[string]string{"k": "v"})); err != nil || len(out) == 0 {
		t.Errorf("UpdateMetadata refused a well-formed document: %v", err)
	}
	if h, err := snapshot.ReadHeader(ctx, bytes.NewReader(clean)); err != nil || h == nil {
		t.Errorf("ReadHeader refused a well-formed document: %v", err)
	}
}

func refusedBy(t *testing.T, run func() diag.Result) bool {
	t.Helper()
	return diagtest.Err(run()) != nil
}

// unresolvedSchema declares a (many) association, so each source can name several missing targets.
const unresolvedSchema = `schema "tied"

type Person {
	id String primary
	--> EMPLOYERS (many) Company { since Timestamp }
}

type Company {
	id String primary
}
`

// Graph.pending is a map, so each Snapshot call collects the records in a fresh order.
func TestMarshal_IsDeterministicOverUnresolvedRecords(t *testing.T) {
	ctx := context.Background()
	s, err := schema.LoadString(t.Context(), unresolvedSchema, "tied.yammm")
	if err != nil {
		t.Fatalf("load schema: %s", err)
	}
	v := instance.NewValidator(s)

	g := graph.New(s)
	for i := range 40 {
		raw := instance.RawInstance{Properties: map[string]any{
			"id": fmt.Sprintf("p%02d", i),
			"employers": []any{
				map[string]any{"_target_id": fmt.Sprintf("c%02d", i), "since": "2020-01-01T00:00:00Z"},
				map[string]any{"_target_id": fmt.Sprintf("c%02d", i+1), "since": "2021-01-01T00:00:00Z"},
			},
		}}
		valid, err := v.ValidateOne(ctx, "Person", raw)
		if err != nil {
			t.Fatalf("validate p%02d: %s", i, err)
		}
		if err := g.Add(ctx, valid); err != nil {
			t.Fatalf("add p%02d: %s", i, err)
		}
	}

	if n := len(slices.Collect(g.Snapshot().Unresolved())); n != 80 {
		t.Fatalf("fixture is vacuous: %d unresolved records, want 80", n)
	}

	var first []byte
	for round := range 12 {
		data, err := snapshot.Marshal(ctx, g.Snapshot())
		if err != nil {
			t.Fatalf("marshal round %d: %s", round, err)
		}
		if round == 0 {
			first = data
			continue
		}
		if !bytes.Equal(data, first) {
			t.Fatalf("round %d wrote different bytes from round 0: map-iteration order reaches the document", round)
		}
	}
}
