package neo4j

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/simon-lentz/yammm/internal/schematest"

	"github.com/neo4j/neo4j-go-driver/v6/neo4j/dbtype"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

func TestNodeQueries_DerivedPerType(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}
	s, v := loadSchemaAndValidator(t, "writeonce.yammm")
	shape := mustShape(t, a, s)

	graphResult := buildGraphResult(t, s, v, map[string][]map[string]any{
		"Entity": {{"id": "e1", "name": "n", "origin": "src", "first_seen": "2024-01-01T00:00:00Z"}},
		"Plain":  {{"id": "p1", "name": "n"}},
	})

	queries, err := NodeQueries(context.Background(), a, graphResult)
	if err != nil {
		t.Fatal(err)
	}

	byType := map[string]NodeQuery{}
	for _, q := range queries {
		if q.Kind != NodeMerge {
			continue
		}
		switch {
		case strings.Contains(q.Statement, "wo_test__Entity"):
			byType["Entity"] = q
		case strings.Contains(q.Statement, "wo_test__Plain"):
			byType["Plain"] = q
		}
	}
	entityQ, ok := byType["Entity"]
	if !ok {
		t.Fatal("no Entity query")
	}
	plainQ, ok := byType["Plain"]
	if !ok {
		t.Fatal("no Plain query")
	}

	entityNS := shape.types[typeID(t, s, "Entity")]
	if want := buildBatchNodeMergeQuery(entityNS.label, entityNS.primaryKeys, immutableKeys); entityQ.Statement != want {
		t.Errorf("Entity statement = %q; want immutable split %q", entityQ.Statement, want)
	}
	plainNS := shape.types[typeID(t, s, "Plain")]
	if want := buildBatchNodeMergeQuery(plainNS.label, plainNS.primaryKeys, mutableKeys); plainQ.Statement != want {
		t.Errorf("Plain statement = %q; want mutable %q", plainQ.Statement, want)
	}

	for _, row := range entityQ.Params["rows"].([]map[string]any) {
		up, ok := row["update_props"].(map[string]any)
		if !ok {
			t.Fatal("Entity row missing update_props")
		}
		for _, k := range []string{"first_seen", "origin"} {
			if _, has := up[k]; has {
				t.Errorf("Entity update_props should exclude derived key %q", k)
			}
		}
	}
	for _, row := range plainQ.Params["rows"].([]map[string]any) {
		if _, has := row["update_props"]; has {
			t.Error("Plain row should have no update_props")
		}
	}
}

func TestNodeQueries_SingleType(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}
	s, v := loadSchemaAndValidator(t, "basic.yammm")
	shape := mustShape(t, a, s)

	graphResult := buildGraphResult(t, s, v, map[string][]map[string]any{
		"Entity": {
			{"id": "e1", "name": "a", "count": int64(1), "active": true, "created_at": "2024-01-01T00:00:00Z"},
			{"id": "e2", "name": "b", "count": int64(2), "active": false, "created_at": "2024-01-02T00:00:00Z"},
		},
	})

	queries, err := NodeQueries(context.Background(), a, graphResult)
	if err != nil {
		t.Fatal(err)
	}

	if len(queries) != 1 {
		t.Fatalf("expected 1 query, got %d", len(queries))
	}

	q := queries[0]
	ns := shape.types[typeID(t, s, "Entity")]
	if want := buildBatchNodeMergeQuery(ns.label, ns.primaryKeys, mutableKeys); q.Statement != want {
		t.Errorf("Statement = %q; want builder output %q", q.Statement, want)
	}
	rows, ok := q.Params["rows"].([]map[string]any)
	if !ok {
		t.Fatal("rows should be []map[string]any")
	}
	if len(rows) != 2 {
		t.Errorf("expected 2 rows, got %d", len(rows))
	}
}

