package neo4j_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/neo4j"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

// database is what SHOW CONSTRAINTS and SHOW INDEXES report.
type database struct {
	constraints []neo4j.RemoteConstraint
	indexes     []neo4j.RemoteIndex
}

// inSync returns the database that holds each constraint and index s declares under c, but an index that a
// constraint serves. It lists no backing index.
func inSync(t *testing.T, c cypher.Config, s schema.Schema) database {
	t.Helper()
	var db database
	constraints, err := c.Constraints(s)
	require.NoError(t, err)
	for _, d := range constraints {
		on := d.LabelOrType
		if d.Kind == cypher.ConstraintRelationshipNotNull || d.Kind == cypher.ConstraintRelationshipType {
			on = ":" + on
		}
		row := constraint(d.Name, d.Kind.String(), on, d.Properties...)
		row.PropertyType = d.TypeExpr
		db.constraints = append(db.constraints, row)
	}
	indexes, err := c.Indexes(s)
	require.NoError(t, err)
	for _, d := range indexes {
		if slices.ContainsFunc(constraints, func(k cypher.Constraint) bool {
			return d.Kind == cypher.IndexRange && k.LabelOrType == d.Label && slices.Equal(k.Properties, d.Properties) &&
				(k.Kind == cypher.ConstraintUnique || k.Kind == cypher.ConstraintNodeKey)
		}) {
			continue
		}
		row := index(d.Name, d.Kind.String(), d.Label, d.Properties...)
		if d.Kind == cypher.IndexVector {
			row.Options = vectorOptions(d.VectorDimensions, strings.ToUpper(d.VectorSimilarity))
		}
		db.indexes = append(db.indexes, row)
	}
	return db
}

// with returns db without the named rows, and with each row added. An added row takes the place of every row
// of its name.
func (db database) with(without []string, constraints []neo4j.RemoteConstraint, indexes []neo4j.RemoteIndex) database {
	gone := slices.Clone(without)
	for _, rc := range constraints {
		gone = append(gone, rc.Name)
	}
	for _, ri := range indexes {
		gone = append(gone, ri.Name)
	}
	return database{
		constraints: append(slices.DeleteFunc(slices.Clone(db.constraints), func(rc neo4j.RemoteConstraint) bool { return slices.Contains(gone, rc.Name) }), constraints...),
		indexes:     append(slices.DeleteFunc(slices.Clone(db.indexes), func(ri neo4j.RemoteIndex) bool { return slices.Contains(gone, ri.Name) }), indexes...),
	}
}

// constraint and index return a row on the labels "A|B" names, on the relationship type ":T" names, or on none.
func constraint(name, typ, on string, props ...string) neo4j.RemoteConstraint {
	entityType, names := place(on)
	return neo4j.RemoteConstraint{Name: name, Type: typ, EntityType: entityType, LabelsOrTypes: names, Properties: props}
}

func index(name, typ, on string, props ...string) neo4j.RemoteIndex {
	entityType, names := place(on)
	return neo4j.RemoteIndex{Name: name, Type: typ, EntityType: entityType, State: "ONLINE", LabelsOrTypes: names, Properties: props}
}

func place(on string) (entityType string, names []string) {
	relType, isType := strings.CutPrefix(on, ":")
	switch {
	case isType:
		return "RELATIONSHIP", []string{relType}
	case on == "":
		return "NODE", nil
	default:
		return "NODE", strings.Split(on, "|")
	}
}

func typed(name, typ, on, prop, propertyType string) neo4j.RemoteConstraint {
	rc := constraint(name, typ, on, prop)
	rc.PropertyType = propertyType
	return rc
}

// backing is the index of the constraint of its name.
func backing(name, label string, props ...string) neo4j.RemoteIndex {
	ri := index(name, "RANGE", label, props...)
	ri.OwningConstraint = name
	return ri
}

func inState(ri neo4j.RemoteIndex, state string) neo4j.RemoteIndex {
	ri.State = state
	return ri
}

// vector is the row of Doc's vector index.
func vector(options object) neo4j.RemoteIndex {
	ri := index("app__Doc_embedding_vector_idx", "VECTOR", doc, "embedding")
	ri.Options = options
	return ri
}

func vectorOptions(dimensions int, similarity string) object {
	return object{"indexConfig": object{"vector.dimensions": int64(dimensions), "vector.similarity_function": similarity}}
}

// planOf checks what holds of every plan and returns the plan of s under c over db as lines. A declaration
// that an object of its own name matches draws no line.
func planOf(t *testing.T, c cypher.Config, s schema.Schema, db database) []string {
	t.Helper()
	given := database{slices.Clone(db.constraints), slices.Clone(db.indexes)}
	plan, err := neo4j.Diff(c, s, given.constraints, given.indexes)
	require.NoError(t, err)
	require.Equal(t, db, given, "Diff reordered its arguments")
	slices.Reverse(given.constraints)
	slices.Reverse(given.indexes)
	reversed, err := neo4j.Diff(c, s, given.constraints, given.indexes)
	require.NoError(t, err)
	require.Empty(t, cmp.Diff(plan, reversed), "the plan depends on the order of the rows")

	r := reader{t: t, db: db, removed: map[string]bool{}, filed: map[string]bool{}}
	r.read(plan)
	for _, rc := range db.constraints {
		if !r.filed["c:"+rc.Name] && !r.removed["c:"+rc.Name] {
			r.constraintsLeft++
		}
	}
	for _, ri := range db.indexes {
		if !r.filed["i:"+ri.Name] && !r.removed[target(ri)] {
			r.indexesLeft++
		}
	}
	assert.Equal(t, r.constraintsLeft, plan.Constraints.Excluded, "each remote constraint in no other place is excluded")
	assert.Equal(t, r.indexesLeft, plan.Indexes.Excluded, "each remote index in no other place is excluded")

	constraints, err := c.Constraints(s)
	require.NoError(t, err)
	assert.Empty(t, cmp.Diff(constraints, r.constraints, byName), "each declared constraint is in one place")
	indexes, err := c.Indexes(s)
	require.NoError(t, err)
	assert.Empty(t, cmp.Diff(indexes, r.indexes, byName), "each declared index is in one place")
	return r.lines
}

var byName = cmp.Options{
	cmpopts.SortSlices(func(a, b cypher.Constraint) bool { return a.Name < b.Name }),
	cmpopts.SortSlices(func(a, b cypher.Index) bool { return a.Name < b.Name }),
}

// target names the object whose drop removes ri.
func target(ri neo4j.RemoteIndex) string {
	if ri.OwningConstraint != "" {
		return "c:" + ri.OwningConstraint
	}
	return "i:" + ri.Name
}

// reader renders a plan, and gathers the declarations it holds and what becomes of each remote row.
type reader struct {
	t                            *testing.T
	db                           database
	lines                        []string
	constraints                  []cypher.Constraint
	indexes                      []cypher.Index
	filed, removed               map[string]bool
	constraintsLeft, indexesLeft int
}

func (r *reader) read(p neo4j.Plan) {
	for _, m := range p.Constraints.Match {
		r.constraints = append(r.constraints, m.Desired)
		r.matched("c:"+m.Desired.Name, r.constraintRow(m.Actual))
	}
	for _, d := range p.Constraints.Drift {
		r.constraints = append(r.constraints, d.Desired)
		r.drifted("c:"+d.Desired.Name, d.Blockers, d.Reason)
	}
	for _, d := range p.Constraints.Create {
		r.constraints = append(r.constraints, d)
		r.linef("create c:%s", d.Name)
	}
	for _, rc := range p.Constraints.Drop {
		r.dropped(r.constraintRow(rc))
	}
	for _, m := range p.Indexes.Match {
		r.indexes = append(r.indexes, m.Desired)
		r.matched("i:"+m.Desired.Name, r.indexRow(m.Actual))
	}
	for _, d := range p.Indexes.Drift {
		r.indexes = append(r.indexes, d.Desired)
		r.drifted("i:"+d.Desired.Name, d.Blockers, d.Reason)
	}
	for _, d := range p.Indexes.Create {
		r.indexes = append(r.indexes, d)
		r.linef("create i:%s", d.Name)
	}
	for _, u := range p.Indexes.Unverified {
		r.indexes = append(r.indexes, u.Desired)
		r.linef("unverified i:%s by %s: %s", u.Desired.Name, r.file(r.indexRow(u.Actual)), u.Reason)
	}
	for _, d := range p.Indexes.Served {
		r.indexes = append(r.indexes, d.Desired)
		assert.Contains(r.t, r.constraints, d.Constraint)
		r.linef("served i:%s by c:%s", d.Desired.Name, d.Constraint.Name)
	}
	for _, ri := range p.Indexes.Drop {
		assert.Empty(r.t, ri.OwningConstraint, "a backing index is never a Drop")
		r.dropped(r.indexRow(ri))
	}
	if p.Constraints.Excluded > 0 {
		r.linef("excluded %d constraints", p.Constraints.Excluded)
	}
	if p.Indexes.Excluded > 0 {
		r.linef("excluded %d indexes", p.Indexes.Excluded)
	}
}

