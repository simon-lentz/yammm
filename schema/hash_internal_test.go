package schema

import (
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
)

// assertClassified checks that classified holds one row for each field of rt.
func assertClassified(t *testing.T, rt reflect.Type, classified map[string]string) {
	t.Helper()
	var fields []string
	for f := range rt.Fields() {
		fields = append(fields, f.Name)
	}
	assert.ElementsMatch(t, fields, slices.Collect(maps.Keys(classified)),
		"%s: each field takes a row that says whether StructuralHash reads it, and a removed field loses its row", rt.Name())
}

// A new field must take a row here, or the hash silently under-covers the rules that decide validity.
func TestStructuralHash_TypeFieldCoverage(t *testing.T) {
	t.Parallel()

	classified := map[string]string{
		"name":            "hashed via ID().Name()",
		"isAbstract":      "hashed: decides E_ABSTRACT_TYPE",
		"isPart":          "hashed: decides part-at-root rejection",
		"allProperties":   "hashed via AllProperties (linearized)",
		"primaryKeys":     "hashed via PrimaryKeys",
		"allAssociations": "hashed via AllAssociations, edge properties included",
		"allCompositions": "hashed via AllCompositions",
		"allInvariants":   "hashed via AllInvariants, order-independent, name excluded",
		"superTypes":      "hashed via SuperTypes (extends rows)",

		"properties":    "subsumed by allProperties",
		"associations":  "subsumed by allAssociations",
		"compositions":  "subsumed by allCompositions",
		"invariants":    "subsumed by allInvariants",
		"inherits":      "subsumed by superTypes (linearized ancestors)",
		"extendsClause": "subsumed by superTypes (linearized ancestors)",

		"annotations":    "excluded: annotations configure DDL, never reject data",
		"allAnnotations": "excluded: annotations configure DDL, never reject data",
		"suppressedAnns": "excluded: annotation bookkeeping",

		"schemaName": "excluded: display form; the schema name hashes in the closure member's frame",
		"sourceID":   "excluded: a hashed path would split embedded:// and disk loads",
		"span":       "excluded: source location",
		"nameSpan":   "excluded: source location",
		"lostMember": "excluded: a schema whose body lost a member does not load",
		"doc":        "excluded: documentation",

		"subTypes":   "excluded: derived from the subtypes' own extends rows",
		"propByName": "excluded: lookup index over allProperties",
		"relByName":  "excluded: lookup index over relations",
		"relByField": "excluded: lookup index over relations by field name",
		"sealed":     "excluded: lifecycle marker",
	}

	assertClassified(t, reflect.TypeFor[typeState](), classified)
}

// A new field must take a row here, as in [TestStructuralHash_TypeFieldCoverage].
func TestStructuralHash_SchemaFieldCoverage(t *testing.T) {
	t.Parallel()

	classified := map[string]string{
		"name":      "hashed: the member frame opens with the schema name",
		"types":     "hashed via Types(), each through hashType",
		"dataTypes": "hashed via DataTypes(), name and resolved constraint",

		"imports":     "excluded as declarations (alias and path never reject data); the imported schemas hash as closure members",
		"closure":     "drives the walk: every member frames, entry first, the rest by name",
		"closureOnce": "excluded: lifecycle marker for closure",
		"typeByID":    "excluded: lookup index over the closure's types",

		"sourceID":   "excluded: a hashed path would split embedded:// and disk loads",
		"span":       "excluded: source location",
		"doc":        "excluded: documentation",
		"sources":    "excluded: the load's source registry, not a rule",
		"moduleRoot": "excluded: load context",

		"typeByName":    "excluded: lookup index over types",
		"dataByName":    "excluded: lookup index over dataTypes",
		"importByAlias": "excluded: lookup index over imports",
		"sealed":        "excluded: lifecycle marker",
	}

	assertClassified(t, reflect.TypeFor[schemaState](), classified)
}

// A new field must take a row here, as in [TestStructuralHash_TypeFieldCoverage].
func TestStructuralHash_ConstraintFieldCoverage(t *testing.T) {
	t.Parallel()

	const refused = "excluded: a schema that holds a refused argument does not load"
	bounds := func(lo, hi string) map[string]string {
		return map[string]string{lo: "hashed", hi: "hashed", "hasMin": "hashed", "hasMax": "hashed", "refusal": refused}
	}
	list := bounds("minLen", "maxLen")
	list["element"] = "hashed"
	for _, row := range []struct {
		constraint Constraint
		classified map[string]string
	}{
		{StringConstraint{}, bounds("minLen", "maxLen")},
		{IntegerConstraint{}, bounds("min", "max")},
		{FloatConstraint{}, bounds("min", "max")},
		{BooleanConstraint{}, nil},
		{TimestampConstraint{}, nil},
		{DateConstraint{}, nil},
		{UUIDConstraint{}, nil},
		{EnumConstraint{}, map[string]string{"values": "hashed, order-independent", "lost": refused}},
		{PatternConstraint{}, map[string]string{"pattern": "hashed", "compiled": "excluded: the compiled form of pattern"}},
		{VectorConstraint{}, map[string]string{"dimension": "hashed", "refused": refused}},
		{ListConstraint{}, list},
		{AliasConstraint{}, map[string]string{"dataTypeName": "excluded: the constraint it names is what decides", "resolved": "hashed via ResolveAlias"}},
	} {
		assertClassified(t, reflect.TypeOf(row.constraint), row.classified)
	}
}
