package cypher

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

// indexes_all.golden pins the statements, so this asserts only the metadata a statement cannot express.
func TestIndexes_Metadata(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "indexes.yammm")
	indexes, genErr := Config{}.Indexes(s)
	if err := genErr; err != nil {
		t.Fatalf("Indexes: %v", err)
	}

	byName := make(map[string]Index, len(indexes))
	for _, idx := range indexes {
		byName[idx.Name] = idx
	}

	tests := []struct {
		name string
		want Index
	}{
		{"index_test__Document_state_idx", Index{
			Kind: IndexRange, Label: "index_test__Document", Properties: []string{"state"},
		}},
		{"index_test__Document_state_published_on_idx", Index{
			Kind: IndexRange, Label: "index_test__Document", Properties: []string{"state", "published_on"},
		}},
		{"index_test__Document_embedding_vector_idx", Index{
			Kind: IndexVector, Label: "index_test__Document", Properties: []string{"embedding"},
			VectorDimensions: 768, VectorSimilarity: "cosine",
		}},
		{"index_test__Document_title_fulltext_idx", Index{
			Kind: IndexFulltext, Label: "index_test__Document", Properties: []string{"title"},
		}},
		{"index_test__Document_title_state_fulltext_idx", Index{
			Kind: IndexFulltext, Label: "index_test__Document", Properties: []string{"title", "state"},
		}},
		// An inherited @@index emits on each concrete subtype's own label.
		{"index_test__Note_first_seen_idx", Index{
			Kind: IndexRange, Label: "index_test__Note", Properties: []string{"first_seen"},
		}},
		// A part type is emitted like any other.
		{"index_test__Section_heading_idx", Index{
			Kind: IndexRange, Label: "index_test__Section", Properties: []string{"heading"},
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := byName[tt.name]
			if !ok {
				t.Fatalf("no index named %q; emitted: %v", tt.name, slices.Sorted(maps.Keys(byName)))
			}
			if got.Kind != tt.want.Kind {
				t.Errorf("Kind = %v; want %v", got.Kind, tt.want.Kind)
			}
			if got.Label != tt.want.Label {
				t.Errorf("Label = %q; want %q", got.Label, tt.want.Label)
			}
			if !slices.Equal(got.Properties, tt.want.Properties) {
				t.Errorf("Properties = %v; want %v", got.Properties, tt.want.Properties)
			}
			if got.VectorDimensions != tt.want.VectorDimensions {
				t.Errorf("VectorDimensions = %d; want %d", got.VectorDimensions, tt.want.VectorDimensions)
			}
			if got.VectorSimilarity != tt.want.VectorSimilarity {
				t.Errorf("VectorSimilarity = %q; want %q", got.VectorSimilarity, tt.want.VectorSimilarity)
			}
		})
	}

	for _, idx := range indexes {
		if strings.Contains(idx.Label, "index_test__Tracked") {
			t.Errorf("abstract type emitted an index: %s", idx.Statement)
		}
	}
}

func TestIndexes_Golden(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "indexes.yammm")
	stmts, result := indexStatements(t, Config{}, s)
	if err := diagtest.Err(result); err != nil {
		t.Fatalf("Indexes: %v", err)
	}
	yammmtest.Golden(t, "indexes_all", []byte(strings.Join(stmts, "\n")+"\n"))
}

// Schema construction is where map iteration could decide an order, so each run loads the source again.
func TestIndexes_DeterministicAcrossLoads(t *testing.T) {
	t.Parallel()
	a := Config{}

	first, r1 := indexStatements(t, a, loadSchema(t, "indexes.yammm"))
	if err := diagtest.Err(r1); err != nil {
		t.Fatalf("first load: %v", err)
	}
	for i := range 5 {
		next, r := indexStatements(t, a, loadSchema(t, "indexes.yammm"))
		if err := diagtest.Err(r); err != nil {
			t.Fatalf("load %d: %v", i+2, err)
		}
		if !slices.Equal(first, next) {
			t.Fatalf("emission differs across loads:\nfirst: %v\n  got: %v", first, next)
		}
	}
}

// (a, b_c) and (a_b, c) both join to {label}_a_b_c_idx, and CREATE ... IF NOT EXISTS silently skips a name in
// use.
func TestIndexes_CollidingNamesAreDisambiguated(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "indexes_collision.yammm")
	indexes, err := Config{}.Indexes(s)
	if err != nil {
		t.Fatalf("a name collision should disambiguate, not fail: %v", err)
	}
	if len(indexes) != 2 {
		t.Fatalf("expected both composites emitted, got %d: %+v", len(indexes), indexes)
	}
	if indexes[0].Name == indexes[1].Name {
		t.Errorf("colliding indexes still share the name %q", indexes[0].Name)
	}
	for _, idx := range indexes {
		if !strings.Contains(idx.Statement, "`"+idx.Name+"`") {
			t.Errorf("statement does not carry the disambiguated name %q quoted: %s", idx.Name, idx.Statement)
		}
	}
}