func (r *reader) linef(format string, args ...any) {
	r.lines = append(r.lines, fmt.Sprintf(format, args...))
}

func (r *reader) matched(desired, actual string) {
	if r.file(actual) != desired {
		r.linef("match %s by %s", desired, actual)
	}
}

func (r *reader) drifted(desired string, b neo4j.Blockers, reason string) {
	var names []string
	for _, rc := range b.Constraints {
		names = append(names, r.constraintRow(rc))
		r.removed["c:"+rc.Name] = true
	}
	for _, ri := range b.Indexes {
		names = append(names, r.indexRow(ri))
		r.removed[target(ri)] = true
	}
	assert.NotEmpty(r.t, names, "a drift has a blocker")
	r.linef("drift %s drops %s: %s", desired, strings.Join(names, " "), reason)
}

func (r *reader) dropped(row string) {
	assert.False(r.t, r.removed[row], "%s is a blocker and a Drop", row)
	r.linef("drop %s", r.file(row))
	r.removed[row] = true
}

// file records that a bucket holds row, which no other may.
func (r *reader) file(row string) string {
	assert.False(r.t, r.filed[row], "%s is in two places", row)
	r.filed[row] = true
	return row
}

// constraintRow and indexRow name a row of the plan, which is the database's own row whole.
func (r *reader) constraintRow(rc neo4j.RemoteConstraint) string {
	assert.Contains(r.t, r.db.constraints, rc)
	return "c:" + rc.Name
}

func (r *reader) indexRow(ri neo4j.RemoteIndex) string {
	assert.Contains(r.t, r.db.indexes, ri)
	return "i:" + ri.Name
}

const (
	doc  = "app__Doc"
	pair = "keys__Pair"
)

// diffCase is a database that differs from the one in sync, and the lines of the plan over it.
type diffCase struct {
	note        string
	without     []string
	constraints []neo4j.RemoteConstraint
	indexes     []neo4j.RemoteIndex
	want        []string
}

func runDiffCases(t *testing.T, c cypher.Config, fixture string, cases []diffCase) {
	t.Helper()
	s := loadFixture(t, fixture)
	for _, tc := range cases {
		t.Run(tc.note, func(t *testing.T) {
			t.Parallel()
			got := planOf(t, c, s, inSync(t, c, s).with(tc.without, tc.constraints, tc.indexes))
			assert.Empty(t, cmp.Diff(tc.want, got))
		})
	}
}

// The clauses a drift's Reason repeats.
const (
	equivalent          = "; the server refuses a constraint whose backing index an equivalent index provides, so drop that index before this constraint can be created"
	otherKind           = "; the server refuses a UNIQUE and a NODE KEY constraint over the same label and properties in the same order, so drop it before this constraint can be created"
	existence           = "; the NODE KEY also requires every node to hold each key property, and the server refuses it after the drop while a node lacks one, leaving the key without a uniqueness constraint"
	oneNamespace        = ", and index and constraint names share one namespace"
	anotherDeclarations = "; it realises another declaration in this schema, so drop it, and that declaration is created again under its own name"
)

func TestDiff_PairsAConstraintWithItsRealisation(t *testing.T) {
	t.Parallel()
	runDiffCases(t, cypher.Config{}, "diff", []diffCase{
		{note: "in sync"},
		{
			note:        "under another name",
			without:     []string{"app__Doc_id_unique"},
			constraints: []neo4j.RemoteConstraint{constraint("hand", "NODE_PROPERTY_UNIQUENESS", doc, "id")},
			want:        []string{"match c:app__Doc_id_unique by c:hand"},
		},
		{
			note:        "a lower-case kind",
			without:     []string{"app__Doc_id_unique"},
			constraints: []neo4j.RemoteConstraint{constraint("hand", "node_property_uniqueness", doc, "id")},
			want:        []string{"match c:app__Doc_id_unique by c:hand"},
		},
		{
			note: "undeclared, in lower case",
			constraints: []neo4j.RemoteConstraint{
				{Name: "a", Type: "node_property_existence", EntityType: "node", LabelsOrTypes: []string{doc}, Properties: []string{"old"}},
				{Name: "b", Type: "relationship_property_existence", EntityType: "relationship", LabelsOrTypes: []string{"HAS_MEMBER"}, Properties: []string{"old"}},
			},
			want: []string{"drop c:a", "drop c:b"},
		},
		{
			note:        "the declared name wins",
			constraints: []neo4j.RemoteConstraint{constraint("aaa", "NODE_PROPERTY_UNIQUENESS", doc, "id")},
			want:        []string{"drop c:aaa"},
		},
		{
			note:    "then the first name",
			without: []string{"app__Doc_id_unique"},
			constraints: []neo4j.RemoteConstraint{
				constraint("zzz", "NODE_PROPERTY_UNIQUENESS", doc, "id"),
				constraint("aaa", "NODE_PROPERTY_UNIQUENESS", doc, "id"),
			},
			want: []string{"match c:app__Doc_id_unique by c:aaa", "drop c:zzz"},
		},
		{
			note:        "the type expression in another case",
			constraints: []neo4j.RemoteConstraint{typed("app__Doc_title_type", "NODE_PROPERTY_TYPE", doc, "title", "string")},
		},
		{
			note:        "another type",
			constraints: []neo4j.RemoteConstraint{typed("app__Doc_title_type", "NODE_PROPERTY_TYPE", doc, "title", "INTEGER")},
			want:        []string{"drift c:app__Doc_title_type drops c:app__Doc_title_type: property type mismatch: schema STRING, database INTEGER"},
		},
		{
			note: "another relationship type expression",
			constraints: []neo4j.RemoteConstraint{
				typed("HAS_MEMBER_run_id_rel_type", "RELATIONSHIP_PROPERTY_TYPE", ":HAS_MEMBER", "run_id", "INTEGER"),
			},
			want: []string{
				"drift c:HAS_MEMBER_run_id_rel_type drops c:HAS_MEMBER_run_id_rel_type: property type mismatch: schema STRING, database INTEGER",
			},
		},
		{
			note: "undeclared, on an owned label",
			constraints: []neo4j.RemoteConstraint{
				constraint("old", "NODE_PROPERTY_EXISTENCE", doc, "old"),
				typed("old_type", "NODE_PROPERTY_TYPE", doc, "old", "STRING"),
				constraint("old_unique", "NODE_PROPERTY_UNIQUENESS", doc, "old"),
				constraint("old_key", "NODE_KEY", doc, "old"),
			},
			want: []string{
				"drop c:old",
				"drop c:old_key",
				"drop c:old_type",
				"drop c:old_unique",
			},
		},
		{
			note: "undeclared, on an owned relationship type or of an optional property",
			constraints: []neo4j.RemoteConstraint{
				constraint("old", "RELATIONSHIP_PROPERTY_EXISTENCE", ":HAS_MEMBER", "old"),
				typed("old_type", "RELATIONSHIP_PROPERTY_TYPE", ":HAS_MEMBER", "old", "STRING"),
				constraint("HAS_MEMBER_funding_rel_not_null", "RELATIONSHIP_PROPERTY_EXISTENCE", ":HAS_MEMBER", "funding"),
			},
			want: []string{
				"drop c:HAS_MEMBER_funding_rel_not_null",
				"drop c:old",
				"drop c:old_type",
			},
		},
		{
			note: "on a label or type the schema does not own",
			constraints: []neo4j.RemoteConstraint{
				constraint("a", "NODE_PROPERTY_UNIQUENESS", "other__Doc", "id"),
				constraint("b", "NODE_PROPERTY_UNIQUENESS", "app__legacy__Doc", "id"),
				constraint("c", "NODE_PROPERTY_UNIQUENESS", "app__Doc__Nested", "id"),
				constraint("d", "NODE_PROPERTY_UNIQUENESS", "Doc", "id"),
				constraint("e", "RELATIONSHIP_PROPERTY_EXISTENCE", ":OTHER", "x"),
				constraint("f", "RELATIONSHIP_PROPERTY_EXISTENCE", ":app__Doc", "x"),
			},
			want: []string{"excluded 6 constraints"},
		},
		{
			note: "of a kind no schema declares, or on the other entity type",
			constraints: []neo4j.RemoteConstraint{
				constraint("a", "NODE_LABEL_EXISTENCE", doc, "x"),
				constraint("b", "RELATIONSHIP_PROPERTY_EXISTENCE", doc, "x"),
				constraint("c", "NODE_PROPERTY_EXISTENCE", ":HAS_MEMBER", "x"),
				constraint("d", "RELATIONSHIP_PROPERTY_UNIQUENESS", ":HAS_MEMBER", "x"),
				constraint("e", "NODE_PROPERTY_UNIQUENESS", ":app__Doc", "id"),
			},
			want: []string{"excluded 5 constraints"},
		},
		{
			note:        "owned through its second label",
			without:     []string{"app__Doc_id_unique"},
			constraints: []neo4j.RemoteConstraint{constraint("two", "NODE_PROPERTY_UNIQUENESS", "other__Doc|app__Doc", "id")},
			want:        []string{"match c:app__Doc_id_unique by c:two"},
		},
		{
			note:        "on no label",
			constraints: []neo4j.RemoteConstraint{constraint("bare", "NODE_PROPERTY_UNIQUENESS", "", "id")},
			want:        []string{"excluded 1 constraints"},
		},
	})
}

