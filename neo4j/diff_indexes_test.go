package neo4j

import (
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/schema/cypher"
)

func vectorOptions(dim int, sim string) map[string]any {
	return map[string]any{
		"indexConfig": map[string]any{
			"vector.dimensions":          int64(dim),
			"vector.similarity_function": sim,
		},
	}
}

// wantCounts takes the Unverified count too, so a plan wrongly filed there does not go unread.
func wantCounts(t *testing.T, r IndexDiff, match, drift, create, drop, unverified int) {
	t.Helper()
	assertCounts(t, "index",
		len(r.Match), len(r.Drift), len(r.Create), len(r.Drop), len(r.Unverified),
		match, drift, create, drop, unverified)
}

func assertCounts(t *testing.T, noun string, gotMatch, gotDrift, gotCreate, gotDrop, gotUnverified,
	match, drift, create, drop, unverified int,
) {
	t.Helper()
	if gotMatch != match || gotDrift != drift || gotCreate != create ||
		gotDrop != drop || gotUnverified != unverified {
		t.Errorf("%s match/drift/create/drop/unverified = %d/%d/%d/%d/%d; want %d/%d/%d/%d/%d",
			noun, gotMatch, gotDrift, gotCreate, gotDrop, gotUnverified,
			match, drift, create, drop, unverified)
	}
}

func TestIndexDiff_AllMatch(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}

	desired := []cypher.Index{
		{Kind: cypher.IndexRange, Label: "test__Entity", Properties: []string{"state"}},
		{Kind: cypher.IndexVector, Label: "test__Entity", Properties: []string{"embedding"}, VectorDimensions: 768, VectorSimilarity: "cosine"},
	}
	actual := []RemoteIndex{
		{Name: "i1", Type: "RANGE", EntityType: "NODE", LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"state"}},
		{Name: "i2", Type: "VECTOR", EntityType: "NODE", LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"embedding"}, Options: vectorOptions(768, "cosine")},
	}

	wantCounts(t, diff(a, nil, desired, nil, actual, testOwned()).Indexes, 2, 0, 0, 0, 0)
}

func TestIndexDiff_CreateNew(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}

	desired := []cypher.Index{
		{Kind: cypher.IndexRange, Label: "test__Entity", Properties: []string{"state"}},
		{Kind: cypher.IndexRange, Label: "test__Entity", Properties: []string{"published_on"}},
	}
	actual := []RemoteIndex{
		{Name: "i1", Type: "RANGE", EntityType: "NODE", LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"state"}},
	}

	result := diff(a, nil, desired, nil, actual, testOwned()).Indexes
	wantCounts(t, result, 1, 0, 1, 0, 0)
	if !slices.Equal(result.Create[0].Properties, []string{"published_on"}) {
		t.Errorf("Create[0].Properties = %v; want [published_on]", result.Create[0].Properties)
	}
}

func TestIndexDiff_DropOrphaned(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}

	desired := []cypher.Index{
		{Kind: cypher.IndexRange, Label: "test__Entity", Properties: []string{"state"}},
	}
	actual := []RemoteIndex{
		{Name: "i1", Type: "RANGE", EntityType: "NODE", LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"state"}},
		{Name: "i2", Type: "RANGE", EntityType: "NODE", LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"old_field"}},
	}

	result := diff(a, nil, desired, nil, actual, testOwned()).Indexes
	wantCounts(t, result, 1, 0, 0, 1, 0)
	if result.Drop[0].Properties[0] != "old_field" {
		t.Errorf("Drop[0] property = %q; want old_field", result.Drop[0].Properties[0])
	}
}

func TestIndexDiff_OrderSensitive(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}

	desired := []cypher.Index{
		{Kind: cypher.IndexRange, Label: "test__Entity", Properties: []string{"a", "b"}},
	}
	actual := []RemoteIndex{
		{Name: "i1", Type: "RANGE", EntityType: "NODE", LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"b", "a"}},
	}

	wantCounts(t, diff(a, nil, desired, nil, actual, testOwned()).Indexes, 0, 0, 1, 1, 0)
}

