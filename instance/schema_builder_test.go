package instance_test

import (
	"fmt"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

func builderFor(tb testing.TB, s schema.Schema, typeName string) *instance.SchemaBuilder {
	tb.Helper()
	b, err := instance.BuilderFor(s, typeName)
	require.NoError(tb, err)
	return b
}

// callSite matches the call and the type name that lead each of Build's messages.
var callSite = regexp.MustCompile(`: [^ ]*schema_builder_test\.go:\d+: \w+: `)

// faultsOf returns the issues of b's Build as [lineOf] renders them, without the call and type name that lead
// each message.
func faultsOf(tb testing.TB, b *instance.SchemaBuilder) []string {
	tb.Helper()
	raw, err := b.Build()
	require.Error(tb, err)
	assert.Zero(tb, raw)
	lines := linesOf(tb, err)
	for i, line := range lines {
		require.Regexp(tb, callSite, line)
		lines[i] = callSite.ReplaceAllString(line, ": ")
	}
	return lines
}

func TestBuilderFor_RefusesATypeNameAsTheValidatorDoes(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "keys")
	for _, name := range []string{"Ghost", "", "nope.Site", "Entity", "G\xffhost"} {
		b, err := instance.BuilderFor(s, name)
		assert.Nil(t, b)
		_, want := instance.NewValidator(s).ValidateOne(t.Context(), name, instance.RawInstance{})
		assert.Equal(t, linesOf(t, want), linesOf(t, err))
		assert.NotEmpty(t, linesOf(t, err))
	}
	_, err := instance.BuilderFor(s, strings.Repeat("G", 100))
	assert.Equal(t, `type "`+strings.Repeat("G", 32)+`"… (100 bytes) not found`, onlyIssue(t, err, instance.E_INSTANCE_TYPE_NOT_FOUND).Message())
	assert.PanicsWithValue(t, "instance.BuilderFor: zero Schema", func() { _, _ = instance.BuilderFor(schema.Schema{}, "Site") })
}

func TestSchemaBuilder_BuildsWhatItsCallsSay(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "people")
	site := []any{"r", "1"}
	raw, err := builderFor(t, s, "Person").
		Property("id", "p").
		Property("name", "first").Property("name", nil).
		EdgeTo("LEAD", "c").
		EdgeTo("partners", "c1").EdgeWith("PARTNERS", nil, "c2").
		EdgeTo("SITE", site...).
		EdgeWith("employer", object{"role": "r"}, "c").
		Build()
	require.NoError(t, err)
	assert.Equal(t, instance.RawInstance{Properties: object{
		"id": "p", "name": nil,
		"lead":     to("c"),
		"partners": []any{to("c1"), to("c2")},
		"site":     object{"_target_region": "r", "_target_number": "1"},
		"employer": object{"_target_id": "c", "role": "r"},
	}}, raw)
	wantOutcome(t, instance.NewValidator(s), "Person", raw.Properties)

	// A part is built as any type is, and the target of an inherited association is the declaring schema's.
	raw, err = builderFor(t, loadSchema(t, "keys"), "Room").Property("code", "r").Build()
	require.NoError(t, err)
	assert.Equal(t, object{"code": "r"}, raw.Properties)
	raw, err = builderFor(t, loadGeo(t), "City").EdgeTo("IN_REGION", "r").Build()
	require.NoError(t, err)
	assert.Equal(t, object{"in_region": to("r")}, raw.Properties)
}

func TestSchemaBuilder_LeavesARequiredMemberToTheValidator(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "people")
	raw, err := builderFor(t, s, "Person").Property("id", "p").EdgeTo("EMPLOYER", "c").Build()
	require.NoError(t, err)
	wantOutcome(t, instance.NewValidator(s), "Person", raw.Properties, `E_MISSING_REQUIRED $.employer: missing required edge property "role" {relation=EMPLOYER, property=role}`)
}