// The server writes a union's members in its own order.
func TestDiff_ComparesAUnionsTypesAsASet(t *testing.T) {
	t.Parallel()
	runDiffCases(t, cypher.Config{}, "diff", []diffCase{
		{
			note: "another order",
			constraints: []neo4j.RemoteConstraint{
				typed("FUNDS_amount_rel_type", "RELATIONSHIP_PROPERTY_TYPE", ":FUNDS", "amount", "STRING | INTEGER"),
			},
		},
		{
			note: "no spaces, in lower case",
			constraints: []neo4j.RemoteConstraint{
				typed("FUNDS_amount_rel_type", "RELATIONSHIP_PROPERTY_TYPE", ":FUNDS", "amount", "integer|string"),
			},
		},
		{
			note: "a member twice",
			constraints: []neo4j.RemoteConstraint{
				typed("FUNDS_amount_rel_type", "RELATIONSHIP_PROPERTY_TYPE", ":FUNDS", "amount", "STRING | INTEGER | STRING"),
			},
		},
		{
			note: "one member of the two",
			constraints: []neo4j.RemoteConstraint{
				typed("FUNDS_amount_rel_type", "RELATIONSHIP_PROPERTY_TYPE", ":FUNDS", "amount", "STRING"),
			},
			want: []string{
				"drift c:FUNDS_amount_rel_type drops c:FUNDS_amount_rel_type: property type mismatch: schema STRING | INTEGER, database STRING",
			},
		},
		{
			note: "a third member",
			constraints: []neo4j.RemoteConstraint{
				typed("FUNDS_amount_rel_type", "RELATIONSHIP_PROPERTY_TYPE", ":FUNDS", "amount", "STRING | INTEGER | FLOAT"),
			},
			want: []string{
				"drift c:FUNDS_amount_rel_type drops c:FUNDS_amount_rel_type: property type mismatch: schema STRING | INTEGER, database STRING | INTEGER | FLOAT",
			},
		},
		{
			note: "a list of the union",
			constraints: []neo4j.RemoteConstraint{
				typed("FUNDS_amount_rel_type", "RELATIONSHIP_PROPERTY_TYPE", ":FUNDS", "amount", "LIST<STRING | INTEGER>"),
			},
			want: []string{
				"drift c:FUNDS_amount_rel_type drops c:FUNDS_amount_rel_type: property type mismatch: schema STRING | INTEGER, database LIST<STRING | INTEGER>",
			},
		},
	})
}

func TestDiff_AHeldNameBlocksAConstraint(t *testing.T) {
	t.Parallel()
	runDiffCases(t, cypher.Config{}, "diff", []diffCase{
		{
			note:        "by an owned constraint of another definition",
			constraints: []neo4j.RemoteConstraint{constraint("app__Doc_title_not_null", "NODE_PROPERTY_UNIQUENESS", doc, "old", "older")},
			want: []string{
				`drift c:app__Doc_title_not_null drops c:app__Doc_title_not_null: constraint "app__Doc_title_not_null" exists with a different definition: schema NODE_PROPERTY_EXISTENCE(title), database NODE_PROPERTY_UNIQUENESS(old, older)`,
			},
		},
		{
			note:        "by a constraint on another label",
			constraints: []neo4j.RemoteConstraint{constraint("app__Doc_id_unique", "NODE_PROPERTY_UNIQUENESS", "other__Doc", "id")},
			want: []string{
				`drift c:app__Doc_id_unique drops c:app__Doc_id_unique: name "app__Doc_id_unique" is already held by a NODE_PROPERTY_UNIQUENESS constraint on other__Doc; drop it before this constraint can be created`,
			},
		},
		{
			note: "by a constraint on another relationship type",
			constraints: []neo4j.RemoteConstraint{
				constraint("HAS_MEMBER_run_id_rel_not_null", "RELATIONSHIP_PROPERTY_EXISTENCE", ":OTHER", "run_id"),
			},
			want: []string{
				`drift c:HAS_MEMBER_run_id_rel_not_null drops c:HAS_MEMBER_run_id_rel_not_null: name "HAS_MEMBER_run_id_rel_not_null" is already held by a RELATIONSHIP_PROPERTY_EXISTENCE constraint on relationship type OTHER; drop it before this constraint can be created`,
			},
		},
		{
			note:    "by an index",
			indexes: []neo4j.RemoteIndex{index("app__Doc_title_not_null", "TEXT", doc, "z")},
			want: []string{
				`drift c:app__Doc_title_not_null drops i:app__Doc_title_not_null: name "app__Doc_title_not_null" is already held by a TEXT index on app__Doc` + oneNamespace + `; drop it before this constraint can be created`,
			},
		},
		{
			note:    "by an index of the other entity type",
			indexes: []neo4j.RemoteIndex{index("app__Doc_title_not_null", "TEXT", ":OTHER", "z")},
			want: []string{
				`drift c:app__Doc_title_not_null drops i:app__Doc_title_not_null: name "app__Doc_title_not_null" is already held by a TEXT index on relationship type OTHER` + oneNamespace + `; drop it before this constraint can be created`,
			},
		},
		{
			note: "by a LOOKUP index",
			indexes: []neo4j.RemoteIndex{
				{Name: "app__Doc_id_unique", Type: "LOOKUP", EntityType: "NODE"},
				{Name: "HAS_MEMBER_run_id_rel_type", Type: "LOOKUP", EntityType: "RELATIONSHIP"},
			},
			want: []string{
				`drift c:app__Doc_id_unique drops i:app__Doc_id_unique: name "app__Doc_id_unique" is already held by a LOOKUP index on no label` + oneNamespace + `; drop it before this constraint can be created`,
				`drift c:HAS_MEMBER_run_id_rel_type drops i:HAS_MEMBER_run_id_rel_type: name "HAS_MEMBER_run_id_rel_type" is already held by a LOOKUP index on no relationship type` + oneNamespace + `; drop it before this constraint can be created`,
			},
		},
		{
			note:        "by a constraint and its backing index, which are one object",
			constraints: []neo4j.RemoteConstraint{constraint("app__Doc_id_unique", "NODE_PROPERTY_UNIQUENESS", "other__Doc", "z")},
			indexes:     []neo4j.RemoteIndex{backing("app__Doc_id_unique", "other__Doc", "z")},
			want: []string{
				`drift c:app__Doc_id_unique drops c:app__Doc_id_unique: name "app__Doc_id_unique" is already held by a NODE_PROPERTY_UNIQUENESS constraint on other__Doc; drop it before this constraint can be created`,
			},
		},
		{
			note: "while another object realises the declaration",
			constraints: []neo4j.RemoteConstraint{
				constraint("hand", "NODE_PROPERTY_UNIQUENESS", doc, "id"),
				constraint("app__Doc_id_unique", "NODE_PROPERTY_EXISTENCE", doc, "old"),
			},
			want: []string{"match c:app__Doc_id_unique by c:hand", "drop c:app__Doc_id_unique"},
		},
		{
			note: "beside a drifted realisation",
			constraints: []neo4j.RemoteConstraint{
				typed("a", "NODE_PROPERTY_TYPE", doc, "title", "INTEGER"),
				constraint("app__Doc_title_type", "NODE_PROPERTY_EXISTENCE", doc, "old"),
			},
			want: []string{
				`drift c:app__Doc_title_type drops c:a c:app__Doc_title_type: property type mismatch: schema STRING, database INTEGER; name "app__Doc_title_type" is already held by a NODE_PROPERTY_EXISTENCE constraint on app__Doc; drop it before this constraint can be created`,
			},
		},
		{
			note:    "by the realisation of another declaration",
			without: []string{"app__Doc_id_unique"},
			constraints: []neo4j.RemoteConstraint{
				typed("a", "NODE_PROPERTY_TYPE", doc, "title", "INTEGER"),
				constraint("app__Doc_title_type", "NODE_PROPERTY_UNIQUENESS", doc, "id"),
			},
			want: []string{
				`drift c:app__Doc_id_unique drops c:app__Doc_title_type: a NODE_PROPERTY_UNIQUENESS constraint "app__Doc_title_type" realises this declaration and the plan drops it; this constraint is created again under its own name`,
				`drift c:app__Doc_title_type drops c:a c:app__Doc_title_type: property type mismatch: schema STRING, database INTEGER; name "app__Doc_title_type" is already held by a NODE_PROPERTY_UNIQUENESS constraint on app__Doc` + anotherDeclarations,
			},
		},
	})
}