func TestNodeQueries_Chunking(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}
	s, v := loadSchemaAndValidator(t, "basic.yammm")

	var instances []map[string]any
	for i := range 5 {
		instances = append(instances, map[string]any{
			"id": fmt.Sprintf("e%d", i), "name": "n", "count": int64(1),
			"active": true, "created_at": "2024-01-01T00:00:00Z",
		})
	}

	graphResult := buildGraphResult(t, s, v, map[string][]map[string]any{
		"Entity": instances,
	})

	queries, err := NodeQueries(context.Background(), a, graphResult, WithNodeChunkSize(2))
	if err != nil {
		t.Fatal(err)
	}

	if len(queries) != 3 {
		t.Errorf("expected 3 queries for 5 instances with chunk size 2, got %d", len(queries))
	}
}

func TestEdgeQueries_GroupBySignature(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}
	s, v := loadSchemaAndValidator(t, "write_basic.yammm")

	graphResult := buildGraphResult(t, s, v, map[string][]map[string]any{
		"Publisher": {
			{"publisher_id": "iss1", "name": "Publisher 1"},
			{"publisher_id": "iss2", "name": "Publisher 2"},
		},
		"Book": {
			{"publisher_id": "iss1", "book_id": "i1", "title": "Book 1", "by_publisher": map[string]any{"_target_publisher_id": "iss1"}},
			{"publisher_id": "iss2", "book_id": "i2", "title": "Book 2", "by_publisher": map[string]any{"_target_publisher_id": "iss2"}},
		},
	})

	queries, err := EdgeQueries(context.Background(), a, graphResult)
	if err != nil {
		t.Fatal(err)
	}

	// Both edges share one signature, so they group into one query.
	if len(queries) != 1 {
		t.Fatalf("expected 1 batch query for one signature, got %d", len(queries))
	}
	q := queries[0]
	if q.RelationType != "BY_PUBLISHER" {
		t.Errorf("RelationType = %q; want BY_PUBLISHER", q.RelationType)
	}
	rows, ok := q.Params["rows"].([]map[string]any)
	if !ok {
		t.Fatal("rows should be []map[string]any")
	}
	if len(rows) != 2 {
		t.Errorf("expected 2 rows (one per edge), got %d", len(rows))
	}
}

func TestEdgeQueries_Chunking(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}
	s, v := loadSchemaAndValidator(t, "write_basic.yammm")

	var publishers []map[string]any
	var issues []map[string]any
	for i := range 5 {
		publisherID := fmt.Sprintf("iss%d", i)
		publishers = append(publishers, map[string]any{"publisher_id": publisherID, "name": fmt.Sprintf("I%d", i)})
		issues = append(issues, map[string]any{
			"publisher_id": publisherID, "book_id": fmt.Sprintf("i%d", i),
			"title": fmt.Sprintf("T%d", i), "by_publisher": map[string]any{"_target_publisher_id": publisherID},
		})
	}

	graphResult := buildGraphResult(t, s, v, map[string][]map[string]any{
		"Publisher": publishers,
		"Book":      issues,
	})

	if totalEdges := len(slices.Collect(graphResult.Edges())); totalEdges != 5 {
		t.Fatalf("fixture should produce 5 edges, got %d", totalEdges)
	}

	queries, err := EdgeQueries(context.Background(), a, graphResult, WithEdgeChunkSize(2))
	if err != nil {
		t.Fatal(err)
	}

	if len(queries) != 3 {
		t.Fatalf("expected 3 chunked queries for 5 edges with chunk size 2, got %d", len(queries))
	}
	wantRows := []int{2, 2, 1}
	total := 0
	for i, q := range queries {
		if q.RelationType != "BY_PUBLISHER" {
			t.Errorf("query %d RelationType = %q; want BY_PUBLISHER", i, q.RelationType)
		}
		rows, ok := q.Params["rows"].([]map[string]any)
		if !ok {
			t.Fatalf("query %d rows missing or wrong type", i)
		}
		if len(rows) != wantRows[i] {
			t.Errorf("query %d rows = %d; want %d", i, len(rows), wantRows[i])
		}
		total += len(rows)
	}
	if total != 5 {
		t.Errorf("total rows across chunks = %d; want 5 (one per edge)", total)
	}
}

