package neo4j_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/neo4j"
	"github.com/simon-lentz/yammm/schema/cypher"
)

func TestDiff_PairsAnIndexWithItsRealisation(t *testing.T) {
	t.Parallel()
	runDiffCases(t, cypher.Config{}, "diff", []diffCase{
		{
			note:    "under another name",
			without: []string{"app__Doc_title_idx", "app__Doc_text_fulltext_idx"},
			indexes: []neo4j.RemoteIndex{index("hand", "RANGE", doc, "title"), index("hand_text", "FULLTEXT", doc, "text")},
			want:    []string{"match i:app__Doc_title_idx by i:hand", "match i:app__Doc_text_fulltext_idx by i:hand_text"},
		},
		{
			note:    "lower case",
			without: []string{"app__Doc_title_idx"},
			indexes: []neo4j.RemoteIndex{
				{Name: "hand", Type: "range", EntityType: "node", State: "online", LabelsOrTypes: []string{doc}, Properties: []string{"title"}},
			},
			want: []string{"match i:app__Doc_title_idx by i:hand"},
		},
		{
			note:    "the declared name wins",
			indexes: []neo4j.RemoteIndex{index("aaa", "RANGE", doc, "title")},
			want:    []string{"drop i:aaa"},
		},
		{
			note:    "then the first name",
			without: []string{"app__Doc_title_idx"},
			indexes: []neo4j.RemoteIndex{index("zzz", "RANGE", doc, "title"), index("aaa", "RANGE", doc, "title")},
			want:    []string{"match i:app__Doc_title_idx by i:aaa", "drop i:zzz"},
		},
		{
			note:    "a definition outranks the name",
			indexes: []neo4j.RemoteIndex{index("app__Doc_title_idx", "RANGE", doc, "old"), index("hand", "RANGE", doc, "title")},
			want:    []string{"match i:app__Doc_title_idx by i:hand", "drop i:app__Doc_title_idx"},
		},
		{
			note: "no declaration of an analyzer, so none is compared",
			indexes: []neo4j.RemoteIndex{
				{Name: "app__Doc_text_fulltext_idx", Type: "FULLTEXT", EntityType: "NODE", LabelsOrTypes: []string{doc}, Properties: []string{"text"}, Options: object{"indexConfig": object{"fulltext.analyzer": "swedish"}}},
			},
		},
		{
			note: "undeclared, on an owned label",
			indexes: []neo4j.RemoteIndex{
				index("r", "RANGE", doc, "old"),
				index("f", "FULLTEXT", doc, "old"),
				index("v", "VECTOR", doc, "old"),
				{Name: "lower", Type: "range", EntityType: "node", LabelsOrTypes: []string{doc}, Properties: []string{"old"}},
			},
			want: []string{
				"drop i:f",
				"drop i:lower",
				"drop i:r",
				"drop i:v",
			},
		},
		{
			note: "on a label the schema does not own",
			indexes: []neo4j.RemoteIndex{
				index("a", "RANGE", "other__Doc", "title"),
				index("b", "RANGE", "app__Gone", "id"),
				index("c", "RANGE", "", "id"),
			},
			want: []string{"excluded 3 indexes"},
		},
		{
			note: "of a kind no schema declares",
			indexes: []neo4j.RemoteIndex{
				index("a", "TEXT", doc, "old"),
				index("b", "POINT", doc, "old"),
				index("c", "BTREE", doc, "old"),
				index("d", "RANGE", ":HAS_MEMBER", "old"),
				index("e", "RANGE", ":app__Doc", "old"),
				index("f", "FULLTEXT", "app__Doc|other__Doc", "text"),
				{Name: "g", Type: "LOOKUP", EntityType: "NODE"},
				backing("h", doc, "old"),
			},
			want: []string{"excluded 8 indexes"},
		},
		{
			note:    "beside an undeclarable one over its definition",
			without: []string{"app__Doc_title_idx", "app__Doc_text_fulltext_idx"},
			indexes: []neo4j.RemoteIndex{index("a", "RANGE", ":app__Doc", "title"), index("b", "FULLTEXT", "app__Doc|other__Doc", "text")},
			want: []string{
				"create i:app__Doc_title_idx",
				"create i:app__Doc_text_fulltext_idx",
				"excluded 2 indexes",
			},
		},
		{
			note:    "no state reported",
			indexes: []neo4j.RemoteIndex{inState(index("app__Doc_title_idx", "RANGE", doc, "title"), "")},
		},
		{
			note: "still populating",
			indexes: []neo4j.RemoteIndex{
				inState(index("app__Doc_title_idx", "RANGE", doc, "title"), "populating"),
				inState(index("app__Doc_text_fulltext_idx", "FULLTEXT", doc, "text"), "POPULATING"),
			},
			want: []string{
				"unverified i:app__Doc_title_idx by i:app__Doc_title_idx: index is still populating; it does not serve queries yet",
				"unverified i:app__Doc_text_fulltext_idx by i:app__Doc_text_fulltext_idx: index is still populating; it does not serve queries yet",
			},
		},
		{
			note: "failed",
			indexes: []neo4j.RemoteIndex{
				inState(index("app__Doc_title_idx", "RANGE", doc, "title"), "FAILED"),
				inState(index("app__Doc_text_fulltext_idx", "FULLTEXT", doc, "text"), "FAILED"),
			},
			want: []string{
				`drift i:app__Doc_title_idx drops i:app__Doc_title_idx: index "app__Doc_title_idx" is in state FAILED and does not serve queries; drop and recreate it`,
				`drift i:app__Doc_text_fulltext_idx drops i:app__Doc_text_fulltext_idx: index "app__Doc_text_fulltext_idx" is in state FAILED and does not serve queries; drop and recreate it`,
			},
		},
		{
			note: "failed, beside another over its definition and the holder of its name",
			indexes: []neo4j.RemoteIndex{
				inState(index("aaa", "RANGE", doc, "title"), "FAILED"),
				index("zzz", "RANGE", doc, "title"),
				index("app__Doc_title_idx", "RANGE", doc, "old"),
			},
			want: []string{
				`drift i:app__Doc_title_idx drops i:aaa i:app__Doc_title_idx i:zzz: index "aaa" is in state FAILED and does not serve queries; drop and recreate it; name "app__Doc_title_idx" is already held by a RANGE index on app__Doc(old); drop it before this index can be created; this definition is already served by index "zzz"; drop it before this index can be created`,
			},
		},
	})
}