// The server refuses a UNIQUE only beside a plain RANGE index over its label and properties.
func TestDiff_AnEquivalentIndexBlocksAConstraint(t *testing.T) {
	t.Parallel()
	runDiffCases(t, cypher.Config{}, "diff", []diffCase{
		{
			note:    "a RANGE index",
			without: []string{"app__Doc_id_unique"},
			indexes: []neo4j.RemoteIndex{index("r", "range", doc, "id")},
			want:    []string{`drift c:app__Doc_id_unique drops i:r: a range index "r" already serves app__Doc` + equivalent},
		},
		{
			note:    "two RANGE indexes",
			without: []string{"app__Doc_id_unique"},
			indexes: []neo4j.RemoteIndex{index("s", "RANGE", doc, "id"), index("r", "RANGE", doc, "id")},
			want: []string{
				`drift c:app__Doc_id_unique drops i:r i:s: a RANGE index "r" already serves app__Doc` + equivalent + `; a RANGE index "s" already serves app__Doc` + equivalent,
			},
		},
		{
			note:    "a RANGE index on a label the schema does not own",
			without: []string{"app__Doc_id_unique"},
			indexes: []neo4j.RemoteIndex{index("r", "RANGE", "other__Doc", "id")},
			want:    []string{"create c:app__Doc_id_unique", "excluded 1 indexes"},
		},
		{
			note:    "other kinds",
			without: []string{"app__Doc_id_unique"},
			indexes: []neo4j.RemoteIndex{
				index("t", "TEXT", doc, "id"),
				index("p", "POINT", doc, "id"),
				index("f", "FULLTEXT", doc, "id"),
				index("v", "VECTOR", doc, "id"),
			},
			want: []string{
				"create c:app__Doc_id_unique",
				"drop i:f",
				"drop i:v",
				"excluded 2 indexes",
			},
		},
		{
			note:    "a relationship index",
			without: []string{"app__Doc_id_unique"},
			indexes: []neo4j.RemoteIndex{index("r", "RANGE", ":app__Doc", "id")},
			want:    []string{"create c:app__Doc_id_unique", "excluded 1 indexes"},
		},
		{
			note:    "an index on two labels",
			without: []string{"app__Doc_id_unique"},
			indexes: []neo4j.RemoteIndex{index("r", "RANGE", "app__Doc|other__Doc", "id")},
			want:    []string{"create c:app__Doc_id_unique", "excluded 1 indexes"},
		},
		{
			note:    "a backing index of an unlisted constraint",
			without: []string{"app__Doc_id_unique"},
			indexes: []neo4j.RemoteIndex{backing("r", doc, "id")},
			want:    []string{"create c:app__Doc_id_unique", "excluded 1 indexes"},
		},
		{
			note:    "a NOT NULL or a TYPE is created beside it",
			without: []string{"app__Doc_title_not_null", "app__Doc_title_type"},
			indexes: []neo4j.RemoteIndex{index("app__Doc_title_idx", "RANGE", doc, "title")},
			want:    []string{"create c:app__Doc_title_not_null", "create c:app__Doc_title_type"},
		},
		{
			note: "every blocker is named",
			constraints: []neo4j.RemoteConstraint{
				constraint("app__Doc_id_unique", "NODE_PROPERTY_EXISTENCE", "other__Doc", "z"),
				constraint("nk", "NODE_KEY", doc, "id"),
			},
			indexes: []neo4j.RemoteIndex{index("r", "RANGE", doc, "id")},
			want: []string{
				`drift c:app__Doc_id_unique drops c:app__Doc_id_unique c:nk i:r: name "app__Doc_id_unique" is already held by a NODE_PROPERTY_EXISTENCE constraint on other__Doc; drop it before this constraint can be created; a RANGE index "r" already serves app__Doc` + equivalent + `; a NODE_KEY constraint "nk" already holds app__Doc(id)` + otherKind,
			},
		},
	})
}

