package symbols_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/lsp/symbols"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

var sourceID = yammmtest.Must(location.NewSourceID("test://index.yammm"))

// index indexes src as parsed, with no loaded schema.
func index(src string) *symbols.SymbolIndex {
	return symbols.NewIndex([]byte(src), sourceID, schema.Schema{})
}

// at returns the position of the first occurrence of needle in src, whose line is ASCII up to it.
func at(t *testing.T, src, needle string) location.Position {
	t.Helper()
	before, _, found := strings.Cut(src, needle)
	require.True(t, found, "%q is not in the source", needle)
	return location.Position{
		Line:   strings.Count(before, "\n") + 1,
		Column: len(before) - strings.LastIndexByte(before, '\n'),
		Offset: len(before),
	}
}

// The source's data types stand between its types, so a level is sorted by position and not by kind.
func TestNewIndex_SymbolsAreInPreorder(t *testing.T) {
	t.Parallel()
	idx := index(outlineSource(t))
	var got []string
	for _, s := range idx.Symbols {
		path := s.Name
		for p := s.Parent; p != nil; p = p.Parent {
			path = p.Name + "/" + path
		}
		got = append(got, path)
	}
	assert.Equal(t, []string{
		"Fleet",
		"Fleet/parts",
		"Fleet/units",
		"Fleet/ShortName",
		"Fleet/Entity",
		"Fleet/Entity/id",
		"Fleet/Wheel",
		"Fleet/Wheel/size",
		"Fleet/Codes",
		"Fleet/Car",
		"Fleet/Car/name",
		"Fleet/Car/nick",
		"Fleet/Car/MAKER",
		"Fleet/Car/OWNERS",
		"Fleet/Car/OWNERS/since",
		"Fleet/Car/OWNERS/note",
		"Fleet/Car/KNOWS",
		"Fleet/Car/WHEELS",
		"Fleet/Car/SPARE",
		"Fleet/Car/named",
		"Fleet/Person",
	}, got)
}

// The schema symbol runs from its doc comment to the end of the file, so every declaration lies in it.
func TestNewIndex_TheSchemaSymbolHoldsTheFile(t *testing.T) {
	t.Parallel()
	src := outlineSource(t)
	sym := index(src).FindByName("Fleet", symbols.SymbolSchema)
	require.NotNil(t, sym)
	end := location.Position{Line: strings.Count(src, "\n") + 1, Column: 1, Offset: len(src)}
	assert.Equal(t, location.Span{Source: sourceID, Start: at(t, src, "/* The"), End: end}, sym.Range)
	assert.Equal(t, `"Fleet"`, src[sym.Selection.Start.Offset:sym.Selection.End.Offset])
}

func TestNewIndex_ATypesKindIsTheDeclaredOne(t *testing.T) {
	t.Parallel()
	idx := index(outlineSource(t))
	for name, want := range map[string]schema.TypeKind{
		"Entity": schema.TypeAbstract,
		"Wheel":  schema.TypePart,
		"Car":    schema.TypeConcrete,
	} {
		sym := idx.FindByName(name, symbols.SymbolType)
		require.NotNil(t, sym, name)
		assert.Equal(t, want, sym.TypeKind, name)
	}
}

// Each reference is written with the text its span starts at.
func TestNewIndex_References(t *testing.T) {
	t.Parallel()
	src := "schema \"m\"\nimport \"./types\" as types\n\ntype Short = String[1, 50]\ntype Codes = List<Short>\n\n" +
		"type B {\n\tid String primary\n}\n\n" +
		"type A extends B, types.C, B {\n\tname Short\n\temail types.Email\n\ttags List<Short>\n" +
		"\t--> OWNS (many) types.D {\n\t\tnote Short\n\t}\n\t*-> HOLDS (many) P\n}\n"
	type reference struct {
		kind                    symbols.ReferenceKind
		qualifier, target, text string
	}
	var got []reference
	for _, ref := range index(src).References {
		line, _, _ := strings.Cut(src[ref.Span.Start.Offset:], "\n")
		got = append(got, reference{ref.Kind, ref.Qualifier, ref.TargetName, line})
	}
	assert.Equal(t, []reference{
		{symbols.RefDataType, "", "Short", "Short>"},
		{symbols.RefExtends, "", "B", "B, types.C, B {"},
		{symbols.RefExtends, "types", "C", "types.C, B {"},
		{symbols.RefExtends, "", "B", "B {"},
		{symbols.RefDataType, "", "Short", "Short"},
		{symbols.RefDataType, "types", "Email", "types.Email"},
		{symbols.RefDataType, "", "Short", "Short>"},
		{symbols.RefTarget, "types", "D", "types.D {"},
		{symbols.RefDataType, "", "Short", "Short"},
		{symbols.RefTarget, "", "P", "P"},
	}, got)
}

func TestNewIndex_AnImportThatDeclaresNoAliasIsNamedByItsPath(t *testing.T) {
	t.Parallel()
	for _, path := range []string{`"./a?"`, `"./"`, `"./type"`} {
		sym := index("schema \"s\"\nimport "+path+"\n").FindByName(path, symbols.SymbolImport)
		if assert.NotNil(t, sym, path) {
			assert.Equal(t, "import "+path, sym.Detail)
		}
	}
}

