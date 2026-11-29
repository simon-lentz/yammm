package neo4j

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/mapping"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

// cypherWords are Cypher 5's reserved words, PROPERTY_EXISTS, which Neo4j
// 2026.05 refuses unquoted in every name position, and a control word no Cypher
// version reserves. The list is held here, so no table under test can agree
// with it.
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

// dslExcludedPropertyWords are the words of [cypherWords] the DSL refuses as a
// property name, as internal/parse's TestReserved_PropertyNamesRejectTheSix
// pins, so no schema can place them there.
var dslExcludedPropertyWords = map[string]bool{"as": true, "in": true, "true": true, "false": true}

// keywordCase is one word placed in every name position the generated Cypher
// writes: a label, a relationship type, a property key and a primary key.
type keywordCase struct {
	schemaName string
	config     cypher.Config
	typeName   string // a type, so a label
	relName    string // an association and a composition
	propName   string // a property, a primary key and an indexed property
	suffix     string // keeps the helper types' names apart across words
}

// newKeywordCase places word under schema "kw", where the type's label is
// kw__<word>, or, with spelled set, splits it as schema word[:1], separator
// word[1:2] and type word[2:], so the label is the word itself.
func newKeywordCase(i int, word string, spelled bool) keywordCase {
	prop := strings.ToLower(word)
	if dslExcludedPropertyWords[prop] {
		prop += "_p"
	}
	k := keywordCase{schemaName: "kw", typeName: word, relName: word, propName: prop, suffix: strconv.Itoa(i)}
	if spelled {
		k.schemaName, k.config.LabelSeparator, k.typeName = word[:1], word[1:2], word[2:]
	}
	return k
}

// keywordCases is every word under each configuration. A two-letter word
// cannot be spelled as a label: the label rule gives each part a byte.
func keywordCases() map[string]keywordCase {
	cases := map[string]keywordCase{}
	for _, spelled := range []bool{false, true} {
		for i, word := range cypherWords {
			if spelled && len(word) < 3 {
				continue
			}
			cases[fmt.Sprintf("spelled=%t/%s", spelled, word)] = newKeywordCase(i, word, spelled)
		}
	}
	return cases
}