// The server refuses a UNIQUE and a NODE KEY over one label and property order.
func TestDiff_AKeyOfTheOtherKindBlocksANodeKey(t *testing.T) {
	t.Parallel()
	runDiffCases(t, cypher.Config{NodeKeys: true}, "diff", []diffCase{
		{note: "in sync"},
		{
			note:    "a UNIQUE and its NOT NULL",
			without: []string{"app__Doc_id_node_key"},
			constraints: []neo4j.RemoteConstraint{
				constraint("app__Doc_id_unique", "NODE_PROPERTY_UNIQUENESS", doc, "id"),
				constraint("app__Doc_id_not_null", "NODE_PROPERTY_EXISTENCE", doc, "id"),
			},
			want: []string{
				`drift c:app__Doc_id_node_key drops c:app__Doc_id_unique: a NODE_PROPERTY_UNIQUENESS constraint "app__Doc_id_unique" already holds app__Doc(id)` + otherKind + existence,
				"drop c:app__Doc_id_not_null",
			},
		},
		{
			note:        "a NOT NULL alone",
			without:     []string{"app__Doc_id_node_key"},
			constraints: []neo4j.RemoteConstraint{constraint("app__Doc_id_not_null", "NODE_PROPERTY_EXISTENCE", doc, "id")},
			want:        []string{"create c:app__Doc_id_node_key", "drop c:app__Doc_id_not_null"},
		},
		{
			note:    "lower case",
			without: []string{"app__Doc_id_node_key"},
			constraints: []neo4j.RemoteConstraint{
				{Name: "u", Type: "node_property_uniqueness", EntityType: "node", LabelsOrTypes: []string{doc}, Properties: []string{"id"}},
			},
			want: []string{
				`drift c:app__Doc_id_node_key drops c:u: a node_property_uniqueness constraint "u" already holds app__Doc(id)` + otherKind + existence,
			},
		},
		{
			note:        "two UNIQUEs",
			without:     []string{"app__Doc_id_node_key"},
			constraints: []neo4j.RemoteConstraint{constraint("v", "NODE_PROPERTY_UNIQUENESS", doc, "id"), constraint("u", "NODE_PROPERTY_UNIQUENESS", doc, "id")},
			want: []string{
				`drift c:app__Doc_id_node_key drops c:u c:v: a NODE_PROPERTY_UNIQUENESS constraint "u" already holds app__Doc(id)` + otherKind + `; a NODE_PROPERTY_UNIQUENESS constraint "v" already holds app__Doc(id)` + otherKind + existence,
			},
		},
		{
			note:        "a UNIQUE on a relationship",
			without:     []string{"app__Doc_id_node_key"},
			constraints: []neo4j.RemoteConstraint{constraint("u", "NODE_PROPERTY_UNIQUENESS", ":app__Doc", "id")},
			want:        []string{"create c:app__Doc_id_node_key", "excluded 1 constraints"},
		},
		{
			note:        "a UNIQUE on two labels",
			without:     []string{"app__Doc_id_node_key"},
			constraints: []neo4j.RemoteConstraint{constraint("u", "NODE_PROPERTY_UNIQUENESS", "app__Doc|other__Doc", "id")},
			want:        []string{"create c:app__Doc_id_node_key", "drop c:u"},
		},
		{
			note:        "a UNIQUE that takes the name",
			constraints: []neo4j.RemoteConstraint{constraint("app__Doc_id_node_key", "NODE_PROPERTY_UNIQUENESS", doc, "id")},
			want: []string{
				`drift c:app__Doc_id_node_key drops c:app__Doc_id_node_key: constraint "app__Doc_id_node_key" exists with a different definition: schema NODE_KEY(id), database NODE_PROPERTY_UNIQUENESS(id)` + existence,
			},
		},
		{
			note:        "a UNIQUE that takes the name, beside a RANGE index",
			constraints: []neo4j.RemoteConstraint{constraint("app__Doc_id_node_key", "NODE_PROPERTY_UNIQUENESS", doc, "id")},
			indexes:     []neo4j.RemoteIndex{index("r", "RANGE", doc, "id")},
			want: []string{
				`drift c:app__Doc_id_node_key drops c:app__Doc_id_node_key i:r: constraint "app__Doc_id_node_key" exists with a different definition: schema NODE_KEY(id), database NODE_PROPERTY_UNIQUENESS(id); a RANGE index "r" already serves app__Doc` + equivalent + existence,
			},
		},
		{
			note:        "a UNIQUE over another property that takes the name",
			constraints: []neo4j.RemoteConstraint{constraint("app__Doc_id_node_key", "NODE_PROPERTY_UNIQUENESS", doc, "old")},
			want: []string{
				`drift c:app__Doc_id_node_key drops c:app__Doc_id_node_key: constraint "app__Doc_id_node_key" exists with a different definition: schema NODE_KEY(id), database NODE_PROPERTY_UNIQUENESS(old)`,
			},
		},
		{
			note:        "a NOT NULL that takes the name",
			constraints: []neo4j.RemoteConstraint{constraint("app__Doc_id_node_key", "NODE_PROPERTY_EXISTENCE", doc, "id")},
			want: []string{
				`drift c:app__Doc_id_node_key drops c:app__Doc_id_node_key: constraint "app__Doc_id_node_key" exists with a different definition: schema NODE_KEY(id), database NODE_PROPERTY_EXISTENCE(id)`,
			},
		},
		{
			note: "a UNIQUE on another label that takes the name, beside one over the key",
			constraints: []neo4j.RemoteConstraint{
				constraint("app__Doc_id_node_key", "NODE_PROPERTY_UNIQUENESS", "other__Doc", "z"),
				constraint("u", "NODE_PROPERTY_UNIQUENESS", doc, "id"),
			},
			want: []string{
				`drift c:app__Doc_id_node_key drops c:app__Doc_id_node_key c:u: name "app__Doc_id_node_key" is already held by a NODE_PROPERTY_UNIQUENESS constraint on other__Doc; drop it before this constraint can be created; a NODE_PROPERTY_UNIQUENESS constraint "u" already holds app__Doc(id)` + otherKind + existence,
			},
		},
		{
			note:        "a UNIQUE on another owned label that takes the name",
			constraints: []neo4j.RemoteConstraint{constraint("app__Doc_id_node_key", "NODE_PROPERTY_UNIQUENESS", "app__Bank", "id")},
			want: []string{
				`drift c:app__Doc_id_node_key drops c:app__Doc_id_node_key: constraint "app__Doc_id_node_key" exists with a different definition: schema NODE_KEY(id), database NODE_PROPERTY_UNIQUENESS(id)`,
			},
		},
		{
			note:        "a UNIQUE that takes the name of a NOT NULL",
			without:     []string{"app__Doc_id_node_key"},
			constraints: []neo4j.RemoteConstraint{constraint("app__Doc_title_not_null", "NODE_PROPERTY_UNIQUENESS", doc, "id")},
			want: []string{
				`drift c:app__Doc_id_node_key drops c:app__Doc_title_not_null: a NODE_PROPERTY_UNIQUENESS constraint "app__Doc_title_not_null" already holds app__Doc(id)` + otherKind + existence,
				`drift c:app__Doc_title_not_null drops c:app__Doc_title_not_null: constraint "app__Doc_title_not_null" exists with a different definition: schema NODE_PROPERTY_EXISTENCE(title), database NODE_PROPERTY_UNIQUENESS(id)`,
			},
		},
	})
}

func TestDiff_ACompositeKeyIsComparedInOrder(t *testing.T) {
	t.Parallel()
	runDiffCases(t, cypher.Config{NodeKeys: true}, "diff_keys", []diffCase{
		{
			note: "in sync",
			want: []string{"served i:keys__Pair_b_a_idx by c:keys__Pair_b_a_node_key"},
		},
		{
			note:        "the key in another order is a match",
			constraints: []neo4j.RemoteConstraint{constraint("keys__Pair_b_a_node_key", "NODE_KEY", pair, "a", "b")},
			want:        []string{"create i:keys__Pair_b_a_idx"},
		},
		{
			note:    "the declared order wins",
			without: []string{"keys__Pair_b_a_node_key"},
			constraints: []neo4j.RemoteConstraint{
				constraint("aaa", "NODE_KEY", pair, "a", "b"),
				constraint("zzz", "NODE_KEY", pair, "b", "a"),
			},
			want: []string{
				"match c:keys__Pair_b_a_node_key by c:zzz",
				"drop c:aaa",
				"served i:keys__Pair_b_a_idx by c:keys__Pair_b_a_node_key",
			},
		},
		{
			note:        "a UNIQUE in the declared order blocks",
			without:     []string{"keys__Pair_b_a_node_key"},
			constraints: []neo4j.RemoteConstraint{constraint("u", "NODE_PROPERTY_UNIQUENESS", pair, "b", "a")},
			want: []string{
				`drift c:keys__Pair_b_a_node_key drops c:u: a NODE_PROPERTY_UNIQUENESS constraint "u" already holds keys__Pair(b, a)` + otherKind + existence,
				"served i:keys__Pair_b_a_idx by c:keys__Pair_b_a_node_key",
			},
		},
		{
			note:        "a UNIQUE in another order does not",
			without:     []string{"keys__Pair_b_a_node_key"},
			constraints: []neo4j.RemoteConstraint{constraint("u", "NODE_PROPERTY_UNIQUENESS", pair, "a", "b")},
			want: []string{
				"create c:keys__Pair_b_a_node_key",
				"drop c:u",
				"served i:keys__Pair_b_a_idx by c:keys__Pair_b_a_node_key",
			},
		},
		{
			note:        "one property whose name spells both",
			without:     []string{"keys__Pair_b_a_node_key"},
			constraints: []neo4j.RemoteConstraint{constraint("u", "NODE_KEY", pair, "b,a")},
			want: []string{
				"create c:keys__Pair_b_a_node_key",
				"drop c:u",
				"served i:keys__Pair_b_a_idx by c:keys__Pair_b_a_node_key",
			},
		},
		{
			note:        "a UNIQUE over the key in another order that takes the name",
			constraints: []neo4j.RemoteConstraint{constraint("keys__Pair_b_a_node_key", "NODE_PROPERTY_UNIQUENESS", pair, "a", "b")},
			want: []string{
				`drift c:keys__Pair_b_a_node_key drops c:keys__Pair_b_a_node_key: constraint "keys__Pair_b_a_node_key" exists with a different definition: schema NODE_KEY(b, a), database NODE_PROPERTY_UNIQUENESS(a, b)` + existence,
				"served i:keys__Pair_b_a_idx by c:keys__Pair_b_a_node_key",
			},
		},
		{
			note:        "a UNIQUE over part of the key that takes the name",
			constraints: []neo4j.RemoteConstraint{constraint("keys__Pair_b_a_node_key", "NODE_PROPERTY_UNIQUENESS", pair, "a")},
			want: []string{
				`drift c:keys__Pair_b_a_node_key drops c:keys__Pair_b_a_node_key: constraint "keys__Pair_b_a_node_key" exists with a different definition: schema NODE_KEY(b, a), database NODE_PROPERTY_UNIQUENESS(a)` + existence,
				"served i:keys__Pair_b_a_idx by c:keys__Pair_b_a_node_key",
			},
		},
		{
			note:        "a UNIQUE over more than the key that takes the name",
			constraints: []neo4j.RemoteConstraint{constraint("keys__Pair_b_a_node_key", "NODE_PROPERTY_UNIQUENESS", pair, "b", "a", "note")},
			want: []string{
				`drift c:keys__Pair_b_a_node_key drops c:keys__Pair_b_a_node_key: constraint "keys__Pair_b_a_node_key" exists with a different definition: schema NODE_KEY(b, a), database NODE_PROPERTY_UNIQUENESS(b, a, note)`,
				"served i:keys__Pair_b_a_idx by c:keys__Pair_b_a_node_key",
			},
		},
		{
			note:    "a RANGE index in the declared order blocks, and one in another order does not",
			without: []string{"keys__Pair_b_a_node_key"},
			indexes: []neo4j.RemoteIndex{index("r", "RANGE", pair, "b", "a")},
			want: []string{
				`drift c:keys__Pair_b_a_node_key drops i:r: a RANGE index "r" already serves keys__Pair` + equivalent,
				"served i:keys__Pair_b_a_idx by c:keys__Pair_b_a_node_key",
			},
		},
		{
			note:    "a fulltext index over the sole key does not",
			without: []string{"keys__Sole_code_node_key"},
			want:    []string{"create c:keys__Sole_code_node_key", "served i:keys__Pair_b_a_idx by c:keys__Pair_b_a_node_key"},
		},
	})
}

