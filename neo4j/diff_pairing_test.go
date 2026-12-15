package neo4j

import (
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/schema/cypher"
)

func ownedSet(labels ...string) labelSet {
	o := make(labelSet, len(labels))
	for _, l := range labels {
		o[l] = struct{}{}
	}
	return o
}

// labelSet is an [owner] over a fixed set of labels, which owns no relationship type.
type labelSet map[string]struct{}

func (o labelSet) Lookup(entityType string, labels []string) (string, bool) {
	if !strings.EqualFold(entityType, "NODE") {
		return "", false
	}
	for _, l := range labels {
		if _, ok := o[l]; ok {
			return l, true
		}
	}
	return "", false
}

// testOwned and appOwned are the label sets the fixtures in this package emit.
func testOwned() labelSet {
	return ownedSet("test__Entity", "test__Company", "test__Employee", "test__Record")
}

func appOwned() labelSet {
	return ownedSet("app__T", "app__Foo", "app__Core__Widget")
}

func rc(name, label string, props ...string) RemoteConstraint {
	return RemoteConstraint{
		Name: name, Type: "UNIQUENESS", EntityType: "NODE",
		LabelsOrTypes: []string{label}, Properties: props,
	}
}

func dc(name, label string, props ...string) cypher.Constraint {
	return cypher.Constraint{Name: name, Kind: cypher.ConstraintUnique, LabelOrType: label, Properties: props}
}

func constraintCounts(t *testing.T, r ConstraintDiff, match, drift, create, drop int) {
	t.Helper()
	assertCounts(t, "constraint",
		len(r.Match), len(r.Drift), len(r.Create), len(r.Drop), 0,
		match, drift, create, drop, 0)
}

// Pairing is one-to-one, so the second of two identical constraints is a drop.
func TestConstraintDiff_DuplicateOfMatchedStillDrops(t *testing.T) {
	t.Parallel()
	got := diff(cypher.Config{}, []cypher.Constraint{dc("app__T_id_unique", "app__T", "id")}, nil, []RemoteConstraint{
		rc("app__T_id_unique", "app__T", "id"),
		rc("hand_made_id_unique", "app__T", "id"),
	}, nil, appOwned()).Constraints

	constraintCounts(t, got, 1, 0, 0, 1)
	if len(got.Drop) == 1 && got.Drop[0].Name != "hand_made_id_unique" {
		t.Errorf("Drop[0] = %q; the undeclared duplicate is the one to drop", got.Drop[0].Name)
	}
}

// The constraint the generator named is the realisation. SHOW CONSTRAINTS orders by name, so a hand-made name
// can arrive first.
func TestConstraintDiff_PairingIsOrderIndependent(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}
	desired := []cypher.Constraint{dc("app__T_id_unique", "app__T", "id")}
	own := rc("app__T_id_unique", "app__T", "id")
	adhoc := rc("aaa_hand_made", "app__T", "id")

	for _, tc := range []struct {
		name   string
		actual []RemoteConstraint
	}{
		{"own first", []RemoteConstraint{own, adhoc}},
		{"adhoc first", []RemoteConstraint{adhoc, own}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := diff(a, desired, nil, tc.actual, nil, ownedSet("app__T", "app__Foo")).Constraints
			constraintCounts(t, got, 1, 0, 0, 1)
			if len(got.Match) == 1 && got.Match[0].Actual.Name != "app__T_id_unique" {
				t.Errorf("Match = %q; the schema's own constraint must be the match", got.Match[0].Actual.Name)
			}
			if len(got.Drop) == 1 && got.Drop[0].Name != "aaa_hand_made" {
				t.Errorf("Drop = %q; the undeclared constraint must be the drop", got.Drop[0].Name)
			}
		})
	}
}

