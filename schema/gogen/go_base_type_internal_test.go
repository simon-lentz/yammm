package gogen

import (
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/schema"
)

// nestedListConstraint loads a property typed as a List nested depth deep and
// returns its constraint.
func nestedListConstraint(t *testing.T, depth int) schema.Constraint {
	t.Helper()
	typ := strings.Repeat("List<", depth) + "Date" + strings.Repeat(">", depth)
	s, err := schema.LoadString(t.Context(), "schema \"s\"\n\ntype T {\n\tid String primary\n\tx "+typ+"\n}\n", "s.yammm")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	typeT, ok := s.Type("T")
	if !ok {
		t.Fatal("no type T")
	}
	p, ok := typeT.Property("x")
	if !ok {
		t.Fatal("no property x")
	}
	return p.Constraint()
}

// TestGoBaseType_NestedListIsOnePrefixPerLevel pins the Go type of a nested
// List and holds its cost linear in the depth: doubling the depth adds a few
// allocations, where a string per level adds one per level.
func TestGoBaseType_NestedListIsOnePrefixPerLevel(t *testing.T) {
	g := &generator{}
	got, err := g.goBaseType(nestedListConstraint(t, 3))
	if err != nil || got != "[][][]"+dateGoName {
		t.Fatalf("goBaseType = (%q, %v), want %q", got, err, "[][][]"+dateGoName)
	}
	if !g.needsDate {
		t.Error("a List of Date did not mark the Date type as needed")
	}

	raceskip.Skip(t)
	shallow, deep := nestedListConstraint(t, 400), nestedListConstraint(t, 800)
	a := testing.AllocsPerRun(20, func() { _, _ = g.goBaseType(shallow) })
	b := testing.AllocsPerRun(20, func() { _, _ = g.goBaseType(deep) })
	if b > a+4 {
		t.Errorf("goBaseType allocates %v times at depth 400 and %v at depth 800, want at most 4 more", a, b)
	}
}

// TestGoBaseType_AListBehindAnAliasIsALevel counts a level a DataType alias
// holds as a level of the List: each alias is resolved before its level is
// counted.
func TestGoBaseType_AListBehindAnAliasIsALevel(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), "schema \"s\"\n\ntype Codes = List<String>\n\ntype T {\n\tid String primary\n\tcs Codes\n\tls List<Codes>\n\tll List<List<Codes>>\n}\n", "s.yammm")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	typeT, _ := s.Type("T")
	for name, want := range map[string]string{"cs": "[]string", "ls": "[][]string", "ll": "[][][]string"} {
		p, ok := typeT.Property(name)
		if !ok {
			t.Fatalf("no property %s", name)
		}
		g := &generator{}
		if got, err := g.goBaseType(p.Constraint()); err != nil || got != want {
			t.Errorf("goBaseType(%s) = (%q, %v), want %q", name, got, err, want)
		}
	}
}