func TestSchemaBuilder_SharesNoMapWithItsCaller(t *testing.T) {
	t.Parallel()
	props := object{"role": "r"}
	b := builderFor(t, loadSchema(t, "people"), "Person").EdgeTo("CLIENTS", "c").EdgeWith("EMPLOYER", props, "c")
	props["role"] = "changed"
	first, err := b.Build()
	require.NoError(t, err)
	want := object{"clients": []any{to("c")}, "employer": object{"_target_id": "c", "role": "r"}}
	require.Equal(t, want, first.Properties)

	first.Properties["employer"].(object)["role"] = "changed"
	first.Properties["clients"].([]any)[0].(object)["_target_id"] = "changed"
	clear(first.Properties)
	second, err := b.Build()
	require.NoError(t, err)
	assert.Equal(t, want, second.Properties)
}

func TestSchemaBuilder_ReportsAFaultAsTheValidatorDoes(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "people")
	for _, row := range []struct {
		calls func(b *instance.SchemaBuilder)
		raw   object
		count int
	}{
		{func(b *instance.SchemaBuilder) { b.Property("bogus", 1) }, object{"bogus": 1}, 1},
		{func(b *instance.SchemaBuilder) { b.EdgeTo("bogus", "x") }, object{"bogus": to("x")}, 1},
		{
			func(b *instance.SchemaBuilder) { b.EdgeWith("BACKUP", object{"rank": 1}, "c") },
			object{"backup": with(to("c"), object{"rank": 1})},
			1,
		},
		{
			func(b *instance.SchemaBuilder) {
				b.EdgeTo("clients", "a").EdgeWith("clients", object{"zeta": 1, "alpha": 2}, "b")
			},
			object{"clients": []any{to("a"), with(to("b"), object{"zeta": 1, "alpha": 2})}},
			2,
		},
		{
			func(b *instance.SchemaBuilder) { b.EdgeWith("SITE", object{"_target_id": 1}, "r", "1") },
			object{"site": object{"_target_region": "r", "_target_number": "1", "_target_id": 1}},
			1,
		},
		{func(b *instance.SchemaBuilder) { b.EdgeTo("BACKUP") }, object{"backup": object{}}, 1},
		{func(b *instance.SchemaBuilder) { b.EdgeTo("SITE") }, object{"site": object{}}, 1},
		{func(b *instance.SchemaBuilder) { b.EdgeTo("SITE", "r") }, object{"site": object{"_target_region": "r"}}, 1},
		{func(b *instance.SchemaBuilder) { b.EdgeTo("CLIENTS", "a").EdgeTo("CLIENTS") }, object{"clients": []any{to("a"), object{}}}, 1},
	} {
		b := builderFor(t, s, "Person")
		row.calls(b)
		got := faultsOf(t, b)
		require.Len(t, got, row.count)
		wantOutcome(t, instance.NewValidator(s), "Person", with(person, row.raw), got...)
	}

	_, err := builderFor(t, loadGeo(t), "common.Region").Property("bogus", 1).Build()
	assert.Contains(t, lineOf(onlyIssue(t, err, instance.E_UNKNOWN_FIELD)), "{type=common.Region, field=bogus}")
	_, err = builderFor(t, loadGeo(t), "common.Region").EdgeTo("id", "x").Build()
	assert.Contains(t, lineOf(onlyIssue(t, err, instance.E_UNKNOWN_FIELD)), "{type=common.Region, field=id}")
}

