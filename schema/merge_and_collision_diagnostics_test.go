package schema_test

import (
	"fmt"
	"iter"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

func issuesOfSource(t *testing.T, src string) []diag.Issue {
	t.Helper()
	_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadString(t.Context(), src, "m.yammm", schema.WithWarnings(warn))
	})
	return slices.Collect(res.Issues())
}

func TestLoad_ARedundantIndexNamesTheFirstEmitter(t *testing.T) {
	t.Parallel()
	issues := issuesOfSource(t, "schema \"i\"\n\nabstract type Base {\n\tid String primary @index\n}\n\ntype Zed extends Base {\n}\n\ntype Yak extends Base {\n}\n")
	if len(issues) != 1 || !strings.Contains(issues[0].Message(), `"Zed"`) {
		t.Errorf("issues = %v, want one naming Zed", issues)
	}
}

func TestLoad_AnInvariantOverAnUnknownTargetDrawsOnlyTheRootCause(t *testing.T) {
	t.Parallel()
	issues := issuesOfSource(t, "schema \"u\"\n\ntype K {\n\tid String primary\n\t*-> ONE (one) Missing\n\t! \"m\" ONE + 1 > 0\n}\n")
	if len(issues) != 1 || issues[0].Code() != diag.E_UNKNOWN_TYPE {
		t.Errorf("issues = %v, want E_UNKNOWN_TYPE alone", issues)
	}
}

// A walk that visits a shared import once per route takes 2^depth steps, so at this depth a regression never
// ends and the package's timeout reports it.
const deepDiamondDepth = 44

func deepDiamond(dir string) map[string][]byte {
	sources := map[string][]byte{}
	for i := range deepDiamondDepth {
		for _, side := range []string{"a", "b"} {
			name := fmt.Sprintf("%s%d", side, i)
			var sb strings.Builder
			fmt.Fprintf(&sb, "schema %q\n\n", name)
			if i+1 < deepDiamondDepth {
				fmt.Fprintf(&sb, "import \"./a%d\" as x\nimport \"./b%d\" as y\n\n", i+1, i+1)
			}
			fmt.Fprintf(&sb, "type T%s {\n\tid String primary\n}\n", name)
			sources[filepath.Join(dir, name+".yammm")] = []byte(sb.String())
		}
	}
	return sources
}

func TestDeepDiamond_EveryWalkVisitsAMemberOnce(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	key := filepath.Join(dir, "next.yammm")
	sources := deepDiamond(dir)
	sources[key] = []byte("schema \"next\"\n\nimport \"./a0\" as t\n\ntype K {\n\tid String primary\n}\n")
	if _, err := schema.LoadSourcesWithEntry(t.Context(), sources, key, schema.WithSourcesOnly(true), schema.WithModuleRoot(dir)); err != nil {
		t.Fatal(err)
	}
}

func breakAfterTheFirst[T any](t *testing.T, name string, seq iter.Seq[T]) {
	t.Helper()
	var n int
	for range seq {
		n++
		break
	}
	if n != 1 {
		t.Errorf("%s yields %d before the break, want 1: the fixture must hold two", name, n)
	}
}

func TestRecordIterators_AnEarlyBreakStopsEachOne(t *testing.T) {
	t.Parallel()
	const src = `schema "b"

abstract type P1 {
	p1 String @index
	p1b String
	! "p1" p1 != ""
	! "p1b" p1b != ""
	--> A1 (one) X
	--> A1B (one) X
	*-> C1 (one) L
	*-> C1B (one) L
	@@index(p1, p1b)
	@@fulltext(p1, p1b)
}

abstract type P2 extends P1 {
}

part type L {
	n String
}

type X {
	id String primary
}

type K extends P1, P2 {
	id String primary
	note String
	! "k" id != ""
	! "kb" note != ""
	--> A2 (one) X {
		e1 String
		e2 String
	}
	--> A2B (one) X
	*-> C2 (one) L
	*-> C2B (one) L
	@@index(id, note)
	@@fulltext(note, id)
}

type Sub1 extends K {
}

type Sub2 extends K {
}
`
	s, err := schema.LoadString(t.Context(), src, "b.yammm")
	if err != nil {
		t.Fatal(err)
	}
	k, ok := s.Type("K")
	if !ok {
		t.Fatal("no type K")
	}
	breakAfterTheFirst(t, "Properties", k.Properties())
	breakAfterTheFirst(t, "AllProperties", k.AllProperties())
	breakAfterTheFirst(t, "Associations", k.Associations())
	breakAfterTheFirst(t, "AllAssociations", k.AllAssociations())
	breakAfterTheFirst(t, "Compositions", k.Compositions())
	breakAfterTheFirst(t, "AllCompositions", k.AllCompositions())
	breakAfterTheFirst(t, "Invariants", k.Invariants())
	breakAfterTheFirst(t, "AllInvariants", k.AllInvariants())
	breakAfterTheFirst(t, "AllAnnotations", k.AllAnnotations())
	breakAfterTheFirst(t, "Inherits", k.Inherits())
	breakAfterTheFirst(t, "SuperTypes", k.SuperTypes())
	breakAfterTheFirst(t, "SubTypes", k.SubTypes())
	breakAfterTheFirst(t, "Annotations", k.Annotations())
	rel, ok := k.Relation("A2")
	if !ok {
		t.Fatal("no relation A2")
	}
	breakAfterTheFirst(t, "Relation.Properties", rel.Properties())
}

func TestSchema_ImportsHoldDeclarationOrder(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	key := filepath.Join(dir, "main.yammm")
	s, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		key:                           []byte("schema \"main\"\n\nimport \"./z\" as z\nimport \"./a\" as a\n\ntype M {\n\tid String primary\n}\n"),
		filepath.Join(dir, "a.yammm"): []byte("schema \"a\"\n\ntype A {\n\tid String primary\n}\n"),
		filepath.Join(dir, "z.yammm"): []byte("schema \"z\"\n\ntype Z {\n\tid String primary\n}\n"),
	}, key, schema.WithModuleRoot(dir))
	if err != nil {
		t.Fatal(err)
	}
	var aliases []string
	for imp := range s.Imports() {
		aliases = append(aliases, imp.Alias())
	}
	yammmtest.Diff(t, []string{"z", "a"}, aliases)
}