func TestDiff_AHeldNameBlocksAnIndex(t *testing.T) {
	t.Parallel()
	runDiffCases(t, cypher.Config{}, "diff", []diffCase{
		{
			note: "by an owned index of another definition",
			indexes: []neo4j.RemoteIndex{
				index("app__Doc_title_idx", "RANGE", doc, "old", "older"),
				index("app__Doc_text_fulltext_idx", "FULLTEXT", doc, "old"),
			},
			want: []string{
				`drift i:app__Doc_title_idx drops i:app__Doc_title_idx: name "app__Doc_title_idx" is already held by a RANGE index on app__Doc(old, older); drop it before this index can be created`,
				`drift i:app__Doc_text_fulltext_idx drops i:app__Doc_text_fulltext_idx: name "app__Doc_text_fulltext_idx" is already held by a FULLTEXT index on app__Doc(old); drop it before this index can be created`,
			},
		},
		{
			note: "by an index of another kind",
			indexes: []neo4j.RemoteIndex{
				index("app__Doc_title_idx", "FULLTEXT", doc, "title"),
				index("app__Doc_body_idx", "TEXT", doc, "body"),
			},
			want: []string{
				`drift i:app__Doc_title_idx drops i:app__Doc_title_idx: name "app__Doc_title_idx" is already held by a FULLTEXT index on app__Doc(title); drop it before this index can be created`,
				`drift i:app__Doc_body_idx drops i:app__Doc_body_idx: name "app__Doc_body_idx" is already held by a TEXT index on app__Doc(body); drop it before this index can be created`,
			},
		},
		{
			note:    "by a LOOKUP index",
			indexes: []neo4j.RemoteIndex{{Name: "app__Doc_title_idx", Type: "LOOKUP", EntityType: "NODE"}},
			want: []string{
				`drift i:app__Doc_title_idx drops i:app__Doc_title_idx: name "app__Doc_title_idx" is already held by a LOOKUP index on no label; drop it before this index can be created`,
			},
		},
		{
			note: "by an index on other labels or a relationship type",
			indexes: []neo4j.RemoteIndex{
				index("app__Doc_text_fulltext_idx", "FULLTEXT", "other__Doc|app__Doc", "text"),
				index("app__Doc_title_idx", "RANGE", ":OTHER", "x"),
			},
			want: []string{
				`drift i:app__Doc_title_idx drops i:app__Doc_title_idx: name "app__Doc_title_idx" is already held by a RANGE index on relationship type OTHER(x); drop it before this index can be created`,
				`drift i:app__Doc_text_fulltext_idx drops i:app__Doc_text_fulltext_idx: name "app__Doc_text_fulltext_idx" is already held by a FULLTEXT index on other__Doc|app__Doc(text); drop it before this index can be created`,
			},
		},
		{
			note:    "by a constraint with no backing index",
			without: []string{"app__Doc_title_idx", "app__Doc_body_idx"},
			constraints: []neo4j.RemoteConstraint{
				constraint("app__Doc_title_idx", "NODE_PROPERTY_EXISTENCE", "other__Doc", "x"),
				constraint("app__Doc_body_idx", "RELATIONSHIP_PROPERTY_EXISTENCE", ":OTHER", "x"),
			},
			want: []string{
				`drift i:app__Doc_title_idx drops c:app__Doc_title_idx: name "app__Doc_title_idx" is already held by a NODE_PROPERTY_EXISTENCE constraint on other__Doc(x)` + oneNamespace + `; drop it before this index can be created`,
				`drift i:app__Doc_body_idx drops c:app__Doc_body_idx: name "app__Doc_body_idx" is already held by a RELATIONSHIP_PROPERTY_EXISTENCE constraint on relationship type OTHER(x)` + oneNamespace + `; drop it before this index can be created`,
			},
		},
		{
			note:        "by a backing index, which stands for its constraint",
			constraints: []neo4j.RemoteConstraint{constraint("app__Doc_title_idx", "NODE_PROPERTY_UNIQUENESS", "other__Doc", "x")},
			indexes:     []neo4j.RemoteIndex{backing("app__Doc_title_idx", "other__Doc", "x")},
			want: []string{
				`drift i:app__Doc_title_idx drops i:app__Doc_title_idx: name "app__Doc_title_idx" is already held by the index backing constraint "app__Doc_title_idx"; drop that constraint before this index can be created`,
			},
		},
		{
			note:    "by the realisation of another declaration",
			without: []string{"app__Doc_title_idx"},
			indexes: []neo4j.RemoteIndex{index("app__Doc_body_idx", "RANGE", doc, "title")},
			want: []string{
				`drift i:app__Doc_title_idx drops i:app__Doc_body_idx: index "app__Doc_body_idx" realises this declaration and the plan drops it; this index is created again`,
				`drift i:app__Doc_body_idx drops i:app__Doc_body_idx: name "app__Doc_body_idx" is already held by a RANGE index on app__Doc(title)` + anotherDeclarations,
			},
		},
		{
			note:        "by a constraint that also blocks an element",
			without:     []string{"e:app__Doc", "app__Doc_body_idx"},
			constraints: []neo4j.RemoteConstraint{constraint("app__Doc_body_idx", "NODE_PROPERTY_EXISTENCE", doc, "title")},
			want: []string{
				`drift e:app__Doc drops c:app__Doc_body_idx: a NODE_PROPERTY_EXISTENCE constraint "app__Doc_body_idx" is on app__Doc` + besideASingle,
				`drift i:app__Doc_body_idx drops c:app__Doc_body_idx: name "app__Doc_body_idx" is already held by a NODE_PROPERTY_EXISTENCE constraint on app__Doc(title)` + oneNamespace + `; drop it before this index can be created`,
			},
		},
		{
			note:        "by the constraint of another declaration and its backing index",
			without:     []string{"app__Doc_id_unique"},
			constraints: []neo4j.RemoteConstraint{constraint("app__Doc_body_idx", "NODE_PROPERTY_UNIQUENESS", doc, "id")},
			indexes:     []neo4j.RemoteIndex{backing("app__Doc_body_idx", doc, "id")},
			want: []string{
				`drift c:app__Doc_id_unique drops c:app__Doc_body_idx: a NODE_PROPERTY_UNIQUENESS constraint "app__Doc_body_idx" realises this declaration and the plan drops it; this constraint is created again`,
				`drift i:app__Doc_body_idx drops i:app__Doc_body_idx: name "app__Doc_body_idx" is already held by the index backing constraint "app__Doc_body_idx"; it realises another declaration in this schema, so drop that constraint, and that declaration is created again`,
			},
		},
		{
			note:        "not while it is held by nothing",
			constraints: []neo4j.RemoteConstraint{constraint("old", "NODE_PROPERTY_EXISTENCE", "other__Doc", "x")},
			indexes:     []neo4j.RemoteIndex{index("old_idx", "TEXT", doc, "title")},
			want:        []string{"excluded 1 constraints", "excluded 1 indexes"},
		},
	})
}

