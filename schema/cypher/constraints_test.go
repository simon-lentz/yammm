package cypher

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

// Absences matter: the abstract_types and inheritance goldens hold no statement for their abstract types.
func TestConstraints_StatementGolden(t *testing.T) {
	t.Parallel()
	fixtures := []string{
		"abstract_types", "aliases", "basic", "composite_pk", "enum_pattern",
		"inheritance", "list_properties", "multiple_types", "part_types",
	}
	for _, fixture := range fixtures {
		t.Run(fixture, func(t *testing.T) {
			t.Parallel()
			s := loadSchema(t, fixture+".yammm")
			stmts, result := constraintStatements(t, Config{}, s)
			if err := diagtest.Err(result); err != nil {
				t.Fatalf("Constraints(%s): %v", fixture, err)
			}
			yammmtest.Golden(t, "constraints_"+fixture, []byte(strings.Join(stmts, "\n")+"\n"))
		})
	}
}

func TestConstraints_NamedConstraints(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "basic.yammm")
	a := Config{}

	stmts, result := constraintStatements(t, a, s)
	if err := diagtest.Err(result); err != nil {
		t.Fatalf("Constraints failed: %v", err)
	}

	for _, stmt := range stmts {
		prefix := "CREATE CONSTRAINT "
		after := strings.TrimPrefix(stmt, prefix)
		if strings.HasPrefix(after, "IF NOT EXISTS") {
			t.Errorf("named constraint missing name: %s", stmt)
		}
	}

	assertContains(t, stmts, "CREATE CONSTRAINT `basic_test__Entity_id_unique` IF NOT EXISTS")
	assertContains(t, stmts, "CREATE CONSTRAINT `basic_test__Entity_id_not_null` IF NOT EXISTS")
	assertContains(t, stmts, "CREATE CONSTRAINT `basic_test__Entity_id_type` IF NOT EXISTS")
}

func TestConstraints_NodeKey(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "basic.yammm")
	a := Config{NodeKeys: true}

	stmts, result := constraintStatements(t, a, s)
	if err := diagtest.Err(result); err != nil {
		t.Fatalf("Constraints failed: %v", err)
	}

	assertContains(t, stmts, "REQUIRE n.`id` IS NODE KEY")
	assertNotContains(t, stmts, "IS UNIQUE")

	// NODE KEY implies NOT NULL.
	assertNotContains(t, stmts, "REQUIRE n.`id` IS NOT NULL")

	assertContains(t, stmts, "REQUIRE n.`name` IS NOT NULL")
}

func TestConstraints_NodeKeyComposite(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "composite_pk.yammm")
	a := Config{NodeKeys: true}

	stmts, result := constraintStatements(t, a, s)
	if err := diagtest.Err(result); err != nil {
		t.Fatalf("Constraints failed: %v", err)
	}

	assertContains(t, stmts, "REQUIRE (n.`schema_id`, n.`record_id`) IS NODE KEY")
	assertNotContains(t, stmts, "IS UNIQUE")

	assertNotContains(t, stmts, "REQUIRE n.`schema_id` IS NOT NULL")
	assertNotContains(t, stmts, "REQUIRE n.`record_id` IS NOT NULL")

	assertContains(t, stmts, "REQUIRE n.`name` IS NOT NULL")
}

func countCode(r diag.Result, code diag.Code) int {
	n := 0
	for issue := range r.Issues() {
		if issue.Code() == code {
			n++
		}
	}
	return n
}

// NODE KEY is Enterprise-only, so a Community emitter that chose it would lose the key to the edition filter.
func TestConstraints_NodeKeyCommunity_DegradesToUnique(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "basic.yammm")
	a := Config{NodeKeys: true, Edition: Community}

	stmts, result := constraintStatements(t, a, s)
	if err := diagtest.Err(result); err != nil {
		t.Fatalf("Constraints failed: %v", err)
	}

	assertContains(t, stmts, "REQUIRE n.`id` IS UNIQUE")
	assertNotContains(t, stmts, "IS NODE KEY")

	if len(stmts) != 1 {
		t.Errorf("expected exactly 1 constraint (UNIQUE), got %d: %v", len(stmts), stmts)
	}
}

