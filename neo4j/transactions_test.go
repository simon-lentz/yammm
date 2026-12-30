package neo4j_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/neo4j"
	"github.com/simon-lentz/yammm/schema/cypher"
)

func TestPlan_Transactions(t *testing.T) {
	t.Parallel()
	s := loadFixture(t, "diff")
	const change = "CYPHER 25 ALTER CURRENT GRAPH TYPE "
	for _, tc := range []struct {
		note string
		diffCase
		want [][]string
	}{
		{note: "in sync"},
		{
			note:     "a graph type alone",
			elements: []neo4j.RemoteElement{element("app__Bank", "id! STRING", "&app__Doc")},
			without:  []string{"e:app__Doc", "e::FUNDS"},
			want: [][]string{{
				// The alteration ends the implied label, so it comes before the addition.
				change + "ALTER { (:`app__Bank` => {`id` :: STRING NOT NULL}) }",
				change + "ADD { (:`app__Doc` => {`id` :: STRING NOT NULL, `title` :: STRING NOT NULL, `body` :: STRING, `text` :: STRING, `embedding` :: VECTOR<FLOAT NOT NULL>(4)}) }",
				change + "ADD { ()-[:`FUNDS` => {`amount` :: STRING NOT NULL | INTEGER NOT NULL}]->(:`app__Issue` =>) }",
			}},
		},
		{
			note:    "every step",
			without: []string{"e:app__Bank", "e:app__Issue", "app__Issue_id_unique", "app__Bank_id_unique", "app__Doc_title_idx", "app__Doc_id_unique", "app__Doc_text_fulltext_idx"},
			elements: []neo4j.RemoteElement{
				element("other__Foo", "&app__Bank"),
				element(":FUNDS", "<-other__Foo", "->app__Issue", "amount! STRING | INTEGER"),
				element(":HAS_MEMBER", "<-app__Doc", "->app__Issue", "run_id! STRING"),
			},
			constraints: []neo4j.RemoteConstraint{
				constraint("app__Doc_title_idx", "NODE_PROPERTY_EXISTENCE", "app__Issue", "id"),
				constraint("app__Doc_body_idx", "NODE_PROPERTY_UNIQUENESS", doc, "id"),
				constraint("old", "NODE_KEY", doc, "old"),
			},
			indexes: []neo4j.RemoteIndex{
				backing("app__Doc_body_idx", doc, "id"),
				index("r", "RANGE", "app__Bank", "id"),
				index("s", "RANGE", doc, "old"),
				vector(vectorOptions(8, "COSINE")),
			},
			want: [][]string{
				{
					"DROP CONSTRAINT `app__Doc_title_idx` IF EXISTS",
					change + "DROP { ()-[:`FUNDS` =>]->() }",
					change + "DROP { (:`other__Foo` =>) }",
					change + "ADD { (:`app__Issue` => {`id` :: STRING NOT NULL}) }",
					change + "ADD { (:`app__Bank` => {`id` :: STRING NOT NULL}) }",
					change + "ALTER { (:`app__Doc` =>)-[:`HAS_MEMBER` => {`run_id` :: STRING NOT NULL, `funding` :: STRING}]->(:`app__Issue` =>) }",
					change + "ADD { ()-[:`FUNDS` => {`amount` :: STRING NOT NULL | INTEGER NOT NULL}]->(:`app__Issue` =>) }",
				},
				{"CREATE CONSTRAINT `app__Issue_id_unique` IF NOT EXISTS FOR (n:`app__Issue`) REQUIRE n.`id` IS UNIQUE"},
				{"DROP CONSTRAINT `app__Doc_body_idx` IF EXISTS"},
				{"CREATE CONSTRAINT `app__Doc_id_unique` IF NOT EXISTS FOR (n:`app__Doc`) REQUIRE n.`id` IS UNIQUE"},
				{"DROP INDEX `r` IF EXISTS"},
				{"CREATE CONSTRAINT `app__Bank_id_unique` IF NOT EXISTS FOR (n:`app__Bank`) REQUIRE n.`id` IS UNIQUE"},
				{"DROP CONSTRAINT `old` IF EXISTS"},
				{"DROP INDEX `app__Doc_embedding_vector_idx` IF EXISTS"},
				{"DROP INDEX `s` IF EXISTS"},
				{"CREATE FULLTEXT INDEX `app__Doc_text_fulltext_idx` IF NOT EXISTS FOR (n:`app__Doc`) ON EACH [n.`text`]"},
				{"CREATE INDEX `app__Doc_title_idx` IF NOT EXISTS FOR (n:`app__Doc`) ON (n.`title`)"},
				{"CREATE INDEX `app__Doc_body_idx` IF NOT EXISTS FOR (n:`app__Doc`) ON (n.`body`)"},
				{"CREATE VECTOR INDEX `app__Doc_embedding_vector_idx` IF NOT EXISTS FOR (n:`app__Doc`) ON (n.`embedding`) OPTIONS {indexConfig: {`vector.dimensions`: 4, `vector.similarity_function`: 'cosine'}}"},
			},
		},
		{
			note:    "a key over other properties, dropped after the create that replaces it",
			without: []string{"app__Bank_id_unique", "app__Issue_id_unique"},
			constraints: []neo4j.RemoteConstraint{
				constraint("app__Doc_id_unique", "NODE_KEY", doc, "old", "id"),
				constraint("app__Bank_id_unique", "NODE_PROPERTY_UNIQUENESS", doc, "body"),
			},
			indexes: []neo4j.RemoteIndex{
				index("r", "RANGE", doc, "id"), index("t", "RANGE", "app__Bank", "id"),
				{Name: "app__Issue_id_unique", Type: "LOOKUP", EntityType: "NODE"},
			},
			want: [][]string{
				{"CREATE CONSTRAINT `app__Issue_id_unique_2` IF NOT EXISTS FOR (n:`app__Issue`) REQUIRE n.`id` IS UNIQUE"},
				{"DROP INDEX `r` IF EXISTS"},
				{"CREATE CONSTRAINT `app__Doc_id_unique_2` IF NOT EXISTS FOR (n:`app__Doc`) REQUIRE n.`id` IS UNIQUE"},
				{"DROP INDEX `t` IF EXISTS"},
				{"CREATE CONSTRAINT `app__Bank_id_unique_2` IF NOT EXISTS FOR (n:`app__Bank`) REQUIRE n.`id` IS UNIQUE"},
				{"DROP CONSTRAINT `app__Bank_id_unique` IF EXISTS"},
				{"DROP CONSTRAINT `app__Doc_id_unique` IF EXISTS"},
			},
		},
	} {
		t.Run(tc.note, func(t *testing.T) {
			t.Parallel()
			db := inSync(t, cypher.Config{}, s).with(tc.without, tc.elements, tc.constraints, tc.indexes)
			plan, err := neo4j.Diff(cypher.Config{}, s, db.constraints, db.indexes)
			require.NoError(t, err)
			assert.Equal(t, tc.want, plan.Transactions())
		})
	}
}