// A name that changed between runs would read as drift. Each run loads the source again, since schema
// construction is where map iteration could decide an order.
func TestIndexes_DisambiguationIsDeterministic(t *testing.T) {
	t.Parallel()
	a := Config{}

	first, err := a.Indexes(loadSchema(t, "indexes_collision.yammm"))
	if err != nil {
		t.Fatalf("first load: %v", err)
	}
	for range 5 {
		next, err := a.Indexes(loadSchema(t, "indexes_collision.yammm"))
		if err != nil {
			t.Fatalf("reload: %v", err)
		}
		if len(next) != len(first) {
			t.Fatalf("emitted %d indexes on reload, first load emitted %d", len(next), len(first))
		}
		for i := range first {
			if first[i].Name != next[i].Name {
				t.Fatalf("index %d name is not stable across loads: %q then %q",
					i, first[i].Name, next[i].Name)
			}
		}
	}
}

func TestIndexes_NonCollidingNamesUnchanged(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "indexes.yammm")
	indexes, err := Config{}.Indexes(s)
	if err != nil {
		t.Fatalf("Indexes: %v", err)
	}
	for _, idx := range indexes {
		if want := indexName(idx.Label, idx.Properties, idx.Kind); idx.Name != want {
			t.Errorf("uncollided index name = %q; want the readable form %q", idx.Name, want)
		}
	}
}

// The loader accepts @index on a property beside @@index over it alone, so the pair must emit one index and
// not fail.
func TestIndexes_DuplicateDeclarationDedups(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "indexes_duplicate_decl.yammm")
	indexes, err := Config{}.Indexes(s)
	if err != nil {
		t.Fatalf("identical duplicate declarations should emit cleanly, got: %v", err)
	}
	if len(indexes) != 2 {
		t.Fatalf("expected 1 range + 1 fulltext index, got %d: %+v", len(indexes), indexes)
	}
	kinds := map[IndexKind]bool{}
	for _, idx := range indexes {
		kinds[idx.Kind] = true
		if got := idx.Properties; !slices.Equal(got, []string{"name"}) {
			t.Errorf("emitted index properties = %v, want [name]", got)
		}
	}
	if !kinds[IndexRange] || !kinds[IndexFulltext] {
		t.Errorf("emitted kinds = %v; want one IndexRange and one IndexFulltext", kinds)
	}
}

// @fulltext on body and @index on body_fulltext both render {label}_body_fulltext_idx.
func TestIndexes_FulltextRangeNameCollisionDisambiguated(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "indexes_fulltext_collision.yammm")
	indexes, err := Config{}.Indexes(s)
	if err != nil {
		t.Fatalf("a name collision should disambiguate, not fail: %v", err)
	}
	if len(indexes) != 2 {
		t.Fatalf("expected both indexes emitted, got %d: %+v", len(indexes), indexes)
	}
	if indexes[0].Name == indexes[1].Name {
		t.Errorf("colliding indexes still share the name %q", indexes[0].Name)
	}
	for _, idx := range indexes {
		if !strings.Contains(idx.Statement, "`"+idx.Name+"`") {
			t.Errorf("statement does not carry the disambiguated name %q quoted: %s", idx.Name, idx.Statement)
		}
	}
}

// An unresolved supertype would hide whether an @@index argument names a real property.
func TestIndexes_DanglingSupertypeRejectedAtBuild(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), `schema "probe"

type Entity extends common.Base {
	id String primary
	@@index(missingProp)
}
`, "probe.yammm")
	if !s.IsZero() {
		t.Fatal("a dangling qualified supertype must nil the schema")
	}
	if !errors.Is(err, diag.E_UNKNOWN_TYPE) {
		t.Errorf("want E_UNKNOWN_TYPE at Build, got: %v", err)
	}
}

func TestIndexes_FulltextRoundTrip(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), `schema "probe"

type Entity {
	id String primary
	title String required @fulltext
	summary String required
	@@fulltext(title, summary)
}
`, "probe.yammm")
	if err != nil {
		t.Fatalf("builder schema should seal cleanly: %v", err)
	}

	indexes, genErr := Config{}.Indexes(s)
	if genErr != nil {
		t.Fatalf("Indexes: %v", genErr)
	}
	var fulltext []Index
	for _, idx := range indexes {
		if idx.Kind == IndexFulltext {
			fulltext = append(fulltext, idx)
		}
	}
	if len(fulltext) != 2 {
		t.Fatalf("expected the property-level and type-level fulltext indexes, got %d: %+v", len(fulltext), indexes)
	}
	if got := fulltext[0].Properties; !slices.Equal(got, []string{"title"}) {
		t.Errorf("property-level fulltext properties = %v, want [title]", got)
	}
	if got := fulltext[1].Properties; !slices.Equal(got, []string{"title", "summary"}) {
		t.Errorf("type-level fulltext properties = %v, want [title summary]", got)
	}
	for _, idx := range fulltext {
		if !strings.Contains(idx.Statement, "CREATE FULLTEXT INDEX") || !strings.Contains(idx.Statement, "ON EACH") {
			t.Errorf("statement is not the fulltext form: %s", idx.Statement)
		}
	}
}

