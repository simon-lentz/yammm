package cypher

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

// relationshipStatements returns the relationship statements c emits for relationships.yammm, beside every
// issue the call drew.
func relationshipStatements(t *testing.T, c Config) ([]string, diag.Result) {
	t.Helper()
	constraints, result := diagtest.Capture(t, func(warn func(diag.Issue)) ([]Constraint, error) {
		return c.Constraints(loadSchema(t, "relationships.yammm"), WithWarnings(warn))
	})
	if err := diagtest.Err(result); err != nil {
		t.Fatalf("Constraints: %v", err)
	}
	var stmts []string
	lastNode, firstRel := -1, len(constraints)
	for i, con := range constraints {
		if entityOf(con.Kind) == "RELATIONSHIP" {
			stmts = append(stmts, con.Statement)
			firstRel = min(firstRel, i)
			continue
		}
		lastNode = i
	}
	if lastNode > firstRel {
		t.Errorf("a node constraint at %d follows a relationship constraint at %d", lastNode, firstRel)
	}
	return stmts, result
}

func detailOf(issue diag.Issue, key string) string {
	for _, d := range issue.Details() {
		if d.Key == key {
			return d.Value
		}
	}
	return ""
}

// A NOT NULL follows only where every relation that writes the type requires the property.
func TestConstraints_RelationshipConstraintsReadEveryDeclaration(t *testing.T) {
	t.Parallel()
	since := "CREATE CONSTRAINT `EMPLOYS_since_rel_not_null` IF NOT EXISTS FOR ()-[r:`EMPLOYS`]-() REQUIRE r.`since` IS NOT NULL"
	sinceType := "CREATE CONSTRAINT `EMPLOYS_since_rel_type` IF NOT EXISTS FOR ()-[r:`EMPLOYS`]-() REQUIRE r.`since` IS :: DATE"
	titleType := "CREATE CONSTRAINT `EMPLOYS_title_rel_type` IF NOT EXISTS FOR ()-[r:`EMPLOYS`]-() REQUIRE r.`title` IS :: STRING"
	amount := "CREATE CONSTRAINT `FUNDS_amount_rel_not_null` IF NOT EXISTS FOR ()-[r:`FUNDS`]-() REQUIRE r.`amount` IS NOT NULL"
	amountType := "CREATE CONSTRAINT `FUNDS_amount_rel_type` IF NOT EXISTS FOR ()-[r:`FUNDS`]-() REQUIRE r.`amount` IS :: INTEGER"
	for _, tc := range []struct {
		name string
		c    Config
		want []string
	}{
		{"all properties", Config{}, []string{since, sinceType, titleType, amount, amountType}},
		{"required properties", Config{TypeConstraints: RequiredProperties}, []string{since, sinceType, amount, amountType}},
		{"no properties", Config{TypeConstraints: NoProperties}, []string{since, amount}},
		{"community", Config{Edition: Community}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, _ := relationshipStatements(t, tc.c)
			if !slices.Equal(got, tc.want) {
				t.Errorf("relationship statements:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
		})
	}
}

// One declaration requires title and the other holds it optional, so an edge of the second can lack it.
func TestConstraints_ARequirednessDisagreementIsNamed(t *testing.T) {
	t.Parallel()
	_, result := relationshipStatements(t, Config{})
	var omitted []diag.Issue
	for issue := range result.Issues() {
		if issue.Code() == W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED {
			omitted = append(omitted, issue)
		}
	}
	if len(omitted) != 1 {
		t.Fatalf("got %d %s, want 1: %v", len(omitted), W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED, result)
	}
	w := omitted[0]
	if w.Severity() != diag.Warning {
		t.Errorf("severity %v, want Warning", w.Severity())
	}
	if !strings.Contains(w.Message(), `the relation EMPLOYS declared on type "Company" holds it optional`) {
		t.Errorf("message %q does not name the optional declaration", w.Message())
	}
	if rel := detailOf(w, diag.DetailKeyRelation); rel != "EMPLOYS" {
		t.Errorf("relation detail %q, want EMPLOYS", rel)
	}
	if prop := detailOf(w, diag.DetailKeyProperty); prop != "title" {
		t.Errorf("property detail %q, want title", prop)
	}
	related := w.Related()
	if w.Span().IsZero() || len(related) != 1 || related[0].Span.IsZero() || related[0].Span == w.Span() {
		t.Errorf("span %v and related %v: want the optional declaration and the required one", w.Span(), related)
	}
}

func TestConstraints_ARelationWithoutThePropertyOmitsTheNotNull(t *testing.T) {
	t.Parallel()
	s := loadSource(t, `schema "s"

type P { id String primary }

type A {
	id String primary
	--> KNOWS (_:many) P { since Date required }
}

type B {
	id String primary
	--> KNOWS (_:many) P
}
`)
	constraints, result := diagtest.Capture(t, func(warn func(diag.Issue)) ([]Constraint, error) {
		return Config{}.Constraints(s, WithWarnings(warn))
	})
	if err := diagtest.Err(result); err != nil {
		t.Fatalf("Constraints: %v", err)
	}
	var names []string
	for _, c := range constraints {
		if entityOf(c.Kind) == "RELATIONSHIP" {
			names = append(names, c.Name)
		}
	}
	if want := []string{"KNOWS_since_rel_type"}; !slices.Equal(names, want) {
		t.Errorf("relationship constraints %v, want %v", names, want)
	}
	if got := countCode(result, W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED); got != 1 {
		t.Errorf("got %d %s, want 1", got, W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED)
	}
	for issue := range result.Issues() {
		if issue.Code() == W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED && !strings.Contains(issue.Message(), `declared on type "B" does not declare it`) {
			t.Errorf("message %q does not name the relation without the property", issue.Message())
		}
	}
}

func TestConstraints_AnEdgePropertyOfTwoTypesTakesTheirUnion(t *testing.T) {
	t.Parallel()
	s := loadSource(t, `schema "s"

type P { id String primary }

type A {
	id String primary
	--> RATES (_:many) P { score Integer required }
}

type B {
	id String primary
	--> RATES (_:many) P { score Float required }
}
`)
	notNull := "CREATE CONSTRAINT `RATES_score_rel_not_null` IF NOT EXISTS FOR ()-[r:`RATES`]-() REQUIRE r.`score` IS NOT NULL"
	union := "CREATE CONSTRAINT `RATES_score_rel_type` IF NOT EXISTS FOR ()-[r:`RATES`]-() REQUIRE r.`score` IS :: INTEGER | FLOAT"
	for _, tc := range []struct {
		name string
		c    Config
		want []string
	}{
		{"all properties", Config{}, []string{notNull, union}},
		{"required properties", Config{TypeConstraints: RequiredProperties}, []string{notNull, union}},
		{"no properties", Config{TypeConstraints: NoProperties}, []string{notNull}},
		{"community", Config{Edition: Community}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			constraints, result := diagtest.Capture(t, func(warn func(diag.Issue)) ([]Constraint, error) {
				return tc.c.Constraints(s, WithWarnings(warn))
			})
			if err := diagtest.Err(result); err != nil {
				t.Fatalf("Constraints: %v", err)
			}
			var got []string
			for _, con := range constraints {
				if entityOf(con.Kind) == "RELATIONSHIP" {
					got = append(got, con.Statement)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("relationship statements:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
		})
	}
}

// The server reads a union back in its own order, whatever order the relations declare it in.
func TestConstraints_AUnionFollowsTheServersOrder(t *testing.T) {
	t.Parallel()
	var src strings.Builder
	src.WriteString("schema \"s\"\n\ntype P { id String primary }\n")
	for i, typ := range []string{"Timestamp", "Date", "Float", "Integer", "Pattern[\"^a\"]", "Enum[\"x\", \"y\"]", "UUID", "String", "Boolean"} {
		fmt.Fprintf(&src, "\ntype W%d {\n\tid String primary\n\t--> HOLDS (_:many) P { v %s required }\n}\n", i, typ)
	}
	constraints, err := Config{}.Constraints(loadSource(t, src.String()))
	if err != nil {
		t.Fatalf("Constraints: %v", err)
	}
	var got []string
	for _, con := range constraints {
		if con.Kind == ConstraintRelationshipType {
			got = append(got, con.TypeExpr)
		}
	}
	if want := []string{"BOOLEAN | STRING | INTEGER | FLOAT | DATE | ZONED DATETIME"}; !slices.Equal(got, want) {
		t.Errorf("type expressions %q, want %q", got, want)
	}
}

// Both are STRING in the database.
func TestConstraints_AnEnumAndAStringAgree(t *testing.T) {
	t.Parallel()
	got, _ := relationshipStatements(t, Config{})
	if !slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, "r.`title` IS :: STRING") }) {
		t.Errorf("no STRING type constraint for title, declared String and Enum: %v", got)
	}
}

