package instance_test

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/schema"
)

// builtIssue is what a builder's issue and the validator's share.
type builtIssue struct {
	Severity diag.Severity
	Code     diag.Code
	Message  string
	Path     string
	Details  []diag.Detail
}

// located matches the call site and the type's name that lead each message.
var located = regexp.MustCompile(`^.*_test\.go:\d+: (\w+): ((?s).*)$`)

// buildIssues returns the issues Build's error holds, each without the call site
// and the type name Person, which must lead its message.
func buildIssues(t *testing.T, b *instance.SchemaBuilder) []builtIssue {
	t.Helper()
	_, err := b.Build()
	re, ok := errors.AsType[*diag.ResultError](err)
	if !ok {
		t.Fatalf("Build's error is %T (%v), want a *diag.ResultError", err, err)
	}
	var out []builtIssue
	for issue := range re.Result.Issues() {
		m := located.FindStringSubmatch(issue.Message())
		if m == nil || m[1] != "Person" {
			t.Fatalf("message %q does not lead with a call site and the type", issue.Message())
		}
		out = append(out, builtIssue{issue.Severity(), issue.Code(), m[2], issue.Path(), issue.Details()})
	}
	return out
}

// rawIssues returns the issues the validator draws on raw.
func rawIssues(t *testing.T, s schema.Schema, typeName string, raw map[string]any) []builtIssue {
	t.Helper()
	_, res := diagtest.Issues(t, func() (instance.ValidInstance, error) {
		return instance.NewValidator(s).ValidateOne(t.Context(), typeName, instance.RawInstance{Properties: raw})
	})
	var out []builtIssue
	for issue := range res.Issues() {
		out = append(out, builtIssue{issue.Severity(), issue.Code(), issue.Message(), issue.Path(), issue.Details()})
	}
	return out
}

// Build reports each fault as the validator reports it in raw data that holds
// the same fault: code, severity, path, details and text.
func TestSchemaBuilder_Build_ReportsAFaultAsTheValidatorDoes(t *testing.T) {
	t.Parallel()
	target := func(id string) map[string]any { return map[string]any{"_target_id": id} }
	for _, c := range []struct {
		name  string
		calls func(*instance.SchemaBuilder)
		raw   map[string]any
		want  []diag.Code
	}{
		{
			"an unknown property",
			func(b *instance.SchemaBuilder) { b.Property("bogus", 1) },
			map[string]any{"bogus": 1},
			[]diag.Code{diag.E_UNKNOWN_FIELD},
		},
		{
			"an unknown relation",
			func(b *instance.SchemaBuilder) { b.EdgeTo("bogus", "x") },
			map[string]any{"bogus": target("x")},
			[]diag.Code{diag.E_UNKNOWN_FIELD},
		},
		{
			"an undeclared edge property of a (one) association",
			func(b *instance.SchemaBuilder) { b.EdgeWith("WORKS_AT", map[string]any{"rank": 1}, "c1") },
			map[string]any{"works_at": map[string]any{"_target_id": "c1", "rank": 1}},
			[]diag.Code{diag.E_UNKNOWN_EDGE_FIELD},
		},
		{
			"undeclared edge properties of a (many) association's second target",
			func(b *instance.SchemaBuilder) {
				b.EdgeTo("knows", "p2").EdgeWith("knows", map[string]any{"zeta": 1, "alpha": 2}, "p3")
			},
			map[string]any{"knows": []any{target("p2"), map[string]any{"_target_id": "p3", "zeta": 1, "alpha": 2}}},
			[]diag.Code{diag.E_UNKNOWN_EDGE_FIELD, diag.E_UNKNOWN_EDGE_FIELD},
		},
		{
			"a target-key field given as an edge property",
			func(b *instance.SchemaBuilder) { b.EdgeWith("HAS_PART", map[string]any{"_target_id": 1}, "p", "b") },
			map[string]any{"has_part": map[string]any{"_target_publisher_id": "p", "_target_book_id": "b", "_target_id": 1}},
			[]diag.Code{diag.E_UNKNOWN_EDGE_FIELD},
		},
		{
			"an empty target key",
			func(b *instance.SchemaBuilder) { b.EdgeTo("WORKS_AT") },
			map[string]any{"works_at": map[string]any{}},
			[]diag.Code{diag.E_MISSING_FK_TARGET},
		},
		{
			"an empty composite target key",
			func(b *instance.SchemaBuilder) { b.EdgeTo("HAS_PART") },
			map[string]any{"has_part": map[string]any{}},
			[]diag.Code{diag.E_MISSING_FK_TARGET},
		},
		{
			"an empty target key after a whole one",
			func(b *instance.SchemaBuilder) { b.EdgeTo("KNOWS", "p2").EdgeTo("KNOWS") },
			map[string]any{"knows": []any{target("p2"), map[string]any{}}},
			[]diag.Code{diag.E_MISSING_FK_TARGET},
		},
		{
			"a short composite target key",
			func(b *instance.SchemaBuilder) { b.EdgeTo("HAS_PART", "publisher-1") },
			map[string]any{"has_part": map[string]any{"_target_publisher_id": "publisher-1"}},
			[]diag.Code{diag.E_PARTIAL_COMPOSITE_FK},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := personSchema(t)
			b, err := instance.BuilderFor(s, "Person")
			if err != nil {
				t.Fatal(err)
			}
			c.calls(b.Property("id", "p1").Property("name", "Alice"))
			c.raw["id"], c.raw["name"] = "p1", "Alice"

			got := buildIssues(t, b)
			var codes []diag.Code
			for _, issue := range got {
				codes = append(codes, issue.Code)
			}
			if !slices.Equal(codes, c.want) {
				t.Errorf("codes = %v, want %v", codes, c.want)
			}
			if diff := cmp.Diff(rawIssues(t, s, "Person", c.raw), got, cmp.AllowUnexported(diag.Code{})); diff != "" {
				t.Errorf("the validator's issues (-) and the builder's (+):\n%s", diff)
			}
		})
	}
}