func TestIndexes_DanglingAliasTargetRejectedAtBuild(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), `schema "probe"

type Entity {
	id String primary
	blob common.Text required @fulltext
}
`, "probe.yammm")
	if !s.IsZero() {
		t.Fatal("a dangling qualified property datatype must nil the schema")
	}
	if !errors.Is(err, diag.E_UNKNOWN_TYPE) {
		t.Errorf("want E_UNKNOWN_TYPE at Build, got: %v", err)
	}
}

func TestIndexes_EmittedNamesAreUnique(t *testing.T) {
	t.Parallel()
	for _, fixture := range []string{"indexes.yammm", "indexes_collision.yammm", "indexes_inherited.yammm"} {
		t.Run(fixture, func(t *testing.T) {
			t.Parallel()
			s := loadSchema(t, fixture)
			indexes, err := Config{}.Indexes(s)
			if err != nil {
				t.Fatalf("Indexes: %v", err)
			}
			seen := make(map[string]Index, len(indexes))
			for _, idx := range indexes {
				if prev, dup := seen[idx.Name]; dup {
					t.Errorf("name %q emitted twice: %v and %v", idx.Name, prev.Properties, idx.Properties)
				}
				seen[idx.Name] = idx
			}
		})
	}
}

func TestUniqueDigestName_AvoidsReservedNames(t *testing.T) {
	t.Parallel()
	// The seed is a name uniqueDigestName would otherwise return, or the reservation is never reached.
	free := uniqueDigestName("n", "identity-one", map[string]bool{})

	taken := map[string]bool{free: true}
	got := uniqueDigestName("n", "identity-one", taken)
	if got == free {
		t.Errorf("uniqueDigestName returned the reserved name %q", got)
	}
	if !strings.HasPrefix(got, free) {
		t.Errorf("uniqueDigestName = %q; want %q lengthened, so the name stays derived from the same identity", got, free)
	}

	// A group of three must not collapse to two names.
	taken[got] = true
	third := uniqueDigestName("n", "identity-one", taken)
	if third == free || third == got {
		t.Errorf("uniqueDigestName returned %q, which is already taken", third)
	}
}

// A statement carries IF NOT EXISTS, so of two constraints sharing a name the server silently skips the
// second.
func TestConstraints_DisambiguationIsUniqueAndReserves(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(context.Background(), `schema "col"
type Item { id String primary
            a_b String required }
type Item_a { id String primary
              b String required }
`, "p.yammm")
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	got, genErr := Config{}.Constraints(s)
	if genErr != nil {
		t.Fatalf("Constraints: %v", genErr)
	}

	seen := make(map[string]Constraint, len(got))
	var collided int
	for _, c := range got {
		if prev, dup := seen[c.Name]; dup {
			t.Errorf("constraint name %q emitted twice: %v(%v) and %v(%v)",
				c.Name, prev.LabelOrType, prev.Properties, c.LabelOrType, c.Properties)
		}
		seen[c.Name] = c
		if !strings.Contains(c.Statement, "CREATE CONSTRAINT `"+c.Name+"` ") {
			t.Errorf("statement %q does not carry its own name %q, quoted", c.Statement, c.Name)
		}
		if strings.HasSuffix(c.Name, "_not_null") {
			continue
		}
		if strings.Contains(c.Name, "_not_null_") {
			collided++
		}
	}
	if collided != 2 {
		t.Errorf("got %d suffixed NOT NULL names; want the two that collide (names: %v)",
			collided, slices.Sorted(maps.Keys(seen)))
	}
}

// Neo4j 5.26 stops the database on a create whose name is 8,150 bytes or more, so a long derived name is cut
// to a digest-suffixed one that fits, and a name that fits is kept.
func TestDerivedNames_ALongNameIsCutToFit(t *testing.T) {
	t.Parallel()
	for _, n := range []int{maxNameBytes - 100, 12000} {
		prop := "p" + strings.Repeat("a", n)
		s := loadSource(t, "schema \"s\"\n\ntype T {\n\t"+prop+" String primary\n\tq String @index\n\t@@index(q, "+prop+")\n}\n")
		indexes, err := Config{}.Indexes(s)
		if err != nil {
			t.Fatalf("Indexes: %v", err)
		}
		constraints, err := Config{}.Constraints(s)
		if err != nil {
			t.Fatalf("Constraints: %v", err)
		}
		names := make([]string, 0, len(indexes)+len(constraints))
		for _, idx := range indexes {
			names = append(names, idx.Name)
		}
		for _, c := range constraints {
			names = append(names, c.Name)
		}
		long := 0
		for _, name := range names {
			if len(name) > maxNameBytes {
				t.Errorf("property of %d bytes: name of %d bytes is past %d", len(prop), len(name), maxNameBytes)
			}
			if len(name) > maxNameBytes-200 {
				long++
			}
		}
		if long == 0 {
			t.Errorf("property of %d bytes: no name reaches the bound, so the case tests nothing: %d names", len(prop), len(names))
		}
	}
}