func TestConstraints_CommunityCountsTheRelationshipKinds(t *testing.T) {
	t.Parallel()
	_, result := relationshipStatements(t, Config{Edition: Community})
	msg := editionOmissionMessage(t, result)
	for _, want := range []string{"2 relationship NOT NULL", "3 relationship PROPERTY_TYPE"} {
		if !strings.Contains(msg, want) {
			t.Errorf("edition warning %q does not count %q", msg, want)
		}
	}
}

func TestConstraintKind_RelationshipKindsNameTheirRemoteType(t *testing.T) {
	t.Parallel()
	for k, want := range map[ConstraintKind]string{
		ConstraintRelationshipNotNull: "RELATIONSHIP_PROPERTY_EXISTENCE",
		ConstraintRelationshipType:    "RELATIONSHIP_PROPERTY_TYPE",
	} {
		if got := k.String(); got != want {
			t.Errorf("%d.String() = %q, want %q", int(k), got, want)
		}
	}
}

func lineCol(span location.Span) string {
	return fmt.Sprintf("%d:%d", span.Start.Line, span.Start.Column)
}

// threeWriters declares since on KNOWS in A, B and D, each as its argument gives it.
func threeWriters(a, b, d string) string {
	return `schema "s"

type P { id String primary }

type A {
	id String primary
	--> KNOWS (_:many) P { since ` + a + ` }
}

type B {
	id String primary
	--> KNOWS (_:many) P { since ` + b + ` }
}

type D {
	id String primary
	--> KNOWS (_:many) P { since ` + d + ` }
}
`
}