// A fault of the call itself draws one issue, in the builder's own words where
// no raw data holds the fault.
func TestSchemaBuilder_Build_RefusesACallTheTypeDoesNotTake(t *testing.T) {
	t.Parallel()
	details := func(expected, got, relation, field string) []diag.Detail {
		return []diag.Detail{
			{Key: diag.DetailKeyExpected, Value: expected},
			{Key: diag.DetailKeyGot, Value: got},
			{Key: diag.DetailKeyRelation, Value: relation},
			{Key: diag.DetailKeyJSONField, Value: field},
		}
	}
	for _, c := range []struct {
		name  string
		calls func(*instance.SchemaBuilder)
		want  []builtIssue
	}{
		{
			"a composition",
			func(b *instance.SchemaBuilder) { b.EdgeTo("addresses", "a1") },
			[]builtIssue{{
				diag.Error, diag.E_EDGE_SHAPE_MISMATCH,
				`relation "ADDRESSES" is a composition; the builder does not support composed children — construct the instance from raw data`,
				"$.addresses", details("association", "composition", "ADDRESSES", "addresses"),
			}},
		},
		{
			"a target key longer than the target's",
			func(b *instance.SchemaBuilder) { b.EdgeTo("KNOWS", "p2").EdgeTo("KNOWS", "p3", "p4") },
			[]builtIssue{{
				diag.Error, diag.E_EDGE_SHAPE_MISMATCH, "edge KNOWS: target key has 1 component(s), got 2",
				"$.knows[1]", details("1", "2", "KNOWS", "knows"),
			}},
		},
		{
			"a property given a relation's name",
			func(b *instance.SchemaBuilder) { b.Property("works_at", "c1") },
			[]builtIssue{{
				diag.Error, diag.E_UNKNOWN_FIELD, `"works_at" is a relation, not a property`,
				"$.works_at",
				[]diag.Detail{{Key: diag.DetailKeyType, Value: "Person"}, {Key: diag.DetailKeyField, Value: "works_at"}},
			}},
		},
		{
			"a property given a relation's declared name",
			func(b *instance.SchemaBuilder) { b.Property("WORKS_AT", "c1") },
			[]builtIssue{{
				diag.Error, diag.E_UNKNOWN_FIELD, `"WORKS_AT" is a relation, not a property`,
				"$.WORKS_AT",
				[]diag.Detail{{Key: diag.DetailKeyType, Value: "Person"}, {Key: diag.DetailKeyField, Value: "WORKS_AT"}},
			}},
		},
		{
			"a property given a composition's name",
			func(b *instance.SchemaBuilder) { b.Property("addresses", "a1") },
			[]builtIssue{{
				diag.Error, diag.E_UNKNOWN_FIELD, `"addresses" is a relation, not a property`,
				"$.addresses",
				[]diag.Detail{{Key: diag.DetailKeyType, Value: "Person"}, {Key: diag.DetailKeyField, Value: "addresses"}},
			}},
		},
		{
			"an edge given a property's name",
			func(b *instance.SchemaBuilder) { b.EdgeTo("name", "c1") },
			[]builtIssue{{
				diag.Error, diag.E_UNKNOWN_FIELD, `"name" is a property, not a relation`,
				"$.name",
				[]diag.Detail{{Key: diag.DetailKeyType, Value: "Person"}, {Key: diag.DetailKeyField, Value: "name"}},
			}},
		},
		{
			"a long key, which leaves a (one) association free",
			func(b *instance.SchemaBuilder) { b.EdgeTo("WORKS_AT", "c1", "c2").EdgeTo("WORKS_AT", "c1") },
			[]builtIssue{{
				diag.Error, diag.E_EDGE_SHAPE_MISMATCH, "edge WORKS_AT: target key has 1 component(s), got 2",
				"$.works_at", details("1", "2", "WORKS_AT", "works_at"),
			}},
		},
		{
			"a short key, which leaves a (one) association free",
			func(b *instance.SchemaBuilder) { b.EdgeTo("HAS_PART", "p").EdgeTo("HAS_PART", "p", "b") },
			[]builtIssue{{
				diag.Error, diag.E_PARTIAL_COMPOSITE_FK, "incomplete composite FK: missing _target_book_id",
				"$.has_part",
				[]diag.Detail{
					{Key: diag.DetailKeyRelation, Value: "HAS_PART"},
					{Key: diag.DetailKeyExpected, Value: "_target_publisher_id, _target_book_id"},
					{Key: diag.DetailKeyGot, Value: "_target_publisher_id"},
				},
			}},
		},
		{
			"each excess target of a (one) association",
			func(b *instance.SchemaBuilder) {
				b.EdgeTo("WORKS_AT", "c1").EdgeTo("works_at", "c2").EdgeWith("WORKS_AT", nil, "c3")
			},
			[]builtIssue{
				{
					diag.Error, diag.E_EDGE_SHAPE_MISMATCH, "edge WORKS_AT: expected object, got array: this call adds target 2",
					"$.works_at", details("object", "array", "WORKS_AT", "works_at"),
				},
				{
					diag.Error, diag.E_EDGE_SHAPE_MISMATCH, "edge WORKS_AT: expected object, got array: this call adds target 3",
					"$.works_at", details("object", "array", "WORKS_AT", "works_at"),
				},
			},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			b := builderFor(t, personSchema, "Person")
			c.calls(b)
			if diff := cmp.Diff(c.want, buildIssues(t, b), cmp.AllowUnexported(diag.Code{})); diff != "" {
				t.Errorf("issues (-want +got):\n%s", diff)
			}
		})
	}
}

