package neo4j

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

// Schema "geo" with Regions__Region and schema "geo__Regions" with Region would both write
// geo__Regions__Region.
func TestShapeFor_RefusesALabelThatDoesNotDecode(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, err := schema.Load(ctx, filepath.Join("testdata", "labelcollide", "entry.yammm"))
	if err != nil {
		t.Fatalf("load: %s", err)
	}

	a := cypher.Config{}
	detect := diagtest.Failures(t, a.CheckIdentifiers(s))
	if !detect.HasCode(cypher.E_NEO4J_INVALID_IDENTIFIER) || !strings.Contains(detect.String(), `schema "geo__Regions"`) {
		t.Errorf("CheckIdentifiers = %v, want schema geo__Regions refused", detect)
	}

	shape, shapeRes := diagtest.Issues(t, func() (*graphShape, error) {
		return shapeFor(a, s)
	})
	if shape != nil {
		t.Errorf("shapeFor built a shape over a refused closure (%d types)", len(shape.types))
	}
	if shapeRes.String() != detect.String() {
		t.Errorf("shapeFor refused with\n%s\nwant CheckIdentifiers' result\n%s", shapeRes, detect)
	}
}

func TestBatchQueries_AClosureWhoseLabelsDoNotDecodeIsRefused(t *testing.T) {
	t.Parallel()
	s, v := loadSchemaAndValidator(t, filepath.Join("labelcollide", "entry.yammm"))
	snap := buildGraphResult(t, s, v, nil)
	a := cypher.Config{}
	for name, call := range map[string]func() (int, error){
		"NodeQueries": func() (int, error) { q, err := NodeQueries(t.Context(), a, snap); return len(q), err },
		"EdgeQueries": func() (int, error) { q, err := EdgeQueries(t.Context(), a, snap); return len(q), err },
	} {
		n, err := call()
		if err == nil || n != 0 {
			t.Fatalf("%s: %d queries, error %v; want none and a refusal", name, n, err)
		}
		re, ok := errors.AsType[*diag.ResultError](err)
		if !ok || !re.Result.HasCode(cypher.E_NEO4J_INVALID_IDENTIFIER) {
			t.Errorf("%s: error %v carries no E_NEO4J_INVALID_IDENTIFIER", name, err)
		}
		if errors.Is(err, ErrUnrepresentable) {
			t.Errorf("%s: error %v is marked ErrUnrepresentable", name, err)
		}
	}
}

func TestGenerators_AClosureWhoseLabelsDoNotDecodeIsRefused(t *testing.T) {
	t.Parallel()

	s, err := schema.Load(t.Context(), filepath.Join("testdata", "labelcollide", "entry.yammm"))
	if err != nil {
		t.Fatalf("load: %s", err)
	}
	constraints, genErr := cypher.Config{}.Constraints(s)
	if constraints != nil || !errors.Is(genErr, cypher.E_NEO4J_INVALID_IDENTIFIER) {
		t.Errorf("Constraints returned %d statements and %s; want none and the refusal", len(constraints), genErr)
	}
	indexes, genErr2 := cypher.Config{}.Indexes(s)
	if indexes != nil || !errors.Is(genErr2, cypher.E_NEO4J_INVALID_IDENTIFIER) {
		t.Errorf("Indexes returned %d statements and %s; want none and the refusal", len(indexes), genErr2)
	}
}