func TestIndexDiff_VectorDimensionDrift(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}

	desired := []cypher.Index{
		{Kind: cypher.IndexVector, Label: "test__Entity", Properties: []string{"embedding"}, VectorDimensions: 768, VectorSimilarity: "cosine"},
	}
	actual := []RemoteIndex{
		{Name: "i1", Type: "VECTOR", EntityType: "NODE", LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"embedding"}, Options: vectorOptions(512, "cosine")},
	}

	result := diff(a, nil, desired, nil, actual, testOwned()).Indexes
	wantCounts(t, result, 0, 1, 0, 0, 0)
	if !strings.Contains(result.Drift[0].Reason, "dimension") {
		t.Errorf("Drift reason = %q; want a dimension mismatch", result.Drift[0].Reason)
	}
}

func TestIndexDiff_VectorSimilarityDrift(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}

	desired := []cypher.Index{
		{Kind: cypher.IndexVector, Label: "test__Entity", Properties: []string{"embedding"}, VectorDimensions: 768, VectorSimilarity: "cosine"},
	}
	actual := []RemoteIndex{
		{Name: "i1", Type: "VECTOR", EntityType: "NODE", LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"embedding"}, Options: vectorOptions(768, "euclidean")},
	}

	result := diff(a, nil, desired, nil, actual, testOwned()).Indexes
	wantCounts(t, result, 0, 1, 0, 0, 0)
	if !strings.Contains(result.Drift[0].Reason, "similarity") {
		t.Errorf("Drift reason = %q; want a similarity mismatch", result.Drift[0].Reason)
	}
}

// Neo4j reports the similarity function in upper case, and the schema side is lower case.
func TestIndexDiff_VectorSimilarityCaseInsensitive(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}

	desired := []cypher.Index{
		{Kind: cypher.IndexVector, Label: "test__Entity", Properties: []string{"embedding"}, VectorDimensions: 768, VectorSimilarity: "cosine"},
	}
	actual := []RemoteIndex{
		{Name: "i1", Type: "VECTOR", EntityType: "NODE", LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"embedding"}, Options: vectorOptions(768, "COSINE")},
	}

	wantCounts(t, diff(a, nil, desired, nil, actual, testOwned()).Indexes, 1, 0, 0, 0, 0)
}

func TestIndexDiff_FiltersNonOwned(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}

	desired := []cypher.Index{
		{Kind: cypher.IndexRange, Label: "test__Entity", Properties: []string{"state"}},
	}
	actual := []RemoteIndex{
		{Name: "i1", Type: "RANGE", EntityType: "NODE", LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"state"}},
		{Name: "other", Type: "RANGE", EntityType: "NODE", LabelsOrTypes: []string{"other_schema__Foo"}, Properties: []string{"x"}},
	}

	wantCounts(t, diff(a, nil, desired, nil, actual, testOwned()).Indexes, 1, 0, 0, 0, 0)
}

func TestIndexDiff_EmptyDesired_AllDrop(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}

	actual := []RemoteIndex{
		{Name: "i1", Type: "RANGE", EntityType: "NODE", LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"state"}},
		{Name: "i2", Type: "VECTOR", EntityType: "NODE", LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"embedding"}, Options: vectorOptions(768, "cosine")},
	}

	wantCounts(t, diff(a, nil, nil, nil, actual, testOwned()).Indexes, 0, 0, 0, 2, 0)
}

func TestIndexDiff_Empty(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}
	wantCounts(t, diff(a, nil, nil, nil, nil, testOwned()).Indexes, 0, 0, 0, 0, 0)
}

// No schema edit could resolve a drop of these kinds. A single-label FULLTEXT is absent, since it is
// declarable.
func TestIndexDiff_IgnoresUndeclarableKinds(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}

	actual := []RemoteIndex{
		{Name: "ft", Type: "FULLTEXT", EntityType: "NODE", LabelsOrTypes: []string{"test__Entity", "other__Thing"}, Properties: []string{"body"}},
		{Name: "tx", Type: "TEXT", EntityType: "NODE", LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"state"}},
		{Name: "pt", Type: "POINT", EntityType: "NODE", LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"loc"}},
		{Name: "bt", Type: "BTREE", EntityType: "NODE", LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"legacy"}},
		{Name: "rel", Type: "RANGE", EntityType: "RELATIONSHIP", LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"since"}},
		{Name: "lk", Type: "LOOKUP", EntityType: "NODE"},
	}

	wantCounts(t, diff(a, nil, nil, nil, actual, testOwned()).Indexes, 0, 0, 0, 0, 0)
}

