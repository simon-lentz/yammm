package snapshot_test

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/simon-lentz/yammm/snapshot"
)

// The indent is written between JSON tokens, so a non-whitespace one produces a document that is not JSON.
func TestWriter_RefusesNonWhitespaceIndent(t *testing.T) {
	t.Parallel()
	s, data := attWireFixture(t)
	snap, err := snapshot.Unmarshal(t.Context(), data, s)
	if err != nil {
		t.Fatalf("load fixture: %s", err)
	}

	// A vertical tab, a form feed and a no-break space are whitespace to Go and not to JSON.
	for _, bad := range []string{"xx", "\v", "\f", "\u00a0", " x", "\tx\t"} {
		out, err := snapshot.Marshal(t.Context(), snap, snapshot.WithIndent(bad))
		want := fmt.Sprintf("snapshot.Marshal: WithIndent(%q): want JSON white space: spaces, tabs, line feeds and carriage returns", bad)
		if err == nil || err.Error() != want {
			t.Errorf("Marshal given the indent %q returned %d bytes and %v; want %q", bad, len(out), err, want)
		}
		if out != nil {
			t.Errorf("Marshal returned bytes alongside its refusal of %q", bad)
		}
	}

	for _, ok := range []string{"", "  ", "\t", "\n", "\r\n"} {
		got, err := snapshot.Marshal(t.Context(), snap, snapshot.WithIndent(ok))
		if err != nil {
			t.Errorf("indent %q refused: %s", ok, err)
			continue
		}
		if !json.Valid(got) {
			t.Errorf("indent %q produced invalid JSON", ok)
		}
	}
}