func TestDiff_ComparesAVectorIndexsSettings(t *testing.T) {
	t.Parallel()
	runDiffCases(t, cypher.Config{}, "diff", []diffCase{
		{
			note:    "another dimension",
			indexes: []neo4j.RemoteIndex{vector(vectorOptions(3, "COSINE"))},
			want: []string{
				"drift i:app__Doc_embedding_vector_idx drops i:app__Doc_embedding_vector_idx: vector dimension mismatch: schema 4, database 3",
			},
		},
		{
			note:    "another similarity",
			indexes: []neo4j.RemoteIndex{vector(vectorOptions(4, "EUCLIDEAN"))},
			want: []string{
				"drift i:app__Doc_embedding_vector_idx drops i:app__Doc_embedding_vector_idx: vector similarity mismatch: schema cosine, database EUCLIDEAN",
			},
		},
		{
			note:    "no settings",
			indexes: []neo4j.RemoteIndex{vector(nil)},
			want: []string{
				"unverified i:app__Doc_embedding_vector_idx by i:app__Doc_embedding_vector_idx: database reported no vector configuration; dimension and similarity not compared",
			},
		},
		{
			note:    "the dimension alone",
			indexes: []neo4j.RemoteIndex{vector(object{"indexConfig": object{"vector.dimensions": int64(4)}})},
			want: []string{
				"unverified i:app__Doc_embedding_vector_idx by i:app__Doc_embedding_vector_idx: database reported no vector similarity function; it was not compared",
			},
		},
		{
			note:    "the similarity alone",
			indexes: []neo4j.RemoteIndex{vector(object{"indexConfig": object{"vector.similarity_function": "cosine"}})},
			want: []string{
				"unverified i:app__Doc_embedding_vector_idx by i:app__Doc_embedding_vector_idx: database reported no vector dimension; it was not compared",
			},
		},
		{
			note:    "another dimension and no similarity",
			indexes: []neo4j.RemoteIndex{vector(object{"indexConfig": object{"vector.dimensions": int64(3)}})},
			want: []string{
				"drift i:app__Doc_embedding_vector_idx drops i:app__Doc_embedding_vector_idx: vector dimension mismatch: schema 4, database 3",
			},
		},
		{
			note:    "another dimension outranks the state",
			indexes: []neo4j.RemoteIndex{inState(vector(vectorOptions(3, "COSINE")), "POPULATING")},
			want: []string{
				"drift i:app__Doc_embedding_vector_idx drops i:app__Doc_embedding_vector_idx: vector dimension mismatch: schema 4, database 3",
			},
		},
		{
			note:    "the state outranks no settings",
			indexes: []neo4j.RemoteIndex{inState(vector(nil), "FAILED")},
			want: []string{
				`drift i:app__Doc_embedding_vector_idx drops i:app__Doc_embedding_vector_idx: index "app__Doc_embedding_vector_idx" is in state FAILED and does not serve queries; drop and recreate it`,
			},
		},
	})
}

