package neo4j

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/schema/cypher"
)

func TestConfig_ShapesUnaffectedByEdition(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "basic.yammm")
	a := cypher.Config{Edition: cypher.Community}

	shape, shapeErr := shapeFor(a, s)
	if err := shapeErr; err != nil {
		t.Fatal(err)
	}
	if _, ok := shape.types[typeID(t, s, "Entity")]; !ok {
		t.Error("shapes should be unaffected by edition")
	}
}

// Every surface that renders a label must render the same one under a labeling option.
func TestConfig_LabelOptionConsistency(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		cfg       cypher.Config
		wantLabel string
	}{
		{"custom separator", cypher.Config{LabelSeparator: "Z"}, "basic_testZEntity"},
		{"custom prefix", cypher.Config{LabelPrefix: "app_"}, "app_basic_test__Entity"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s, v := loadSchemaAndValidator(t, "basic.yammm")
			a := tc.cfg
			ctx := context.Background()

			if got := a.Label(schemaType(t, s, "Entity")); got != tc.wantLabel {
				t.Errorf("Label() = %q; want %q", got, tc.wantLabel)
			}

			stmts, result := constraintStatements(t, a, s)
			if err := diagtest.Err(result); err != nil {
				t.Fatal(err)
			}
			constraintHasLabel := false
			for _, stmt := range stmts {
				if strings.Contains(stmt, tc.wantLabel) {
					constraintHasLabel = true
					break
				}
			}
			if !constraintHasLabel {
				t.Errorf("no constraint contains label %q", tc.wantLabel)
			}

			shape, result := diagtest.Issues(t, func() (*graphShape, error) {
				return shapeFor(a, s)
			})
			if err := diagtest.Err(result); err != nil {
				t.Fatal(err)
			}
			if ns, ok := shape.types[typeID(t, s, "Entity")]; !ok || ns.label != tc.wantLabel {
				t.Errorf("shape label = %q; want %q", shape.types[typeID(t, s, "Entity")].label, tc.wantLabel)
			}

			graphResult := buildGraphResult(t, s, v, map[string][]map[string]any{
				"Entity": {{"id": "e1", "name": "test", "count": int64(1), "active": true, "created_at": "2024-01-01T00:00:00Z"}},
			})
			nodeQueries, err := NodeQueries(ctx, a, graphResult)
			if err != nil {
				t.Fatal(err)
			}
			if len(nodeQueries) != 1 {
				t.Fatalf("expected 1 node query, got %d", len(nodeQueries))
			}
			if !strings.Contains(nodeQueries[0].Statement, "`"+tc.wantLabel+"`") {
				t.Errorf("MERGE statement uses wrong label: %s", nodeQueries[0].Statement)
			}
		})
	}
}

func TestConfig_LabelConsistency(t *testing.T) {
	t.Parallel()
	s, v := loadSchemaAndValidator(t, "multiple_types.yammm")
	a := cypher.Config{}
	ctx := context.Background()
	shape := mustShape(t, a, s)

	structured, genErr := a.Constraints(s)
	if err := genErr; err != nil {
		t.Fatal(err)
	}

	constraintLabels := make(map[string]bool)
	for _, c := range structured {
		constraintLabels[c.LabelOrType] = true
	}

	graphResult := buildGraphResult(t, s, v, map[string][]map[string]any{
		"Widget": {{"id": "w1", "code": "C1"}},
		"Gadget": {{"uid": "g1", "sku": "S1"}},
	})

	nodeQueries, err := NodeQueries(ctx, a, graphResult)
	if err != nil {
		t.Fatal(err)
	}

	for t2 := range s.Types() {
		if t2.IsAbstract() {
			continue
		}
		typeName := t2.Name()

		directLabel := a.Label(t2)

		ns, ok := shape.types[t2.ID()]
		if !ok {
			t.Errorf("type %q missing from shape", typeName)
			continue
		}
		if ns.label != directLabel {
			t.Errorf("type %q: shape.Label=%q != Label()=%q", typeName, ns.label, directLabel)
		}

		if !constraintLabels[directLabel] {
			t.Errorf("type %q: Label()=%q not found in constraint labels", typeName, directLabel)
		}

		mergeFound := false
		for _, nq := range nodeQueries {
			if strings.Contains(nq.Statement, "`"+directLabel+"`") {
				mergeFound = true
				break
			}
		}
		if !mergeFound {
			t.Errorf("type %q: Label()=%q not found in any MERGE statement", typeName, directLabel)
		}
	}
}