func TestDiff_ACommunityPlanLeavesWhatItCannotDeclare(t *testing.T) {
	t.Parallel()
	runDiffCases(t, cypher.Config{Edition: cypher.Community}, "diff", []diffCase{
		{note: "in sync"},
		{
			note: "constraints of other kinds",
			constraints: []neo4j.RemoteConstraint{
				constraint("nn", "NODE_PROPERTY_EXISTENCE", doc, "title"),
				typed("ty", "NODE_PROPERTY_TYPE", doc, "title", "STRING"),
				constraint("rel", "RELATIONSHIP_PROPERTY_EXISTENCE", ":HAS_MEMBER", "run_id"),
				constraint("nk", "NODE_KEY", doc, "title"),
			},
			want: []string{"excluded 4 constraints"},
		},
		{
			note:        "a UNIQUE it does not declare",
			constraints: []neo4j.RemoteConstraint{constraint("old", "NODE_PROPERTY_UNIQUENESS", doc, "old")},
			want:        []string{"drop c:old"},
		},
		{
			note:        "a NODE KEY over the declared key",
			without:     []string{"app__Doc_id_unique"},
			constraints: []neo4j.RemoteConstraint{constraint("nk", "NODE_KEY", doc, "id")},
			indexes:     []neo4j.RemoteIndex{backing("nk", doc, "id")},
			want:        []string{`drift c:app__Doc_id_unique drops c:nk: a NODE_KEY constraint "nk" already holds app__Doc(id)` + otherKind},
		},
		{
			note:        "a NODE KEY whose backing index serves a declared index",
			without:     []string{"app__Doc_title_idx"},
			constraints: []neo4j.RemoteConstraint{constraint("nk", "NODE_KEY", doc, "title")},
			indexes: []neo4j.RemoteIndex{
				{Name: "nk", Type: "range", EntityType: "node", State: "online", LabelsOrTypes: []string{doc}, Properties: []string{"title"}, OwningConstraint: "nk"},
			},
			want: []string{"match i:app__Doc_title_idx by i:nk", "excluded 1 constraints"},
		},
	})
}

func TestDiff_SettlesBothSidesTogether(t *testing.T) {
	t.Parallel()
	runDiffCases(t, cypher.Config{}, "diff", []diffCase{
		{
			note:        "a dropped constraint whose backing index serves a declaration",
			without:     []string{"app__Doc_body_idx"},
			constraints: []neo4j.RemoteConstraint{constraint("u", "NODE_PROPERTY_UNIQUENESS", doc, "body")},
			indexes:     []neo4j.RemoteIndex{backing("u", doc, "body")},
			want:        []string{"drop c:u", "create i:app__Doc_body_idx"},
		},
		{
			note:        "a dropped constraint whose populating backing index serves a declaration",
			without:     []string{"app__Doc_body_idx"},
			constraints: []neo4j.RemoteConstraint{constraint("u", "NODE_PROPERTY_UNIQUENESS", doc, "body")},
			indexes:     []neo4j.RemoteIndex{inState(backing("u", doc, "body"), "POPULATING")},
			want:        []string{"drop c:u", "create i:app__Doc_body_idx"},
		},
		{
			note:        "a constraint whose failed backing index serves a declaration",
			without:     []string{"app__Doc_body_idx"},
			constraints: []neo4j.RemoteConstraint{constraint("u", "NODE_PROPERTY_UNIQUENESS", doc, "body")},
			indexes:     []neo4j.RemoteIndex{inState(backing("u", doc, "body"), "FAILED")},
			want:        []string{`drift i:app__Doc_body_idx drops i:u: index "u" is in state FAILED and does not serve queries; drop and recreate it`},
		},
		{
			note:        "a blocking constraint whose backing index serves a declaration",
			without:     []string{"app__Doc_body_idx"},
			constraints: []neo4j.RemoteConstraint{constraint("app__Doc_title_type", "NODE_PROPERTY_UNIQUENESS", doc, "body")},
			indexes:     []neo4j.RemoteIndex{backing("app__Doc_title_type", doc, "body")},
			want: []string{
				`drift c:app__Doc_title_type drops c:app__Doc_title_type: constraint "app__Doc_title_type" exists with a different definition: schema NODE_PROPERTY_TYPE(title), database NODE_PROPERTY_UNIQUENESS(body)`,
				"create i:app__Doc_body_idx",
			},
		},
		{
			note:    "an index a constraint needs dropped realises a declaration",
			without: []string{"app__Doc_title_idx"},
			indexes: []neo4j.RemoteIndex{index("app__Doc_title_not_null", "RANGE", doc, "title")},
			want: []string{
				`drift c:app__Doc_title_not_null drops i:app__Doc_title_not_null: name "app__Doc_title_not_null" is already held by a RANGE index on app__Doc` + oneNamespace + anotherDeclarations,
				`drift i:app__Doc_title_idx drops i:app__Doc_title_not_null: index "app__Doc_title_not_null" realises this declaration and the plan drops it; this index is created again under its own name`,
			},
		},
		{
			note:        "a constraint whose own backing index failed",
			constraints: []neo4j.RemoteConstraint{constraint("app__Doc_id_unique", "NODE_PROPERTY_UNIQUENESS", doc, "id")},
			indexes:     []neo4j.RemoteIndex{inState(backing("app__Doc_id_unique", doc, "id"), "FAILED")},
			want: []string{
				`drift c:app__Doc_id_unique drops c:app__Doc_id_unique: its backing index "app__Doc_id_unique" is in state FAILED and does not serve queries; drop the constraint, and it is created again`,
			},
		},
		{
			note: "a spare over the key of a constraint whose backing index failed",
			constraints: []neo4j.RemoteConstraint{
				constraint("app__Doc_id_unique", "NODE_PROPERTY_UNIQUENESS", doc, "id"),
				constraint("spare", "NODE_PROPERTY_UNIQUENESS", doc, "id"),
			},
			indexes: []neo4j.RemoteIndex{inState(backing("app__Doc_id_unique", doc, "id"), "FAILED")},
			want: []string{
				`drift c:app__Doc_id_unique drops c:app__Doc_id_unique: its backing index "app__Doc_id_unique" is in state FAILED and does not serve queries; drop the constraint, and it is created again`,
				"drop c:spare",
			},
		},
		{
			note:        "a constraint whose own backing index populates",
			constraints: []neo4j.RemoteConstraint{constraint("app__Doc_id_unique", "NODE_PROPERTY_UNIQUENESS", doc, "id")},
			indexes:     []neo4j.RemoteIndex{inState(backing("app__Doc_id_unique", doc, "id"), "POPULATING")},
			want:        []string{"excluded 1 indexes"},
		},
		{
			note:        "a constraint dropped with its backing index",
			constraints: []neo4j.RemoteConstraint{constraint("old", "NODE_PROPERTY_UNIQUENESS", doc, "old")},
			indexes:     []neo4j.RemoteIndex{backing("old", doc, "old")},
			want:        []string{"drop c:old"},
		},
		{
			note:        "an excluded constraint and its backing index",
			constraints: []neo4j.RemoteConstraint{constraint("old", "NODE_PROPERTY_UNIQUENESS", "other__Doc", "old")},
			indexes:     []neo4j.RemoteIndex{backing("old", "other__Doc", "old")},
			want:        []string{"excluded 1 constraints", "excluded 1 indexes"},
		},
		{
			note:        "an index that one side drops is no Drop of the other",
			without:     []string{"app__Doc_id_unique"},
			constraints: []neo4j.RemoteConstraint{constraint("nk", "NODE_KEY", doc, "id")},
			indexes:     []neo4j.RemoteIndex{index("app__Doc_id_unique", "RANGE", doc, "old"), backing("nk", doc, "id")},
			want: []string{
				`drift c:app__Doc_id_unique drops c:nk i:app__Doc_id_unique: name "app__Doc_id_unique" is already held by a RANGE index on app__Doc` + oneNamespace + `; drop it before this constraint can be created; a NODE_KEY constraint "nk" already holds app__Doc(id)` + otherKind,
			},
		},
		{
			note:    "drops of each side reach the other",
			without: []string{"app__Doc_title_idx", "app__Doc_id_unique"},
			constraints: []neo4j.RemoteConstraint{
				constraint("app__Doc_body_idx", "NODE_PROPERTY_UNIQUENESS", doc, "id"),
				constraint("u", "NODE_PROPERTY_UNIQUENESS", doc, "body"),
			},
			indexes: []neo4j.RemoteIndex{
				index("app__Doc_title_not_null", "RANGE", doc, "title"),
				backing("app__Doc_body_idx", doc, "id"),
				backing("u", doc, "body"),
			},
			want: []string{
				`drift c:app__Doc_id_unique drops c:app__Doc_body_idx: a NODE_PROPERTY_UNIQUENESS constraint "app__Doc_body_idx" realises this declaration and the plan drops it; this constraint is created again under its own name`,
				`drift c:app__Doc_title_not_null drops i:app__Doc_title_not_null: name "app__Doc_title_not_null" is already held by a RANGE index on app__Doc` + oneNamespace + anotherDeclarations,
				"drop c:u",
				`drift i:app__Doc_title_idx drops i:app__Doc_title_not_null: index "app__Doc_title_not_null" realises this declaration and the plan drops it; this index is created again under its own name`,
				`drift i:app__Doc_body_idx drops i:app__Doc_body_idx: name "app__Doc_body_idx" is already held by the index backing constraint "app__Doc_body_idx"; it realises another declaration in this schema, so drop that constraint, and that declaration is created again under its own name`,
			},
		},
	})
}

