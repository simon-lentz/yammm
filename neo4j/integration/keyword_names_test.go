//go:build neo4j_integration

package integration

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	neo4jdriver "github.com/neo4j/neo4j-go-driver/v6/neo4j"

	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/instance"
	n4j "github.com/simon-lentz/yammm/neo4j"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

// cypherWords are names a schema may declare that Cypher spells as keywords:
// the reserved words of Cypher 5, PROPERTY_EXISTS (a keyword of the Cypher 25
// lexer that Neo4j 2026.05 refuses unquoted in every name position) and a
// control word no Cypher version reserves.
var cypherWords = []string{
	"ADD", "ALL", "AND", "AS", "ASC", "ASCENDING", "BY", "CALL", "CASE",
	"CONSTRAINT", "CONTAINS", "CREATE", "DELETE", "DESC", "DESCENDING",
	"DETACH", "DISTINCT", "DO", "DROP", "ELSE", "END", "ENDS", "EXISTS",
	"FALSE", "FOR", "FOREACH", "IN", "IS", "LIMIT", "LOAD", "MANDATORY",
	"MATCH", "MERGE", "NOT", "NULL", "OF", "ON", "OPTIONAL", "OR", "ORDER",
	"REMOVE", "REQUIRE", "RETURN", "SCALAR", "SET", "SKIP", "START",
	"STARTS", "THEN", "TRUE", "UNION", "UNIQUE", "UNWIND", "WHEN", "WHERE",
	"WITH", "XOR", "YIELD",
	"PROPERTY_EXISTS",
	"CTRLWORD",
}

// keywordCase is one word in every name position: the main type, the
// association and the composition named by relName, and propName as a primary
// key and as an indexed, required, list and vector property.
type keywordCase struct {
	schemaName, separator     string
	typeName, relName, suffix string
	propName                  string
}

// newKeywordCase places word under schema "kw", where the type's label is
// kw__<word>, or, with spelled set, splits it as schema word[:1], separator
// word[1:2] and type word[2:], so the label is the word itself. The DSL refuses
// as, in, true and false as property names, so those take a suffix there.
func newKeywordCase(i int, word string, spelled bool) keywordCase {
	c := keywordCase{schemaName: "kw", typeName: word, relName: word, suffix: strconv.Itoa(i)}
	if spelled {
		c.schemaName, c.separator, c.typeName = word[:1], word[1:2], word[2:]
	}
	c.propName = strings.ToLower(word)
	switch c.propName {
	case "as", "in", "true", "false":
		c.propName += "_p"
	}
	return c
}

func (c keywordCase) source() string {
	return fmt.Sprintf(`schema %q

type %[2]s {
    %[3]s String primary

    *-> HOLDS (_:many) Piece%[5]s
    *-> SHELVES (_:many) Shelf%[5]s
}

type Src%[5]s {
    src_id String primary

    --> %[4]s (_:one) %[2]s
}

type Holder%[5]s {
    holder_id String primary

    *-> %[4]s (_:many) Part%[5]s
}

part type Part%[5]s {
    %[3]s Vector[4] required @vector(cosine)
}

part type Piece%[5]s {
    %[3]s String primary
}

part type Shelf%[5]s {
    shelf_id String primary

    *-> %[4]s (_:many) Leaf%[5]s
}

part type Leaf%[5]s {
    %[3]s String primary
}

type Prop%[5]s {
    prop_id String primary
    %[3]s String required @index @fulltext

    @@index(prop_id, %[3]s)
}

type Bag%[5]s {
    bag_id String primary
    %[3]s List<String> required
}
`, c.schemaName, c.typeName, c.propName, c.relName, c.suffix)
}

func stringList(t *testing.T, v any) []string {
	t.Helper()
	raw, ok := v.([]any)
	if !ok {
		t.Fatalf("got %T, want a list", v)
	}
	out := make([]string, len(raw))
	for i, e := range raw {
		s, ok := e.(string)
		if !ok {
			t.Fatalf("list element %T, want string", e)
		}
		out[i] = s
	}
	return out
}

