package completion

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/lsp/internal/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/internal/docstate"
	"github.com/simon-lentz/yammm/internal/lsp/internal/testutil"
	"github.com/simon-lentz/yammm/internal/typekind"
	"github.com/simon-lentz/yammm/schema"
)

// A relation's target position is after its name, with or without a
// multiplicity, and DetectContext names the arrow's kind and the declaring
// type.
func TestDetectContext_ATargetAfterTheNameWithOrWithoutMultiplicity(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		line     string
		want     Context
		relation typekind.Relation
	}{
		{"\t--> WORKS_AT ", RelationTarget, typekind.Association},
		{"\t--> WORKS_AT Co", RelationTarget, typekind.Association},
		{"\t*-> WHEELS (many) ", RelationTarget, typekind.Composition},
		{"\t*-> WHEELS (many) Wh", RelationTarget, typekind.Composition},
		{"\t--> WORKS_AT (one:", TypeBody, 0},
		{"\t--> WORKS_AT Company ", TypeBody, 0},
		{"\t-->", TypeBody, 0},
		{"\t--> WORKS_AT (one) Company ", TypeBody, 0},
		{"\t--> WORKS_AT (one) Company Other", TypeBody, 0},
		{"\t--> WORKS_AT(one", TypeBody, 0},
		{"\t--> (one) ", TypeBody, 0},
		{"\t--> WORKS_A", TypeBody, 0},
		{"\t--> WORKS_ATà", TypeBody, 0},
		{"\t--> WORKS_AT Coà", RelationTarget, typekind.Association},
	} {
		text := "part type Wheel {\n\tid String primary\n}\n\ntype Car {\n" + row.line
		lines := strings.Split(text, "\n")
		got, site := DetectContext(textToDoc(text), len(lines)-1, len(row.line))
		if got != row.want || site.relation != row.relation {
			t.Errorf("DetectContext(%q) = (%v, relation %d), want (%v, relation %d)", row.line, got, site.relation, row.want, row.relation)
		}
		if row.want == RelationTarget && (site.declaring != "Car" || site.declaringKind != typekind.Concrete) {
			t.Errorf("DetectContext(%q) declares (%q, %d), want the concrete type Car", row.line, site.declaring, site.declaringKind)
		}
	}
}