func TestConstraints_NodeKeyCommunity_MatchesPlainCommunity(t *testing.T) {
	t.Parallel()
	for _, fixture := range []string{"basic", "composite_pk", "multiple_types", "inheritance"} {
		t.Run(fixture, func(t *testing.T) {
			t.Parallel()
			s := loadSchema(t, fixture+".yammm")

			withNodeKeys, r1 := constraintStatements(t, Config{NodeKeys: true, Edition: Community}, s)
			if err := diagtest.Err(r1); err != nil {
				t.Fatalf("Constraints(node-keys): %v", err)
			}
			plain, r2 := constraintStatements(t, Config{Edition: Community}, s)
			if err := diagtest.Err(r2); err != nil {
				t.Fatalf("Constraints(plain): %v", err)
			}

			if !slices.Equal(withNodeKeys, plain) {
				t.Errorf("Community output differs by node-keys flag:\n with: %v\n without: %v",
					withNodeKeys, plain)
			}
		})
	}
}

// The tuple form's suffix is built on a separate branch from the single-property form's.
func TestConstraints_NodeKeyCommunity_Composite(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "composite_pk.yammm")
	a := Config{NodeKeys: true, Edition: Community}

	stmts, result := constraintStatements(t, a, s)
	if err := diagtest.Err(result); err != nil {
		t.Fatalf("Constraints failed: %v", err)
	}

	assertContains(t, stmts, "REQUIRE (n.`schema_id`, n.`record_id`) IS UNIQUE")
	assertNotContains(t, stmts, "IS NODE KEY")
}

func TestConstraints_NodeKeyCommunity_WarnsOncePerCall(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "multiple_types.yammm")
	a := Config{NodeKeys: true, Edition: Community}

	_, result := constraintStatements(t, a, s)
	if err := diagtest.Err(result); err != nil {
		t.Fatalf("Constraints failed: %v", err)
	}

	if diagtest.Err(result) != nil {
		t.Errorf("degrade must not fail the call: %v", result)
	}
	if got := countCode(result, W_NEO4J_NODE_KEY_UNSUPPORTED); got != 1 {
		t.Errorf("expected exactly 1 %s, got %d", W_NEO4J_NODE_KEY_UNSUPPORTED, got)
	}

	// An Info would carry the code too, but HasWarnings would not see it.
	for issue := range result.Issues() {
		if issue.Code() != W_NEO4J_NODE_KEY_UNSUPPORTED {
			continue
		}
		if issue.Severity() != diag.Warning {
			t.Errorf("%s severity = %v, want %v", issue.Code(), issue.Severity(), diag.Warning)
		}
	}
	if !result.HasWarnings() {
		t.Error("result carries no warning; the degrade is invisible to severity-gated callers")
	}
}

// A primary key's NOT NULL is skipped only where a NODE KEY covers it. Only the list before the edition
// filter shows it, as the filter drops every NOT NULL on Community.
func TestConstraintsForType_CommunityNodeKeyKeepsPrimaryKeyNotNull(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "basic.yammm")
	a := Config{NodeKeys: true, Edition: Community}

	collector := diag.NewCollector(0)
	var unfiltered []Constraint
	for typ, label := range a.labels().LabeledTypes(s) {
		unfiltered = append(unfiltered, a.constraintsForType(s, typ, label, collector)...)
	}
	if unfiltered == nil {
		t.Fatal("no constraints emitted for basic.yammm")
	}

	var sawPKUnique, sawPKNotNull bool
	for _, c := range unfiltered {
		if !slices.Contains(c.Properties, "id") {
			continue
		}
		switch c.Kind {
		case ConstraintUnique:
			sawPKUnique = true
		case ConstraintNotNull:
			sawPKNotNull = true
		case ConstraintNodeKey:
			t.Errorf("Community emitted a NODE KEY pre-filter: %s", c.Statement)
		case ConstraintType:
		}
	}
	if !sawPKUnique {
		t.Error("no UNIQUE emitted for the primary key")
	}
	if !sawPKNotNull {
		t.Error("primary key's NOT NULL was skipped, but no NODE KEY was emitted to cover it")
	}
}

