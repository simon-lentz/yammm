package graph_test

import (
	"cmp"
	"embed"
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/internal/schematest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

//go:embed testdata/schemas
var schemaFiles embed.FS

// loadSchema loads testdata/schemas/<name>.yammm.
func loadSchema(tb testing.TB, name string) schema.Schema {
	tb.Helper()
	text := yammmtest.Must(schemaFiles.ReadFile("testdata/schemas/" + name + ".yammm"))
	s, err := schema.LoadString(tb.Context(), string(text), name+".yammm")
	require.NoError(tb, err)
	return s
}

// rawInstant and canonInstant spell one instant, the second as a graph stores it.
const (
	rawInstant   = "2020-01-02T03:04:05+00:00"
	canonInstant = "2020-01-02T03:04:05Z"
)

// loadClosure loads testdata/schemas/closure, whose entry imports base and base imports deep, so entry cannot
// name a type of deep.
func loadClosure(t *testing.T) (entry, base, deep schema.Schema) {
	t.Helper()
	sources := map[string][]byte{}
	for _, name := range []string{"entry.yammm", "base.yammm", "deep.yammm"} {
		sources[name] = yammmtest.Must(schemaFiles.ReadFile("testdata/schemas/closure/" + name))
	}
	entry, err := schema.LoadSourcesWithEntry(t.Context(), sources, "entry.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("."))
	require.NoError(t, err)
	importedBase, ok := entry.ImportByAlias("geo")
	require.True(t, ok)
	importedDeep, ok := importedBase.Schema().ImportByAlias("deep")
	require.True(t, ok)
	for typ := range importedDeep.Schema().Types() {
		_, addressable := schema.AddressableTag(entry, typ.ID())
		require.False(t, addressable, "the entry schema can name %s", typ.Name())
	}
	return entry, importedBase.Schema(), importedDeep.Schema()
}

// object is one JSON object of raw input.
type object = map[string]any

// to is an association target with the key property id.
func to(id string) object { return object{"_target_id": id} }

func toAll(ids ...string) []any {
	targets := make([]any, 0, len(ids))
	for _, id := range ids {
		targets = append(targets, to(id))
	}
	return targets
}

// mustTypeID resolves a local name or an alias-qualified one.
func mustTypeID(tb testing.TB, s schema.Schema, name string) schema.TypeID {
	tb.Helper()
	typ, ok := s.ResolveTypeName(name)
	require.True(tb, ok, "no type %s", name)
	return typ.ID()
}

// rowAt is the provenance of the i-th row of people.json.
func rowAt(i int) instance.Provenance {
	at := location.Position{Line: i + 1, Column: 1, Offset: i}
	return instance.NewProvenance("people.json", path.Root.Key("Person").Index(i),
		location.Span{Source: yammmtest.Must(location.NewSourceID("people.json")), Start: at, End: at})
}

// validAt validates props as a typeName over s, read from row.
func validAt(tb testing.TB, s schema.Schema, typeName string, row instance.Provenance, props object) instance.ValidInstance {
	tb.Helper()
	return schematest.ValidRaw(tb, s, typeName, instance.RawInstance{Properties: props, Provenance: row})
}

// onlyIssue returns the one issue err holds, which must have code.
func onlyIssue(tb testing.TB, err error, code diagnostic.Code) diagnostic.Issue {
	tb.Helper()
	issues := sortedIssues(tb, err)
	require.Len(tb, issues, 1, "%v", err)
	require.Equal(tb, code, issues[0].Code(), "%v", err)
	return issues[0]
}

// sortedIssues returns err's issues in message order, since [graph.Graph.Check] reports its records in none.
func sortedIssues(tb testing.TB, err error) []diagnostic.Issue {
	tb.Helper()
	return slices.SortedFunc(diagnostictest.Failures(tb, err).Issues(), func(a, b diagnostic.Issue) int {
		return cmp.Compare(a.Message(), b.Message())
	})
}

// detailsOf returns the issue's details by key, and no key repeats.
func detailsOf(tb testing.TB, issue diagnostic.Issue) map[string]string {
	tb.Helper()
	details := map[string]string{}
	for _, d := range issue.Details() {
		require.NotContains(tb, details, d.Key)
		details[d.Key] = d.Value
	}
	return details
}

func assertPlacedAt(tb testing.TB, issue diagnostic.Issue, want instance.Provenance) {
	tb.Helper()
	assert.Equal(tb, want.SourceName(), issue.SourceName(), issue.Message())
	assert.Equal(tb, want.Path().String(), issue.Path(), issue.Message())
	assert.Equal(tb, want.Span(), issue.Span(), issue.Message())
}

func mustAdd(tb testing.TB, g *graph.Graph, insts ...instance.ValidInstance) {
	tb.Helper()
	for _, inst := range insts {
		require.NoError(tb, g.Add(tb.Context(), inst), "%s", inst.PrimaryKey())
	}
}

// addValid validates each object as a typeName over s and adds it.
func addValid(tb testing.TB, g *graph.Graph, s schema.Schema, typeName string, objects ...object) {
	tb.Helper()
	for _, props := range objects {
		mustAdd(tb, g, schematest.Valid(tb, s, typeName, props))
	}
}

// issuesGraph holds every kind of record Add makes: an edge with properties and without, a composed child, a
// duplicate, and an unresolved record of each reason.
func issuesGraph(t *testing.T) (schema.Schema, *graph.Graph) {
	t.Helper()
	s := loadSchema(t, "issues")
	g := graph.New(s)
	addValid(t, g, s, "Issuer", object{"id": "a", "name": "A"})
	addValid(t, g, s, "Page", object{"id": "p1"})
	addValid(
		t, g, s, "Issue",
		object{
			"id": "i1", "title": "t", "home": to("p1"), "listed_on": toAll("p1"), "lead": to("gone"),
			"issued_by": []any{object{"_target_id": "a", "role": "r1"}, object{"_target_id": "late", "role": "r2"}},
			"notes":     []any{object{"id": "n1"}, object{"id": "n2"}},
		},
		object{"id": "i2", "listed_on": []any{}},
	)
	require.ErrorIs(t, g.Add(t.Context(), schematest.Valid(t, s, "Issuer", object{"id": "a", "name": "again"})), graph.E_DUPLICATE_PK)
	snap := g.Snapshot()
	require.Equal(t, []string{
		`Issue["i1"] HOME Page["p1"]`,
		`Issue["i1"] ISSUED_BY Issuer["a"] map[role:r1]`,
		`Issue["i1"] LISTED_ON Page["p1"]`,
	}, edgesOf(snap))
	require.Equal(t, []string{
		`Issue["i1"] ISSUED_BY Issuer["late"] target_missing map[role:r2]`,
		`Issue["i1"] LEAD Issuer["gone"] target_missing`,
		`Issue["i2"] HOME Page absent required`,
		`Issue["i2"] LISTED_ON Page empty required`,
	}, unresolvedOf(snap))
	require.Equal(t, []string{`Issuer["a"] of Issuer["a"]`}, duplicatesOf(snap))
	return s, g
}

func wrapKey(parts ...any) immutable.Key { return immutable.WrapKey(parts) }

func wrapProps(props object) immutable.Properties { return immutable.WrapProperties(props) }

func instancesOf(snap graph.Snapshot) []string {
	var out []string
	for inst := range snap.Instances() {
		out = append(out, place(inst))
	}
	return out
}

// childrenOf renders the children of one composition of inst, in the snapshot's order.
func childrenOf(inst graph.Instance, relation string) []string {
	var out []string
	for child := range inst.Composed(relation) {
		out = append(out, place(child))
	}
	return out
}

// edgesOf renders each edge, in the snapshot's order, as `Person["p1"] EMPLOYER Company["c1"]` with its
// properties after it.
func edgesOf(snap graph.Snapshot) []string {
	var out []string
	for e := range snap.Edges() {
		out = append(out, place(e.Source())+" "+e.Relation()+" "+place(e.Target())+propertiesText(e.Properties()))
	}
	return out
}

// unresolvedOf renders each unresolved record, in the snapshot's order, as
// `Person["p1"] EMPLOYER Company["c9"] target_missing required` with its properties after it.
func unresolvedOf(snap graph.Snapshot) []string {
	var out []string
	for u := range snap.Unresolved() {
		line := place(u.Source()) + " " + u.Relation() + " " + schema.TagForm(snap.Schema(), u.TargetType()) + u.TargetKey() + " " + u.Reason().String()
		if u.Required() {
			line += " required"
		}
		out = append(out, line+propertiesText(u.Properties()))
	}
	return out
}

func duplicatesOf(snap graph.Snapshot) []string {
	var out []string
	for d := range snap.Duplicates() {
		out = append(out, place(d.Instance())+" of "+place(d.Conflict()))
	}
	return out
}

func place(inst graph.Instance) string { return inst.TypeName() + inst.PrimaryKey().String() }

func propertiesText(p immutable.Properties) string {
	if p.Len() == 0 {
		return ""
	}
	return fmt.Sprintf(" %v", p.Clone())
}