// RequiredProperties reads requiredness over the whole relationship type, so no type constraint follows a NOT
// NULL the type does not hold.
func TestConstraints_TheOmissionWarningPointsAtBothDeclarations(t *testing.T) {
	t.Parallel()
	s := loadSource(t, threeWriters("Date required", "Date", "Date required"))
	constraints, result := diagtest.Capture(t, func(warn func(diag.Issue)) ([]Constraint, error) {
		return Config{TypeConstraints: RequiredProperties}.Constraints(s, WithWarnings(warn))
	})
	if err := diagtest.Err(result); err != nil {
		t.Fatalf("Constraints: %v", err)
	}
	for _, c := range constraints {
		if entityOf(c.Kind) == "RELATIONSHIP" {
			t.Errorf("emitted %s; since is required on no edge of B", c.Name)
		}
	}
	var omitted []diag.Issue
	for issue := range result.Issues() {
		if issue.Code() == W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED {
			omitted = append(omitted, issue)
		}
	}
	if len(omitted) != 1 {
		t.Fatalf("got %d %s, want 1: %v", len(omitted), W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED, result)
	}
	w := omitted[0]
	if got := lineCol(w.Span()); got != "12:25" {
		t.Errorf("warning at %s, want 12:25, B's declaration of since", got)
	}
	if related := w.Related(); len(related) != 1 || lineCol(related[0].Span) != "7:25" {
		t.Errorf("related %v, want 7:25, A's declaration of since", related)
	}
}

func TestConstraints_AUnionKeepsTheOmissionWarning(t *testing.T) {
	t.Parallel()
	s := loadSource(t, threeWriters("Date required", "String", "Integer required"))
	constraints, result := diagtest.Capture(t, func(warn func(diag.Issue)) ([]Constraint, error) {
		return Config{}.Constraints(s, WithWarnings(warn))
	})
	if err := diagtest.Err(result); err != nil {
		t.Fatalf("Constraints: %v", err)
	}
	var got []string
	for _, c := range constraints {
		if entityOf(c.Kind) == "RELATIONSHIP" {
			got = append(got, c.Statement)
		}
	}
	want := []string{"CREATE CONSTRAINT `KNOWS_since_rel_type` IF NOT EXISTS FOR ()-[r:`KNOWS`]-() REQUIRE r.`since` IS :: STRING | INTEGER | DATE"}
	if !slices.Equal(got, want) {
		t.Errorf("relationship statements %q, want %q", got, want)
	}
	if n := countCode(result, W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED); n != 1 {
		t.Errorf("got %d %s, want 1: %v", n, W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED, result)
	}
}

func TestConstraints_TheOmissionWarningNamesAnImportedOwnerAsTheSchemaReadsIt(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./lib.yammm" as lib

type A extends lib.Base { id String primary }

type B {
	id String primary
	--> KNOWS (_:many) lib.P { since Date required }
}
`),
		"lib.yammm": []byte(`schema "lib"

type P { id String primary }

abstract type Base { --> KNOWS (_:many) P }
`),
	}, "main.yammm", schema.WithModuleRoot(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	_, result := diagtest.Capture(t, func(warn func(diag.Issue)) ([]Constraint, error) {
		return Config{}.Constraints(s, WithWarnings(warn))
	})
	var messages []string
	for issue := range result.Issues() {
		if issue.Code() == W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED {
			messages = append(messages, issue.Message())
		}
	}
	if len(messages) != 1 || !strings.Contains(messages[0], `declared on type "lib.Base" does not declare it`) {
		t.Errorf("%s messages = %q, want one naming lib.Base", W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED, messages)
	}
}