func TestIndexDiff_UndeclaredRangeStillDrops(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}

	actual := []RemoteIndex{
		{Name: "r", Type: "RANGE", EntityType: "NODE", LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"state"}},
	}

	wantCounts(t, diff(a, nil, nil, nil, actual, testOwned()).Indexes, 0, 0, 0, 1, 0)
}

// Pairing is one-to-one, so the second of two identical indexes is a drop.
func TestIndexDiff_DuplicateOfMatchedIndexStillDrops(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}

	desired := []cypher.Index{
		{Name: "test__Entity_code_idx", Kind: cypher.IndexRange, Label: "test__Entity", Properties: []string{"code"}},
	}
	actual := []RemoteIndex{
		{Name: "test__Entity_code_idx", Type: "RANGE", EntityType: "NODE", LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"code"}},
		{Name: "hand_made_code_lookup", Type: "RANGE", EntityType: "NODE", LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"code"}},
	}

	got := diff(a, nil, desired, nil, actual, testOwned()).Indexes
	wantCounts(t, got, 1, 0, 0, 1, 0)
	if len(got.Drop) == 1 && got.Drop[0].Name != "hand_made_code_lookup" {
		t.Errorf("Drop[0].Name = %q; the row the declaration's name does not pair is the undeclared duplicate", got.Drop[0].Name)
	}
}

// The identity key holds no vector setting, so a wrong dimension would otherwise read as in sync.
func TestIndexDiff_VectorMissingConfig_Unverified(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}

	desired := []cypher.Index{
		{Kind: cypher.IndexVector, Label: "test__Entity", Properties: []string{"embedding"}, VectorDimensions: 768, VectorSimilarity: "cosine"},
	}
	actual := []RemoteIndex{
		{Name: "i1", Type: "VECTOR", EntityType: "NODE", LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"embedding"}},
	}

	got := diff(a, nil, desired, nil, actual, testOwned()).Indexes
	wantCounts(t, got, 0, 0, 0, 0, 1)
	if got.Unverified[0].Reason == "" {
		t.Error("an unverified entry should carry a reason")
	}
}

func TestIndexDiff_VectorPartialConfig_ReasonNamesTheGap(t *testing.T) {
	t.Parallel()
	desired := []cypher.Index{{
		Kind: cypher.IndexVector, Label: "test__Entity", Properties: []string{"embedding"},
		VectorDimensions: 768, VectorSimilarity: "cosine",
	}}

	for _, tc := range []struct {
		name string
		cfg  map[string]any
		want string
	}{
		{"dimension only", map[string]any{"vector.dimensions": int64(768)}, "similarity"},
		{"similarity only", map[string]any{"vector.similarity_function": "cosine"}, "dimension"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := diff(cypher.Config{}, nil, desired, nil, []RemoteIndex{{
				Name: "i1", Type: "VECTOR", EntityType: "NODE",
				LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"embedding"},
				Options: map[string]any{"indexConfig": tc.cfg},
			}}, testOwned()).Indexes
			wantCounts(t, got, 0, 0, 0, 0, 1)
			if !strings.Contains(got.Unverified[0].Reason, tc.want) {
				t.Errorf("reason = %q; should name the %s as the unread setting",
					got.Unverified[0].Reason, tc.want)
			}
		})
	}
}

func TestIndexDiff_ReadableDriftOutranksUnreadable(t *testing.T) {
	t.Parallel()
	got := diff(cypher.Config{}, nil, []cypher.Index{{
		Kind: cypher.IndexVector, Label: "test__Entity", Properties: []string{"embedding"},
		VectorDimensions: 768, VectorSimilarity: "cosine",
	}}, nil, []RemoteIndex{{
		Name: "i1", Type: "VECTOR", EntityType: "NODE",
		LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"embedding"},
		Options: map[string]any{"indexConfig": map[string]any{"vector.dimensions": int64(512)}},
	}}, ownedSet("test__Entity")).Indexes

	wantCounts(t, got, 0, 1, 0, 0, 0)
	if !strings.Contains(got.Drift[0].Reason, "dimension") {
		t.Errorf("Drift reason = %q; want the readable dimension mismatch", got.Drift[0].Reason)
	}
}