// Build reports every fault of every call: one that refuses its target beside
// one that does not, and each of several in one call, the same on every run.
func TestSchemaBuilder_Build_ReportsEveryFault(t *testing.T) {
	t.Parallel()
	want := []string{
		"E_EDGE_SHAPE_MISMATCH $.works_at",
		"E_MISSING_FK_TARGET $.knows[0]",
		"E_UNKNOWN_EDGE_FIELD $.knows[0].rank",
		"E_UNKNOWN_EDGE_FIELD $.works_at.alpha",
		"E_UNKNOWN_EDGE_FIELD $.works_at.zeta",
		"E_UNKNOWN_FIELD $.bogus1",
		"E_UNKNOWN_FIELD $.bogus2",
	}
	for range 20 {
		b := builderFor(t, personSchema, "Person")
		b.Property("bogus2", "y").Property("bogus1", "x").
			EdgeTo("WORKS_AT", "c1").
			EdgeWith("WORKS_AT", map[string]any{"zeta": 1, "alpha": 2}, "c2").
			EdgeWith("KNOWS", map[string]any{"rank": 1})
		var got []string
		for _, issue := range buildIssues(t, b) {
			got = append(got, issue.Code.String()+" "+issue.Path)
		}
		slices.Sort(got)
		if diff := cmp.Diff(want, got); diff != "" {
			t.Fatalf("issues (-want +got):\n%s", diff)
		}
	}
}

