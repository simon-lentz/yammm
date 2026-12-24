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

// inSync returns the database that holds each element, constraint and index s declares under c, but an index
// that a constraint serves. It lists no backing index.
func inSync(t *testing.T, c cypher.Config, s schema.Schema) database {
	t.Helper()
	var db database
	elements, err := c.GraphType(s)
	require.NoError(t, err)
	for _, d := range elements {
		db.constraints = append(db.constraints, rules(remote(d))...)
	}
	constraints, err := c.Constraints(s)
	require.NoError(t, err)
	for _, d := range constraints {
		db.constraints = append(db.constraints, constraint(d.Name, "NODE_PROPERTY_UNIQUENESS", d.Label, d.Properties...))
	}
	indexes, err := c.Indexes(s)
	require.NoError(t, err)
	for _, d := range indexes {
		if slices.ContainsFunc(constraints, func(k cypher.Constraint) bool {
			return d.Kind == cypher.IndexRange && k.Label == d.Label && slices.Equal(k.Properties, d.Properties)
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

// remote is the database's element that holds what d declares.
func remote(d cypher.Element) neo4j.RemoteElement {
	return neo4j.RemoteElement{EntityType: d.EntityType, LabelOrType: d.LabelOrType, Source: d.Source, Target: d.Target, Properties: d.Properties}
}

// element parses the element on a label, or on the relationship type ":T" names, from its rules: "p STRING",
// "p! STRING" for a required property, "<-L" and "->L" for the source and the target, and "&L" for an implied
// label.
func element(on string, rules ...string) neo4j.RemoteElement {
	entityType, names := place(on)
	e := neo4j.RemoteElement{EntityType: entityType, LabelOrType: names[0]}
	for _, rule := range rules {
		if label, ok := strings.CutPrefix(rule, "<-"); ok {
			e.Source = label
		} else if label, ok := strings.CutPrefix(rule, "->"); ok {
			e.Target = label
		} else if label, ok := strings.CutPrefix(rule, "&"); ok {
			e.ImpliedLabels = append(e.ImpliedLabels, label)
		} else {
			name, typeExpr, _ := strings.Cut(rule, " ")
			name, required := strings.CutSuffix(name, "!")
			e.Properties = append(e.Properties, cypher.ElementProperty{Name: name, TypeExpr: typeExpr, Required: required})
		}
	}
	return e
}

// rules returns the rows SHOW CONSTRAINTS reports for e.
func rules(e neo4j.RemoteElement) []neo4j.RemoteConstraint {
	var rows []neo4j.RemoteConstraint
	add := func(typ, label, propertyType string, props ...string) {
		rows = append(rows, neo4j.RemoteConstraint{
			Name: fmt.Sprintf("rule_%s_%s_%s_%s", e.EntityType, e.LabelOrType, typ, strings.Join(append(props, label), "_")),
			Type: typ, EntityType: e.EntityType, LabelsOrTypes: []string{e.LabelOrType}, Properties: props,
			PropertyType: propertyType, EnforcedLabel: label, Classification: "dependent",
		})
	}
	if e.Source != "" {
		add("RELATIONSHIP_SOURCE_LABEL", e.Source, "")
	}
	if e.Target != "" {
		add("RELATIONSHIP_TARGET_LABEL", e.Target, "")
	}
	for _, label := range e.ImpliedLabels {
		add("NODE_LABEL_EXISTENCE", label, "")
	}
	for _, p := range e.Properties {
		if p.Required {
			add(e.EntityType+"_PROPERTY_EXISTENCE", "", "", p.Name)
		}
		if p.TypeExpr != "ANY" {
			add(e.EntityType+"_PROPERTY_TYPE", "", p.TypeExpr, p.Name)
		}
	}
	return rows
}

// with returns db without the named rows, and without each element that without names as "e:L" or "e::T", and
// adds each row and element. An added one takes the place of every one of its name.
func (db database) with(without []string, elements []neo4j.RemoteElement, constraints []neo4j.RemoteConstraint, indexes []neo4j.RemoteIndex) database {
	gone := slices.Clone(without)
	var added []neo4j.RemoteConstraint
	for _, e := range elements {
		gone = append(gone, elementName(e))
		added = append(added, rules(e)...)
	}
	for _, rc := range constraints {
		gone = append(gone, rc.Name)
	}
	for _, ri := range indexes {
		gone = append(gone, ri.Name)
	}
	return database{
		constraints: slices.Concat(slices.DeleteFunc(slices.Clone(db.constraints), func(rc neo4j.RemoteConstraint) bool {
			return slices.Contains(gone, rc.Name) || rc.Classification == "dependent" && slices.Contains(gone, elementName(neo4j.RemoteElement{EntityType: rc.EntityType, LabelOrType: rc.LabelsOrTypes[0]}))
		}), added, constraints),
		indexes: append(slices.DeleteFunc(slices.Clone(db.indexes), func(ri neo4j.RemoteIndex) bool { return slices.Contains(gone, ri.Name) }), indexes...),
	}
}

func elementName(e neo4j.RemoteElement) string {
	if e.EntityType == "RELATIONSHIP" {
		return "e::" + e.LabelOrType
	}
	return "e:" + e.LabelOrType
}

// constraint and index return a row on the labels "A|B" names, on the relationship type ":T" names, or on none.
func constraint(name, typ, on string, props ...string) neo4j.RemoteConstraint {
	entityType, names := place(on)
	class := "independent"
	if upper := strings.ToUpper(typ); strings.HasSuffix(upper, "_KEY") || strings.HasSuffix(upper, "_UNIQUENESS") {
		class = "undesignated"
	}
	return neo4j.RemoteConstraint{Name: name, Type: typ, EntityType: entityType, LabelsOrTypes: names, Properties: props, Classification: class}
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
	var elementsLeft []neo4j.RemoteElement
	for _, e := range neo4j.RemoteElements(db.constraints) {
		if name := elementName(e); !r.filed[name] && !r.removed[name] {
			elementsLeft = append(elementsLeft, e)
		}
	}
	assert.Empty(t, cmp.Diff(elementsLeft, plan.GraphType.Excluded), "each remote element in no other place is excluded")
	var constraintsLeft []neo4j.RemoteConstraint
	for _, rc := range db.constraints {
		if !strings.EqualFold(rc.Classification, "dependent") && !r.filed["c:"+rc.Name] && !r.removed["c:"+rc.Name] {
			constraintsLeft = append(constraintsLeft, rc)
		}
	}
	slices.SortFunc(constraintsLeft, func(a, b neo4j.RemoteConstraint) int { return strings.Compare(a.Name, b.Name) })
	assert.Empty(t, cmp.Diff(constraintsLeft, plan.Constraints.Excluded), "each remote constraint in no other place is excluded")
	var indexesLeft []neo4j.RemoteIndex
	for _, ri := range db.indexes {
		if !r.filed["i:"+ri.Name] && !r.removed[target(ri)] {
			indexesLeft = append(indexesLeft, ri)
		}
	}
	slices.SortFunc(indexesLeft, func(a, b neo4j.RemoteIndex) int { return strings.Compare(a.Name, b.Name) })
	assert.Empty(t, cmp.Diff(indexesLeft, plan.Indexes.Excluded), "each remote index in no other place is excluded")

	elements, err := c.GraphType(s)
	require.NoError(t, err)
	assert.Empty(t, cmp.Diff(elements, r.elements, byName), "each declared element is in one place")
	constraints, err := c.Constraints(s)
	require.NoError(t, err)
	assert.Empty(t, cmp.Diff(constraints, r.constraints, byName), "each declared constraint is in one place")
	indexes, err := c.Indexes(s)
	require.NoError(t, err)
	assert.Empty(t, cmp.Diff(indexes, r.indexes, byName), "each declared index is in one place")
	return r.lines
}

var byName = cmp.Options{
	cmpopts.SortSlices(func(a, b cypher.Element) bool { return a.Statement < b.Statement }),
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
	t              *testing.T
	db             database
	lines          []string
	elements       []cypher.Element
	constraints    []cypher.Constraint
	indexes        []cypher.Index
	filed, removed map[string]bool
}

func (r *reader) read(p neo4j.Plan) {
	for _, d := range p.GraphType.Match {
		r.elements = append(r.elements, d)
		r.file(elementName(remote(d)))
	}
	for _, d := range p.GraphType.Drift {
		r.elements = append(r.elements, d.Desired)
		name := elementName(remote(d.Desired))
		if len(d.Blockers.Constraints)+len(d.Blockers.Elements) == 0 {
			r.linef("alter %s: %s", r.file(name), d.Reason)
			continue
		}
		r.drifted(name, d.Blockers, d.Reason)
	}
	for _, d := range p.GraphType.Create {
		r.elements = append(r.elements, d)
		r.linef("create %s", elementName(remote(d)))
	}
	for _, e := range p.GraphType.Drop {
		r.dropped(r.elementRow(e))
	}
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
	if n := len(p.GraphType.Excluded); n > 0 {
		r.linef("excluded %d elements", n)
	}
	if n := len(p.Constraints.Excluded); n > 0 {
		r.linef("excluded %d constraints", n)
	}
	if n := len(p.Indexes.Excluded); n > 0 {
		r.linef("excluded %d indexes", n)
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
	for _, e := range b.Elements {
		names = append(names, r.elementRow(e))
		r.removed[elementName(e)] = true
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

// constraintRow, elementRow and indexRow name a row of the plan, which is the database's own row whole.
func (r *reader) constraintRow(rc neo4j.RemoteConstraint) string {
	assert.Contains(r.t, r.db.constraints, rc)
	return "c:" + rc.Name
}

func (r *reader) elementRow(e neo4j.RemoteElement) string {
	assert.Contains(r.t, neo4j.RemoteElements(r.db.constraints), e)
	return elementName(e)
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
	elements    []neo4j.RemoteElement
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
			got := planOf(t, c, s, inSync(t, c, s).with(tc.without, tc.elements, tc.constraints, tc.indexes))
			assert.Empty(t, cmp.Diff(tc.want, got))
		})
	}
}

// The clauses a drift's Reason repeats.
const (
	equivalent          = "; the server refuses a constraint whose backing index an equivalent index provides, so drop that index before this constraint can be created"
	besideASingle       = "; the server holds no element beside a constraint that states one rule of its own, so drop it before this element can be added"
	oneNamespace        = ", and index and constraint names share one namespace"
	anotherDeclarations = "; it realises another declaration in this schema, so drop it, and that declaration is created again under its own name"
)

// docRules are the rules of Doc's element.
func docRules(rules ...string) []string {
	return append([]string{"id! STRING", "title! STRING", "body STRING", "text STRING", "embedding VECTOR<FLOAT NOT NULL>(4)"}, rules...)
}

func TestDiff_ComparesAnElementWhole(t *testing.T) {
	t.Parallel()
	runDiffCases(t, cypher.Config{}, "diff", []diffCase{
		{note: "in sync"},
		{
			note:    "absent",
			without: []string{"e:app__Doc", "e::HAS_MEMBER"},
			want:    []string{"create e:app__Doc", "create e::HAS_MEMBER"},
		},
		{
			note:     "a rule less, a rule more, and two that differ",
			elements: []neo4j.RemoteElement{element(doc, "id! STRING", "title STRING", "text INTEGER", "embedding VECTOR<FLOAT NOT NULL>(4)", "old! DATE")},
			want: []string{
				`alter e:app__Doc: property "body": schema optional STRING, database no rule; property "old": schema no rule, database required DATE; property "text": schema optional STRING, database optional INTEGER; property "title": schema required STRING, database optional STRING`,
			},
		},
		{
			note:     "a property of any type",
			elements: []neo4j.RemoteElement{element(doc, "id! STRING", "title! ANY", "body STRING", "text STRING", "embedding VECTOR<FLOAT NOT NULL>(4)")},
			want:     []string{`alter e:app__Doc: property "title": schema required STRING, database required ANY`},
		},
		{
			note:     "an implied label",
			elements: []neo4j.RemoteElement{element(doc, docRules("&other__A", "&other__B")...)},
			want:     []string{"alter e:app__Doc: the database's element implies other__A&other__B, and a schema declares no implied label"},
		},
		{
			note: "the ends of a relationship",
			elements: []neo4j.RemoteElement{
				element(":HAS_MEMBER", "->app__Bank", "run_id! STRING", "funding STRING"),
				element(":FUNDS", "<-app__Doc", "->app__Issue", "amount! STRING | INTEGER"),
			},
			want: []string{
				"alter e::HAS_MEMBER: source: schema app__Doc, database any node; target: schema app__Issue, database app__Bank",
				"alter e::FUNDS: source: schema any node, database app__Doc",
			},
		},
		{
			note:    "in lower case",
			without: []string{"e:app__Doc"},
			constraints: func() []neo4j.RemoteConstraint {
				rows := rules(element(doc, docRules()...))
				for i := range rows {
					rows[i].Type, rows[i].EntityType = strings.ToLower(rows[i].Type), "node"
					rows[i].PropertyType, rows[i].Classification = strings.ToLower(rows[i].PropertyType), "DEPENDENT"
				}
				return rows
			}(),
		},
		{
			note: "on a label or type the schema does not own",
			elements: []neo4j.RemoteElement{
				element("other__Doc", "id! STRING"),
				element("HAS_MEMBER", "id! STRING"),
				element(":OTHER", "->app__Doc"),
				element(":app__Doc", "id! STRING"),
			},
			want: []string{"excluded 4 elements"},
		},
	})
}

// The server writes a union's members in its own order.
func TestDiff_ComparesAUnionsTypesAsASet(t *testing.T) {
	t.Parallel()
	var cases []diffCase
	for held, same := range map[string]bool{
		"STRING | INTEGER": true, "INTEGER | STRING": true, "integer|string": true, "STRING | INTEGER | STRING": true,
		"STRING": false, "STRING | INTEGER | FLOAT": false, "LIST<STRING | INTEGER>": false,
	} {
		tc := diffCase{note: held, elements: []neo4j.RemoteElement{element(":FUNDS", "->app__Issue", "amount! "+held)}}
		if !same {
			tc.want = []string{`alter e::FUNDS: property "amount": schema required STRING | INTEGER, database required ` + held}
		}
		cases = append(cases, tc)
	}
	runDiffCases(t, cypher.Config{}, "diff", cases)
}

// The server holds no element beside a single constraint on its label, or on a label that another element
// implies, and drops no element that a relationship's element names.
func TestDiff_NamesWhatBlocksAnElement(t *testing.T) {
	t.Parallel()
	const reachesFoo = ` names label "other__Foo" at an end, so drop it before that label's element`
	implies := func(label string) string {
		return fmt.Sprintf(`the element of label "other__Foo" implies label %q; the server lets no element have a label that another implies, so drop it before this element can be added`, label)
	}
	runDiffCases(t, cypher.Config{}, "diff", []diffCase{
		{
			note:    "single constraints, declared or not",
			without: []string{"e:app__Doc", "e::HAS_MEMBER"},
			constraints: []neo4j.RemoteConstraint{
				typed("b", "NODE_PROPERTY_TYPE", doc, "old", "STRING"),
				constraint("a", "NODE_PROPERTY_EXISTENCE", doc, "title"),
				constraint("c", "relationship_property_existence", ":HAS_MEMBER", "run_id"),
			},
			want: []string{
				`drift e:app__Doc drops c:a c:b: a NODE_PROPERTY_EXISTENCE constraint "a" is on app__Doc` + besideASingle + `; a NODE_PROPERTY_TYPE constraint "b" is on app__Doc` + besideASingle,
				`drift e::HAS_MEMBER drops c:c: a relationship_property_existence constraint "c" is on relationship type HAS_MEMBER` + besideASingle,
			},
		},
		{
			note:    "a single constraint in lower case",
			without: []string{"e:app__Doc"},
			constraints: []neo4j.RemoteConstraint{{
				Name: "a", Type: "node_property_existence", EntityType: "node", LabelsOrTypes: []string{doc}, Properties: []string{"title"}, Classification: "INDEPENDENT",
			}},
			want: []string{`drift e:app__Doc drops c:a: a node_property_existence constraint "a" is on app__Doc` + besideASingle},
		},
		{
			note:    "no key, and no constraint on another label or on the other entity type",
			without: []string{"e:app__Doc"},
			constraints: []neo4j.RemoteConstraint{
				constraint("a", "NODE_PROPERTY_EXISTENCE", "other__Doc", "title"),
				constraint("b", "RELATIONSHIP_PROPERTY_EXISTENCE", ":app__Doc", "title"),
				constraint("k", "NODE_KEY", doc, "title"),
				constraint("r", "RELATIONSHIP_KEY", ":HAS_MEMBER", "run_id"),
			},
			want: []string{"create e:app__Doc", "drop c:k", "excluded 3 constraints"},
		},
		{
			note:    "an element that implies the label, and each that names it",
			without: []string{"e:app__Doc", "e:app__Bank"},
			elements: []neo4j.RemoteElement{
				element("other__Foo", "&app__Doc", "&app__Bank", "&other__Z"),
				element(":OTHER", "<-other__Foo", "->other__Foo"),
				element(":AFTER", "->other__Foo", "x STRING"),
				element(":LEFT", "->other__Bar"),
			},
			want: []string{
				"drift e:app__Doc drops e:other__Foo e::AFTER e::OTHER: " + implies(doc) + `; the element of relationship type "AFTER"` + reachesFoo + `; the element of relationship type "OTHER"` + reachesFoo,
				"drift e:app__Bank drops e:other__Foo e::AFTER e::OTHER: " + implies("app__Bank") + `; the element of relationship type "AFTER"` + reachesFoo + `; the element of relationship type "OTHER"` + reachesFoo,
				"excluded 1 elements",
			},
		},
		{
			note:    "its drop takes a declared relationship's element",
			without: []string{"e:app__Doc"},
			elements: []neo4j.RemoteElement{
				element("other__Foo", "&app__Doc"),
				element(":HAS_MEMBER", "<-other__Foo", "->app__Issue", "run_id! STRING", "funding STRING"),
			},
			want: []string{
				"drift e:app__Doc drops e:other__Foo e::HAS_MEMBER: " + implies(doc) + `; the element of relationship type "HAS_MEMBER"` + reachesFoo,
				"drift e::HAS_MEMBER drops e::HAS_MEMBER: the plan drops this element with another that it names at an end; it is added again",
			},
		},
		{
			note:     "a declared label's element that implies another is altered",
			without:  []string{"e:app__Doc"},
			elements: []neo4j.RemoteElement{element("app__Bank", "id! STRING", "&app__Doc")},
			want: []string{
				"alter e:app__Bank: the database's element implies app__Doc, and a schema declares no implied label",
				"create e:app__Doc",
			},
		},
	})
}

// A relationship type that only compositions with several parts write has two open ends and no property, so it is
// owned and gets no element.
func TestDiff_DropsWhatAnOwnedTypeWithNoElementHolds(t *testing.T) {
	t.Parallel()
	s := loadString(t, `schema "app"

type A {
	id String primary
	*-> HAS (_:many) P
}

type B {
	id String primary
	*-> HAS (_:many) Q
}

part type P { x String }
part type Q { x String }
`)
	db := inSync(t, cypher.Config{}, s)
	assert.Empty(t, planOf(t, cypher.Config{}, s, db))
	assert.Equal(t, []string{"drop e::HAS"},
		planOf(t, cypher.Config{}, s, db.with(nil, []neo4j.RemoteElement{element(":HAS", "->app__P", "x STRING")}, nil, nil)))
	assert.Equal(t, []string{"drop c:a", "drop c:b", "drop c:c", "excluded 1 constraints"}, planOf(t, cypher.Config{}, s, db.with(nil, nil, []neo4j.RemoteConstraint{
		constraint("a", "NODE_KEY", "app__A", "x"),
		constraint("b", "RELATIONSHIP_PROPERTY_EXISTENCE", ":HAS", "x"),
		constraint("c", "NODE_KEY", "app__B", "x"),
		constraint("d", "RELATIONSHIP_PROPERTY_UNIQUENESS", ":HAS", "x"),
	}, nil)))
}

func TestDiff_PairsAConstraintWithItsRealisation(t *testing.T) {
	t.Parallel()
	runDiffCases(t, cypher.Config{}, "diff", []diffCase{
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
			note:        "a NODE KEY",
			without:     []string{"app__Doc_id_unique"},
			constraints: []neo4j.RemoteConstraint{constraint("nk", "NODE_KEY", doc, "id")},
			indexes:     []neo4j.RemoteIndex{backing("nk", doc, "id")},
			want:        []string{"match c:app__Doc_id_unique by c:nk", "excluded 1 indexes"},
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
			note: "undeclared, on an owned label",
			constraints: []neo4j.RemoteConstraint{
				constraint("old_unique", "NODE_PROPERTY_UNIQUENESS", doc, "old"),
				constraint("old_key", "NODE_KEY", doc, "old"),
			},
			want: []string{"drop c:old_key", "drop c:old_unique"},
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
				constraint("a", "RELATIONSHIP_PROPERTY_UNIQUENESS", ":HAS_MEMBER", "x"),
				constraint("b", "RELATIONSHIP_KEY", ":HAS_MEMBER", "x"),
				constraint("c", "NODE_PROPERTY_UNIQUENESS", ":app__Doc", "id"),
			},
			want: []string{"excluded 3 constraints"},
		},
		{
			note:        "owned through its second label",
			without:     []string{"app__Doc_id_unique"},
			constraints: []neo4j.RemoteConstraint{constraint("two", "NODE_PROPERTY_UNIQUENESS", "other__Doc|app__Doc", "id")},
			want:        []string{"match c:app__Doc_id_unique by c:two"},
		},
	})
}

func TestDiff_AHeldNameBlocksAConstraint(t *testing.T) {
	t.Parallel()
	runDiffCases(t, cypher.Config{}, "diff", []diffCase{
		{
			note:        "by an owned constraint of another definition",
			constraints: []neo4j.RemoteConstraint{constraint("app__Doc_id_unique", "NODE_KEY", doc, "old", "older")},
			want: []string{
				`drift c:app__Doc_id_unique drops c:app__Doc_id_unique: constraint "app__Doc_id_unique" exists with a different definition: schema NODE_PROPERTY_UNIQUENESS(id), database NODE_KEY(old, older)`,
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
			note:        "by a constraint on a relationship type",
			constraints: []neo4j.RemoteConstraint{constraint("app__Doc_id_unique", "RELATIONSHIP_PROPERTY_EXISTENCE", ":OTHER", "id")},
			want: []string{
				`drift c:app__Doc_id_unique drops c:app__Doc_id_unique: name "app__Doc_id_unique" is already held by a RELATIONSHIP_PROPERTY_EXISTENCE constraint on relationship type OTHER; drop it before this constraint can be created`,
			},
		},
		{
			note:    "by an index",
			without: []string{"app__Doc_id_unique"},
			indexes: []neo4j.RemoteIndex{index("app__Doc_id_unique", "TEXT", doc, "z")},
			want: []string{
				`drift c:app__Doc_id_unique drops i:app__Doc_id_unique: name "app__Doc_id_unique" is already held by a TEXT index on app__Doc` + oneNamespace + `; drop it before this constraint can be created`,
			},
		},
		{
			note:    "by an index of the other entity type",
			without: []string{"app__Doc_id_unique"},
			indexes: []neo4j.RemoteIndex{index("app__Doc_id_unique", "TEXT", ":OTHER", "z")},
			want: []string{
				`drift c:app__Doc_id_unique drops i:app__Doc_id_unique: name "app__Doc_id_unique" is already held by a TEXT index on relationship type OTHER` + oneNamespace + `; drop it before this constraint can be created`,
			},
		},
		{
			note: "by a LOOKUP index",
			indexes: []neo4j.RemoteIndex{
				{Name: "app__Doc_id_unique", Type: "LOOKUP", EntityType: "NODE"},
				{Name: "app__Bank_id_unique", Type: "LOOKUP", EntityType: "RELATIONSHIP"},
			},
			want: []string{
				`drift c:app__Doc_id_unique drops i:app__Doc_id_unique: name "app__Doc_id_unique" is already held by a LOOKUP index on no label` + oneNamespace + `; drop it before this constraint can be created`,
				`drift c:app__Bank_id_unique drops i:app__Bank_id_unique: name "app__Bank_id_unique" is already held by a LOOKUP index on no relationship type` + oneNamespace + `; drop it before this constraint can be created`,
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
				constraint("app__Doc_id_unique", "NODE_KEY", doc, "old"),
			},
			want: []string{"match c:app__Doc_id_unique by c:hand", "drop c:app__Doc_id_unique"},
		},
		{
			note:    "beside a drifted realisation",
			without: []string{"app__Doc_id_unique"},
			constraints: []neo4j.RemoteConstraint{
				constraint("a", "NODE_PROPERTY_UNIQUENESS", doc, "id"),
				constraint("app__Doc_id_unique", "RELATIONSHIP_KEY", ":OTHER", "x"),
			},
			indexes: []neo4j.RemoteIndex{inState(backing("a", doc, "id"), "FAILED")},
			want: []string{
				`drift c:app__Doc_id_unique drops c:a c:app__Doc_id_unique: its backing index "a" is in state FAILED and does not serve queries; drop the constraint, and it is created again; name "app__Doc_id_unique" is already held by a RELATIONSHIP_KEY constraint on relationship type OTHER; drop it before this constraint can be created`,
			},
		},
		{
			note:        "by the realisation of another declaration",
			without:     []string{"app__Doc_id_unique"},
			constraints: []neo4j.RemoteConstraint{constraint("app__Bank_id_unique", "NODE_PROPERTY_UNIQUENESS", doc, "id")},
			want: []string{
				`drift c:app__Doc_id_unique drops c:app__Bank_id_unique: a NODE_PROPERTY_UNIQUENESS constraint "app__Bank_id_unique" realises this declaration and the plan drops it; this constraint is created again under its own name`,
				`drift c:app__Bank_id_unique drops c:app__Bank_id_unique: name "app__Bank_id_unique" is already held by a NODE_PROPERTY_UNIQUENESS constraint on app__Doc` + anotherDeclarations,
			},
		},
		{
			note:        "by a constraint that also blocks an element",
			without:     []string{"e:app__Doc"},
			constraints: []neo4j.RemoteConstraint{constraint("app__Doc_id_unique", "NODE_PROPERTY_EXISTENCE", doc, "id")},
			want: []string{
				`drift e:app__Doc drops c:app__Doc_id_unique: a NODE_PROPERTY_EXISTENCE constraint "app__Doc_id_unique" is on app__Doc` + besideASingle,
				`drift c:app__Doc_id_unique drops c:app__Doc_id_unique: name "app__Doc_id_unique" is already held by a NODE_PROPERTY_EXISTENCE constraint on app__Doc; drop it before this constraint can be created`,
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
			note:        "every blocker is named",
			constraints: []neo4j.RemoteConstraint{constraint("app__Doc_id_unique", "NODE_PROPERTY_EXISTENCE", "other__Doc", "z")},
			indexes:     []neo4j.RemoteIndex{index("r", "RANGE", doc, "id")},
			want: []string{
				`drift c:app__Doc_id_unique drops c:app__Doc_id_unique i:r: name "app__Doc_id_unique" is already held by a NODE_PROPERTY_EXISTENCE constraint on other__Doc; drop it before this constraint can be created; a RANGE index "r" already serves app__Doc` + equivalent,
			},
		},
	})
}

func TestDiff_ACompositeKeyIsComparedInOrder(t *testing.T) {
	t.Parallel()
	const served = "served i:keys__Pair_b_a_idx by c:keys__Pair_b_a_unique"
	runDiffCases(t, cypher.Config{}, "diff_keys", []diffCase{
		{note: "in sync", want: []string{served}},
		{
			note:        "the key in another order is a match",
			constraints: []neo4j.RemoteConstraint{constraint("keys__Pair_b_a_unique", "NODE_PROPERTY_UNIQUENESS", pair, "a", "b")},
			want:        []string{"create i:keys__Pair_b_a_idx"},
		},
		{
			note: "the declared order wins over the declared name",
			constraints: []neo4j.RemoteConstraint{
				constraint("keys__Pair_b_a_unique", "NODE_PROPERTY_UNIQUENESS", pair, "a", "b"),
				constraint("zzz", "NODE_KEY", pair, "b", "a"),
			},
			want: []string{"match c:keys__Pair_b_a_unique by c:zzz", "drop c:keys__Pair_b_a_unique", served},
		},
		{
			note:        "one property whose name spells both",
			without:     []string{"keys__Pair_b_a_unique"},
			constraints: []neo4j.RemoteConstraint{constraint("u", "NODE_KEY", pair, "b,a")},
			want:        []string{"create c:keys__Pair_b_a_unique", "drop c:u", served},
		},
		{
			note:    "a RANGE index in the declared order blocks, and one in another order does not",
			without: []string{"keys__Pair_b_a_unique"},
			indexes: []neo4j.RemoteIndex{index("r", "RANGE", pair, "b", "a")},
			want: []string{
				`drift c:keys__Pair_b_a_unique drops i:r: a RANGE index "r" already serves keys__Pair` + equivalent,
				served,
			},
		},
		{
			note:    "a fulltext index over the sole key does not",
			without: []string{"keys__Sole_code_unique"},
			want:    []string{"create c:keys__Sole_code_unique", served},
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
			note: "a graph type",
			elements: []neo4j.RemoteElement{
				element("other__Foo", "&app__Doc"),
				element(":HAS_MEMBER", "->app__Issue"),
			},
			want: []string{"excluded 2 elements"},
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
			want:        []string{"match c:app__Doc_id_unique by c:nk", "excluded 1 indexes"},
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
			constraints: []neo4j.RemoteConstraint{constraint("app__Doc_id_unique", "NODE_PROPERTY_UNIQUENESS", doc, "body")},
			indexes:     []neo4j.RemoteIndex{backing("app__Doc_id_unique", doc, "body")},
			want: []string{
				`drift c:app__Doc_id_unique drops c:app__Doc_id_unique: constraint "app__Doc_id_unique" exists with a different definition: schema NODE_PROPERTY_UNIQUENESS(id), database NODE_PROPERTY_UNIQUENESS(body)`,
				"create i:app__Doc_body_idx",
			},
		},
		{
			note:    "an index a constraint needs dropped realises a declaration",
			without: []string{"app__Doc_title_idx", "app__Doc_id_unique"},
			indexes: []neo4j.RemoteIndex{index("app__Doc_id_unique", "RANGE", doc, "title")},
			want: []string{
				`drift c:app__Doc_id_unique drops i:app__Doc_id_unique: name "app__Doc_id_unique" is already held by a RANGE index on app__Doc` + oneNamespace + anotherDeclarations,
				`drift i:app__Doc_title_idx drops i:app__Doc_id_unique: index "app__Doc_id_unique" realises this declaration and the plan drops it; this index is created again under its own name`,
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
			note:    "an index that one side drops is no Drop of the other",
			without: []string{"app__Doc_id_unique"},
			indexes: []neo4j.RemoteIndex{index("app__Doc_id_unique", "RANGE", doc, "old")},
			want: []string{
				`drift c:app__Doc_id_unique drops i:app__Doc_id_unique: name "app__Doc_id_unique" is already held by a RANGE index on app__Doc` + oneNamespace + `; drop it before this constraint can be created`,
			},
		},
		{
			note:    "drops of each side reach the other",
			without: []string{"app__Doc_title_idx", "app__Doc_id_unique", "app__Bank_id_unique"},
			constraints: []neo4j.RemoteConstraint{
				constraint("app__Doc_body_idx", "NODE_PROPERTY_UNIQUENESS", doc, "id"),
				constraint("u", "NODE_PROPERTY_UNIQUENESS", doc, "body"),
			},
			indexes: []neo4j.RemoteIndex{
				index("app__Bank_id_unique", "RANGE", doc, "title"),
				backing("app__Doc_body_idx", doc, "id"),
				backing("u", doc, "body"),
			},
			want: []string{
				`drift c:app__Doc_id_unique drops c:app__Doc_body_idx: a NODE_PROPERTY_UNIQUENESS constraint "app__Doc_body_idx" realises this declaration and the plan drops it; this constraint is created again under its own name`,
				`drift c:app__Bank_id_unique drops i:app__Bank_id_unique: name "app__Bank_id_unique" is already held by a RANGE index on app__Doc` + oneNamespace + anotherDeclarations,
				"drop c:u",
				`drift i:app__Doc_title_idx drops i:app__Bank_id_unique: index "app__Bank_id_unique" realises this declaration and the plan drops it; this index is created again under its own name`,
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
	for _, c := range []cypher.Config{{}, {Edition: cypher.Community}} {
		warnings = nil
		plan, err := neo4j.Diff(c, s, nil, nil, neo4j.WithWarnings(func(is diagnostic.Issue) { warnings = append(warnings, is) }))
		require.NoError(t, err)
		var generated []diagnostic.Issue
		elements, err := c.GraphType(s, cypher.WithWarnings(func(is diagnostic.Issue) { generated = append(generated, is) }))
		require.NoError(t, err)
		constraints, err := c.Constraints(s)
		require.NoError(t, err)
		indexes, err := c.Indexes(s)
		require.NoError(t, err)
		yammmtest.Diff(t, neo4j.Plan{
			GraphType:   neo4j.GraphTypeDiff{Create: elements},
			Constraints: neo4j.ConstraintDiff{Create: constraints},
			Indexes:     neo4j.IndexDiff{Create: indexes},
		}, plan)
		assert.Equal(t, codes(generated), codes(warnings))

		silent, err := neo4j.Diff(c, s, nil, nil)
		require.NoError(t, err)
		yammmtest.Diff(t, plan, silent)
	}
	assert.Equal(t, []string{"W_NEO4J_EDITION_CONSTRAINT_OMITTED"}, codes(warnings))
}

func TestDiff_OwnsTheLabelsTheConfigComposes(t *testing.T) {
	t.Parallel()
	c, s := cypher.Config{LabelPrefix: "x_"}, loadFixture(t, "diff")
	stale := []neo4j.RemoteConstraint{constraint("a", "NODE_PROPERTY_UNIQUENESS", "x_app__Doc", "old"), constraint("b", "NODE_PROPERTY_UNIQUENESS", doc, "old")}
	assert.Equal(t, []string{"drop c:a", "excluded 1 constraints"}, planOf(t, c, s, inSync(t, c, s).with(nil, nil, stale, nil)))
}

// A refusal holds the schema's failures and the remote rows' together, and no warning.
func TestDiff_ReportsEveryFailureOfOneCall(t *testing.T) {
	t.Parallel()
	const nested = "schema \"p\"\n\ntype T {\n\tid String primary\n\tnested List<List<String>>\n}\n"
	sound := "schema \"p\"\n\ntype T {\n\tid String primary\n\tx String @index\n}\n"
	nameless := []neo4j.RemoteConstraint{constraint("", "NODE_PROPERTY_UNIQUENESS", "p__T", "id")}
	for _, tc := range []struct {
		src  string
		c    cypher.Config
		rows []neo4j.RemoteConstraint

		want, warnings []string
	}{
		{src: sound, c: cypher.Config{LabelPrefix: "9"}, want: []string{"E_NEO4J_INVALID_IDENTIFIER"}},
		{src: sound, c: cypher.Config{LabelPrefix: "9"}, rows: nameless, want: []string{"E_NEO4J_INVALID_IDENTIFIER", "E_NEO4J_INVALID_REMOTE_OBJECT"}},
		{src: nested, want: []string{"E_NEO4J_UNSUPPORTED_TYPE"}},
		{
			src: nested, c: cypher.Config{Edition: cypher.Community}, rows: nameless,
			want: []string{"E_NEO4J_INVALID_REMOTE_OBJECT", "E_NEO4J_UNSUPPORTED_TYPE"}, warnings: []string{"W_NEO4J_EDITION_CONSTRAINT_OMITTED"},
		},
	} {
		var warnings []diagnostic.Issue
		plan, err := neo4j.Diff(tc.c, loadString(t, tc.src), tc.rows, nil, neo4j.WithWarnings(func(is diagnostic.Issue) { warnings = append(warnings, is) }))
		assert.Empty(t, cmp.Diff(neo4j.Plan{}, plan))
		assert.Equal(t, tc.want, slices.Sorted(slices.Values(codes(slices.Collect(diagnostictest.Failures(t, err).Issues())))))
		assert.Equal(t, tc.warnings, codes(warnings))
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
			constraints: []neo4j.RemoteConstraint{
				{Name: "a", Type: "NODE_PROPERTY_UNIQUENESS", LabelsOrTypes: []string{doc}, Classification: "undesignated"},
				{Name: "b", Type: "NODE_PROPERTY_UNIQUENESS", EntityType: "EDGE", LabelsOrTypes: []string{doc}, Classification: "undesignated"},
				{Name: "c", EntityType: "NODE", LabelsOrTypes: []string{doc}, Classification: "undesignated"},
				{Name: "d", Type: "NODE_KEY", EntityType: "NODE", LabelsOrTypes: []string{doc}},
				{Name: "e", Type: "relationship_source_label", EntityType: "RELATIONSHIP", LabelsOrTypes: []string{"HAS_MEMBER"}, Classification: "dependent"},
			},
			want: []string{
				"remote constraint 3 reports no classification",
				"remote constraint 4 reports no enforcedLabel",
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
			constraints: []neo4j.RemoteConstraint{
				{Name: "a", Type: "NODE_PROPERTY_EXISTENCE", EntityType: "NODE", Properties: []string{"title"}, Classification: "dependent"},
				constraint("b", "NODE_PROPERTY_UNIQUENESS", "", "id"),
			},
			want: []string{
				"remote constraint 0 reports no label or relationship type",
				"remote constraint 1 reports no label or relationship type",
			},
		},
		{
			constraints: []neo4j.RemoteConstraint{typed("", "NODE_PROPERTY_TYPE", doc, "title", ""), typed("r", "relationship_property_type", ":HAS_MEMBER", "run_id", "")},
			indexes:     []neo4j.RemoteIndex{ranged("i"), ranged("i")},
			want: []string{
				"remote constraint 0 has no name",
				`remote indexes 0 and 1 share the name "i"`,
				"remote constraint 0 reports no propertyType",
				"remote constraint 1 reports no propertyType",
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