// No raw data holds these faults, so the words are the builder's own.
func TestSchemaBuilder_RefusesACallTheTypeDoesNotTake(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		schema, typeName string
		calls            func(b *instance.SchemaBuilder)
		want             []string
	}{
		{"documents", "Doc", func(b *instance.SchemaBuilder) { b.EdgeTo("lines", "1") }, []string{`E_EDGE_SHAPE_MISMATCH $.lines: relation "LINES" is a composition; the builder does not support composed children — construct the instance from raw data {expected=association, got=composition, relation=LINES, json_field=lines}`}},
		{"documents", "Doc", func(b *instance.SchemaBuilder) { b.Property("lines", "1") }, []string{`E_UNKNOWN_FIELD $.lines: "lines" is a relation, not a property {type=Doc, field=lines}`}},
		{"people", "Person", func(b *instance.SchemaBuilder) { b.Property("backup", "c") }, []string{`E_UNKNOWN_FIELD $.backup: "backup" is a relation, not a property {type=Person, field=backup}`}},
		{"people", "Person", func(b *instance.SchemaBuilder) { b.Property("BACKUP", "c") }, []string{`E_UNKNOWN_FIELD $.BACKUP: "BACKUP" is a relation, not a property {type=Person, field=BACKUP}`}},
		{"people", "Person", func(b *instance.SchemaBuilder) { b.EdgeTo("name", "c") }, []string{`E_UNKNOWN_FIELD $.name: "name" is a property, not a relation {type=Person, field=name}`}},
		{"people", "Person", func(b *instance.SchemaBuilder) { b.EdgeTo("CLIENTS", "a").EdgeTo("CLIENTS", "b", "c") }, []string{`E_EDGE_SHAPE_MISMATCH $.clients[1]: edge CLIENTS: target key has 1 component(s), got 2 {expected=1, got=2, relation=CLIENTS, json_field=clients}`}},
		// An undeclared edge property does not hide the target key's own fault.
		{"people", "Person", func(b *instance.SchemaBuilder) { b.EdgeWith("CLIENTS", object{"rank": 1}, "a", "b") }, []string{
			"E_EDGE_SHAPE_MISMATCH $.clients[0]: edge CLIENTS: target key has 1 component(s), got 2 {expected=1, got=2, relation=CLIENTS, json_field=clients}",
			`E_UNKNOWN_EDGE_FIELD $.clients[0].rank: unknown field in edge object: "rank" {relation=CLIENTS, field=rank}`,
		}},
		// A refused target leaves a (one) association free.
		{"people", "Person", func(b *instance.SchemaBuilder) { b.EdgeTo("BACKUP", "a", "b").EdgeTo("BACKUP", "a") }, []string{`E_EDGE_SHAPE_MISMATCH $.backup: edge BACKUP: target key has 1 component(s), got 2 {expected=1, got=2, relation=BACKUP, json_field=backup}`}},
		{"people", "Person", func(b *instance.SchemaBuilder) { b.EdgeTo("SITE", "r").EdgeTo("SITE", "r", "1") }, []string{`E_PARTIAL_COMPOSITE_FK $.site: incomplete composite FK: missing _target_number {relation=SITE, expected=_target_region, _target_number, got=_target_region}`}},
		{"people", "Person", func(b *instance.SchemaBuilder) {
			b.EdgeTo("BACKUP", "a").EdgeTo("backup", "b").EdgeWith("BACKUP", nil, "c")
		}, []string{`E_EDGE_SHAPE_MISMATCH $.backup: edge BACKUP: expected object, got array: this call adds target 2 {expected=object, got=array, relation=BACKUP, json_field=backup}`, `E_EDGE_SHAPE_MISMATCH $.backup: edge BACKUP: expected object, got array: this call adds target 3 {expected=object, got=array, relation=BACKUP, json_field=backup}`}},
	} {
		b := builderFor(t, loadSchema(t, row.schema), row.typeName)
		row.calls(b)
		assert.Equal(t, row.want, faultsOf(t, b))
	}
}

// The index counts the association's calls, so a refused target keeps its own.
func TestSchemaBuilder_AFaultNamesItsCallAndItsEdge(t *testing.T) {
	t.Parallel()
	b := builderFor(t, loadSchema(t, "people"), "Person")
	var calls []string
	// here records the line of the call it is an argument of, and returns a value for the call.
	here := func() string {
		_, file, line, _ := runtime.Caller(1)
		calls = append(calls, fmt.Sprintf("%s:%d", file, line))
		return "c"
	}
	b.Property("bogus", here())
	b.EdgeTo("CLIENTS", here(), "d")
	b.EdgeTo("BACKUP", "c").EdgeTo("CLIENTS", "c").
		EdgeWith("BACKUP", nil, here()).
		EdgeWith("CLIENTS", object{"rank": 1}, here())

	_, err := b.Build()
	got := map[string]string{}
	for issue := range diagnostictest.Failures(t, err).Issues() {
		call, _, _ := strings.Cut(issue.Message(), ": Person: ")
		got[issue.Path()] = call
	}
	assert.Equal(t, map[string]string{"$.bogus": calls[0], "$.clients[0]": calls[1], "$.backup": calls[2], "$.clients[2].rank": calls[3]}, got)
}