func TestNodeQueries_PropertyCoercion(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		fixture   string
		instance  map[string]any
		wantTypes map[string]string
	}{
		{
			name:    "scalars",
			fixture: "basic.yammm",
			instance: map[string]any{
				"id": "e1", "name": "test", "count": int64(42), "active": true,
				"created_at": "2024-01-01T00:00:00Z",
				"birth_date": "2024-06-15",
				"score":      int64(42), // int under a Float
			},
			wantTypes: map[string]string{
				"id":         "string",
				"count":      "int64",
				"active":     "bool",
				"created_at": "time.Time",
				"birth_date": "dbtype.Date",
				"score":      "float64",
			},
		},
		{
			name:    "lists",
			fixture: "list_properties.yammm",
			instance: map[string]any{
				"id": "e1", "name": "test", "active": true,
				"tags":   []any{"a", "b"},
				"scores": []any{int64(1), int64(2)},
				"times":  []any{"2024-01-01T00:00:00Z", "2024-06-15T12:30:00Z"},
				"dates":  []any{"2024-01-01", "2024-06-15"},
			},
			wantTypes: map[string]string{
				"tags":   "[]string",
				"scores": "[]int64",
				"times":  "[]time.Time",
				"dates":  "[]dbtype.Date",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			a := cypher.Config{}
			s, v := loadSchemaAndValidator(t, tc.fixture)

			graphResult := buildGraphResult(t, s, v, map[string][]map[string]any{
				"Entity": {tc.instance},
			})

			queries, err := NodeQueries(context.Background(), a, graphResult)
			if err != nil {
				t.Fatal(err)
			}
			if len(queries) != 1 {
				t.Fatalf("expected 1 query, got %d", len(queries))
			}

			rows := queries[0].Params["rows"].([]map[string]any)
			props := rows[0]["props"].(map[string]any)
			for prop, wantType := range tc.wantTypes {
				got, ok := props[prop]
				if !ok {
					t.Errorf("prop %q missing from row props", prop)
					continue
				}
				if gotType := reflect.TypeOf(got).String(); gotType != wantType {
					t.Errorf("prop %q coerced to %s; want %s", prop, gotType, wantType)
				}
			}
			if tc.name == "scalars" {
				if f, _ := props["score"].(float64); f != 42.0 {
					t.Errorf("score = %v; want 42.0 preserved through int→Float repair", props["score"])
				}
			}
		})
	}
}

func TestCoerceSlice_DateStringElements(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "list_properties.yammm")
	st, ok := s.Type("Entity")
	if !ok {
		t.Fatal("Entity not found")
	}
	prop, ok := st.Property("dates")
	if !ok {
		t.Fatal("dates property not found")
	}

	raw := []any{"2024-01-01", "2024-06-15"}
	result, err := coerceSlice(raw, prop.Constraint())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out, ok := result.([]dbtype.Date)
	if !ok {
		t.Fatalf("expected []dbtype.Date, got %T", result)
	}
	if len(out) != 2 {
		t.Fatalf("length = %d; want 2", len(out))
	}
	expected0 := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	expected1 := time.Date(2024, 6, 15, 0, 0, 0, 0, time.UTC)
	if !time.Time(out[0]).Equal(expected0) {
		t.Errorf("out[0] = %v; want %v", out[0], expected0)
	}
	if !time.Time(out[1]).Equal(expected1) {
		t.Errorf("out[1] = %v; want %v", out[1], expected1)
	}
}