func TestConstraints_NodeKeyWarning_OnlyOnTheDegrade(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		c    Config
	}{
		{"enterprise with node-keys", Config{NodeKeys: true}},
		{"community without node-keys", Config{Edition: Community}},
		{"enterprise without node-keys", Config{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := loadSchema(t, "basic.yammm")

			_, result := diagtest.Capture(t, func(warn func(diag.Issue)) ([]Constraint, error) {
				return tc.c.Constraints(s, WithWarnings(warn))
			})
			if err := diagtest.Err(result); err != nil {
				t.Fatalf("Constraints failed: %v", err)
			}
			if result.HasCode(W_NEO4J_NODE_KEY_UNSUPPORTED) {
				t.Errorf("unexpected %s: %v", W_NEO4J_NODE_KEY_UNSUPPORTED, result)
			}
		})
	}
}

func TestConstraints_CommunityEdition(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "basic.yammm")
	a := Config{Edition: Community}

	stmts, result := constraintStatements(t, a, s)
	if err := diagtest.Err(result); err != nil {
		t.Fatalf("Constraints failed: %v", err)
	}

	for _, stmt := range stmts {
		if !strings.Contains(stmt, "IS UNIQUE") {
			t.Errorf("Community edition should only have UNIQUE, got: %s", stmt)
		}
	}
	if len(stmts) != 1 {
		t.Errorf("expected exactly 1 UNIQUE constraint, got %d", len(stmts))
	}
}

func TestConstraints_RequiredOnlyTypes(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "basic.yammm")
	a := Config{TypeConstraints: RequiredProperties}

	stmts, result := constraintStatements(t, a, s)
	if err := diagtest.Err(result); err != nil {
		t.Fatalf("Constraints failed: %v", err)
	}

	assertContains(t, stmts, "REQUIRE n.`id` IS :: STRING")
	assertContains(t, stmts, "REQUIRE n.`name` IS :: STRING")
	assertContains(t, stmts, "REQUIRE n.`count` IS :: INTEGER")
	assertContains(t, stmts, "REQUIRE n.`active` IS :: BOOLEAN")
	assertContains(t, stmts, "REQUIRE n.`created_at` IS :: ZONED DATETIME")

	assertNotContains(t, stmts, "REQUIRE n.`description` IS :: STRING")
	assertNotContains(t, stmts, "REQUIRE n.`score` IS :: FLOAT")
	assertNotContains(t, stmts, "REQUIRE n.`birth_date` IS :: DATE")
	assertNotContains(t, stmts, "REQUIRE n.`ref` IS :: STRING")
	assertNotContains(t, stmts, "REQUIRE n.`embedding` IS ::")
}

// A Vector and a List<Float> emit the same expression, so the option suppresses both or neither.
func TestConstraints_TypeConstraintsDisabled(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "list_properties.yammm")
	a := Config{TypeConstraints: NoProperties}

	stmts, result := constraintStatements(t, a, s)
	if err := diagtest.Err(result); err != nil {
		t.Fatalf("Constraints failed: %v", err)
	}

	for _, unwanted := range []string{
		"REQUIRE n.`tags` IS :: LIST<STRING NOT NULL>",
		"REQUIRE n.`id` IS :: STRING",
		"REQUIRE n.`name` IS :: STRING",
		"REQUIRE n.`active` IS :: BOOLEAN",
	} {
		assertNotContains(t, stmts, unwanted)
	}
	for _, stmt := range stmts {
		if strings.Contains(stmt, "IS ::") {
			t.Errorf("a property-type constraint survived the gate: %q", stmt)
		}
	}

	if len(stmts) == 0 {
		t.Error("every constraint was suppressed; the gate should reach type constraints alone")
	}
}

func TestConstraints_DeterministicOrder(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "multiple_types.yammm")
	a := Config{}

	stmts1, result := constraintStatements(t, a, s)
	if err := diagtest.Err(result); err != nil {
		t.Fatalf("first call failed: %v", err)
	}
	stmts2, result := constraintStatements(t, a, s)
	if err := diagtest.Err(result); err != nil {
		t.Fatalf("second call failed: %v", err)
	}

	if !slices.Equal(stmts1, stmts2) {
		t.Error("Constraints produced different output on second call")
	}
}

func TestConstraints_Golden(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "basic.yammm")

	constraints, genErr := Config{}.Constraints(s)
	if err := genErr; err != nil {
		t.Fatalf("Constraints failed: %v", err)
	}
	yammmtest.GoldenJSON(t, "constraints_structured_basic", constraints)
}

