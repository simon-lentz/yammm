package instance_test

import (
	"embed"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

//go:embed testdata/schemas
var schemaFiles embed.FS

// loadSchema loads testdata/schemas/<name>.yammm.
func loadSchema(tb testing.TB, name string) schema.Schema {
	tb.Helper()
	return loadText(tb, string(yammmtest.Must(schemaFiles.ReadFile("testdata/schemas/"+name+".yammm"))))
}

// probe loads testdata/schemas/<name>.yammm with the invariant "probe" added to typeName.
func probe(tb testing.TB, name, typeName, invariant string) schema.Schema {
	tb.Helper()
	return loadText(tb, probeText(tb, name, typeName, invariant))
}

func probeText(tb testing.TB, name, typeName, invariant string) string {
	tb.Helper()
	text := string(yammmtest.Must(schemaFiles.ReadFile("testdata/schemas/" + name + ".yammm")))
	head, declaration, found := strings.Cut(text, "\ntype "+typeName+" {")
	require.True(tb, found, "%s declares no type %s", name, typeName)
	body, rest, _ := strings.Cut(declaration, "\n}\n")
	return head + "\ntype " + typeName + " {" + body + "\n\t! \"probe\" " + invariant + "\n}\n" + rest
}

func loadText(tb testing.TB, text string) schema.Schema {
	tb.Helper()
	s, err := schema.LoadString(tb.Context(), text, "s.yammm")
	require.NoError(tb, err)
	return s
}

// loadGeo loads testdata/schemas/geo, whose entry imports common and common imports base, so the entry has no
// alias for base.
func loadGeo(tb testing.TB) schema.Schema {
	tb.Helper()
	sources := map[string][]byte{}
	for _, name := range []string{"entry.yammm", "common.yammm", "base.yammm"} {
		sources[name] = yammmtest.Must(schemaFiles.ReadFile("testdata/schemas/geo/" + name))
	}
	s, err := schema.LoadSourcesWithEntry(tb.Context(), sources, "entry.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("."))
	require.NoError(tb, err)
	return s
}

// object is one JSON object of raw input.
type object = map[string]any

// with returns base with over's members in place of its own.
func with(base, over object) object {
	out := maps.Clone(base)
	maps.Copy(out, over)
	return out
}

// to is an edge to the target with the key property id.
func to(id string) object { return object{"_target_id": id} }

// outcome validates props and returns the instance and the issues drawn, each as [lineOf] renders it. An
// instance comes back exactly when no issue does.
func outcome(tb testing.TB, v *instance.Validator, typeName string, props object) (instance.ValidInstance, []string) {
	tb.Helper()
	return outcomeRaw(tb, v, typeName, instance.RawInstance{Properties: props})
}

func outcomeRaw(tb testing.TB, v *instance.Validator, typeName string, raw instance.RawInstance) (instance.ValidInstance, []string) {
	tb.Helper()
	inst, err := v.ValidateOne(tb.Context(), typeName, raw)
	issues := linesOf(tb, err)
	assert.Equal(tb, len(issues) > 0, inst.IsZero(), "%v", err)
	return inst, issues
}

// wantOutcome checks that props draws the issues want, and none for no want.
func wantOutcome(tb testing.TB, v *instance.Validator, typeName string, props object, want ...string) {
	tb.Helper()
	_, got := outcome(tb, v, typeName, props)
	assert.Equal(tb, want, got)
}

func linesOf(tb testing.TB, err error) []string {
	tb.Helper()
	var lines []string
	for issue := range diagnostictest.Failures(tb, err).Issues() {
		lines = append(lines, lineOf(issue))
	}
	return lines
}

// lineOf renders issue as "CODE path: message {key=value, …}", led by its severity when that is not Error.
func lineOf(issue diagnostic.Issue) string {
	line := issue.Code().String() + " " + issue.Path() + ": " + issue.Message()
	if issue.Severity() != diagnostic.Error {
		line = issue.Severity().String() + " " + line
	}
	var details []string
	for _, d := range issue.Details() {
		details = append(details, d.Key+"="+d.Value)
	}
	if details == nil {
		return line
	}
	return line + " {" + strings.Join(details, ", ") + "}"
}

// onlyIssue returns the one issue err holds, which must have code.
func onlyIssue(tb testing.TB, err error, code diagnostic.Code) diagnostic.Issue {
	tb.Helper()
	issues := slices.Collect(diagnostictest.Failures(tb, err).Issues())
	require.Len(tb, issues, 1, "%v", err)
	require.Equal(tb, code, issues[0].Code(), "%v", err)
	return issues[0]
}

// targetsOf renders the target keys of inst's edge, in order. It is nil when inst has no such edge, and empty
// when the edge has no target.
func targetsOf(inst instance.ValidInstance, relation string) []string {
	data, ok := inst.Edge(relation)
	if !ok {
		return nil
	}
	keys := []string{}
	for target := range data.Targets() {
		keys = append(keys, target.TargetKey().String())
	}
	return keys
}

// childrenOf renders the keys of inst's composed children under relation, in order.
func childrenOf(inst instance.ValidInstance, relation string) []string {
	var keys []string
	for child := range inst.Composed(relation) {
		keys = append(keys, child.TypeName()+child.PrimaryKey().String())
	}
	return keys
}
