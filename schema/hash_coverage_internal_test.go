package schema

import (
	"reflect"
	"testing"
)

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

	rt := reflect.TypeFor[typeState]()
	for f := range rt.Fields() {
		if _, ok := classified[f.Name]; !ok {
			t.Errorf("Type field %q is not classified for StructuralHash — decide hashed or excluded, and record it here", f.Name)
		}
	}
	for name := range classified {
		if _, ok := rt.FieldByName(name); !ok {
			t.Errorf("classified field %q no longer exists on Type; delete its row", name)
		}
	}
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

	rt := reflect.TypeFor[schemaState]()
	for f := range rt.Fields() {
		if _, ok := classified[f.Name]; !ok {
			t.Errorf("Schema field %q is not classified for StructuralHash — decide hashed or excluded, and record it here", f.Name)
		}
	}
	for name := range classified {
		if _, ok := rt.FieldByName(name); !ok {
			t.Errorf("classified field %q no longer exists on Schema; delete its row", name)
		}
	}
}
