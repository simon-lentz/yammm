package snapshot_test

import (
	"bytes"
	"testing"

	"github.com/simon-lentz/yammm/internal/yammmtest"

	"github.com/simon-lentz/yammm/snapshot"
)

func TestMarshal_WritesNoSchemaSource(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	for _, opts := range [][]snapshot.Option{nil, {snapshot.WithIndent("  ")}} {
		if data := makeSnapshotBytes(ctx, t, opts...); bytes.Contains(data, []byte("schema_source")) {
			t.Errorf("Marshal wrote a schema_source:\n%s", data)
		}
	}
}

// A document an earlier writer wrote carries the member at the same version.
func TestRead_AcceptsTheSchemaSourceAnEarlierWriterWrote(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := testSchema(t)
	data := makeSnapshotBytes(ctx, t)
	legacy := bytes.Replace(data, []byte(`"schema_name":"test",`), []byte(`"schema_name":"test","schema_source":"string://test.yammm",`), 1)
	if bytes.Equal(legacy, data) {
		t.Fatal("fixture shape changed; schema_name not found")
	}
	legacy = rehashDocument(t, legacy)

	if _, err := snapshot.Unmarshal(ctx, legacy, s); err != nil {
		t.Errorf("Unmarshal: %s", err)
	}
	if err := snapshot.Verify(ctx, legacy, s); err != nil {
		t.Errorf("Verify: %s", err)
	}
	if _, err := snapshot.Stat(ctx, legacy); err != nil {
		t.Errorf("Stat: %s", err)
	}
	if _, err := snapshot.ReadHeader(ctx, bytes.NewReader(legacy)); err != nil {
		t.Errorf("ReadHeader: %s", err)
	}
	out, err := snapshot.UpdateMetadata(ctx, legacy, yammmtest.ReplaceMetadata(nil))
	if err != nil {
		t.Fatalf("UpdateMetadata: %s", err)
	}
	if !bytes.Contains(out, []byte(`,"schema_source":"string://test.yammm"},"types":`)) {
		t.Errorf("UpdateMetadata did not keep the schema_source after the declared members:\n%s", out)
	}
}