func TestPlan_TransactionsKeepAnObjectTakenFromItsDrop(t *testing.T) {
	t.Parallel()
	s := loadFixture(t, "diff")
	db := inSync(t, cypher.Config{}, s).with(nil, nil,
		[]neo4j.RemoteConstraint{constraint("old", "NODE_KEY", doc, "old")}, []neo4j.RemoteIndex{index("s", "RANGE", doc, "old")})
	plan, err := neo4j.Diff(cypher.Config{}, s, db.constraints, db.indexes)
	require.NoError(t, err)
	plan.Constraints.Drop = nil
	assert.Equal(t, [][]string{{"DROP INDEX `s` IF EXISTS"}}, plan.Transactions())
	plan.Indexes.Drop = nil
	assert.Empty(t, plan.Transactions())
}

func TestPlan_TransactionsLeavesTheCallersDropAsItIs(t *testing.T) {
	t.Parallel()
	drop := append(make([]neo4j.RemoteElement, 0, 2), element(":OLD", "x STRING"))
	plan := neo4j.Plan{GraphType: neo4j.GraphTypeDiff{
		Drop: drop,
		Drift: []neo4j.ElementDrift{{
			Desired:  cypher.Element{EntityType: "NODE", LabelOrType: doc, Statement: "ADD"},
			Blockers: neo4j.Blockers{Elements: []neo4j.RemoteElement{element("other__Foo", "&app__Doc")}},
		}},
	}}
	assert.Len(t, plan.Transactions()[0], 3)
	assert.Zero(t, drop[:2][1])
}