// A caller that keeps Build's issues under a limit keeps the same ones on every run.
func TestSchemaBuilder_RecordsUndeclaredEdgePropertiesInNameOrder(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "people")
	for range 20 {
		_, err := builderFor(t, s, "Person").EdgeWith("BACKUP", object{"d": 1, "b": 1, "a": 1, "c": 1}, "c").Build()
		kept := diagnostic.NewCollector(1)
		kept.Merge(diagnostictest.Failures(t, err))
		require.Equal(t, "$.backup.a", onlyIssue(t, kept.Err(), instance.E_UNKNOWN_EDGE_FIELD).Path())
	}
}

func TestSchemaBuilder_CutsALongName(t *testing.T) {
	t.Parallel()
	name := "T" + strings.Repeat("x", 5000)
	field := "f" + strings.Repeat("y", 5000)
	s := loadText(t, "schema \"s\"\n\ntype "+name+" {\n\tid String primary\n\t"+field+" String\n}\n")
	_, err := builderFor(t, s, name).Property("nope", 1).Build()
	message := onlyIssue(t, err, instance.E_UNKNOWN_FIELD).Message()
	assert.True(t, strings.HasSuffix(message, ": T"+strings.Repeat("x", 31)+`… (5001 bytes): unknown field "nope"`), message)
	_, err = builderFor(t, s, name).EdgeTo(field, "x").Build()
	message = onlyIssue(t, err, instance.E_UNKNOWN_FIELD).Message()
	assert.True(t, strings.HasSuffix(message, `: "f`+strings.Repeat("y", 31)+`"… (5001 bytes) is a property, not a relation`), message)
}

func TestSchemaBuilder_ACallWithNoFaultAllocatesNoCallSite(t *testing.T) {
	b := builderFor(t, loadSchema(t, "people"), "Person").Property("name", "n")
	assert.Zero(t, testing.AllocsPerRun(200, func() { b.Property("name", "n") }))
}

func TestSchemaBuilder_EdgeToAllocatesOnlyItsEdge(t *testing.T) {
	raceskip.Skip(t)
	b := builderFor(t, loadSchema(t, "people"), "Person").EdgeTo("CLIENTS", "c")
	var sink object // keeps the measured map on the heap, as the builder's edge object is
	edge := testing.AllocsPerRun(200, func() {
		sink = make(object, 1)
		sink["_target_id"] = "c"
	})
	require.Len(t, sink, 1)
	got := testing.AllocsPerRun(200, func() { b.EdgeTo("CLIENTS", "c") })
	assert.LessOrEqual(t, got, edge+1, "the edge object and its key field's name")
}

// One schema serves a builder and a validator call in each goroutine.
func TestValidator_ServesConcurrentCalls(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "documents")
	v := instance.NewValidator(s)
	yammmtest.RunConcurrent(8, 20, func() {
		b, err := instance.BuilderFor(s, "Doc")
		if !assert.NoError(t, err) { //nolint:testifylint // require stops only the test's goroutine
			return
		}
		raw, err := b.Property("id", "d").EdgeTo("NEXT", "a").Build()
		assert.NoError(t, err) //nolint:testifylint // require stops only the test's goroutine
		_, err = v.ValidateOne(t.Context(), "Doc", raw)
		assert.NoError(t, err) //nolint:testifylint // require stops only the test's goroutine
		_, err = v.ValidateOne(t.Context(), "Doc", instance.RawInstance{Properties: validDoc()})
		assert.NoError(t, err)
	})
}