// A FAILED index matches its declaration in every other column. POPULATING resolves on its own.
func TestIndexDiff_IndexState(t *testing.T) {
	t.Parallel()
	desired := []cypher.Index{{Name: "i", Kind: cypher.IndexRange, Label: "test__Entity", Properties: []string{"state"}}}

	for _, tc := range []struct {
		state                    string
		match, drift, unverified int
	}{
		{"ONLINE", 1, 0, 0},
		{"", 1, 0, 0}, // the server did not report it
		{"FAILED", 0, 1, 0},
		{"POPULATING", 0, 0, 1},
	} {
		t.Run("state="+tc.state, func(t *testing.T) {
			t.Parallel()
			got := diff(cypher.Config{}, nil, desired, nil, []RemoteIndex{{
				Name: "i", Type: "RANGE", EntityType: "NODE",
				LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"state"},
				State: tc.state,
			}}, testOwned()).Indexes
			if len(got.Match) != tc.match || len(got.Drift) != tc.drift || len(got.Unverified) != tc.unverified {
				t.Errorf("match/drift/unverified = %d/%d/%d; want %d/%d/%d",
					len(got.Match), len(got.Drift), len(got.Unverified),
					tc.match, tc.drift, tc.unverified)
			}
		})
	}
}

func TestIndexDiff_IgnoresConstraintBackedIndexes(t *testing.T) {
	t.Parallel()
	got := diff(cypher.Config{}, nil, nil, nil, []RemoteIndex{{
		Name: "test__Entity_id_unique", Type: "RANGE", EntityType: "NODE",
		LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"id"},
		OwningConstraint: "test__Entity_id_unique",
	}}, testOwned()).Indexes
	if len(got.Drop) != 0 {
		t.Errorf("Drop = %d; a constraint-backing index is not independently declarable", len(got.Drop))
	}
}

// The declarability rule folds case, so the identity key must fold it too.
func TestIndexDiff_LowercaseRemoteTypeStillPairs(t *testing.T) {
	t.Parallel()
	got := diff(cypher.Config{}, nil, []cypher.Index{{Name: "app__T_x_idx", Kind: cypher.IndexRange, Label: "app__T", Properties: []string{"x"}}}, nil, []RemoteIndex{{
		Name: "app__T_x_idx", Type: "range", EntityType: "NODE",
		LabelsOrTypes: []string{"app__T"}, Properties: []string{"x"}, State: "ONLINE",
	}}, appOwned()).Indexes
	wantCounts(t, got, 1, 0, 0, 0, 0)
}

// The names disagree, so only the identity key can match the pair.
func TestIndexDiff_LowercaseRemoteTypePairsByIdentity(t *testing.T) {
	t.Parallel()
	got := diff(cypher.Config{}, nil, []cypher.Index{{Name: "schema_name", Kind: cypher.IndexRange, Label: "app__T", Properties: []string{"x"}}}, nil, []RemoteIndex{{
		Name: "database_name", Type: "range", EntityType: "NODE",
		LabelsOrTypes: []string{"app__T"}, Properties: []string{"x"}, State: "ONLINE",
	}}, appOwned()).Indexes
	wantCounts(t, got, 1, 0, 0, 0, 0)
}

// Node and relationship indexes hold separate definition namespaces.
func TestIndexDiff_RelationshipIndexDoesNotBlockNodeCreate(t *testing.T) {
	t.Parallel()
	got := diff(cypher.Config{}, nil, []cypher.Index{{Name: "app__T_since_idx", Kind: cypher.IndexRange, Label: "app__T", Properties: []string{"since"}}}, nil, []RemoteIndex{{
		Name: "rel_idx", Type: "RANGE", EntityType: "RELATIONSHIP",
		LabelsOrTypes: []string{"app__T"}, Properties: []string{"since"}, State: "ONLINE",
	}}, appOwned()).Indexes
	wantCounts(t, got, 0, 0, 1, 0, 0)
	if len(got.Drop) != 0 {
		t.Error("a relationship index was claimed as a droppable schema object")
	}

	// Control: the same record as a NODE index realises the declaration.
	asNode := diff(cypher.Config{}, nil, []cypher.Index{{Name: "app__T_since_idx", Kind: cypher.IndexRange, Label: "app__T", Properties: []string{"since"}}}, nil, []RemoteIndex{{
		Name: "rel_idx", Type: "RANGE", EntityType: "NODE",
		LabelsOrTypes: []string{"app__T"}, Properties: []string{"since"}, State: "ONLINE",
	}}, appOwned()).Indexes
	wantCounts(t, asNode, 1, 0, 0, 0, 0)
}

