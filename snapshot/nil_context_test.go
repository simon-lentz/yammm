package snapshot_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/snapshot"
)

// ScanDir panics when called, before its sequence runs.
func TestNilArgument_EachPanicNamesTheCall(t *testing.T) {
	t.Parallel()
	s, doc := duplicateEdgeDoc(t)
	loaded, err := snapshot.Unmarshal(t.Context(), doc, s)
	if err != nil {
		t.Fatal(err)
	}
	var nilCtx context.Context
	dir := t.TempDir()
	for want, call := range map[string]func(){
		"snapshot.Unmarshal: nil context":      func() { _, _ = snapshot.Unmarshal(nilCtx, doc, s) },
		"snapshot.Verify: nil context":         func() { _ = snapshot.Verify(nilCtx, doc, s) },
		"snapshot.Marshal: nil context":        func() { _, _ = snapshot.Marshal(nilCtx, loaded) },
		"snapshot.UpdateMetadata: nil context": func() { _, _ = snapshot.UpdateMetadata(nilCtx, doc, yammmtest.ReplaceMetadata(nil)) },
		"snapshot.UpdateMetadata: nil edit":    func() { _, _ = snapshot.UpdateMetadata(t.Context(), nil, nil) },
		"snapshot.Stat: nil context":           func() { _, _ = snapshot.Stat(nilCtx, doc) },
		"snapshot.ReadHeader: nil context":     func() { _, _ = snapshot.ReadHeader(nilCtx, bytes.NewReader(doc)) },
		"snapshot.ScanDir: nil context":        func() { _ = snapshot.ScanDir(nilCtx, dir) },
	} {
		if got := yammmtest.AssertPanics(t, call); got != want {
			t.Errorf("panic = %v, want %q", got, want)
		}
	}
}