func TestConstraintDiff_TwoDesiredShareIdentity(t *testing.T) {
	t.Parallel()
	got := diff(cypher.Config{}, []cypher.Constraint{dc("", "app__T", "id"), dc("", "app__T", "id")}, nil, []RemoteConstraint{rc("a", "app__T", "id"), rc("b", "app__T", "id")}, nil, appOwned()).Constraints
	constraintCounts(t, got, 2, 0, 0, 0)
}

// Another writer can hold app__legacy__Foo, and no edit to schema "app" could resolve a drop of it.
func TestConstraintDiff_SiblingSchemaNotClaimed(t *testing.T) {
	t.Parallel()
	got := diff(cypher.Config{}, nil, nil, []RemoteConstraint{rc("other", "app__legacy__Foo", "x")}, nil, ownedSet("app__T", "app__Foo")).Constraints
	constraintCounts(t, got, 0, 0, 0, 0)
}

// Control for [TestConstraintDiff_SiblingSchemaNotClaimed].
func TestConstraintDiff_OwnSchemaStillDrops(t *testing.T) {
	t.Parallel()
	got := diff(cypher.Config{}, nil, nil, []RemoteConstraint{rc("mine", "app__Foo", "x")}, nil, ownedSet("app__T", "app__Foo")).Constraints
	constraintCounts(t, got, 0, 0, 0, 1)
}

// A bare label carries no namespace, so only the label set can say whose it is.
func TestConstraintDiff_UnscopedLabels(t *testing.T) {
	t.Parallel()
	got := diff(cypher.Config{}, []cypher.Constraint{dc("Person_id_unique", "Person", "id")}, nil, []RemoteConstraint{rc("Person_id_unique", "Person", "id")}, nil, ownedSet("Person")).Constraints
	constraintCounts(t, got, 1, 0, 0, 0)
}

// A drop of another application's objects would delete what this schema never owned.
func TestDiff_UnscopedDoesNotClaimTheDatabase(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}
	owned := ownedSet("Person")

	cons := diff(a, nil, nil, []RemoteConstraint{
		rc("theirs", "other__Foo", "x"),
		rc("unrelated", "LegacyThing", "y"),
	}, nil, owned).Constraints
	constraintCounts(t, cons, 0, 0, 0, 0)

	idx := diff(a, nil, nil, nil, []RemoteIndex{
		{Name: "theirs", Type: "RANGE", EntityType: "NODE", LabelsOrTypes: []string{"other__Foo"}, Properties: []string{"x"}},
		{Name: "unrelated", Type: "RANGE", EntityType: "NODE", LabelsOrTypes: []string{"LegacyThing"}, Properties: []string{"y"}},
	}, owned).Indexes
	wantCounts(t, idx, 0, 0, 0, 0, 0)
}

// Schemas "app" and "app__Core" both give labels that begin "app__", so no rule that reads a label can tell
// them apart.
func TestConstraintDiff_SiblingSchemaNotClaimed_AnyCase(t *testing.T) {
	t.Parallel()
	owned := ownedSet("app__T", "app__Foo")
	for _, label := range []string{
		"app__legacy__Foo",
		"app__Core__Widget",
		"app__T__Nested", // extends a label this schema owns
	} {
		t.Run(label, func(t *testing.T) {
			t.Parallel()
			got := diff(cypher.Config{}, nil, nil, []RemoteConstraint{rc("sib", label, "id")}, nil, owned).Constraints
			constraintCounts(t, got, 0, 0, 0, 0)
		})
	}
}

func TestConstraintDiff_OwnershipIgnoresSeparatorConfig(t *testing.T) {
	t.Parallel()
	owned := ownedSet("app__T")
	for _, sep := range []string{"__", "_", "", "-", "X"} {
		t.Run("sep="+sep, func(t *testing.T) {
			t.Parallel()
			a := cypher.Config{LabelSeparator: sep}
			outside := diff(a, nil, nil, []RemoteConstraint{rc("sib", "appLegacyFoo", "id")}, nil, owned).Constraints
			constraintCounts(t, outside, 0, 0, 0, 0)
			inside := diff(a, nil, nil, []RemoteConstraint{rc("mine", "app__T", "id")}, nil, owned).Constraints
			constraintCounts(t, inside, 0, 0, 0, 1)
		})
	}
}