// source renders the case's schema: the word's type keys on it and roots two
// compositions, Src associates to it, Holder and the part Shelf compose under
// it, and Part, Piece, Leaf, Prop and Bag hold it as a vector, a part key at
// depth one and two, an indexed scalar and a list.
func (k keywordCase) source() string {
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
`, k.schemaName, k.typeName, k.propName, k.relName, k.suffix)
}

// instances is one instance of every type, with the association and both
// compositions populated, so every write template renders.
func (k keywordCase) instances() map[string][]map[string]any {
	rel := strings.ToLower(k.relName)
	return map[string][]map[string]any{
		k.typeName: {{
			k.propName: "t1",
			"holds":    []any{map[string]any{k.propName: "c1"}},
			"shelves":  []any{map[string]any{"shelf_id": "sh1", rel: []any{map[string]any{k.propName: "l1"}}}},
		}},
		"Src" + k.suffix: {{
			"src_id": "s1",
			rel:      map[string]any{"_target_" + k.propName: "t1"},
		}},
		"Holder" + k.suffix: {{
			"holder_id": "h1",
			rel:         []any{map[string]any{k.propName: []any{0.1, 0.2, 0.3, 0.4}}},
		}},
		"Prop" + k.suffix: {{"prop_id": "p1", k.propName: "x"}},
		"Bag" + k.suffix:  {{"bag_id": "b1", k.propName: []any{"a"}}},
	}
}

// keywordStatements is every statement generated for one case, by group, and
// the label of each type.
type keywordStatements struct {
	groups map[string][]string // constraints, indexes, nodes, edges
	labels map[string]string   // type name -> label
}

func (s keywordStatements) all() []string {
	var out []string
	for _, group := range []string{"constraints", "indexes", "nodes", "edges"} {
		out = append(out, s.groups[group]...)
	}
	return out
}

// emitKeywordCase loads the case's schema and runs every generator over it,
// failing the test on any refusal.
func emitKeywordCase(t *testing.T, k keywordCase) keywordStatements {
	t.Helper()
	ctx := context.Background()
	s, err := schema.LoadString(ctx, k.source(), "kw.yammm")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	c := k.config
	out := keywordStatements{groups: map[string][]string{}, labels: map[string]string{}}
	for ty := range s.Types() {
		out.labels[ty.Name()] = c.Label(ty)
	}
	constraints, err := c.Constraints(s)
	if err != nil {
		t.Fatalf("Constraints refused: %v", err)
	}
	for _, con := range constraints {
		out.groups["constraints"] = append(out.groups["constraints"], con.Statement)
	}
	indexes, err := c.Indexes(s)
	if err != nil {
		t.Fatalf("Indexes refused: %v", err)
	}
	for _, idx := range indexes {
		out.groups["indexes"] = append(out.groups["indexes"], idx.Statement)
	}

	v := instance.NewValidator(s)
	g := graph.New(s)
	for typeName, records := range k.instances() {
		for _, props := range records {
			valid, err := v.ValidateOne(ctx, typeName, instance.RawInstance{Properties: props})
			if err != nil {
				t.Fatalf("validate %s: %v", typeName, err)
			}
			if err := g.Add(ctx, valid); err != nil {
				t.Fatalf("graph.Add %s: %v", typeName, err)
			}
		}
	}
	snap := g.Snapshot()
	nodes, err := NodeQueries(ctx, c, snap)
	if err != nil {
		t.Fatalf("NodeQueries refused: %v", err)
	}
	for _, q := range nodes {
		out.groups["nodes"] = append(out.groups["nodes"], q.Statement)
	}
	edges, err := EdgeQueries(ctx, c, snap)
	if err != nil {
		t.Fatalf("EdgeQueries refused: %v", err)
	}
	for _, q := range edges {
		out.groups["edges"] = append(out.groups["edges"], q.Statement)
	}
	return out
}

func bt(name string) string { return "`" + name + "`" }

// TestKeywordNames_EveryPositionIsQuoted places each word as a property, a
// primary key, a type, an association and a composition of one schema, and
// requires every generator to accept it and to write each of those names
// backtick-quoted.
func TestKeywordNames_EveryPositionIsQuoted(t *testing.T) {
	t.Parallel()
	for name, k := range keywordCases() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			st := emitKeywordCase(t, k)
			l := bt(k.propName)
			label := bt(st.labels[k.typeName])
			src := bt(st.labels["Src"+k.suffix])
			holder := bt(st.labels["Holder"+k.suffix])
			part := bt(st.labels["Part"+k.suffix])
			piece := bt(st.labels["Piece"+k.suffix])
			shelf := bt(st.labels["Shelf"+k.suffix])
			leaf := bt(st.labels["Leaf"+k.suffix])
			prop := bt(st.labels["Prop"+k.suffix])
			bag := bt(st.labels["Bag"+k.suffix])
			rel := bt(k.relName)

			want := map[string][]string{
				"constraints": {
					"FOR (n:" + label + ") REQUIRE n." + l + " IS UNIQUE",
					"FOR (n:" + label + ") REQUIRE n." + l + " IS NOT NULL",
					"FOR (n:" + label + ") REQUIRE n." + l + " IS :: STRING",
					"FOR (n:" + piece + ") REQUIRE n." + l + " IS NOT NULL",
					"FOR (n:" + piece + ") REQUIRE n." + bt(mapping.ComposedKeyProp) + " IS UNIQUE",
					"FOR (n:" + leaf + ") REQUIRE n." + l + " IS NOT NULL",
					"FOR (n:" + part + ") REQUIRE n." + l + " IS :: LIST<FLOAT NOT NULL>",
					"FOR (n:" + prop + ") REQUIRE n." + l + " IS NOT NULL",
					"FOR (n:" + bag + ") REQUIRE n." + l + " IS :: LIST<STRING NOT NULL>",
					"CREATE CONSTRAINT " + bt(st.labels[k.typeName]+"_"+k.propName+"_unique") + " IF NOT EXISTS",
				},
				"indexes": {
					"FOR (n:" + prop + ") ON (n." + l + ")",
					"FOR (n:" + prop + ") ON EACH [n." + l + "]",
					"FOR (n:" + prop + ") ON (n.`prop_id`, n." + l + ")",
					"FOR (n:" + part + ") ON (n." + l + ") OPTIONS",
					"CREATE INDEX " + bt(st.labels["Prop"+k.suffix]+"_"+k.propName+"_idx") + " IF NOT EXISTS",
				},
				"nodes": {
					"MERGE (n:" + label + " {" + l + ": row." + bt("key_"+k.propName) + "})",
					"MATCH (p:" + label + " {" + l + ": row." + bt("key_"+k.propName) + "})",
					"(()-[:" + rel + "]->(:" + part + ")){1,}",
					"CREATE (p)-[:" + rel + "]->(c:" + part + ")",
					"MATCH (p:" + holder + " {`holder_id`: row.`key_holder_id`})",
					"MATCH (p:" + shelf + " {" + bt(mapping.ComposedKeyProp) + ": row.parent_ck})\nCREATE (p)-[:" + rel + "]->(c:" + leaf + ")",
				},
				"edges": {
					"MATCH (from:" + src + " {`src_id`: row.`from_src_id`})",
					"MATCH (to:" + label + " {" + l + ": row." + bt("to_"+k.propName) + "})",
					"MERGE (from)-[r:" + rel + "]->(to)",
				},
			}
			for group, frags := range want {
				joined := strings.Join(st.groups[group], "\n")
				for _, frag := range frags {
					if !strings.Contains(joined, frag) {
						t.Errorf("%s: no statement contains %q; got:\n%s", group, frag, joined)
					}
				}
			}
		})
	}
}

// cypherToken is one lexeme of a statement, as [lexCypher] reads it.
type cypherToken struct {
	kind byte // 'q' backtick-quoted, 'i' identifier, '$' parameter, 's' string, 'n' number, 'p' punctuation
	text string
}

// lexCypher splits a statement into lexemes. It knows backtick quoting with a
// doubled backtick as the escape, single- and double-quoted strings, $
// parameters, identifiers, numbers and one-character punctuation, and nothing
// about which generator produced the text.
func lexCypher(t *testing.T, stmt string) []cypherToken {
	t.Helper()
	var out []cypherToken
	isIdent := func(c byte) bool {
		return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
	}
	for i := 0; i < len(stmt); {
		c := stmt[i]
		switch {
		case c == ' ' || c == '\n' || c == '\t':
			i++
		case c == '`':
			var b strings.Builder
			j := i + 1
			for {
				if j >= len(stmt) {
					t.Fatalf("unterminated backtick in %q", stmt)
				}
				if stmt[j] == '`' {
					if j+1 < len(stmt) && stmt[j+1] == '`' {
						b.WriteByte('`')
						j += 2
						continue
					}
					break
				}
				b.WriteByte(stmt[j])
				j++
			}
			out = append(out, cypherToken{'q', b.String()})
			i = j + 1
		case c == '\'' || c == '"':
			j := i + 1
			for j < len(stmt) && stmt[j] != c {
				if stmt[j] == '\\' {
					j++
				}
				j++
			}
			out = append(out, cypherToken{'s', stmt[i : j+1]})
			i = j + 1
		case c == '$':
			j := i + 1
			for j < len(stmt) && isIdent(stmt[j]) {
				j++
			}
			out = append(out, cypherToken{'$', stmt[i+1 : j]})
			i = j
		case c >= '0' && c <= '9':
			j := i
			for j < len(stmt) && isIdent(stmt[j]) {
				j++
			}
			out = append(out, cypherToken{'n', stmt[i:j]})
			i = j
		case isIdent(c):
			j := i
			for j < len(stmt) && isIdent(stmt[j]) {
				j++
			}
			out = append(out, cypherToken{'i', stmt[i:j]})
			i = j
		default:
			out = append(out, cypherToken{'p', string(c)})
			i++
		}
	}
	return out
}