func TestDiff_AConstraintServesTheIndexOverItsKey(t *testing.T) {
	t.Parallel()
	runDiffCases(t, cypher.Config{Edition: cypher.Community}, "diff_keys", []diffCase{
		{
			note: "in sync",
			want: []string{"served i:keys__Pair_b_a_idx by c:keys__Pair_b_a_unique"},
		},
		{
			note:        "in sync, its backing index listed",
			constraints: []neo4j.RemoteConstraint{constraint("keys__Pair_b_a_unique", "NODE_PROPERTY_UNIQUENESS", pair, "b", "a")},
			indexes:     []neo4j.RemoteIndex{backing("keys__Pair_b_a_unique", pair, "b", "a")},
			want:        []string{"served i:keys__Pair_b_a_idx by c:keys__Pair_b_a_unique", "excluded 1 indexes"},
		},
		{
			note:    "created",
			without: []string{"keys__Pair_b_a_unique"},
			want:    []string{"create c:keys__Pair_b_a_unique", "served i:keys__Pair_b_a_idx by c:keys__Pair_b_a_unique"},
		},
		{
			note:        "drifted",
			constraints: []neo4j.RemoteConstraint{constraint("keys__Pair_b_a_unique", "NODE_PROPERTY_UNIQUENESS", pair, "note")},
			want: []string{
				`drift c:keys__Pair_b_a_unique drops c:keys__Pair_b_a_unique: constraint "keys__Pair_b_a_unique" exists with a different definition: schema NODE_PROPERTY_UNIQUENESS(b, a), database NODE_PROPERTY_UNIQUENESS(note)`,
				"served i:keys__Pair_b_a_idx by c:keys__Pair_b_a_unique",
			},
		},
		{
			note:        "in another order",
			constraints: []neo4j.RemoteConstraint{constraint("keys__Pair_b_a_unique", "NODE_PROPERTY_UNIQUENESS", pair, "a", "b")},
			indexes:     []neo4j.RemoteIndex{backing("keys__Pair_b_a_unique", pair, "a", "b")},
			want:        []string{"create i:keys__Pair_b_a_idx", "excluded 1 indexes"},
		},
		{
			note:        "populating",
			constraints: []neo4j.RemoteConstraint{constraint("keys__Pair_b_a_unique", "NODE_PROPERTY_UNIQUENESS", pair, "b", "a")},
			indexes:     []neo4j.RemoteIndex{inState(backing("keys__Pair_b_a_unique", pair, "b", "a"), "POPULATING")},
			want:        []string{"unverified i:keys__Pair_b_a_idx by i:keys__Pair_b_a_unique: index is still populating; it does not serve queries yet"},
		},
		{
			note:        "failed",
			constraints: []neo4j.RemoteConstraint{constraint("keys__Pair_b_a_unique", "NODE_PROPERTY_UNIQUENESS", pair, "b", "a")},
			indexes:     []neo4j.RemoteIndex{inState(backing("keys__Pair_b_a_unique", pair, "b", "a"), "FAILED")},
			want: []string{
				`drift c:keys__Pair_b_a_unique drops c:keys__Pair_b_a_unique: its backing index "keys__Pair_b_a_unique" is in state FAILED and does not serve queries; drop the constraint, and it is created again`,
				"served i:keys__Pair_b_a_idx by c:keys__Pair_b_a_unique",
			},
		},
		{
			note:    "an index of its own is a Drop",
			indexes: []neo4j.RemoteIndex{index("i", "RANGE", pair, "b", "a")},
			want:    []string{"served i:keys__Pair_b_a_idx by c:keys__Pair_b_a_unique", "drop i:i"},
		},
		{
			note:    "the other order is another index",
			without: []string{"keys__Triple_b_a_idx"},
			indexes: []neo4j.RemoteIndex{index("keys__Triple_a_b_idx", "RANGE", "keys__Triple", "b", "a")},
			want: []string{
				`drift i:keys__Triple_b_a_idx drops i:keys__Triple_a_b_idx: index "keys__Triple_a_b_idx" realises this declaration and the plan drops it; this index is created again under its own name`,
				`drift i:keys__Triple_a_b_idx drops i:keys__Triple_a_b_idx: name "keys__Triple_a_b_idx" is already held by a RANGE index on keys__Triple` + anotherDeclarations,
				"served i:keys__Pair_b_a_idx by c:keys__Pair_b_a_unique",
			},
		},
		{
			note:    "a backing index the plan keeps serves",
			without: []string{"keys__Triple_b_a_idx"},
			indexes: []neo4j.RemoteIndex{backing("y", "keys__Triple", "b", "a"), backing("x", "keys__Triple", "b", "a")},
			want: []string{
				"match i:keys__Triple_b_a_idx by i:x",
				"served i:keys__Pair_b_a_idx by c:keys__Pair_b_a_unique",
				"excluded 1 indexes",
			},
		},
		{
			note:    "a populating backing index the plan keeps",
			without: []string{"keys__Triple_b_a_idx"},
			indexes: []neo4j.RemoteIndex{inState(backing("x", "keys__Triple", "b", "a"), "POPULATING")},
			want: []string{
				"unverified i:keys__Triple_b_a_idx by i:x: index is still populating; it does not serve queries yet",
				"served i:keys__Pair_b_a_idx by c:keys__Pair_b_a_unique",
			},
		},
		{
			note:    "a failed backing index the plan keeps",
			without: []string{"keys__Triple_b_a_idx"},
			indexes: []neo4j.RemoteIndex{inState(backing("x", "keys__Triple", "b", "a"), "FAILED")},
			want: []string{
				`drift i:keys__Triple_b_a_idx drops i:x: index "x" is in state FAILED and does not serve queries; drop and recreate it`,
				"served i:keys__Pair_b_a_idx by c:keys__Pair_b_a_unique",
			},
		},
	})
}

func TestDiff_AnEmptyDatabaseCreatesEverything(t *testing.T) {
	t.Parallel()
	s := loadFixture(t, "diff")
	var warnings []diagnostic.Issue
	c := cypher.Config{Edition: cypher.Community, NodeKeys: true}
	plan, err := neo4j.Diff(c, s, nil, nil, neo4j.WithWarnings(func(is diagnostic.Issue) { warnings = append(warnings, is) }))
	require.NoError(t, err)
	var generated []diagnostic.Issue
	constraints, err := c.Constraints(s, cypher.WithWarnings(func(is diagnostic.Issue) { generated = append(generated, is) }))
	require.NoError(t, err)
	indexes, err := c.Indexes(s)
	require.NoError(t, err)
	yammmtest.Diff(t, neo4j.Plan{
		Constraints: neo4j.ConstraintDiff{Create: constraints},
		Indexes:     neo4j.IndexDiff{Create: indexes},
	}, plan)
	assert.Equal(t, []string{"W_NEO4J_NODE_KEY_UNSUPPORTED", "W_NEO4J_EDITION_CONSTRAINT_OMITTED"}, codes(warnings))
	assert.Equal(t, codes(generated), codes(warnings))

	silent, err := neo4j.Diff(c, s, nil, nil)
	require.NoError(t, err)
	yammmtest.Diff(t, plan, silent)
}