func TestConstraintDiff_MemberOrderInsensitive(t *testing.T) {
	t.Parallel()
	got := diff(cypher.Config{}, []cypher.Constraint{dc("", "app__T", "a", "b")}, nil, []RemoteConstraint{rc("r", "app__T", "b", "a")}, nil, appOwned()).Constraints
	constraintCounts(t, got, 1, 0, 0, 0)
}

// Neo4j accepts any property key in backticks, so one member named "a,b" must not encode as the set (a, b).
func TestConstraintDiff_IdentityEncodingIsInjective(t *testing.T) {
	t.Parallel()
	got := diff(cypher.Config{}, []cypher.Constraint{dc("", "app__T", "a", "b")}, nil, []RemoteConstraint{rc("r", "app__T", "a,b")}, nil, appOwned()).Constraints
	constraintCounts(t, got, 0, 0, 1, 1)
}

// A remote constraint owned through a non-first label must be keyed by that label, or no declaration pairs
// with it.
func TestConstraintDiff_MultiLabelUsesOwnedLabel(t *testing.T) {
	t.Parallel()
	got := diff(cypher.Config{}, []cypher.Constraint{dc("", "app__T", "x")}, nil, []RemoteConstraint{{
		Name: "ml", Type: "UNIQUENESS", EntityType: "NODE",
		LabelsOrTypes: []string{"other__Z", "app__T"}, Properties: []string{"x"},
	}}, nil, appOwned()).Constraints
	constraintCounts(t, got, 1, 0, 0, 0)
}

func TestConstraintDiff_TypeExprDrift(t *testing.T) {
	t.Parallel()
	got := diff(cypher.Config{}, []cypher.Constraint{{
		Name: "c", Kind: cypher.ConstraintType, LabelOrType: "app__T",
		Properties: []string{"amount"}, TypeExpr: "INTEGER",
	}}, nil, []RemoteConstraint{{
		Name: "c", Type: "NODE_PROPERTY_TYPE", EntityType: "NODE",
		LabelsOrTypes: []string{"app__T"}, Properties: []string{"amount"},
		PropertyType: "STRING",
	}}, nil, appOwned()).Constraints
	constraintCounts(t, got, 0, 1, 0, 0)
}

// Each create carries IF NOT EXISTS, so a create under the held name would do nothing on every run.
func TestConstraintDiff_SameNameDifferentDefinitionIsDrift(t *testing.T) {
	t.Parallel()
	got := diff(cypher.Config{}, []cypher.Constraint{dc("app__T_id_unique", "app__T", "id")}, nil, []RemoteConstraint{rc("app__T_id_unique", "app__T", "other_id")}, nil, appOwned()).Constraints
	constraintCounts(t, got, 0, 1, 0, 0)
}

func TestConstraintDiff_ResultOrderIsStable(t *testing.T) {
	t.Parallel()
	got := diff(cypher.Config{}, []cypher.Constraint{dc("", "app__T", "c3"), dc("", "app__T", "c1"), dc("", "app__T", "c2")}, nil, []RemoteConstraint{rc("r2", "app__T", "x2"), rc("r1", "app__T", "x1")}, nil, appOwned()).Constraints

	var created, dropped []string
	for _, c := range got.Create {
		created = append(created, c.Properties[0])
	}
	for _, d := range got.Drop {
		dropped = append(dropped, d.Name)
	}
	if !slices.Equal(created, []string{"c3", "c1", "c2"}) {
		t.Errorf("Create order = %v; want desired order", created)
	}
	if !slices.Equal(dropped, []string{"r1", "r2"}) {
		t.Errorf("Drop order = %v; want the sorted order", dropped)
	}
}