// bareNamePositions reports each name position of stmt — a label, a
// relationship type, a property key, a map key, a declared object name — that
// holds no backtick-quoted name, and each bare use of a name in propNames. A row
// field is a fixed name written bare, or a fixed prefix and a name of propNames
// written quoted; an OPTIONS map key is exempt.
func bareNamePositions(t *testing.T, stmt string, propNames map[string]bool) []string {
	t.Helper()
	toks := lexCypher(t, stmt)
	var bad []string
	type frame struct {
		open    string
		options bool
	}
	var stack []frame
	top := func() frame {
		if len(stack) == 0 {
			return frame{}
		}
		return stack[len(stack)-1]
	}
	at := func(i int) cypherToken {
		if i < 0 || i >= len(toks) {
			return cypherToken{}
		}
		return toks[i]
	}
	fixedRowField := func(f cypherToken) bool {
		switch f.text {
		case "props", "update_props", "rel_props", "parent_ck":
			return f.kind == 'i'
		}
		return false
	}
	keyRowField := func(f cypherToken) bool {
		if f.kind != 'q' {
			return false
		}
		for _, prefix := range []string{batchKeyParamPrefix, RelFromRowPrefix, RelToRowPrefix} {
			if rest, ok := strings.CutPrefix(f.text, prefix); ok && propNames[rest] {
				return true
			}
		}
		return false
	}
	for i, tok := range toks {
		switch {
		case tok.kind == 'p' && (tok.text == "(" || tok.text == "[" || tok.text == "{"):
			opts := top().options || (tok.text == "{" && at(i-1).kind == 'i' && at(i-1).text == "OPTIONS")
			stack = append(stack, frame{tok.text, opts})
		case tok.kind == 'p' && (tok.text == ")" || tok.text == "]" || tok.text == "}"):
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		case tok.kind == 'p' && tok.text == ":" && (top().open == "(" || top().open == "["):
			for j := i + 1; ; j += 2 {
				if at(j).kind != 'q' {
					bad = append(bad, fmt.Sprintf("label or type %q", at(j).text))
				}
				if at(j+1).text != "|" {
					break
				}
			}
		case tok.kind == 'p' && tok.text == ":" && top().open == "{" && !top().options:
			if at(i-1).kind != 'q' {
				bad = append(bad, fmt.Sprintf("map key %q", at(i-1).text))
			}
		case tok.kind == 'p' && tok.text == "." && at(i-1).kind == 'i':
			next := at(i + 1)
			if at(i-1).text == "row" {
				if !fixedRowField(next) && !keyRowField(next) {
					bad = append(bad, fmt.Sprintf("row field %q", next.text))
				}
			} else if next.kind != 'q' {
				bad = append(bad, fmt.Sprintf("property key %q", next.text))
			}
		case tok.kind == 'i' && (tok.text == "CONSTRAINT" || tok.text == "INDEX") && at(0).text == "CREATE":
			if next := at(i + 1); (next.kind != 'i' || next.text != "IF") && next.kind != 'q' {
				bad = append(bad, fmt.Sprintf("object name %q", next.text))
			}
		case tok.kind == 'i' && propNames[tok.text]:
			bad = append(bad, fmt.Sprintf("bare property name %q", tok.text))
		}
	}
	return bad
}

// TestKeywordNames_NoBareSchemaName is a second reading of the table's
// statements that shares nothing with the generators: it lexes each statement
// and requires every name position to hold a backtick-quoted name, and every
// word to appear quoted somewhere.
func TestKeywordNames_NoBareSchemaName(t *testing.T) {
	t.Parallel()
	for name, k := range keywordCases() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			st := emitKeywordCase(t, k)
			props := map[string]bool{
				k.propName: true, "src_id": true, "holder_id": true,
				"prop_id": true, "bag_id": true, mapping.ComposedKeyProp: true,
			}
			quoted := map[string]bool{}
			for _, stmt := range st.all() {
				for _, b := range bareNamePositions(t, stmt, props) {
					t.Errorf("%s in:\n%s", b, stmt)
				}
				for _, tok := range lexCypher(t, stmt) {
					if tok.kind == 'q' {
						quoted[tok.text] = true
					}
				}
			}
			for _, name := range []string{k.propName, k.relName, st.labels[k.typeName]} {
				if !quoted[name] {
					t.Errorf("%q never appears quoted in any statement", name)
				}
			}
		})
	}
}