// Completion offers in each type position only what the load accepts there:
// an extends clause the kinds the declaring type may extend, without the type
// itself or a type below it; an association a concrete target; a composition
// a part target; and an association in a part type nothing.
func TestComplete_OffersOnlyWhatTheLoadAccepts(t *testing.T) {
	t.Parallel()
	const base = "schema \"s\"\n\n" +
		"abstract type Named {\n\tname String\n}\n\n" +
		"type Person extends Named {\n\tid String primary\n}\n\n" +
		"type Employee extends Person {\n\tbadge String\n}\n\n" +
		"part type Wheel {\n\tid String primary\n}\n\n" +
		"part type Rim extends Wheel {\n\tsize Integer\n}\n"
	path := filepath.Join(t.TempDir(), "s.yammm")
	snap, err := testutil.AnalyzePaths(t.Context(), t, analysis.NewAnalyzer(nil), path, map[string][]byte{path: []byte(base)}, filepath.Dir(path), true)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Schema.IsZero() {
		t.Fatalf("the fixture does not load: %v", snap.Result)
	}
	for _, row := range []struct {
		name, edit string
		want       []string
	}{
		{"a concrete type's supertypes", "type Person extends Named, ", []string{"Named"}},
		{"a new concrete type's supertypes", "type Car extends ", []string{"Employee", "Named", "Person"}},
		{"a part type's supertypes", "part type Rim extends ", []string{"Named", "Wheel"}},
		{"an abstract type's supertypes", "abstract type Thing extends ", []string{"Named"}},
		{"an association's targets", "type Car {\n\t--> OWNER (one) ", []string{"Employee", "Person"}},
		{"an association's targets with no multiplicity", "type Car {\n\t--> OWNER ", []string{"Employee", "Person"}},
		{"a composition's targets", "type Car {\n\t*-> WHEELS (many) ", []string{"Rim", "Wheel"}},
		{"an association in a part type", "part type Hub {\n\t--> MAKER ", nil},
		{"a part type's supertypes after a doc comment", "/* d */ part type Rim extends ", []string{"Named", "Wheel"}},
		{"a part type's supertypes after a doc comment's end", "/* d\n e */ part type Rim extends ", []string{"Named", "Wheel"}},
		{"an abstract type's supertypes after a doc comment", "/* d */ abstract type Thing extends ", []string{"Named"}},
		{"an association in a part type after a doc comment", "/* d */ part type Hub {\n\t--> MAKER ", nil},
		{"an association's targets after a doc comment", "/* d */ type Car {\n\t--> OWNER ", []string{"Employee", "Person"}},
		{"a head after another declaration on its line", "part type Hub { size Integer } type Car {\n\t--> OWNER ", []string{"Employee", "Person"}},
		{"a property named type in a part type", "part type Hub {\n\ttype String\n\t--> MAKER ", nil},
		{"a brace in a comment above the head", "// {\npart type Hub {\n\t--> MAKER ", nil},
		{"no head above an extends clause", "extends ", []string{"Employee", "Named", "Person", "Rim", "Wheel"}},
	} {
		text := base + "\n" + row.edit
		lines := strings.Split(text, "\n")
		doc := &docstate.Snapshot{URI: snap.EntryURI, Version: 2, Text: text}
		items := Complete(snap, doc, len(lines)-1, len(lines[len(lines)-1]), testutil.DiscardLogger())
		var got []string
		for _, it := range items {
			got = append(got, it.Label)
		}
		slices.Sort(got)
		if !slices.Equal(got, row.want) {
			t.Errorf("%s: offered %v, want %v", row.name, got, row.want)
		}
	}
}

func everyType(schema.Type) bool { return true }

// An imported type is offered by the kind rules as a local one is: an
// association's target is concrete, and a supertype of a concrete type is no
// part type.
func TestComplete_AnImportedTypeIsOfferedByTheKindRules(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	parts := filepath.Join(dir, "parts.yammm")
	main := filepath.Join(dir, "main.yammm")
	base := "schema \"m\"\n\nimport \"./parts\" as p\n\ntype Person {\n\tid String primary\n}\n"
	overlays := map[string][]byte{
		parts: []byte("schema \"parts\"\n\npart type Bolt {\n\tid String primary\n}\n\nabstract type Thing {\n\tname String\n}\n\ntype Maker {\n\tid String primary\n}\n"),
		main:  []byte(base),
	}
	snap, err := testutil.AnalyzePaths(t.Context(), t, analysis.NewAnalyzer(nil), main, overlays, dir, true)
	if err != nil || snap.Schema.IsZero() {
		t.Fatalf("the fixture does not load: %v %v", err, snap.Result)
	}
	for _, row := range []struct {
		name, edit string
		want       []string
	}{
		{"an association's targets", "type Car {\n\t--> OWNER ", []string{"Person", "p.Maker"}},
		{"a concrete type's supertypes", "type Car extends ", []string{"Person", "p.Maker", "p.Thing"}},
		{"a part type's supertypes", "part type Nut extends ", []string{"p.Bolt", "p.Thing"}},
	} {
		text := base + "\n" + row.edit
		lines := strings.Split(text, "\n")
		doc := &docstate.Snapshot{URI: snap.EntryURI, Version: 2, Text: text}
		var got []string
		for _, it := range Complete(snap, doc, len(lines)-1, len(lines[len(lines)-1]), testutil.DiscardLogger()) {
			got = append(got, it.Label)
		}
		slices.Sort(got)
		if !slices.Equal(got, row.want) {
			t.Errorf("%s: offered %v, want %v", row.name, got, row.want)
		}
	}
}