func TestIndexDiff_NamePassIsWired(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}
	owned := ownedSet("app__T")
	desired := []cypher.Index{{Name: "app__T_code_idx", Kind: cypher.IndexRange, Label: "app__T", Properties: []string{"code"}}}
	own := RemoteIndex{
		Name: "app__T_code_idx", Type: "RANGE", EntityType: "NODE",
		LabelsOrTypes: []string{"app__T"}, Properties: []string{"code"},
	}
	adhoc := RemoteIndex{
		Name: "aaa_hand_made", Type: "RANGE", EntityType: "NODE",
		LabelsOrTypes: []string{"app__T"}, Properties: []string{"code"},
	}

	for _, tc := range []struct {
		name   string
		actual []RemoteIndex
	}{
		{"own first", []RemoteIndex{own, adhoc}},
		{"adhoc first", []RemoteIndex{adhoc, own}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := diff(a, nil, desired, nil, tc.actual, owned).Indexes
			wantCounts(t, got, 1, 0, 0, 1, 0)
			if len(got.Match) == 1 && got.Match[0].Actual.Name != "app__T_code_idx" {
				t.Errorf("Match = %q; the schema's own index must be the match", got.Match[0].Actual.Name)
			}
			if len(got.Drop) == 1 && got.Drop[0].Name != "aaa_hand_made" {
				t.Errorf("Drop = %q; the undeclared index must be the drop", got.Drop[0].Name)
			}
		})
	}
}

func TestIndexDiff_ExactRealisationOutranksNameHolder(t *testing.T) {
	t.Parallel()
	got := diff(cypher.Config{}, nil, []cypher.Index{{Name: "app__T_x_idx", Kind: cypher.IndexRange, Label: "app__T", Properties: []string{"x"}}}, nil, []RemoteIndex{
		{Name: "app__T_x_idx", Type: "RANGE", EntityType: "NODE", LabelsOrTypes: []string{"app__T"}, Properties: []string{"y"}},
		{Name: "adhoc_on_x", Type: "RANGE", EntityType: "NODE", LabelsOrTypes: []string{"app__T"}, Properties: []string{"x"}},
	}, ownedSet("app__T")).Indexes

	wantCounts(t, got, 1, 0, 0, 1, 0)
	if len(got.Match) == 1 && got.Match[0].Actual.Name != "adhoc_on_x" {
		t.Errorf("Match = %q; the index realising the declaration must match", got.Match[0].Actual.Name)
	}
	if len(got.Drop) == 1 && got.Drop[0].Name != "app__T_x_idx" {
		t.Errorf("Drop = %q; the misnamed index must be the drop", got.Drop[0].Name)
	}
}

// IF NOT EXISTS matches on the name, so the create would be a silent no-op on every run.
func TestIndexDiff_NameHeldByUndeclarableKind(t *testing.T) {
	t.Parallel()
	got := diff(cypher.Config{}, nil, []cypher.Index{{Name: "app__T_body_idx", Kind: cypher.IndexRange, Label: "app__T", Properties: []string{"body"}}}, nil, []RemoteIndex{{
		Name: "app__T_body_idx", Type: "FULLTEXT", EntityType: "NODE",
		LabelsOrTypes: []string{"app__T"}, Properties: []string{"body"},
	}}, ownedSet("app__T")).Indexes

	wantCounts(t, got, 0, 1, 0, 0, 0)
	if len(got.Drift) == 1 && !strings.Contains(got.Drift[0].Reason, "FULLTEXT") {
		t.Errorf("Drift reason = %q; it should name the kind holding the name", got.Drift[0].Reason)
	}
}