func TestDeclarableIndexType(t *testing.T) {
	t.Parallel()
	for remoteType, want := range map[string]bool{
		"RANGE": true, "range": true, "VECTOR": true, "Vector": true, "FULLTEXT": true, "FullText": true,
		"TEXT": false, "POINT": false, "BTREE": false, "LOOKUP": false, "": false, "UNKNOWN": false,
	} {
		assert.Equal(t, want, neo4j.DeclarableIndexType(remoteType), remoteType)
	}
}

func TestRemoteIndex_Declarable(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		index neo4j.RemoteIndex
		want  bool
	}{
		{index("i", "RANGE", doc, "title"), true},
		{neo4j.RemoteIndex{Type: "fulltext", EntityType: "node", LabelsOrTypes: []string{doc}}, true},
		{index("i", "RANGE", "", "title"), true},
		{index("i", "FULLTEXT", "app__Doc|app__Bank", "title"), false},
		{index("i", "RANGE", ":HAS_MEMBER", "title"), false},
		{neo4j.RemoteIndex{Type: "RANGE", LabelsOrTypes: []string{doc}}, false},
		{index("i", "POINT", doc, "title"), false},
		{index("i", "", doc, "title"), false},
		{backing("i", doc, "title"), false},
	} {
		assert.Equal(t, tc.want, tc.index.Declarable(), "%+v", tc.index)
	}
}

// In a chain, each declaration is realised by the index that holds the next one's name, so each drifts only
// after the next one has.
func TestDiff_ANameChainCostsLinearWork(t *testing.T) {
	raceskip.Skip(t)
	cost := func(n int) float64 {
		var src strings.Builder
		src.WriteString("schema \"app\"\n\ntype T {\n\tid String primary\n")
		var rows []neo4j.RemoteIndex
		for i := range n + 1 {
			fmt.Fprintf(&src, "\tp%04d String @index\n", i)
			if i < n {
				rows = append(rows, index(fmt.Sprintf("app__T_p%04d_idx", i+1), "RANGE", "app__T", fmt.Sprintf("p%04d", i)))
			}
		}
		src.WriteString("}\n")
		s := loadString(t, src.String())
		plan, err := neo4j.Diff(cypher.Config{Edition: cypher.Community}, s, nil, rows)
		require.NoError(t, err)
		require.Len(t, plan.Indexes.Drift, n+1)
		return testing.AllocsPerRun(3, func() {
			if _, err := neo4j.Diff(cypher.Config{Edition: cypher.Community}, s, nil, rows); err != nil {
				t.Fatal(err)
			}
		})
	}
	assert.Less(t, cost(400)/cost(200), 2.5)
}
