package cypher

import (
	"fmt"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/schematest"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/schema"
)

// defenseModel is a schema every public entry point accepts. Its annotations
// are borrowed below and paired with properties they do not name, a pairing no
// schema an entry point returns holds, so only these tests reach the re-checks.
func defenseModel(t *testing.T) (schema.Schema, schema.Type) {
	t.Helper()
	s, err := schema.LoadString(t.Context(), `schema "defense"

type Entity {
	id String primary
	title String required @index @fulltext
	tags List<String> required
	count Integer required
	embedding Vector[3] required @vector(cosine)
	flat Vector[3] required
}
`, "defense.yammm")
	if err != nil {
		t.Fatalf("defense model must build cleanly: %v", err)
	}
	typ, ok := s.Type("Entity")
	if !ok {
		t.Fatal("Entity missing from the defense model")
	}
	return s, typ
}

func annotationOn(t *testing.T, typ schema.Type, prop, name string) (schema.Property, schema.Annotation) {
	t.Helper()
	p, ok := typ.Property(prop)
	if !ok {
		t.Fatalf("property %q missing", prop)
	}
	ann, ok := p.Annotation(name)
	if !ok {
		t.Fatalf("property %q carries no @%s", prop, name)
	}
	return p, ann
}

func propertyOn(t *testing.T, typ schema.Type, name string) schema.Property {
	t.Helper()
	p, ok := typ.Property(name)
	if !ok {
		t.Fatalf("property %q missing", name)
	}
	return p
}

// The three index-target re-checks are unreachable through any public entry
// point — [schema] proves that by exhaustion — so they are driven directly.
// Without this, deleting any of them leaves the suite green while the generator
// silently emits DDL the DSL's own rule forbids.
func TestIndexTargetDefense_RejectsTargetsTheLoaderWouldHaveRejected(t *testing.T) {
	t.Parallel()
	s, typ := defenseModel(t)
	_, indexAnn := annotationOn(t, typ, "title", "index")
	_, fulltextAnn := annotationOn(t, typ, "title", "fulltext")
	_, vectorAnn := annotationOn(t, typ, "embedding", "vector")

	t.Run("scalar target rejects a List", func(t *testing.T) {
		t.Parallel()
		collector := diag.NewCollector(0)
		ok := validScalarTarget(s, typ, propertyOn(t, typ, "tags"), indexAnn, collector, reportedTargets{})
		if ok {
			t.Error("validScalarTarget accepted a List — a range index over it is not emittable")
		}
		if !collector.Result().HasCode(E_NEO4J_INVALID_INDEX_TARGET) {
			t.Errorf("want %s, got: %v", E_NEO4J_INVALID_INDEX_TARGET, collector.Result())
		}
	})

	t.Run("fulltext target rejects a non-text property", func(t *testing.T) {
		t.Parallel()
		collector := diag.NewCollector(0)
		ok := validFulltextTarget(s, typ, propertyOn(t, typ, "count"), fulltextAnn, collector, reportedTargets{})
		if ok {
			t.Error("validFulltextTarget accepted an Integer — a fulltext index over it is not emittable")
		}
		if !collector.Result().HasCode(E_NEO4J_INVALID_INDEX_TARGET) {
			t.Errorf("want %s, got: %v", E_NEO4J_INVALID_INDEX_TARGET, collector.Result())
		}
	})

	t.Run("vector target rejects a non-Vector property", func(t *testing.T) {
		t.Parallel()
		collector := diag.NewCollector(0)
		// A valid dimension, so only the not-a-Vector guard can fire: a zero
		// one is caught by the guard after it and the branch stays unpinned.
		ok := validVectorTarget(s, typ, propertyOn(t, typ, "title"), vectorAnn,
			vectorOf(t, 3), false, collector, reportedTargets{})
		if ok {
			t.Error("validVectorTarget accepted a String — the declared ANN index would be dropped silently")
		}
		if !collector.Result().HasCode(E_NEO4J_INVALID_INDEX_TARGET) {
			t.Errorf("want %s, got: %v", E_NEO4J_INVALID_INDEX_TARGET, collector.Result())
		}
		if !strings.Contains(collector.Result().String(), "not a Vector") {
			t.Errorf("the diagnostic does not name the reason: %v", collector.Result())
		}
	})

	t.Run("vector target rejects a dimension outside 1 to the bound", func(t *testing.T) {
		t.Parallel()
		for d, c := range map[int]schema.VectorConstraint{0: {}, parse.MaxIndexedVectorDimensions + 1: vectorOf(t, parse.MaxIndexedVectorDimensions+1)} {
			collector := diag.NewCollector(0)
			ok := validVectorTarget(s, typ, propertyOn(t, typ, "flat"), vectorAnn,
				c, true, collector, reportedTargets{})
			if ok {
				t.Errorf("validVectorTarget accepted dimension %d — Neo4j aborts the DDL apply on it", d)
			}
			if !collector.Result().HasCode(E_NEO4J_INVALID_INDEX_TARGET) {
				t.Errorf("dimension %d: want %s, got: %v", d, E_NEO4J_INVALID_INDEX_TARGET, collector.Result())
			}
		}
	})

	t.Run("each accepts the target it is meant to", func(t *testing.T) {
		t.Parallel()
		collector := diag.NewCollector(0)
		if !validScalarTarget(s, typ, propertyOn(t, typ, "title"), indexAnn, collector, reportedTargets{}) {
			t.Error("validScalarTarget rejected a String")
		}
		if !validFulltextTarget(s, typ, propertyOn(t, typ, "title"), fulltextAnn, collector, reportedTargets{}) {
			t.Error("validFulltextTarget rejected a String")
		}
		if !validVectorTarget(s, typ, propertyOn(t, typ, "embedding"), vectorAnn,
			vectorOf(t, 3), true, collector, reportedTargets{}) {
			t.Error("validVectorTarget rejected a 3-dimensional Vector")
		}
		if !validVectorTarget(s, typ, propertyOn(t, typ, "embedding"), vectorAnn,
			vectorOf(t, parse.MaxIndexedVectorDimensions), true, collector, reportedTargets{}) {
			t.Errorf("validVectorTarget rejected a %d-dimensional Vector, the bound Neo4j accepts", parse.MaxIndexedVectorDimensions)
		}
		if collector.Err() != nil {
			t.Errorf("valid targets drew diagnostics: %v", collector.Result())
		}
	})
}

