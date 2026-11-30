package hover

import (
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/internal/lsp/internal/symbols"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

func TestCodeSpan_WritesOneSpanOnOneLine(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ text, want string }{
		{"Person", "`Person`"},
		{"a`b", "``a`b``"},
		{"a``b`c", "```a``b`c```"},
		{"`a", "`` `a ``"},
		{"a`", "`` a` ``"},
		{" a ", "`  a  `"},
		{" a", "` a`"},
		{"  ", "`  `"},
		{"n\na\rme", "`n\\na\\rme`"},
		{"", "``"},
	} {
		if got := codeSpan(tt.text); got != tt.want {
			t.Errorf("codeSpan(%q) = %q, want %q", tt.text, got, tt.want)
		}
	}
}

// Every hover span taken from source text is one code span on one line,
// whatever the text holds: the import path and the path it resolves to, a
// constraint's text and an invariant's name.
func TestRenderSymbol_ASpanOfSourceTextIsOneCodeSpan(t *testing.T) {
	t.Parallel()
	entry := yammmtest.HostAbs("/test/main.yammm")
	sources := map[string][]byte{
		entry:                                []byte("schema \"main\"\nimport \"./a`b\" as ab\n\ntype D = Pattern[\"q`r\"]\n\ntype T {\n\tid String primary\n\tk Enum[\"x`y\", \"z\"]\n\t! \"n`a\\nme\" id != \"\"\n}\n"),
		yammmtest.HostAbs("/test/a`b.yammm"): []byte("schema \"ab\"\n"),
	}
	s, err := schema.LoadSourcesWithEntry(t.Context(), sources, entry, schema.WithModuleRoot(yammmtest.HostAbs("/test")))
	if err != nil {
		t.Fatalf("load: %s", err)
	}
	var imp schema.Import
	for i := range s.Imports() {
		imp = i
	}
	dt, _ := s.DataType("D")
	typ, _ := s.Type("T")
	prop, _ := typ.Property("k")
	var inv schema.Invariant
	for i := range typ.Invariants() {
		inv = i
	}
	rows := []struct {
		sym  *symbols.Symbol
		want []string
	}{
		{&symbols.Symbol{Name: "ab", Kind: symbols.SymbolImport, Data: imp}, []string{"**import** ``./a`b`` as `ab`", "Resolved to: ``" + imp.ResolvedSourceID().String() + "``"}},
		{&symbols.Symbol{Name: "D", Kind: symbols.SymbolDataType, Data: dt}, []string{"**datatype** `D` = ``" + dt.Constraint().String() + "``"}},
		{&symbols.Symbol{Name: "k", Kind: symbols.SymbolProperty, ParentName: "T", Data: prop}, []string{"- Type: ``" + prop.Constraint().String() + "``"}},
		{&symbols.Symbol{Name: "n`a\nme", Kind: symbols.SymbolInvariant, Data: inv}, []string{"**invariant** ``n`a\\nme``\n"}},
	}
	for _, row := range rows {
		got := RenderSymbol(row.sym, "")
		for _, want := range row.want {
			if !strings.Contains(got, want) {
				t.Errorf("RenderSymbol(%s) = %q, want it to hold %q", row.sym.Name, got, want)
			}
		}
	}
}