func TestCoerceSlice_TimestampStringElements(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "list_properties.yammm")
	st, ok := s.Type("Entity")
	if !ok {
		t.Fatal("Entity not found")
	}
	prop, ok := st.Property("times")
	if !ok {
		t.Fatal("times property not found")
	}

	raw := []any{"2024-01-01T00:00:00Z", "2024-06-15T12:30:00Z"}
	result, err := coerceSlice(raw, prop.Constraint())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out, ok := result.([]time.Time)
	if !ok {
		t.Fatalf("expected []time.Time, got %T", result)
	}
	if len(out) != 2 {
		t.Fatalf("length = %d; want 2", len(out))
	}
}

func TestCoerceSlice_TemporalParseFailure(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "list_properties.yammm")
	st, ok := s.Type("Entity")
	if !ok {
		t.Fatal("Entity not found")
	}

	t.Run("DateParseFailure", func(t *testing.T) {
		t.Parallel()
		prop, ok := st.Property("dates")
		if !ok {
			t.Fatal("dates property not found")
		}
		raw := []any{"not-a-date", "also-not"}
		if _, err := coerceSlice(raw, prop.Constraint()); err == nil {
			t.Error("expected an error on unparseable Date elements, got nil")
		}
	})

	t.Run("TimestampParseFailure", func(t *testing.T) {
		t.Parallel()
		prop, ok := st.Property("times")
		if !ok {
			t.Fatal("times property not found")
		}
		raw := []any{"not-a-timestamp", "also-not"}
		if _, err := coerceSlice(raw, prop.Constraint()); err == nil {
			t.Error("expected an error on unparseable Timestamp elements, got nil")
		}
	})
}

func TestCoerceSlice_ListValueUnderScalarConstraintErrors(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "basic.yammm")
	st, ok := s.Type("Entity")
	if !ok {
		t.Fatal("Entity not found")
	}
	prop, ok := st.Property("score")
	if !ok {
		t.Fatal("score property not found")
	}
	if _, err := coerceSlice([]any{int64(1), int64(2)}, prop.Constraint()); err == nil {
		t.Error("expected an error for a []any under a scalar constraint, got nil")
	}
}

func TestCoerceSlice_AliasedElementCoercesAsItsResolvedKind(t *testing.T) {
	t.Parallel()
	// Read unresolved, the element's kind is Alias, and the dates would reach the driver as strings.
	s := loadInline(t, `schema "aliased_element"

type Day = Date

type Calendar {
	id String primary
	holidays List<Day> required
}
`)
	st, ok := s.Type("Calendar")
	if !ok {
		t.Fatal("Calendar not found")
	}
	prop, ok := st.Property("holidays")
	if !ok {
		t.Fatal("holidays property not found")
	}
	got, err := coerceSlice([]any{"2026-01-01", "2026-12-25"}, prop.Constraint())
	if err != nil {
		t.Fatalf("coerceSlice: %v", err)
	}
	dates, ok := got.([]dbtype.Date)
	if !ok {
		t.Fatalf("got %T, want []dbtype.Date", got)
	}
	if len(dates) != 2 {
		t.Errorf("got %d dates, want 2", len(dates))
	}
}

func TestCoerceParams_RefusesAListWithoutAnElementConstraint(t *testing.T) {
	t.Parallel()
	// The zero ListConstraint holds no element, and the constraints are judged before any value.
	_, err := CoerceParams(
		map[string]any{"tags": []any{"a"}},
		ParamTypes{"tags": schema.ListConstraint{}},
	)
	if err == nil {
		t.Fatal("expected an error for a List constraint holding no element constraint, got nil")
	}
	if !strings.Contains(err.Error(), `param type "tags"`) || !strings.Contains(err.Error(), "no element constraint") {
		t.Errorf("error %q does not name the key and the missing element constraint", err)
	}
	if strings.Contains(err.Error(), "scalar") {
		t.Errorf("error %q calls a List constraint scalar", err)
	}
}