// Each edge's fault stands at its call's place among the calls for that
// association: a target refused before it keeps its index.
func TestSchemaBuilder_Build_IndexesAnEdgeByItsCall(t *testing.T) {
	t.Parallel()
	b := builderFor(t, personSchema, "Person")
	b.EdgeTo("KNOWS").
		EdgeTo("WORKS_AT", "c1").
		EdgeTo("KNOWS", "p1", "p2").
		EdgeTo("KNOWS", "p1").
		EdgeWith("KNOWS", map[string]any{"rank": 1}, "p2")
	var got []string
	for _, issue := range buildIssues(t, b) {
		got = append(got, issue.Code.String()+" "+issue.Path)
	}
	slices.Sort(got)
	want := []string{"E_EDGE_SHAPE_MISMATCH $.knows[1]", "E_MISSING_FK_TARGET $.knows[0]", "E_UNKNOWN_EDGE_FIELD $.knows[3].rank"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("issues (-want +got):\n%s", diff)
	}
}

// The undeclared properties of one call are recorded in name order, so a caller
// that merges Build's issues under a limit keeps the same one on every run.
func TestSchemaBuilder_Build_RecordsUndeclaredEdgePropertiesInNameOrder(t *testing.T) {
	t.Parallel()
	for range 20 {
		b := builderFor(t, personSchema, "Person")
		b.EdgeWith("WORKS_AT", map[string]any{"d": 1, "b": 1, "a": 1, "c": 1}, "c1")
		_, err := b.Build()
		c := diag.NewCollector(1)
		c.Merge(diagtest.Failures(t, err))
		for issue := range c.Result().Issues() {
			if issue.Path() != "$.works_at.a" {
				t.Fatalf("a limit of one keeps %s, want $.works_at.a", issue.Path())
			}
		}
	}
}

// A message cuts the type name that leads it and the name the call gave.
func TestSchemaBuilder_Build_CutsALongName(t *testing.T) {
	t.Parallel()
	name := "T" + strings.Repeat("x", 5000)
	field := "f" + strings.Repeat("y", 5000)
	b, err := instance.BuilderFor(mustLoad(t, "schema \"long\"\n\ntype "+name+" {\n\tid String primary\n\t"+field+" String\n}\n"), name)
	if err != nil {
		t.Fatal(err)
	}
	_, err = b.Property("nope", 1).EdgeTo(field, "x").Build()
	var got []string
	for issue := range diagtest.Failures(t, err).Issues() {
		_, text, _ := strings.Cut(issue.Message(), "_test.go:")
		_, text, _ = strings.Cut(text, ": ")
		got = append(got, text)
	}
	slices.Sort(got)
	lead := diag.CutValue(name) + ": "
	want := []string{lead + diag.QuoteValue(field) + " is a property, not a relation", lead + `unknown field "nope"`}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("messages (-want +got):\n%s", diff)
	}
}

// BuilderFor refuses a type name as ValidateOne refuses it, whole.
func TestBuilderFor_RefusesATypeAsTheValidatorDoes(t *testing.T) {
	t.Parallel()
	s := personSchema(t)
	for _, name := range []string{"Ghost", "", "nope.Person", "Vehicle", "G\xffhost"} {
		b, err := instance.BuilderFor(s, name)
		if b != nil {
			t.Errorf("BuilderFor(%q) returned a builder", name)
		}
		_, want := instance.NewValidator(s).ValidateOne(t.Context(), name, instance.RawInstance{})
		got, ok := errors.AsType[*diag.ResultError](err)
		if !ok {
			t.Errorf("BuilderFor(%q)'s error is %T, want a *diag.ResultError", name, err)
			continue
		}
		wantErr, _ := errors.AsType[*diag.ResultError](want)
		if !slices.EqualFunc(slices.Collect(got.Result.Issues()), slices.Collect(wantErr.Result.Issues()), func(a, b diag.Issue) bool {
			return a.Code() == b.Code() && a.Severity() == b.Severity() && a.Message() == b.Message() &&
				a.Path() == b.Path() && a.SourceName() == b.SourceName() && slices.Equal(a.Details(), b.Details())
		}) {
			t.Errorf("BuilderFor(%q) = %v, ValidateOne = %v", name, err, want)
		}
	}
}