func TestTargetScope_AnUnknownPropertyNamesTheAnnotatedType(t *testing.T) {
	t.Parallel()
	s, book := defenseModel(t)
	if got := targetScope(s, book, schema.Property{}); got != (targetSubject{TypeName: "Entity"}) {
		t.Errorf("targetScope = %+v", got)
	}
}

// importedModel loads Book, which inherits every property from the imported
// lib.Base, and returns the schema, Book and lib.Base.
func importedModel(t *testing.T) (schema.Schema, schema.Type, schema.Type) {
	t.Helper()
	s, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		"main.yammm": []byte(`schema "main"
import "./lib.yammm" as lib

type Book extends lib.Base { id String primary }
`),
		"lib.yammm": []byte(`schema "lib"

abstract type Base {
	title String @index @fulltext
	tags List<String>
	count Integer
	embedding Vector[3] @vector(cosine)
}
`),
	}, "main.yammm", schema.WithModuleRoot(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	book, _ := s.Type("Book")
	base, ok := s.ResolveTypeName("lib.Base")
	if !ok {
		t.Fatal("lib.Base does not resolve")
	}
	return s, book, base
}

// A type is reported as the reading schema spells it: an imported annotated
// type, and the imported type that declares an inherited property.
func TestTargetScope_NamesATypeAsTheSchemaReadsIt(t *testing.T) {
	t.Parallel()
	s, book, base := importedModel(t)
	if got := targetScope(s, base, schema.Property{}); got != (targetSubject{TypeName: "lib.Base"}) {
		t.Errorf("targetScope(lib.Base, no property) = %+v, want lib.Base", got)
	}
	if got := targetScope(s, book, propertyOn(t, book, "title")); got != (targetSubject{TypeName: "lib.Base"}) {
		t.Errorf("targetScope(Book, title) = %+v, want lib.Base", got)
	}
}

// Each re-check names an inherited property's declaring type as the reading
// schema spells it.
func TestIndexTargetDefense_NamesTheDeclaringTypeAsTheSchemaReadsIt(t *testing.T) {
	t.Parallel()
	s, book, _ := importedModel(t)
	_, indexAnn := annotationOn(t, book, "title", "index")
	_, fulltextAnn := annotationOn(t, book, "title", "fulltext")
	_, vectorAnn := annotationOn(t, book, "embedding", "vector")
	checks := map[string]func(*diag.Collector) bool{
		"scalar": func(c *diag.Collector) bool {
			return validScalarTarget(s, book, propertyOn(t, book, "tags"), indexAnn, c, reportedTargets{})
		},
		"fulltext": func(c *diag.Collector) bool {
			return validFulltextTarget(s, book, propertyOn(t, book, "count"), fulltextAnn, c, reportedTargets{})
		},
		"vector": func(c *diag.Collector) bool {
			return validVectorTarget(s, book, propertyOn(t, book, "title"), vectorAnn,
				vectorOf(t, 3), false, c, reportedTargets{})
		},
	}
	for name, check := range checks {
		collector := diag.NewCollector(0)
		if check(collector) {
			t.Errorf("%s: the re-check accepted a target it refuses", name)
			continue
		}
		var typeNames []string
		for issue := range collector.Result().Issues() {
			for _, d := range issue.Details() {
				if d.Key == diag.DetailKeyTypeName {
					typeNames = append(typeNames, d.Value)
				}
			}
		}
		if len(typeNames) != 1 || typeNames[0] != "lib.Base" {
			t.Errorf("%s: type names = %q, want [lib.Base]", name, typeNames)
		}
	}
}

// vectorOf returns the constraint the DSL declares as Vector[d].
func vectorOf(tb testing.TB, d int) schema.VectorConstraint {
	tb.Helper()
	c, ok := schematest.Constraint(tb, fmt.Sprintf("Vector[%d]", d)).(schema.VectorConstraint)
	if !ok {
		tb.Fatalf("Vector[%d] is not a VectorConstraint", d)
	}
	return c
}