func TestPropsToParamMap_DeterministicError(t *testing.T) {
	t.Parallel()
	// The error names the first failing property in name order, whatever order the map iterates in.
	s := loadSchema(t, "basic.yammm")
	st, ok := s.Type("Entity")
	if !ok {
		t.Fatal("Entity not found")
	}
	props := immutable.WrapProperties(map[string]any{
		"birth_date": "not-a-date",
		"created_at": "not-a-timestamp",
	})
	var first string
	for i := range 64 {
		_, err := propsToParamMap(props, st)
		if err == nil {
			t.Fatal("want a coercion error, got nil")
		}
		if i == 0 {
			first = err.Error()
			continue
		}
		if err.Error() != first {
			t.Fatalf("non-deterministic error: run %d = %q, first = %q", i, err.Error(), first)
		}
	}
	if !strings.Contains(first, "birth_date") {
		t.Errorf("error should name the lexicographically-first bad property (birth_date): %q", first)
	}
}

func TestCoerceRelProps_DeterministicError(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "edge_typed_props.yammm")
	src, ok := s.Type("Source")
	if !ok {
		t.Fatal("Source not found")
	}
	rel, ok := src.Relation("LINKED_AT")
	if !ok {
		t.Fatal("LINKED_AT relation not found")
	}
	var first string
	for i := range 64 {
		props := map[string]any{
			"observed_at": "not-a-timestamp",
			"weight":      "not-a-number",
		}
		_, err := coerceRelProps(props, rel)
		if err == nil {
			t.Fatal("want a coercion error, got nil")
		}
		if i == 0 {
			first = err.Error()
			continue
		}
		if err.Error() != first {
			t.Fatalf("non-deterministic error: run %d = %q, first = %q", i, err.Error(), first)
		}
	}
	if !strings.Contains(first, "observed_at") {
		t.Errorf("error should name the lexicographically-first bad rel-prop (observed_at): %q", first)
	}
}

func TestPropsToParamMap_TemporalErrorPropagates(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "basic.yammm")
	st, ok := s.Type("Entity")
	if !ok {
		t.Fatal("Entity not found")
	}

	props := immutable.WrapProperties(map[string]any{
		"id":         "e1",
		"created_at": "not-a-timestamp",
	})
	if _, err := propsToParamMap(props, st); err == nil {
		t.Fatal("want error from propsToParamMap on an unparseable Timestamp, got nil")
	}

	clean, err := propsToParamMap(immutable.WrapProperties(map[string]any{"x": "y"}), schema.Type{})
	if err != nil || clean["x"] != "y" {
		t.Fatalf("nil schemaType should pass through unchanged: clean=%v err=%v", clean, err)
	}
}

func TestEdgeQueries_MixedProperties(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}
	s, v := loadSchemaAndValidator(t, "edge_mixed.yammm")

	// e1 provides the optional edge property and e2 does not. A row without rel_props would make the server
	// read `SET r += null`, a TypeError.
	graphResult := buildGraphResult(t, s, v, map[string][]map[string]any{
		"Company": {
			{"company_id": "c1", "name": "Acme"},
		},
		"Employee": {
			{"employee_id": "e1", "name": "Alice", "works_at": map[string]any{"_target_company_id": "c1", "note": "senior"}},
			{"employee_id": "e2", "name": "Bob", "works_at": map[string]any{"_target_company_id": "c1"}},
		},
	})

	queries, err := EdgeQueries(context.Background(), a, graphResult)
	if err != nil {
		t.Fatal(err)
	}

	var worksAtQuery *EdgeQuery
	for i, q := range queries {
		if q.RelationType == "WORKS_AT" {
			worksAtQuery = &queries[i]
			break
		}
	}
	if worksAtQuery == nil {
		t.Fatal("expected a WORKS_AT batch edge query")
	}

	if strings.Contains(worksAtQuery.Statement, "rel_props") {
		rows, ok := worksAtQuery.Params["rows"].([]map[string]any)
		if !ok {
			t.Fatal("rows should be []map[string]any")
		}
		for i, row := range rows {
			relProps, exists := row["rel_props"]
			if !exists {
				t.Errorf("row %d missing rel_props key — would cause SET r += null TypeError in Neo4j", i)
				continue
			}
			if relProps == nil {
				t.Errorf("row %d has nil rel_props — would cause SET r += null TypeError in Neo4j", i)
			}
		}
	}
}