// The server serves an index declared over a sole primary key from the constraint's backing index. Drift here
// would be permanent, since dropping that index means dropping the key.
func TestIndexDiff_ConstraintBackedDefinitionSatisfiesDeclaration(t *testing.T) {
	t.Parallel()
	backing := RemoteIndex{
		Name: "pk__Doc_doc_id_unique", Type: "RANGE", EntityType: "NODE",
		LabelsOrTypes: []string{"app__T"}, Properties: []string{"doc_id"},
		OwningConstraint: "pk__Doc_doc_id_unique", State: "ONLINE",
	}
	got := diff(cypher.Config{}, nil, []cypher.Index{{Name: "app__T_doc_id_idx", Kind: cypher.IndexRange, Label: "app__T", Properties: []string{"doc_id"}}}, nil, []RemoteIndex{backing}, appOwned()).Indexes
	wantCounts(t, got, 1, 0, 0, 0, 0)
	if got.Match[0].Actual.Name != backing.Name {
		t.Errorf("Match Actual = %q; want the backing index that serves the definition", got.Match[0].Actual.Name)
	}

	// Control: a backing index over another property serves nothing the schema declares.
	elsewhere := backing
	elsewhere.Properties = []string{"other_id"}
	got = diff(cypher.Config{}, nil, []cypher.Index{{Name: "app__T_doc_id_idx", Kind: cypher.IndexRange, Label: "app__T", Properties: []string{"doc_id"}}}, nil, []RemoteIndex{elsewhere}, appOwned()).Indexes
	wantCounts(t, got, 0, 0, 1, 0, 0)
}

func TestIndexDiff_ConstraintBackedDefinitionHonoursState(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}
	desired := []cypher.Index{{
		Name: "app__Doc_doc_id_idx", Kind: cypher.IndexRange,
		Label: "app__Doc", Properties: []string{"doc_id"},
	}}
	backing := func(state string) []RemoteIndex {
		return []RemoteIndex{{
			Name: "pk__Doc_doc_id_unique", Type: "RANGE", EntityType: "NODE",
			LabelsOrTypes: []string{"app__Doc"}, Properties: []string{"doc_id"},
			OwningConstraint: "pk__Doc_doc_id_unique", State: state,
		}}
	}

	wantCounts(t, diff(a, nil, desired, nil, backing("ONLINE"), ownedSet("app__Doc")).Indexes, 1, 0, 0, 0, 0)
	wantCounts(t, diff(a, nil, desired, nil, backing("POPULATING"), ownedSet("app__Doc")).Indexes, 0, 0, 0, 0, 1)
	wantCounts(t, diff(a, nil, desired, nil, backing("FAILED"), ownedSet("app__Doc")).Indexes, 0, 1, 0, 0, 0)
}

// Such a constraint has no backing index, so no SHOW INDEXES row shows that its name is taken.
func TestIndexDiff_ConstraintNameBlocksCreate(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}
	desired := []cypher.Index{{
		Name: "app__T_x_idx", Kind: cypher.IndexRange, Label: "app__T", Properties: []string{"x"},
	}}
	blocker := RemoteConstraint{
		Name: "app__T_x_idx", Type: "NODE_PROPERTY_EXISTENCE", EntityType: "NODE",
		LabelsOrTypes: []string{"app__T"}, Properties: []string{"y"},
	}

	got := diff(a, nil, desired, []RemoteConstraint{blocker}, nil, ownedSet("app__T")).Indexes
	wantCounts(t, got, 0, 1, 0, 0, 0)
	if len(got.Drift) == 1 && !strings.Contains(got.Drift[0].Reason, "constraint") {
		t.Errorf("Reason = %q; want it to name the constraint holding the name", got.Drift[0].Reason)
	}

	// Control: nothing holds the name.
	wantCounts(t, diff(a, nil, desired, nil, nil, ownedSet("app__T")).Indexes, 0, 0, 1, 0, 0)

	// Control: the constraint holds another name.
	free := blocker
	free.Name = "app__T_y_not_null"
	wantCounts(t, diff(a, nil, desired, []RemoteConstraint{free}, nil, ownedSet("app__T")).Indexes, 0, 0, 1, 0, 0)
}