func TestConstraintDiff_IgnoresUndeclarableKinds(t *testing.T) {
	t.Parallel()
	got := diff(cypher.Config{}, nil, nil, []RemoteConstraint{
		{
			Name: "relc", Type: "RELATIONSHIP_PROPERTY_EXISTENCE", EntityType: "RELATIONSHIP",
			LabelsOrTypes: []string{"app__T"}, Properties: []string{"since"},
		},
		{
			Name: "labelex", Type: "NODE_LABEL_EXISTENCE", EntityType: "NODE",
			LabelsOrTypes: []string{"app__T"}, Properties: []string{"x"},
		},
	}, nil, ownedSet("app__T")).Constraints
	constraintCounts(t, got, 0, 0, 0, 0)
}

// Control for [TestConstraintDiff_IgnoresUndeclarableKinds].
func TestConstraintDiff_DeclarableKindStillDrops(t *testing.T) {
	t.Parallel()
	got := diff(cypher.Config{}, nil, nil, []RemoteConstraint{rc("mine", "app__T", "id")}, nil, ownedSet("app__T")).Constraints
	constraintCounts(t, got, 0, 0, 0, 1)
}

// A candidate one desired object rejects must stay available to a later one that it realises.
func TestPairObjects_RejectedCandidateStaysAvailable(t *testing.T) {
	t.Parallel()
	type d struct{ name, key string }
	type a struct{ name, key string }

	pairs, unmatched, _ := pairObjects(
		[]d{{"N", "A"}, {"Q", "B"}, {"N", "B"}},
		[]a{{"N", "B"}, {"N", "A"}},
		identityFuncs[d, a]{
			desiredName: func(x d) string { return x.name },
			actualName:  func(x a) string { return x.name },
			desiredKey:  func(x d) string { return x.key },
			actualKey:   func(x a) string { return x.key },
		},
	)

	got := map[string]string{}
	for _, p := range pairs {
		got[p.Desired.name+"/"+p.Desired.key] = p.Actual.name + "/" + p.Actual.key
		if p.byName {
			t.Errorf("pair %v was matched by name alone; both are exact identity matches", p.Desired)
		}
	}
	for _, want := range [][2]string{{"N/A", "N/A"}, {"N/B", "N/B"}} {
		if got[want[0]] != want[1] {
			t.Errorf("desired %s paired with %q; want %q", want[0], got[want[0]], want[1])
		}
	}
	if len(unmatched) != 1 || unmatched[0].name != "Q" {
		t.Errorf("unmatched = %v; want exactly Q, whose only candidate was legitimately claimed", unmatched)
	}
}

// A consumer that assembles its own records may change the case of the Type column.
func TestDeclarability_TypeComparisonIsCaseInsensitive(t *testing.T) {
	t.Parallel()
	owned := ownedSet("app__T")

	idx := diff(cypher.Config{}, nil, nil, nil, []RemoteIndex{
		{Name: "i", Type: "range", EntityType: "node", LabelsOrTypes: []string{"app__T"}, Properties: []string{"x"}},
	}, owned).Indexes
	wantCounts(t, idx, 0, 0, 0, 1, 0)

	cons := diff(cypher.Config{}, nil, nil, []RemoteConstraint{
		{Name: "c", Type: "uniqueness", EntityType: "node", LabelsOrTypes: []string{"app__T"}, Properties: []string{"id"}},
	}, nil, owned).Constraints
	constraintCounts(t, cons, 0, 0, 0, 1)
}