func TestCoerceRelProps(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "edge_typed_props.yammm")
	st, ok := s.Type("Source")
	if !ok {
		t.Fatal("Source type not found")
	}
	rels := slices.Collect(st.Associations())
	if len(rels) != 1 {
		t.Fatalf("want 1 association on Source, got %d", len(rels))
	}
	rel := rels[0]

	out, err := coerceRelProps(map[string]any{
		"observed_at": "2024-01-01T00:00:00Z",
		"weight":      5.0,
		"undeclared":  "passthrough",
	}, rel)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, isTime := out["observed_at"].(time.Time); !isTime {
		t.Errorf("observed_at should be time.Time, got %T", out["observed_at"])
	}
	if _, isFloat := out["weight"].(float64); !isFloat {
		t.Errorf("weight should be float64, got %T", out["weight"])
	}
	if out["undeclared"] != "passthrough" {
		t.Errorf("undeclared property should pass through, got %#v", out["undeclared"])
	}

	if _, err := coerceRelProps(map[string]any{"observed_at": "not-a-timestamp"}, rel); err == nil {
		t.Error("want error on unparseable Timestamp edge property, got nil")
	}

	read, err := coerceRelProps(map[string]any{"weight": json.Number("5"), "undeclared": json.Number("7")}, rel)
	if err != nil {
		t.Fatalf("unexpected error over json.Number values: %v", err)
	}
	if read["weight"] != float64(5) || read["undeclared"] != int64(7) {
		t.Errorf("json.Number values coerced to %#v and %#v, want float64(5) and int64(7)", read["weight"], read["undeclared"])
	}

	// The driver packs a nil slice as an empty list, so it becomes nil.
	none, err := coerceRelProps(map[string]any{"weight": []float64(nil), "undeclared": []string(nil)}, rel)
	if err != nil || none["weight"] != nil || none["undeclared"] != nil {
		t.Errorf("nil slices coerced to %#v, %v; want nil at each key", none, err)
	}

	clean, err := coerceRelProps(map[string]any{"x": "y"}, schema.Relation{})
	if err != nil || clean["x"] != "y" {
		t.Fatalf("nil relation should pass through: clean=%v err=%v", clean, err)
	}
}

func TestEdgeQueries_CoercesTypedRelProps(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}
	s, v := loadSchemaAndValidator(t, "edge_typed_props.yammm")

	graphResult := buildGraphResult(t, s, v, map[string][]map[string]any{
		"Target": {{"target_id": "t1"}},
		"Source": {{
			"source_id": "s1",
			"linked_at": map[string]any{
				"_target_target_id": "t1",
				"observed_at":       "2024-01-01T00:00:00Z",
			},
		}},
	})

	queries, err := EdgeQueries(context.Background(), a, graphResult)
	if err != nil {
		t.Fatal(err)
	}
	var linked *EdgeQuery
	for i, q := range queries {
		if q.RelationType == "LINKED_AT" {
			linked = &queries[i]
		}
	}
	if linked == nil {
		t.Fatal("expected a LINKED_AT batch edge query")
	}
	rows := linked.Params["rows"].([]map[string]any)
	relProps, ok := rows[0]["rel_props"].(map[string]any)
	if !ok {
		t.Fatalf("rel_props missing or wrong type: %T", rows[0]["rel_props"])
	}
	if _, isTime := relProps["observed_at"].(time.Time); !isTime {
		t.Errorf("observed_at should be coerced to time.Time, got %T", relProps["observed_at"])
	}
}