func assertContains(t *testing.T, stmts []string, substring string) {
	t.Helper()
	for _, stmt := range stmts {
		if strings.Contains(stmt, substring) {
			return
		}
	}
	t.Errorf("no statement contains %q\nstatements:\n%s", substring, strings.Join(stmts, "\n"))
}

func assertNotContains(t *testing.T, stmts []string, substring string) {
	t.Helper()
	for _, stmt := range stmts {
		if strings.Contains(stmt, substring) {
			t.Errorf("unexpected statement containing %q: %s", substring, stmt)
			return
		}
	}
}

// enterpriseKindCounts returns how many constraints of each kind the default configuration emits for s.
func enterpriseKindCounts(t *testing.T, s schema.Schema) map[ConstraintKind]int {
	t.Helper()
	constraints, genErr := Config{}.Constraints(s)
	if err := genErr; err != nil {
		t.Fatalf("Enterprise Constraints: %v", err)
	}
	counts := map[ConstraintKind]int{}
	for _, c := range constraints {
		counts[c.Kind]++
	}
	return counts
}

// editionOmissionMessage returns the one W_NEO4J_EDITION_CONSTRAINT_OMITTED message in result, failing when
// there is not exactly one.
func editionOmissionMessage(t *testing.T, result diag.Result) string {
	t.Helper()
	if got := countCode(result, W_NEO4J_EDITION_CONSTRAINT_OMITTED); got != 1 {
		t.Fatalf("expected exactly 1 %s, got %d: %s", W_NEO4J_EDITION_CONSTRAINT_OMITTED, got, result)
	}
	for issue := range result.Issues() {
		if issue.Code() == W_NEO4J_EDITION_CONSTRAINT_OMITTED {
			if issue.Severity() != diag.Warning {
				t.Errorf("%s severity = %v, want %v", issue.Code(), issue.Severity(), diag.Warning)
			}
			return issue.Message()
		}
	}
	return ""
}

func TestConstraints_EditionOmission_WarnsOncePerCallWithCounts(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "multiple_types.yammm")
	want := enterpriseKindCounts(t, s)
	if want[ConstraintNotNull] == 0 || want[ConstraintType] == 0 {
		t.Fatalf("fixture must drop both kinds under Community, Enterprise counts %v", want)
	}

	_, result := diagtest.Capture(t, func(warn func(diag.Issue)) ([]Constraint, error) {
		return Config{Edition: Community}.Constraints(s, WithWarnings(warn))
	})
	if diagtest.Err(result) != nil {
		t.Fatalf("omission must not fail the call: %v", result)
	}
	if !result.HasWarnings() {
		t.Error("result carries no warning; the omission is invisible to severity-gated callers")
	}
	msg := editionOmissionMessage(t, result)
	dropped := want[ConstraintNotNull] + want[ConstraintType]
	total := dropped + want[ConstraintUnique] + want[ConstraintNodeKey]
	for _, part := range []string{
		fmt.Sprintf("%d of %d", dropped, total),
		fmt.Sprintf("%d NOT NULL", want[ConstraintNotNull]),
		fmt.Sprintf("%d PROPERTY_TYPE", want[ConstraintType]),
	} {
		if !strings.Contains(msg, part) {
			t.Errorf("message %q does not carry %q", msg, part)
		}
	}
}

func TestConstraints_EditionOmission_OrderIsFixed(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "multiple_types.yammm")
	a := Config{Edition: Community}

	// A two-key map iterates in the wrong order about one time in eight, so one comparison would miss a
	// map-ordered rendering.
	var first string
	for i := range 64 {
		_, result := diagtest.Capture(t, func(warn func(diag.Issue)) ([]Constraint, error) {
			return a.Constraints(s, WithWarnings(warn))
		})
		msg := editionOmissionMessage(t, result)
		if i == 0 {
			first = msg
		}
		if msg != first {
			t.Fatalf("call %d rendered a different message:\n%s\n%s", i, first, msg)
		}
		if strings.Index(msg, "NOT NULL") > strings.Index(msg, "PROPERTY_TYPE") {
			t.Fatalf("kinds are not in declaration order: %s", msg)
		}
	}
}