func TestIndexDiff_BlockerThatRealisesAnotherDeclarationSaysSo(t *testing.T) {
	t.Parallel()
	a := cypher.Config{}
	desired := []cypher.Index{
		{Name: "app__T_code_idx", Kind: cypher.IndexRange, Label: "app__T", Properties: []string{"code"}},
		{Name: "app__T_sku_idx", Kind: cypher.IndexRange, Label: "app__T", Properties: []string{"sku"}},
	}
	// The index carries the `code` declaration's name and serves the `sku` one.
	actual := []RemoteIndex{{
		Name: "app__T_code_idx", Type: "RANGE", EntityType: "NODE",
		LabelsOrTypes: []string{"app__T"}, Properties: []string{"sku"},
	}}

	got := diff(a, nil, desired, nil, actual, ownedSet("app__T")).Indexes
	wantCounts(t, got, 0, 2, 0, 0, 0)
	if len(got.Drift) == 2 {
		if !strings.Contains(got.Drift[0].Reason, "realises another declaration in this schema, so drop it, and that declaration is created again under its own name") {
			t.Errorf("Reason = %q; want it to say the holder realises another declaration, created again in this apply", got.Drift[0].Reason)
		}
		if !strings.Contains(got.Drift[1].Reason, "realises this declaration") {
			t.Errorf("Reason = %q; want it to say its realisation is dropped for another", got.Drift[1].Reason)
		}
	}

	// Control: a blocker that realises no declaration gets the plain message.
	foreign := []RemoteIndex{{
		Name: "app__T_code_idx", Type: "TEXT", EntityType: "NODE",
		LabelsOrTypes: []string{"other__Thing"}, Properties: []string{"z"},
	}}
	plain := diff(a, nil, desired[:1], nil, foreign, ownedSet("app__T")).Indexes
	if len(plain.Drift) != 1 {
		t.Fatalf("got %d drift entries; want 1", len(plain.Drift))
	}
	if strings.Contains(plain.Drift[0].Reason, "realises another declaration") {
		t.Errorf("Reason = %q; a foreign blocker realises nothing here", plain.Drift[0].Reason)
	}
}

func TestIndexDiff_BlockerMessageNamesEveryLabel(t *testing.T) {
	t.Parallel()
	desired := []cypher.Index{{
		Name: "app__Doc_body_idx", Kind: cypher.IndexRange, Label: "app__Doc", Properties: []string{"body"},
	}}
	actual := []RemoteIndex{{
		Name: "app__Doc_body_idx", Type: "FULLTEXT", EntityType: "NODE",
		LabelsOrTypes: []string{"other__Thing", "app__Doc"}, Properties: []string{"body"},
	}}

	got := diff(cypher.Config{}, nil, desired, nil, actual, ownedSet("app__Doc")).Indexes
	if len(got.Drift) != 1 {
		t.Fatalf("got %d drift entries; want 1", len(got.Drift))
	}
	if !strings.Contains(got.Drift[0].Reason, "other__Thing|app__Doc") {
		t.Errorf("Reason = %q; want every label the blocker carries", got.Drift[0].Reason)
	}
}

func TestIndexDiff_ExcludedCountsWhatWasNotCompared(t *testing.T) {
	t.Parallel()
	actual := []RemoteIndex{
		{Name: "mine", Type: "RANGE", EntityType: "NODE", LabelsOrTypes: []string{"app__T"}, Properties: []string{"x"}},
		// A multi-label FULLTEXT, which the DSL cannot declare.
		{Name: "ft", Type: "FULLTEXT", EntityType: "NODE", LabelsOrTypes: []string{"app__T", "other__Thing"}, Properties: []string{"body"}},
		// A label no current type declares.
		{Name: "stale", Type: "RANGE", EntityType: "NODE", LabelsOrTypes: []string{"app__Publisher"}, Properties: []string{"id"}},
	}
	got := diff(cypher.Config{}, nil, []cypher.Index{{Name: "mine", Kind: cypher.IndexRange, Label: "app__T", Properties: []string{"x"}}}, nil, actual, ownedSet("app__T")).Indexes
	wantCounts(t, got, 1, 0, 0, 0, 0)
	if got.Excluded != 2 {
		t.Errorf("Excluded = %d; want the multi-label FULLTEXT and stale-label indexes counted", got.Excluded)
	}
}