func TestCoerceSlice_TypeMismatchErrors(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		c    schema.Constraint
		raw  []any
	}{
		{"String", schematest.Constraint(t, "List<String>"), []any{"a", int64(2)}},
		{"Integer", schematest.Constraint(t, "List<Integer>"), []any{int64(1), "x"}},
		{"Float", schematest.Constraint(t, "List<Float>"), []any{float64(1), "x"}},
		{"Boolean", schematest.Constraint(t, "List<Boolean>"), []any{true, "x"}},
		{"Date", schematest.Constraint(t, "List<Date>"), []any{"2024-01-01", int64(5)}},
		{"Timestamp", schematest.Constraint(t, "List<Timestamp>"), []any{"2024-01-01T00:00:00Z", int64(5)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := coerceSlice(tc.raw, tc.c); err == nil {
				t.Errorf("List<%s> with a wrong-type element: want error, got nil", tc.name)
			}
		})
	}
}

func TestParamTypes_CoverInheritedMembers(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(context.Background(), `schema "inh"
abstract type Base { created_on Date primary }
type Doc extends Base { title String required }
`, "p.yammm")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	dt, ok := s.Type("Doc")
	if !ok {
		t.Fatal("type Doc not found")
	}

	if _, ok := ParamTypesForType(dt)["created_on"]; !ok {
		t.Error("no created_on entry; an inherited property belongs in a flat row too")
	}
}

func TestShapeFor_NoWriteOnceRecordsNoImmutableKeys(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}
	s := loadSchema(t, "writeonce.yammm")
	shape := mustShape(t, a, s)
	plain := shape.types[typeID(t, s, "Plain")]
	if len(plain.immutableKeys) != 0 {
		t.Errorf("Plain's immutableKeys = %v; want none", plain.immutableKeys)
	}
}

func TestNodeQueries_RowCarriesTheKeyTheTemplateReads(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}
	s, v := loadSchemaAndValidator(t, "writeonce.yammm")
	shape := mustShape(t, a, s)

	graphResult := buildGraphResult(t, s, v, map[string][]map[string]any{
		"Plain": {{"id": "p1", "name": "n"}},
	})
	queries, err := NodeQueries(context.Background(), a, graphResult)
	if err != nil {
		t.Fatal(err)
	}

	ns := shape.types[typeID(t, s, "Plain")]
	var checked int
	for _, q := range queries {
		if !strings.Contains(q.Statement, ns.label) {
			continue
		}
		for _, pk := range ns.primaryKeys {
			want := "row.`" + batchKeyParamPrefix + pk + "`"
			if !strings.Contains(q.Statement, want) {
				t.Errorf("statement does not read %q:\n%s", want, q.Statement)
			}
			for _, row := range q.Params["rows"].([]map[string]any) {
				if _, has := row[batchKeyParamPrefix+pk]; !has {
					t.Errorf("row has no %q entry; the MERGE would match on null: %v",
						batchKeyParamPrefix+pk, row)
				}
				if _, unprefixed := row[pk]; unprefixed {
					t.Errorf("row carries an unprefixed %q entry, which shares the namespace with props", pk)
				}
				checked++
			}
		}
	}
	if checked == 0 {
		t.Fatal("no rows were checked; the assertion would be vacuous")
	}
}

func TestNodeQueries_CoercesMergeKey(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}
	s, v := loadSchemaAndValidator(t, "temporal_pk.yammm")
	shape := mustShape(t, a, s)

	graphResult := buildGraphResult(t, s, v, map[string][]map[string]any{
		"Doc": {{"created_on": "2024-01-02", "updated_on": "2024-03-04", "title": "t"}},
	})
	queries, err := NodeQueries(context.Background(), a, graphResult)
	if err != nil {
		t.Fatal(err)
	}

	var checked int
	for _, q := range queries {
		if !strings.Contains(q.Statement, shape.types[typeID(t, s, "Doc")].label) {
			continue
		}
		for _, row := range q.Params["rows"].([]map[string]any) {
			key := row[batchKeyParamPrefix+"created_on"]
			if _, isDate := key.(dbtype.Date); !isDate {
				t.Errorf("row.%screated_on = %#v (%T); want dbtype.Date",
					batchKeyParamPrefix, key, key)
			}
			checked++
		}
	}
	if checked == 0 {
		t.Fatal("no rows were checked; the assertion would be vacuous")
	}
}