// Every emitted statement executes with a Cypher keyword as a label, a
// relationship type, a property key and a primary key, and the server stores
// the name itself: labels(n), keys(n), type(r) and SHOW CONSTRAINTS / SHOW
// INDEXES read back exactly the names the schema declares. The spelled
// configuration makes the word the label; a two-letter word cannot be one, as
// the label rule gives every part at least one byte.
func TestKeywordNames_RoundTripThroughTheServer(t *testing.T) {
	ctx := context.Background()
	wipe := func() {
		run(t, ctx, "MATCH (n) DETACH DELETE n")
		dropAll(t, ctx)
	}
	wipe()
	t.Cleanup(wipe)

	for _, spelled := range []bool{false, true} {
		for i, word := range cypherWords {
			if spelled && len(word) < 3 {
				continue
			}
			kc := newKeywordCase(i, word, spelled)
			t.Run(fmt.Sprintf("spelled=%t/%s", spelled, word), func(t *testing.T) {
				roundTripKeywordCase(t, ctx, kc, spelled)
			})
		}
	}
}

func roundTripKeywordCase(t *testing.T, ctx context.Context, kc keywordCase, spelled bool) {
	t.Helper()
	s, err := schema.LoadString(ctx, kc.source(), "kw.yammm")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	c := newConfig(t, ctx, cypher.Config{LabelSeparator: kc.separator})
	label := func(name string) string {
		t.Helper()
		ty, ok := s.Type(name)
		if !ok {
			t.Fatalf("schema has no type %q", name)
		}
		return c.Label(ty)
	}
	if spelled && label(kc.typeName) != kc.relName {
		t.Fatalf("label = %q, want the word %q", label(kc.typeName), kc.relName)
	}

	constraints, err := c.Constraints(s)
	if err != nil {
		t.Fatalf("constraints: %v", err)
	}
	indexes, err := c.Indexes(s)
	if err != nil {
		t.Fatalf("indexes: %v", err)
	}
	for _, con := range constraints {
		run(t, ctx, con.Statement)
	}
	for _, idx := range indexes {
		run(t, ctx, idx.Statement)
	}

	rel := strings.ToLower(kc.relName)
	data := map[string][]map[string]any{
		kc.typeName: {{
			kc.propName: "t1",
			"holds":     []any{map[string]any{kc.propName: "c1"}},
			"shelves":   []any{map[string]any{"shelf_id": "sh1", rel: []any{map[string]any{kc.propName: "l1"}}}},
		}},
		"Src" + kc.suffix:    {{"src_id": "s1", rel: map[string]any{"_target_" + kc.propName: "t1"}}},
		"Holder" + kc.suffix: {{"holder_id": "h1", rel: []any{map[string]any{kc.propName: []any{0.1, 0.2, 0.3, 0.4}}}}},
		"Prop" + kc.suffix:   {{"prop_id": "p1", kc.propName: "x"}},
		"Bag" + kc.suffix:    {{"bag_id": "b1", kc.propName: []any{"a"}}},
	}
	v := instance.NewValidator(s)
	g := graph.New(s)
	for typ, records := range data {
		for _, props := range records {
			valid, err := v.ValidateOne(ctx, typ, instance.RawInstance{Properties: props})
			if err != nil {
				t.Fatalf("validate %s: %v", typ, err)
			}
			if err := g.Add(ctx, valid); err != nil {
				t.Fatalf("graph.Add %s: %v", typ, err)
			}
		}
	}
	snap := g.Snapshot()
	nodes, err := n4j.NodeQueries(ctx, c, snap)
	if err != nil {
		t.Fatalf("node queries: %v", err)
	}
	for _, q := range nodes {
		execWithParams(t, ctx, q.Statement, q.Params)
	}
	edges, err := n4j.EdgeQueries(ctx, c, snap)
	if err != nil {
		t.Fatalf("edge queries: %v", err)
	}
	for _, q := range edges {
		result, err := neo4jdriver.ExecuteQuery(ctx, driver(t), q.Statement, q.Params,
			neo4jdriver.EagerResultTransformer)
		if err != nil {
			t.Fatalf("executing %q: %v", q.Statement, err)
		}
		if m, _ := result.Records[0].AsMap()["matched_rows"].(int64); m != 1 {
			t.Errorf("edge merge matched %d rows, want 1:\n%s", m, q.Statement)
		}
	}

	// Each node: its labels are exactly its label, and its keys hold the
	// declared names.
	for typ, wantKeys := range map[string][]string{
		kc.typeName:          {kc.propName},
		"Prop" + kc.suffix:   {"prop_id", kc.propName},
		"Bag" + kc.suffix:    {"bag_id", kc.propName},
		"Part" + kc.suffix:   {"_composed_key", kc.propName},
		"Piece" + kc.suffix:  {"_composed_key", kc.propName},
		"Shelf" + kc.suffix:  {"_composed_key", "shelf_id"},
		"Leaf" + kc.suffix:   {"_composed_key", kc.propName},
		"Src" + kc.suffix:    {"src_id"},
		"Holder" + kc.suffix: {"holder_id"},
	} {
		l := label(typ)
		rec := single(t, ctx, "MATCH (n:"+cypher.QuoteIdentifier(l)+") RETURN labels(n) AS l, keys(n) AS k")
		if got := stringList(t, rec["l"]); !slices.Equal(got, []string{l}) {
			t.Errorf("%s: labels(n) = %q, want [%q]", typ, got, l)
		}
		got := stringList(t, rec["k"])
		slices.Sort(got)
		slices.Sort(wantKeys)
		if !slices.Equal(got, wantKeys) {
			t.Errorf("%s: keys(n) = %q, want %q", typ, got, wantKeys)
		}
	}

	// The association and the composition carry the word as type(r).
	for _, pair := range [][2]string{
		{"Src" + kc.suffix, kc.typeName},
		{"Holder" + kc.suffix, "Part" + kc.suffix},
		{"Shelf" + kc.suffix, "Leaf" + kc.suffix},
	} {
		rec := single(t, ctx, "MATCH (:"+cypher.QuoteIdentifier(label(pair[0]))+")-[r]->(:"+
			cypher.QuoteIdentifier(label(pair[1]))+") RETURN type(r) AS t")
		if got, _ := rec["t"].(string); got != kc.relName {
			t.Errorf("%s -> %s: type(r) = %q, want %q", pair[0], pair[1], got, kc.relName)
		}
	}

	// The server holds each declared constraint and index under its name, on
	// its label and properties.
	type object struct{ labels, props []string }
	held := func(show string) map[string]object {
		out := map[string]object{}
		for _, rec := range query(t, ctx, show) {
			name, _ := rec["name"].(string)
			if rec["labelsOrTypes"] == nil {
				continue
			}
			out[name] = object{stringList(t, rec["labelsOrTypes"]), stringList(t, rec["properties"])}
		}
		return out
	}
	remoteConstraints := held("SHOW CONSTRAINTS YIELD name, labelsOrTypes, properties")
	for _, con := range constraints {
		got, ok := remoteConstraints[con.Name]
		if !ok {
			t.Errorf("constraint %q is not on the server:\n%s", con.Name, con.Statement)
			continue
		}
		if !slices.Equal(got.labels, []string{con.LabelOrType}) || !slices.Equal(got.props, con.Properties) {
			t.Errorf("constraint %q: server holds %q %q, want [%q] %q", con.Name, got.labels, got.props, con.LabelOrType, con.Properties)
		}
	}
	remoteIndexes := held("SHOW INDEXES YIELD name, labelsOrTypes, properties")
	for _, idx := range indexes {
		got, ok := remoteIndexes[idx.Name]
		if !ok {
			t.Errorf("index %q is not on the server:\n%s", idx.Name, idx.Statement)
			continue
		}
		if !slices.Equal(got.labels, []string{idx.Label}) || !slices.Equal(got.props, idx.Properties) {
			t.Errorf("index %q: server holds %q %q, want [%q] %q", idx.Name, got.labels, got.props, idx.Label, idx.Properties)
		}
	}
}