func TestConfig_ThreadSafety(t *testing.T) {
	t.Parallel()
	s, v := loadSchemaAndValidator(t, "write_basic.yammm")
	a := cypher.Config{}
	ctx := context.Background()

	graphResult := buildGraphResult(t, s, v, map[string][]map[string]any{
		"Publisher": {{"publisher_id": "iss1", "name": "Test Publisher"}},
		"Book":      {{"publisher_id": "iss1", "book_id": "i1", "title": "Test Book", "by_publisher": map[string]any{"_target_publisher_id": "iss1"}}},
	})

	var wg sync.WaitGroup
	errs := make(chan error, 50)

	for range 10 {
		wg.Go(func() {
			_, result := constraintStatements(t, a, s)
			if err := diagtest.Err(result); err != nil {
				errs <- fmt.Errorf("constraints: %w", err)
			}
		})
		wg.Go(func() {
			_, shapeErr := shapeFor(a, s)
			if err := shapeErr; err != nil {
				errs <- fmt.Errorf("shape: %w", err)
			}
		})
		wg.Go(func() {
			for ty := range s.Types() {
				_ = a.Label(ty)
			}
		})
		wg.Go(func() {
			if _, err := NodeQueries(ctx, a, graphResult); err != nil {
				errs <- fmt.Errorf("batch nodes: %w", err)
			}
		})
		wg.Go(func() {
			if _, err := EdgeQueries(ctx, a, graphResult); err != nil {
				errs <- fmt.Errorf("batch edges: %w", err)
			}
		})
	}

	wg.Wait()
	close(errs)

	for err := range errs {
		t.Errorf("concurrent error: %v", err)
	}
}

func TestQueries_TheConfigDecidesTheLabels(t *testing.T) {
	t.Parallel()
	s, v := loadSchemaAndValidator(t, "write_basic.yammm")
	snap := buildGraphResult(t, s, v, map[string][]map[string]any{
		"Publisher": {{"publisher_id": "iss1", "name": "Test Publisher"}},
		"Book":      {{"publisher_id": "iss1", "book_id": "i1", "title": "Test Book", "by_publisher": map[string]any{"_target_publisher_id": "iss1"}}},
	})
	for _, a := range []cypher.Config{{}, {LabelPrefix: "app_"}, {LabelSeparator: "_x_"}} {
		book, publisher := a.Label(schemaType(t, s, "Book")), a.Label(schemaType(t, s, "Publisher"))
		nodes, err := NodeQueries(t.Context(), a, snap)
		if err != nil {
			t.Fatal(err)
		}
		var written []string
		for _, q := range nodes {
			written = append(written, q.Statement)
		}
		edges, err := EdgeQueries(t.Context(), a, snap)
		if err != nil {
			t.Fatal(err)
		}
		if len(edges) != 1 {
			t.Fatalf("%s: %d edge queries, want 1", book, len(edges))
		}
		all := strings.Join(written, "\n")
		for _, want := range []string{":`" + book + "` ", ":`" + publisher + "` "} {
			if !strings.Contains(all, want) {
				t.Errorf("no node statement writes %q:\n%s", want, all)
			}
		}
		for _, want := range []string{":`" + book + "` ", ":`" + publisher + "` "} {
			if !strings.Contains(edges[0].Statement, want) {
				t.Errorf("the edge statement does not match %q:\n%s", want, edges[0].Statement)
			}
		}
	}
}

func TestBatchQueries_ALabelNoIdentifierHoldsIsRefused(t *testing.T) {
	t.Parallel()
	s, v := loadSchemaAndValidator(t, "write_basic.yammm")
	snap := buildGraphResult(t, s, v, map[string][]map[string]any{
		"Publisher": {{"publisher_id": "iss1", "name": "Test Publisher"}},
	})
	a := cypher.Config{LabelSeparator: "-"}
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
		if !strings.HasPrefix(err.Error(), "label the schema's types: ") {
			t.Errorf("%s: error %q does not name the derivation", name, err)
		}
	}
}