func TestEdgeQueries_CoerceEndpointKeysFromAGraph(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}
	s, v := loadSchemaAndValidator(t, "temporal_pk.yammm")

	graphResult := buildGraphResult(t, s, v, map[string][]map[string]any{
		"Doc":      {{"created_on": "2024-01-02", "updated_on": "2024-03-04", "title": "t"}},
		"Citation": {{"citation_id": "c1", "cites": map[string]any{"_target_created_on": "2024-01-02"}}},
	})

	if edges := slices.Collect(graphResult.Edges()); len(edges) != 1 {
		t.Fatalf("got %d edges; want 1", len(edges))
	}

	batches, err := EdgeQueries(context.Background(), a, graphResult)
	if err != nil {
		t.Fatal(err)
	}
	if len(batches) != 1 {
		t.Fatalf("got %d batch queries; want 1", len(batches))
	}
	rows := batches[0].Params["rows"].([]map[string]any)
	if to := rows[0][RelToRowPrefix+"created_on"]; !isDateValue(to) {
		t.Errorf("EdgeQueries row.%screated_on = %#v (%T); want dbtype.Date",
			RelToRowPrefix, to, to)
	}
}

func isDateValue(v any) bool {
	_, ok := v.(dbtype.Date)
	return ok
}

func TestParamTypesForType_NilTypeIsEmptyNotPanic(t *testing.T) {
	t.Parallel()
	if got := ParamTypesForType(schema.Type{}); len(got) != 0 {
		t.Errorf("ParamTypesForType(nil) = %v; want an empty map", got)
	}
}

func TestExtractKeyProps_ReportsEveryProblemInOnePass(t *testing.T) {
	t.Parallel()
	shape := &nodeShape{
		label:       "T",
		primaryKeys: []string{"first", "kept", "second"},
		keyConstraints: map[string]schema.Constraint{
			"first":  schematest.Constraint(t, "Date"),
			"second": schematest.Constraint(t, "Date"),
		},
	}
	props := immutable.WrapProperties(map[string]any{"first": "not-a-date", "kept": "k", "second": "not-a-date"})

	_, err := extractKeyProps(props, shape, "type \"T\"")
	if err == nil {
		t.Fatal("two uncoercible keys were accepted")
	}
	for _, want := range []string{`"first"`, `"second"`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %q; every problem belongs in one report", err, want)
		}
	}
}

func TestNodeQueryKind_TheZeroValueNamesNoPhase(t *testing.T) {
	t.Parallel()

	var k NodeQueryKind
	if k == NodeMerge || k.String() != "NodeQueryKind(0)" {
		t.Errorf("the zero kind %q names a phase", k)
	}
}

// A nil context panics at entry, before the snapshot is read, so an empty snapshot does not hide it.
func TestQueries_ANilContextPanicsAtEntry(t *testing.T) {
	t.Parallel()
	var nilCtx context.Context
	for want, call := range map[string]func(){
		"neo4j.NodeQueries: nil context": func() { _, _ = NodeQueries(nilCtx, cypher.Config{}, graph.Snapshot{}) },
		"neo4j.EdgeQueries: nil context": func() { _, _ = EdgeQueries(nilCtx, cypher.Config{}, graph.Snapshot{}) },
	} {
		func() {
			defer func() {
				if got := recover(); got != want {
					t.Errorf("panic = %v, want %q", got, want)
				}
			}()
			call()
		}()
	}
}