// Every concrete type carries a primary key whose NOT NULL Community cannot hold, so only a schema with no
// emittable type drops nothing there.
func TestConstraints_EditionOmission_OnlyWhenSomethingIsDropped(t *testing.T) {
	t.Parallel()
	t.Run("enterprise", func(t *testing.T) {
		t.Parallel()
		_, result := diagtest.Capture(t, func(warn func(diag.Issue)) ([]Constraint, error) {
			return Config{}.Constraints(loadSchema(t, "multiple_types.yammm"), WithWarnings(warn))
		})
		if result.HasCode(W_NEO4J_EDITION_CONSTRAINT_OMITTED) {
			t.Errorf("Enterprise reported an omission: %s", result)
		}
	})
	t.Run("community with nothing emittable", func(t *testing.T) {
		t.Parallel()
		s, err := schema.LoadString(context.Background(),
			"schema \"empty\"\n\nabstract type Base {\n\tid String primary\n}\n", "empty.yammm")
		if err != nil {
			t.Fatalf("load: %v", err)
		}
		constraints, result := diagtest.Capture(t, func(warn func(diag.Issue)) ([]Constraint, error) {
			return Config{Edition: Community}.Constraints(s, WithWarnings(warn))
		})
		if len(constraints) != 0 {
			t.Fatalf("fixture emitted %d constraints, want none", len(constraints))
		}
		if result.HasCode(W_NEO4J_EDITION_CONSTRAINT_OMITTED) {
			t.Errorf("a call that dropped nothing reported an omission: %s", result)
		}
	})
}

func TestConstraints_EditionOmission_CoexistsWithNodeKeyWarning(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "multiple_types.yammm")
	_, result := diagtest.Capture(t, func(warn func(diag.Issue)) ([]Constraint, error) {
		return Config{NodeKeys: true, Edition: Community}.Constraints(s, WithWarnings(warn))
	})
	for _, code := range []diag.Code{W_NEO4J_NODE_KEY_UNSUPPORTED, W_NEO4J_EDITION_CONSTRAINT_OMITTED} {
		if got := countCode(result, code); got != 1 {
			t.Errorf("expected exactly 1 %s, got %d", code, got)
		}
	}
}

func TestConstraints_RequiredOnlyTypes_SkipsOptionalList(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "list_properties.yammm")

	stmts, result := constraintStatements(t, Config{TypeConstraints: RequiredProperties}, s)
	if err := diagtest.Err(result); err != nil {
		t.Fatalf("Constraints: %v", err)
	}

	for _, optional := range []string{"tags", "scores", "ratios", "flags", "times", "dates"} {
		assertNotContains(t, stmts, "REQUIRE n."+optional+" IS ::")
	}
	assertContains(t, stmts, "REQUIRE n.`name` IS :: STRING")
}

// docs/SPEC.md promises the rejection whatever the options, and RequiredProperties would skip this optional
// property.
func TestConstraints_NestedListRejectedEvenWhenSkippedForVolume(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "nested_list_optional.yammm")

	for _, tc := range []TypeConstraints{AllProperties, RequiredProperties, NoProperties} {
		_, err := Config{TypeConstraints: tc}.Constraints(s)
		if !errors.Is(err, E_NEO4J_UNSUPPORTED_TYPE) {
			t.Errorf("TypeConstraints %d: no %s for an optional List<List<Integer>>",
				tc, E_NEO4J_UNSUPPORTED_TYPE)
		}
	}
}

func TestConstraints_TheEntrySchemasTypesComeBeforeAnImports(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		"geo.yammm":    []byte("schema \"geo\"\n\nimport \"./common\" as common\n\ntype Region {\n\tid String primary\n}\n\ntype County {\n\tfips String primary\n\t--> IN_REGION (one) common.Region\n}\n"),
		"common.yammm": []byte("schema \"common\"\n\ntype Region {\n\tid String primary\n}\n"),
	}, "geo.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("."))
	if err != nil {
		t.Fatal(err)
	}
	constraints, cres := constraintStatements(t, Config{}, s)
	if diagtest.Err(cres) != nil {
		t.Fatal(cres)
	}
	entry := slices.IndexFunc(constraints, func(c string) bool { return strings.Contains(c, "geo__Region") })
	imported := slices.IndexFunc(constraints, func(c string) bool { return strings.Contains(c, "common__Region") })
	if entry < 0 || imported < 0 || entry > imported {
		t.Errorf("geo__Region at %d, common__Region at %d, want the entry first in %q", entry, imported, constraints)
	}
}