// The server refuses a constraint's create over an index's name, IF NOT EXISTS or not.
func TestConstraintDiff_IndexNameBlocksCreate(t *testing.T) {
	t.Parallel()
	desired := []cypher.Constraint{
		{Name: "test__Entity_id_unique", Kind: cypher.ConstraintUnique, LabelOrType: "test__Entity", Properties: []string{"id"}},
	}
	handMade := func(name string) []RemoteIndex {
		return []RemoteIndex{{
			Name: name, Type: "RANGE", EntityType: "NODE",
			LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"id"},
		}}
	}

	got := diff(cypher.Config{}, desired, nil, nil, handMade("test__Entity_id_unique"), testOwned()).Constraints
	constraintCounts(t, got, 0, 1, 0, 0)
	if len(got.Drift) == 1 {
		if !slices.Equal(blockerNames(got.Drift[0].Blockers), []string{"i:test__Entity_id_unique"}) {
			t.Fatalf("Blockers = %q; want the blocking index alone", blockerNames(got.Drift[0].Blockers))
		}
		if !strings.Contains(got.Drift[0].Reason, "index") {
			t.Errorf("Reason = %q; want it to say the holder is an index", got.Drift[0].Reason)
		}
	}

	// Control: nothing holds the name.
	constraintCounts(t, diff(cypher.Config{}, desired, nil, nil, nil, testOwned()).Constraints, 0, 0, 1, 0)

	// Control: the index holds neither the name nor the definition.
	elsewhere := []RemoteIndex{{
		Name: "unrelated_idx", Type: "RANGE", EntityType: "NODE",
		LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"other_prop"},
	}}
	constraintCounts(t, diff(cypher.Config{}, desired, nil, nil, elsewhere, testOwned()).Constraints, 0, 0, 1, 0)

	// A plain index over the same label and properties blocks under any name.
	equivalent := []RemoteIndex{{
		Name: "some_other_name", Type: "RANGE", EntityType: "NODE",
		LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"id"},
	}}
	byDef := diff(cypher.Config{}, desired, nil, nil, equivalent, testOwned()).Constraints
	constraintCounts(t, byDef, 0, 1, 0, 0)
	if len(byDef.Drift) == 1 && !strings.Contains(byDef.Drift[0].Reason, "already serves") {
		t.Errorf("Reason = %q; want it to say an equivalent index already serves the definition", byDef.Drift[0].Reason)
	}

	// A backing index is no independent blocker: it leaves with its constraint.
	backing := []RemoteIndex{{
		Name: "some_other_name", Type: "RANGE", EntityType: "NODE",
		LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"id"},
		OwningConstraint: "test__Entity_id_unique",
	}}
	constraintCounts(t, diff(cypher.Config{}, desired, nil, nil, backing, testOwned()).Constraints, 0, 0, 1, 0)
}

// The declarability rule folds case, so the identity key must fold it too.
func TestConstraintDiff_LowercaseRemoteTypeStillPairs(t *testing.T) {
	t.Parallel()
	desired := []cypher.Constraint{
		{Name: "schema_name", Kind: cypher.ConstraintUnique, LabelOrType: "test__Entity", Properties: []string{"id"}},
	}
	actual := []RemoteConstraint{{
		Name: "database_name", Type: "uniqueness", EntityType: "NODE",
		LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"id"},
	}}

	constraintCounts(t, diff(cypher.Config{}, desired, nil, actual, nil, testOwned()).Constraints, 1, 0, 0, 0)
}

// A Community config declares UNIQUE alone, and a drop of the other kinds would remove every guarantee they
// hold.
func TestConstraintDiff_CommunityDoesNotDropEnterpriseKinds(t *testing.T) {
	t.Parallel()
	actual := []RemoteConstraint{
		{Name: "u", Type: "UNIQUENESS", EntityType: "NODE", LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"id"}},
		{Name: "nn", Type: "NODE_PROPERTY_EXISTENCE", EntityType: "NODE", LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"name"}},
		{Name: "ty", Type: "NODE_PROPERTY_TYPE", EntityType: "NODE", LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"name"}, PropertyType: "STRING"},
	}
	desired := []cypher.Constraint{
		{Name: "u", Kind: cypher.ConstraintUnique, LabelOrType: "test__Entity", Properties: []string{"id"}},
	}

	got := diff(cypher.Config{Edition: cypher.Community}, desired, nil, actual, nil, testOwned()).Constraints
	constraintCounts(t, got, 1, 0, 0, 0)
	if got.Excluded != 2 {
		t.Errorf("Excluded = %d; want the two Enterprise-only constraints counted as not compared", got.Excluded)
	}

	// Control: under Enterprise the same rows are owned.
	enterprise := diff(cypher.Config{}, desired, nil, actual, nil, testOwned()).Constraints
	constraintCounts(t, enterprise, 1, 0, 0, 2)
	if enterprise.Excluded != 0 {
		t.Errorf("Excluded = %d under Enterprise; want 0", enterprise.Excluded)
	}
}