// The protocol refuses a symbol with an empty name.
func TestNewIndex_LeavesOutASymbolWithNoName(t *testing.T) {
	t.Parallel()
	idx := index("schema \"s\"\ntype A {\n\tid String primary\n\t! \"\" id != \"\"\n\t! \"m\" id != \"\"\n}\n")
	var names []string
	for _, s := range idx.Symbols {
		names = append(names, s.Name)
	}
	assert.Equal(t, []string{"s", "A", "id", "m"}, names)
}

func TestNewIndex_TheLoadedSchemaGivesEachSymbolItsData(t *testing.T) {
	t.Parallel()
	const src = `schema "m"

import "./lib" as lib

type Short = String[1, 50]

type A extends lib.Base {
	name Short
	--> OWNS (many) A {
		since Date
	}
	*-> HOLDS (many) P
	! "named" name != ""
}

part type P {
	size Integer
}
`
	s, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		"m.yammm":   []byte(src),
		"lib.yammm": []byte("schema \"lib\"\n\nabstract type Base {\n\tid String primary\n}\n"),
	}, "m.yammm", schema.WithSyntheticRoot("test://load"))
	require.NoError(t, err)
	idx := symbols.NewIndex([]byte(src), s.SourceID(), s)

	imp, ok := idx.FindByName("lib", symbols.SymbolImport).Data.(schema.Import)
	require.True(t, ok)
	assert.Equal(t, "lib", imp.Schema().Name())
	short, ok := idx.FindByName("Short", symbols.SymbolDataType).Data.(schema.DataType)
	require.True(t, ok)
	assert.Equal(t, "Short", short.Name())
	a, ok := idx.FindByName("A", symbols.SymbolType).Data.(schema.Type)
	require.True(t, ok)
	assert.Equal(t, "A", a.Name())
	name, ok := idx.FindByName("name", symbols.SymbolProperty).Data.(schema.Property)
	require.True(t, ok)
	assert.Equal(t, "name", name.Name())
	owns, ok := idx.FindByName("OWNS", symbols.SymbolAssociation).Data.(schema.Relation)
	require.True(t, ok)
	assert.Equal(t, "OWNS", owns.Name())
	since, ok := idx.FindByName("since", symbols.SymbolProperty).Data.(schema.Property)
	require.True(t, ok)
	assert.Equal(t, "since", since.Name())
	holds, ok := idx.FindByName("HOLDS", symbols.SymbolComposition).Data.(schema.Relation)
	require.True(t, ok)
	assert.Equal(t, "HOLDS", holds.Name())
	named, ok := idx.FindByName("named", symbols.SymbolInvariant).Data.(schema.Invariant)
	require.True(t, ok)
	assert.Equal(t, "named", named.Name())

	for _, sym := range index(src).Symbols {
		assert.Nil(t, sym.Data, "%s, from the parse alone", sym.Name)
	}
}

func TestFindByName_TellsKindsApart(t *testing.T) {
	t.Parallel()
	idx := index("schema \"Person\"\n\ntype Person {\n\tid String primary\n}\n")
	for _, kind := range []symbols.SymbolKind{symbols.SymbolSchema, symbols.SymbolType} {
		sym := idx.FindByName("Person", kind)
		if assert.NotNil(t, sym, kind) {
			assert.Equal(t, kind, sym.Kind)
		}
	}
	assert.Nil(t, idx.FindByName("Person", symbols.SymbolDataType))
	assert.Nil(t, idx.FindByName("Other", symbols.SymbolType))
}

// OWNS covers as many lines as Company and fewer bytes. The schema symbol, whose range is the file, answers on
// its name alone, so a blank line between declarations names nothing.
func TestSymbolAtPosition_IsTheInnermost(t *testing.T) {
	t.Parallel()
	src := "schema \"m\"\n\ntype Company { id String primary --> OWNS (many) Company {\nsince Date\n} }\n\ntype B {\n\tid String primary\n}\n"
	idx := index(src)
	for needle, want := range map[string]string{
		"\"m\"":        "m",
		"Company {":    "Company",
		"OWNS":         "OWNS",
		"since":        "since",
		"\n\ntype B":   "",
		"schema \"m\"": "",
	} {
		got := ""
		if sym := idx.SymbolAtPosition(at(t, src, needle)); sym != nil {
			got = sym.Name
		}
		assert.Equal(t, want, got, needle)
	}
}

func TestReferenceAtPosition(t *testing.T) {
	t.Parallel()
	src := "schema \"m\"\ntype B { id String primary }\ntype A extends B { }\n"
	idx := index(src)
	ref := idx.ReferenceAtPosition(at(t, src, "B { }"))
	require.NotNil(t, ref)
	assert.Equal(t, symbols.RefExtends, ref.Kind)
	assert.Nil(t, idx.ReferenceAtPosition(at(t, src, "A extends")))
}

// A lone CR ends a line, as the parser counts lines.
func TestNewIndex_TheSchemasRangeIsOnItsOwnLines(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]string{"LF": "\n", "CR LF": "\r\n", "CR": "\r"} {
		head := "// a" + end + "// b" + end
		src := head + strings.ReplaceAll("schema \"s\"\ntype T {\n\tid String primary\n}\n", "\n", end)
		assert.Equal(t, location.Span{
			Source: sourceID,
			Start:  location.Position{Line: 3, Column: 1, Offset: len(head)},
			End:    location.Position{Line: 7, Column: 1, Offset: len(src)},
		}, index(src).Symbols[0].Range, name)
	}
}