func TestDiff_OwnsTheLabelsTheConfigComposes(t *testing.T) {
	t.Parallel()
	c, s := cypher.Config{LabelPrefix: "x_"}, loadFixture(t, "diff")
	stale := []neo4j.RemoteConstraint{constraint("a", "NODE_PROPERTY_UNIQUENESS", "x_app__Doc", "old"), constraint("b", "NODE_PROPERTY_UNIQUENESS", doc, "old")}
	assert.Equal(t, []string{"drop c:a", "excluded 1 constraints"}, planOf(t, c, s, inSync(t, c, s).with(nil, stale, nil)))
}

// A refusal holds the schema's failures and the remote rows' together, and no warning.
func TestDiff_ReportsEveryFailureOfOneCall(t *testing.T) {
	t.Parallel()
	const nested = "schema \"p\"\n\ntype T {\n\tid String primary\n\tnested List<List<String>>\n}\n"
	sound := "schema \"p\"\n\ntype T {\n\tid String primary\n\tx String @index\n}\n"
	nameless := []neo4j.RemoteConstraint{constraint("", "NODE_PROPERTY_UNIQUENESS", "p__T", "id")}
	omitting := cypher.Config{Edition: cypher.Community, NodeKeys: true, TypeConstraints: cypher.NoProperties}
	for _, tc := range []struct {
		src            string
		c              cypher.Config
		rows           []neo4j.RemoteConstraint
		want, warnings []string
	}{
		{src: sound, c: cypher.Config{LabelPrefix: "9"}, want: []string{"E_NEO4J_INVALID_IDENTIFIER"}},
		{src: sound, c: cypher.Config{LabelPrefix: "9"}, rows: nameless, want: []string{"E_NEO4J_INVALID_IDENTIFIER", "E_NEO4J_INVALID_REMOTE_OBJECT"}},
		{src: nested, want: []string{"E_NEO4J_UNSUPPORTED_TYPE"}},
		{src: nested, c: cypher.Config{TypeConstraints: cypher.NoProperties}, rows: nameless, want: []string{"E_NEO4J_INVALID_REMOTE_OBJECT", "E_NEO4J_UNSUPPORTED_TYPE"}},
		{
			src: nested, c: omitting, want: []string{"E_NEO4J_UNSUPPORTED_TYPE"},
			warnings: []string{"W_NEO4J_EDITION_CONSTRAINT_OMITTED", "W_NEO4J_NODE_KEY_UNSUPPORTED"},
		},
	} {
		var warnings []diagnostic.Issue
		plan, err := neo4j.Diff(tc.c, loadString(t, tc.src), tc.rows, nil, neo4j.WithWarnings(func(is diagnostic.Issue) { warnings = append(warnings, is) }))
		assert.Empty(t, cmp.Diff(neo4j.Plan{}, plan))
		assert.Equal(t, tc.want, slices.Sorted(slices.Values(codes(slices.Collect(diagnostictest.Failures(t, err).Issues())))))
		assert.Equal(t, tc.warnings, slices.Sorted(slices.Values(codes(warnings))))
	}
}

func codes(issues []diagnostic.Issue) []string {
	var out []string
	for _, is := range issues {
		out = append(out, is.Code().String())
	}
	return out
}

func TestDiff_RefusesARemoteRowItCannotPlanFrom(t *testing.T) {
	t.Parallel()
	s := loadFixture(t, "diff")
	unique := func(name string) neo4j.RemoteConstraint {
		return constraint(name, "NODE_PROPERTY_UNIQUENESS", doc, "id")
	}
	ranged := func(name string) neo4j.RemoteIndex { return index(name, "RANGE", doc, "title") }
	for _, tc := range []struct {
		constraints []neo4j.RemoteConstraint
		indexes     []neo4j.RemoteIndex
		want        []string
	}{
		{constraints: []neo4j.RemoteConstraint{unique("a"), unique("")}, want: []string{"remote constraint 1 has no name"}},
		{indexes: []neo4j.RemoteIndex{ranged("")}, want: []string{"remote index 0 has no name"}},
		{
			constraints: []neo4j.RemoteConstraint{unique("k"), unique("a"), constraint("k", "NODE_KEY", doc, "id")},
			want:        []string{`remote constraints 0 and 2 share the name "k"`},
		},
		{
			indexes: []neo4j.RemoteIndex{ranged("j"), ranged("i"), ranged("i"), ranged("j"), ranged("i")},
			want:    []string{`remote indexes 1, 2 and 4 share the name "i"`, `remote indexes 0 and 3 share the name "j"`},
		},
		{
			constraints: []neo4j.RemoteConstraint{{Name: "a", Type: "NODE_PROPERTY_UNIQUENESS"}, {Name: "b", Type: "NODE_PROPERTY_UNIQUENESS", EntityType: "EDGE"}, {Name: "c", EntityType: "NODE"}},
			want: []string{
				"remote constraint 0 reports no entity type",
				`remote constraint 1 reports the entity type "EDGE", which is neither NODE nor RELATIONSHIP`,
				"remote constraint 2 reports no type",
			},
		},
		{
			indexes: []neo4j.RemoteIndex{{Name: "a", Type: "RANGE"}, {Name: "b", Type: "RANGE", EntityType: " NODE"}, {Name: "c", EntityType: "NODE"}},
			want: []string{
				"remote index 0 reports no entity type",
				`remote index 1 reports the entity type " NODE", which is neither NODE nor RELATIONSHIP`,
				"remote index 2 reports no type",
			},
		},
		{
			constraints: []neo4j.RemoteConstraint{typed("", "NODE_PROPERTY_TYPE", doc, "title", ""), typed("r", "relationship_property_type", ":HAS_MEMBER", "run_id", "")},
			indexes:     []neo4j.RemoteIndex{ranged("i"), ranged("i")},
			want: []string{
				"remote constraint 0 has no name",
				`remote indexes 0 and 1 share the name "i"`,
				"remote constraint 0 is a property type constraint that reports no property type",
				"remote constraint 1 is a property type constraint that reports no property type",
			},
		},
	} {
		plan, err := neo4j.Diff(cypher.Config{}, s, tc.constraints, tc.indexes)
		assert.Empty(t, cmp.Diff(neo4j.Plan{}, plan))
		var got []string
		for is := range diagnostictest.Failures(t, err).Issues() {
			assert.Equal(t, neo4j.E_NEO4J_INVALID_REMOTE_OBJECT, is.Code())
			got = append(got, is.Message())
		}
		assert.ElementsMatch(t, tc.want, got)
	}
}

// A collector that keeps one issue keeps the same one on every run.
func TestDiff_RemoteRowFailuresArriveInOneOrder(t *testing.T) {
	t.Parallel()
	s := loadFixture(t, "diff")
	var rows []neo4j.RemoteIndex
	for _, name := range []string{"b", "a", "b", "a", "c", "c"} {
		rows = append(rows, index(name, "RANGE", "other__T", "x"))
	}
	for range 100 {
		_, err := neo4j.Diff(cypher.Config{}, s, nil, rows)
		kept := diagnostic.NewCollector(1)
		kept.Merge(diagnostictest.Failures(t, err))
		issues := slices.Collect(kept.Result().Issues())
		require.Len(t, issues, 1)
		require.Equal(t, `remote indexes 1 and 3 share the name "a"`, issues[0].Message())
	}
}

func TestDiff_PanicsOnAZeroSchema(t *testing.T) {
	t.Parallel()
	assert.PanicsWithValue(t, "neo4j.Diff: zero Schema", func() {
		_, _ = neo4j.Diff(cypher.Config{}, schema.Schema{}, nil, nil)
	})
}

// Another schema's key constraints block nothing here, so each costs no more than any other row of its schema.
func TestDiff_AnUnownedKeyConstraintCostsWhatAnyUnownedRowCosts(t *testing.T) {
	raceskip.Skip(t)
	s := loadFixture(t, "diff")
	cost := func(typ string) float64 {
		var rows []neo4j.RemoteConstraint
		for i := range 500 {
			rows = append(rows, constraint(fmt.Sprintf("c%d", i), typ, fmt.Sprintf("other__T%d", i), "id"))
		}
		return testing.AllocsPerRun(10, func() {
			if _, err := neo4j.Diff(cypher.Config{}, s, rows, nil); err != nil {
				t.Fatal(err)
			}
		})
	}
	assert.Equal(t, cost("NODE_PROPERTY_EXISTENCE"), cost("NODE_PROPERTY_UNIQUENESS"))
}