func TestIndexDiff_FulltextIdentityPairingUnderForeignName(t *testing.T) {
	t.Parallel()
	desired := []cypher.Index{{
		Name: "app__Doc_body_fulltext_idx", Kind: cypher.IndexFulltext,
		Label: "app__Doc", Properties: []string{"body"},
	}}
	actual := []RemoteIndex{{
		Name: "legacy_body_fulltext", Type: "FULLTEXT", EntityType: "NODE",
		LabelsOrTypes: []string{"app__Doc"}, Properties: []string{"body"},
	}}
	got := diff(cypher.Config{}, nil, desired, nil, actual, ownedSet("app__Doc")).Indexes
	wantCounts(t, got, 1, 0, 0, 0, 0)
	if len(got.Match) == 1 && got.Match[0].Actual.Name != "legacy_body_fulltext" {
		t.Errorf("Match.Actual.Name = %q; want the legacy name claimed as-is", got.Match[0].Actual.Name)
	}
}

func TestIndexDiff_UndeclaredFulltextDrops(t *testing.T) {
	t.Parallel()
	actual := []RemoteIndex{{
		Name: "orphan_ft", Type: "FULLTEXT", EntityType: "NODE",
		LabelsOrTypes: []string{"test__Entity"}, Properties: []string{"body"},
	}}
	wantCounts(t, diff(cypher.Config{}, nil, nil, nil, actual, testOwned()).Indexes, 0, 0, 0, 1, 0)
}

func TestIndexDiff_FulltextNameOnlyPairingIsDrift(t *testing.T) {
	t.Parallel()
	desired := []cypher.Index{{
		Name: "app__Doc_body_fulltext_idx", Kind: cypher.IndexFulltext,
		Label: "app__Doc", Properties: []string{"body"},
	}}
	actual := []RemoteIndex{{
		Name: "app__Doc_body_fulltext_idx", Type: "FULLTEXT", EntityType: "NODE",
		LabelsOrTypes: []string{"app__Doc"}, Properties: []string{"title"},
	}}
	got := diff(cypher.Config{}, nil, desired, nil, actual, ownedSet("app__Doc")).Indexes
	wantCounts(t, got, 0, 1, 0, 0, 0)
	if len(got.Drift) == 1 && !strings.Contains(got.Drift[0].Reason, "FULLTEXT") {
		t.Errorf("Reason = %q; want the shapes rendered with their FULLTEXT kind", got.Drift[0].Reason)
	}
}

// The server creates a single-label declaration beside a multi-label index over the same properties.
func TestIndexDiff_MultiLabelFulltextExcludedAndDoesNotBlockDefinition(t *testing.T) {
	t.Parallel()
	desired := []cypher.Index{{
		Name: "app__Doc_body_fulltext_idx", Kind: cypher.IndexFulltext,
		Label: "app__Doc", Properties: []string{"body"},
	}}
	actual := []RemoteIndex{{
		Name: "combined_ft", Type: "FULLTEXT", EntityType: "NODE",
		LabelsOrTypes: []string{"app__Doc", "other__Thing"}, Properties: []string{"body"},
	}}
	got := diff(cypher.Config{}, nil, desired, nil, actual, ownedSet("app__Doc")).Indexes
	wantCounts(t, got, 0, 0, 1, 0, 0)
	if got.Excluded != 1 {
		t.Errorf("Excluded = %d; want the multi-label row counted", got.Excluded)
	}
}

func TestIndexDiff_MultiLabelFulltextNameStillBlocks(t *testing.T) {
	t.Parallel()
	desired := []cypher.Index{{
		Name: "held_name", Kind: cypher.IndexFulltext, Label: "app__Doc", Properties: []string{"body"},
	}}
	actual := []RemoteIndex{{
		Name: "held_name", Type: "FULLTEXT", EntityType: "NODE",
		LabelsOrTypes: []string{"app__Doc", "other__Thing"}, Properties: []string{"other"},
	}}
	got := diff(cypher.Config{}, nil, desired, nil, actual, ownedSet("app__Doc")).Indexes
	wantCounts(t, got, 0, 1, 0, 0, 0)
	if got.Excluded != 0 {
		t.Errorf("Excluded = %d; the multi-label row is a blocker, not excluded", got.Excluded)
	}
	if len(got.Drift) == 1 && !strings.Contains(got.Drift[0].Reason, "app__Doc|other__Thing") {
		t.Errorf("Reason = %q; want every label the blocker carries", got.Drift[0].Reason)
	}
}