func TestConstraintDiff_ExcludedCountsWhatWasNotCompared(t *testing.T) {
	t.Parallel()
	actual := []RemoteConstraint{
		rc("mine", "app__T", "x"),
		// A label no current type declares.
		rc("stale", "app__Publisher", "id"),
		// A relationship constraint: LabelsOrTypes holds a type, not a label.
		{
			Name: "rel", Type: "RELATIONSHIP_PROPERTY_EXISTENCE", EntityType: "RELATIONSHIP",
			LabelsOrTypes: []string{"app__T"}, Properties: []string{"since"},
		},
	}
	got := diff(cypher.Config{}, []cypher.Constraint{dc("mine", "app__T", "x")}, nil, actual, nil, ownedSet("app__T")).Constraints
	constraintCounts(t, got, 1, 0, 0, 0)
	if got.Excluded != 2 {
		t.Errorf("Excluded = %d; want the stale-label and relationship constraints counted", got.Excluded)
	}
}

func TestConstraintDiff_ConstraintNameBlocksCreate(t *testing.T) {
	t.Parallel()
	desired := []cypher.Constraint{{
		Name: "shared_name", Kind: cypher.ConstraintUnique,
		LabelOrType: "app__T", Properties: []string{"id"},
	}}
	// The holder is on an unowned label, so it pairs with nothing and only its name collides.
	remote := []RemoteConstraint{{
		Name: "shared_name", Type: "UNIQUENESS", EntityType: "NODE",
		LabelsOrTypes: []string{"other__Foo"}, Properties: []string{"id"},
	}}

	got := diff(cypher.Config{}, desired, nil, remote, nil, appOwned()).Constraints
	constraintCounts(t, got, 0, 1, 0, 0)
	if len(got.Drift) == 1 {
		if !strings.Contains(got.Drift[0].Reason, `name "shared_name" is already held by a UNIQUENESS constraint on other__Foo`) {
			t.Errorf("Reason = %q; want it to name the constraint that holds the name", got.Drift[0].Reason)
		}
		if !slices.Equal(blockerNames(got.Drift[0].Blockers), []string{"c:shared_name"}) || got.Drift[0].Blockers.Constraints[0].Type != "UNIQUENESS" {
			t.Errorf("Blockers = %+v; want the holder alone, carrying its own type", got.Drift[0].Blockers)
		}
	}
}

// The server refuses DROP INDEX on a backing index, so the clause names the constraint to drop. A holder that
// realises another declaration is created again, so the clause says so.
func TestIndexNameHeld_NamesTheOwningConstraint(t *testing.T) {
	t.Parallel()
	blocker := RemoteIndex{
		Name: "app__T_id_unique", Type: "RANGE", EntityType: "NODE",
		LabelsOrTypes: []string{"app__T"}, Properties: []string{"id"},
		OwningConstraint: "app__T_id_unique",
	}
	for _, c := range []struct {
		claimed map[string]struct{}
		want    string
	}{
		{nil, `name "app__T_id_unique" is already held by the index backing constraint "app__T_id_unique"; drop that constraint before this index can be created`},
		{map[string]struct{}{"app__T_id_unique": {}}, `name "app__T_id_unique" is already held by the index backing constraint "app__T_id_unique"; it realises another declaration in this schema, so drop that constraint, and that declaration is created again under its own name`},
	} {
		if got := indexNameHeld(blocker, "index", c.claimed); got != c.want {
			t.Errorf("indexNameHeld = %q, want %q", got, c.want)
		}
	}
}
