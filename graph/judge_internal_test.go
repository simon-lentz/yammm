package graph

import (
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/instancetest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

// A judge that fails with no issue draws a Fatal E_INTERNAL on the root it was
// given: at the root's place, with the root's type and key.
func TestCheck_ReportsAJudgesPlainErrorOnTheRoot(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), `schema "plain"
type T {
	id String primary
}
type P {
	id String primary
	--> FANS (many) T
	! "few" FANS -> Len <= 9
}
`, "plain.yammm")
	if err != nil {
		t.Fatal(err)
	}
	g := New(s)
	for _, fan := range []string{"a", "b"} {
		root := instancetest.ValidRaw(t, s, "P", instance.RawInstance{
			Properties: map[string]any{"id": "p", "fans": []any{map[string]any{"_target_id": fan}}},
			Provenance: instance.NewProvenance("d.json", path.Root.Key("P").Index(0), location.Span{}),
		})
		if _, err := g.AddOrMerge(t.Context(), root); err != nil {
			t.Fatal(err)
		}
	}
	for id := range g.judges {
		g.judges[id] = judgeTarget{v: instance.NewValidator(s, instance.WithIssueLimit(-1)), name: "P"}
	}
	issues := slices.Collect(diagtest.Failures(t, g.Check(t.Context())).Issues())
	if len(issues) != 1 {
		t.Fatalf("issues = %v, want one", issues)
	}
	is := issues[0]
	if is.Code() != diag.E_INTERNAL || is.Severity() != diag.Fatal || !strings.HasPrefix(is.Message(), `merged root P[["p"]]: `) {
		t.Errorf("issue = %v", is)
	}
	if is.SourceName() != "d.json" || is.Path() != "$.P[0]" {
		t.Errorf("placed at %q %q", is.SourceName(), is.Path())
	}
	if want := []diag.Detail{{Key: diag.DetailKeyType, Value: "P"}, {Key: diag.DetailKeyPK, Value: `["p"]`}}; !slices.Equal(is.Details(), want) {
		t.Errorf("details = %v, want %v", is.Details(), want)
	}
}