func TestIndexDiff_FulltextStateProblems(t *testing.T) {
	t.Parallel()
	desired := []cypher.Index{{
		Name: "app__Doc_body_fulltext_idx", Kind: cypher.IndexFulltext,
		Label: "app__Doc", Properties: []string{"body"},
	}}
	remote := func(state string) []RemoteIndex {
		return []RemoteIndex{{
			Name: "app__Doc_body_fulltext_idx", Type: "FULLTEXT", EntityType: "NODE",
			LabelsOrTypes: []string{"app__Doc"}, Properties: []string{"body"}, State: state,
		}}
	}
	wantCounts(t, diff(cypher.Config{}, nil, desired, nil, remote("FAILED"), ownedSet("app__Doc")).Indexes, 0, 1, 0, 0, 0)
	wantCounts(t, diff(cypher.Config{}, nil, desired, nil, remote("POPULATING"), ownedSet("app__Doc")).Indexes, 0, 0, 0, 0, 1)
}

// The schema cannot declare an analyzer, so a custom one is not drift.
func TestIndexDiff_FulltextAnalyzerNotCompared(t *testing.T) {
	t.Parallel()
	desired := []cypher.Index{{
		Name: "app__Doc_body_fulltext_idx", Kind: cypher.IndexFulltext,
		Label: "app__Doc", Properties: []string{"body"},
	}}
	actual := []RemoteIndex{{
		Name: "app__Doc_body_fulltext_idx", Type: "FULLTEXT", EntityType: "NODE",
		LabelsOrTypes: []string{"app__Doc"}, Properties: []string{"body"},
		Options: map[string]any{"indexConfig": map[string]any{
			"fulltext.analyzer":              "swedish",
			"fulltext.eventually_consistent": false,
		}},
	}}
	wantCounts(t, diff(cypher.Config{}, nil, desired, nil, actual, ownedSet("app__Doc")).Indexes, 1, 0, 0, 0, 0)
}

func TestIndexDiff_BackingIndexIsMatchedOrExcluded_NotBoth(t *testing.T) {
	t.Parallel()
	desired := []cypher.Index{{
		Name: "app__T_id_idx", Kind: cypher.IndexRange,
		Label: "app__T", Properties: []string{"id"},
	}}
	backing := []RemoteIndex{{
		Name: "app__T_id_unique", Type: "RANGE", EntityType: "NODE",
		LabelsOrTypes: []string{"app__T"}, Properties: []string{"id"},
		State: "ONLINE", OwningConstraint: "app__T_id_unique",
	}}

	got := diff(cypher.Config{}, nil, desired, nil, backing, appOwned()).Indexes
	accounted := len(got.Match) + len(got.Drift) + len(got.Create) + len(got.Drop) +
		len(got.Unverified) + got.Excluded
	if accounted != len(backing) {
		t.Errorf("one remote row was accounted %d times: match=%d drift=%d create=%d drop=%d unverified=%d excluded=%d",
			accounted, len(got.Match), len(got.Drift), len(got.Create), len(got.Drop),
			len(got.Unverified), got.Excluded)
	}
	if len(got.Match) != 1 {
		t.Errorf("the backing index serves the declaration; want it matched, got %d matches", len(got.Match))
	}
	if got.Excluded != 0 {
		t.Errorf("Excluded = %d; a row the comparison used is not excluded", got.Excluded)
	}
}

func TestIndexDiff_UnusedBackingIndexStaysExcluded(t *testing.T) {
	t.Parallel()
	backing := []RemoteIndex{{
		Name: "app__T_other_unique", Type: "RANGE", EntityType: "NODE",
		LabelsOrTypes: []string{"app__T"}, Properties: []string{"other"},
		State: "ONLINE", OwningConstraint: "app__T_other_unique",
	}}

	got := diff(cypher.Config{}, nil, nil, nil, backing, appOwned()).Indexes
	if got.Excluded != 1 {
		t.Errorf("Excluded = %d; a backing index serving no declaration is not compared", got.Excluded)
	}
}

// ParseIndexes gives a label-less row when a server record omits labelsOrTypes.
func TestFirstLabel_EmptyLabels(t *testing.T) {
	t.Parallel()
	if got := firstLabel(nil); got != "" {
		t.Errorf("firstLabel(nil) = %q, want the empty string", got)
	}
	if got := firstLabel([]string{}); got != "" {
		t.Errorf("firstLabel([]) = %q, want the empty string", got)
	}
	if got := firstLabel([]string{"A", "B"}); got != "A" {
		t.Errorf("firstLabel([A B]) = %q, want %q", got, "A")
	}
}
