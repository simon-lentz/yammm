package symbols_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"

	"github.com/simon-lentz/yammm/internal/lsp/analysis"
	"github.com/simon-lentz/yammm/internal/lsp/lsputil"
	"github.com/simon-lentz/yammm/internal/lsp/symbols"
)

// index indexes src as parsed, with no loaded schema.
func index(t *testing.T, src string) *symbols.SymbolIndex {
	t.Helper()
	return symbols.NewIndex([]byte(src), yammmtest.Must(location.NewSourceID("test://index.yammm")), schema.Schema{})
}

// find returns the symbol named name of kind, failing the test when there is none.
func find(t *testing.T, idx *symbols.SymbolIndex, name string, kind symbols.SymbolKind) *symbols.Symbol {
	t.Helper()
	for i := range idx.Symbols {
		if idx.Symbols[i].Name == name && idx.Symbols[i].Kind == kind {
			return &idx.Symbols[i]
		}
	}
	t.Fatalf("no %v symbol %q in %v", kind, name, idx.Symbols)
	return nil
}

// at returns the position of the first occurrence of needle in src.
func at(t *testing.T, src, needle string) location.Position {
	t.Helper()
	offset := strings.Index(src, needle)
	require.GreaterOrEqual(t, offset, 0, "%q is not in the source", needle)
	line := strings.Count(src[:offset], "\n") + 1
	column := offset - strings.LastIndexByte(src[:offset], '\n')
	return location.Position{Line: line, Column: column, Offset: offset}
}

func TestNewIndex_EmptySchema(t *testing.T) {
	t.Parallel()
	idx := index(t, `schema "empty"`)
	require.Len(t, idx.Symbols, 1)
	assert.Equal(t, symbols.SymbolSchema, idx.Symbols[0].Kind)
	assert.Equal(t, "empty", idx.Symbols[0].Name)
}

func TestNewIndex_WithType(t *testing.T) {
	t.Parallel()
	idx := index(t, "schema \"People\"\n\ntype Person {\n    id String primary\n}\n")
	schemaSym := find(t, idx, "People", symbols.SymbolSchema)
	person := find(t, idx, "Person", symbols.SymbolType)
	assert.Same(t, schemaSym, person.Parent)
	assert.Same(t, person, find(t, idx, "id", symbols.SymbolProperty).Parent)
}

// The schema symbol runs from its doc comment to the end of the file, so every declaration lies in it, and its
// selection is its name.
func TestNewIndex_TheSchemaSymbolHoldsTheFile(t *testing.T) {
	t.Parallel()
	src := "// header\n/* The model. */\nschema \"m\"\n\ntype A {\n\tid String primary\n}\n"
	sym := find(t, index(t, src), "m", symbols.SymbolSchema)
	assert.Equal(t, strings.Index(src, "/*"), sym.Range.Start.Offset)
	assert.Equal(t, 2, sym.Range.Start.Line)
	assert.Equal(t, len(src), sym.Range.End.Offset)
	assert.Equal(t, 8, sym.Range.End.Line)
	assert.Equal(t, `"m"`, src[sym.Selection.Start.Offset:sym.Selection.End.Offset])
}

func TestSymbolAtPosition_FindsSymbol(t *testing.T) {
	t.Parallel()
	src := "schema \"Find\"\n\ntype Target {\n    id String primary\n}\n"
	sym := index(t, src).SymbolAtPosition(at(t, src, "Target"))
	require.NotNil(t, sym)
	assert.Equal(t, "Target", sym.Name)
}

// A relation and its type can span as many lines; the relation is the smaller by bytes.
func TestSymbolAtPosition_IsTheInnermostByBytes(t *testing.T) {
	t.Parallel()
	src := "schema \"m\"\n\ntype Company { id String primary --> OWNS (many) Company {\nsince Date\n} }\n"
	idx := index(t, src)
	sym := idx.SymbolAtPosition(at(t, src, "OWNS"))
	require.NotNil(t, sym)
	assert.Equal(t, symbols.SymbolAssociation, sym.Kind)
	sym = idx.SymbolAtPosition(at(t, src, "since"))
	require.NotNil(t, sym)
	assert.Equal(t, "since", sym.Name)
}

// The schema symbol answers on its name alone, so a blank line between declarations names nothing.
func TestSymbolAtPosition_TheSchemaAnswersOnItsName(t *testing.T) {
	t.Parallel()
	src := "schema \"m\"\n\ntype A {\n\tid String primary\n}\n\ntype B {\n\tid String primary\n}\n"
	idx := index(t, src)
	assert.Nil(t, idx.SymbolAtPosition(at(t, src, "\n\ntype B")))
	sym := idx.SymbolAtPosition(at(t, src, "\"m\""))
	require.NotNil(t, sym)
	assert.Equal(t, symbols.SymbolSchema, sym.Kind)
}

func TestIsSmaller_ByBytes(t *testing.T) {
	t.Parallel()
	span := func(start, end int) location.Span {
		return location.Span{Start: location.Position{Line: 1, Column: 1, Offset: start}, End: location.Position{Line: 3, Column: 1, Offset: end}}
	}
	assert.True(t, symbols.IsSmaller(span(10, 40), span(0, 60)))
	assert.False(t, symbols.IsSmaller(span(0, 60), span(10, 40)))
	assert.False(t, symbols.IsSmaller(span(0, 10), span(20, 30)))
}

func TestNewIndex_AbstractAndPart(t *testing.T) {
	t.Parallel()
	idx := index(t, "schema \"Types\"\n\nabstract type Entity {\n    id String primary\n}\n\npart type Wheel {\n    size Integer required\n}\n")
	assert.Equal(t, "abstract type Entity", find(t, idx, "Entity", symbols.SymbolType).Detail)
	assert.Equal(t, "part type Wheel", find(t, idx, "Wheel", symbols.SymbolType).Detail)
}

func TestNewIndex_WithDataType(t *testing.T) {
	t.Parallel()
	idx := index(t, "schema \"DataTypes\"\n\ntype ShortString = String[1, 50]\n")
	dt := find(t, idx, "ShortString", symbols.SymbolDataType)
	assert.Equal(t, "datatype ShortString = String[1, 50]", dt.Detail)
	require.NotNil(t, dt.Parent)
	assert.Equal(t, "DataTypes", dt.Parent.Name)
}

// A detail states a declaration as the grammar writes it: the one modifier written, and the relation's
// canonical multiplicity.
func TestNewIndex_DetailsAreTheDeclaredForm(t *testing.T) {
	t.Parallel()
	idx := index(t, "schema \"m\"\n\ntype Person {\n\tid String primary\n\tname String required\n\tnick String\n"+
		"\t--> EMPLOYER Company\n\t--> MANAGES (one:many) Company\n\t--> KNOWS (many) Person\n\t*-> HOME (one) Address\n}\n")
	for name, want := range map[string]string{
		"id":   "id String primary",
		"name": "name String required",
		"nick": "nick String",
	} {
		assert.Equal(t, want, find(t, idx, name, symbols.SymbolProperty).Detail)
	}
	for name, want := range map[string]string{
		"EMPLOYER": "--> EMPLOYER (_) Company",
		"MANAGES":  "--> MANAGES (one:many) Company",
		"KNOWS":    "--> KNOWS (many) Person",
	} {
		assert.Equal(t, want, find(t, idx, name, symbols.SymbolAssociation).Detail)
	}
	assert.Equal(t, "*-> HOME (one) Address", find(t, idx, "HOME", symbols.SymbolComposition).Detail)
}

func TestNewIndex_EdgePropertiesAreTheAssociationsChildren(t *testing.T) {
	t.Parallel()
	idx := index(t, "schema \"m\"\n\ntype Company {\n\t--> OWNS (many) Company {\n\t\tsince Date required\n\t}\n}\n")
	since := find(t, idx, "since", symbols.SymbolProperty)
	assert.Same(t, find(t, idx, "OWNS", symbols.SymbolAssociation), since.Parent)
	assert.Equal(t, "since Date required", since.Detail)
}

func TestNewIndex_References(t *testing.T) {
	t.Parallel()
	src := "schema \"RefTest\"\nimport \"./types\" as types\n\ntype ShortString = String[1, 50]\ntype Codes = List<ShortString>\n\n" +
		"type Person {\n    id String primary\n    name ShortString\n    email types.Email\n    tags List<ShortString>\n" +
		"    --> OWNS (many) Person {\n        note ShortString\n    }\n}\n"
	refs := index(t, src).References
	var got []string
	for _, ref := range refs {
		if ref.Kind == symbols.RefDataType {
			got = append(got, ref.Qualifier+"."+ref.TargetName+"@"+strings.Split(src[ref.Span.Start.Offset:], "\n")[0])
		}
	}
	assert.Equal(t, []string{
		".ShortString@ShortString>",
		".ShortString@ShortString",
		"types.Email@types.Email",
		".ShortString@ShortString>",
		".ShortString@ShortString",
	}, got)
}

func TestNewIndex_EachSpellingOfARepeatedSupertype(t *testing.T) {
	t.Parallel()
	var spans []location.Span
	for _, ref := range index(t, "schema \"m\"\ntype B { id String primary }\ntype A extends B, B { }\n").References {
		if ref.Kind == symbols.RefExtends {
			assert.Equal(t, "B", ref.TargetName)
			spans = append(spans, ref.Span)
		}
	}
	if len(spans) != 2 || spans[0] == spans[1] {
		t.Errorf("extends references hold spans %v, want one per spelling", spans)
	}
}

// An error the load reports keeps the parsed outline, and only a source that loaded gives its symbols data.
func TestNewIndex_SurvivesAFailedLoad(t *testing.T) {
	t.Parallel()
	src := "schema \"m\"\n\ntype A {\n\tid String primary\n\tb Missing\n}\n\ntype B {\n\tid String primary\n}\n"
	_, err := schema.LoadString(t.Context(), src, "m.yammm")
	require.Error(t, err)
	idx := index(t, src)
	find(t, idx, "B", symbols.SymbolType)
	assert.Nil(t, find(t, idx, "A", symbols.SymbolType).Data)

	ok := "schema \"m\"\n\ntype A {\n\tid String primary\n}\n"
	s, err := schema.LoadString(t.Context(), ok, "m.yammm")
	require.NoError(t, err)
	loaded := symbols.NewIndex([]byte(ok), s.SourceID(), s)
	_, isProperty := find(t, loaded, "id", symbols.SymbolProperty).Data.(schema.Property)
	assert.True(t, isProperty)
}

func TestSymbolAtPosition_Empty(t *testing.T) {
	t.Parallel()

	var idx *symbols.SymbolIndex
	sym := idx.SymbolAtPosition(location.Position{Line: 1, Column: 1})
	assert.Nil(t, sym, "SymbolAtPosition(nil index) should return nil")
}

func TestReferenceAtPosition_Empty(t *testing.T) {
	t.Parallel()

	var idx *symbols.SymbolIndex
	ref := idx.ReferenceAtPosition(location.Position{Line: 1, Column: 1})
	assert.Nil(t, ref, "ReferenceAtPosition(nil index) should return nil")
}

func TestSnapshot_SymbolIndexAt(t *testing.T) {
	t.Parallel()

	sourceID := yammmtest.Must(location.NewSourceID("test://snap.yammm"))
	idx := &symbols.SymbolIndex{
		Symbols:    []symbols.Symbol{{Name: "Test", Kind: symbols.SymbolType}},
		References: []symbols.ReferenceSymbol{},
	}

	snapshot := &analysis.Snapshot{
		SymbolsBySource: map[location.SourceID]*symbols.SymbolIndex{
			sourceID: idx,
		},
	}

	got := snapshot.SymbolIndexAt(sourceID)
	assert.Equal(t, idx, got, "SymbolIndexAt() returned wrong index")

	unknownID := yammmtest.Must(location.NewSourceID("test://unknown.yammm"))
	got = snapshot.SymbolIndexAt(unknownID)
	assert.Nil(t, got, "SymbolIndexAt(unknown) should return nil")

	var nilSnap *analysis.Snapshot
	got = nilSnap.SymbolIndexAt(sourceID)
	assert.Nil(t, got, "nil snapshot SymbolIndexAt() should return nil")
}

func TestSnapshot_FindSymbolByName(t *testing.T) {
	t.Parallel()

	sourceID := yammmtest.Must(location.NewSourceID("test://find.yammm"))
	idx := &symbols.SymbolIndex{
		Symbols: []symbols.Symbol{
			{Name: "Person", Kind: symbols.SymbolType},
			{Name: "name", Kind: symbols.SymbolProperty},
			{Name: "Employee", Kind: symbols.SymbolType},
		},
		References: []symbols.ReferenceSymbol{},
	}

	snapshot := &analysis.Snapshot{
		SymbolsBySource: map[location.SourceID]*symbols.SymbolIndex{
			sourceID: idx,
		},
	}

	sym := snapshot.FindSymbolByName(sourceID, "Person", symbols.SymbolType)
	require.NotNil(t, sym, "FindSymbolByName(Person, symbols.SymbolType) returned nil")
	assert.Equal(t, "Person", sym.Name)

	sym = snapshot.FindSymbolByName(sourceID, "name", symbols.SymbolProperty)
	require.NotNil(t, sym, "FindSymbolByName(name, symbols.SymbolProperty) returned nil")

	sym = snapshot.FindSymbolByName(sourceID, "name", symbols.SymbolType)
	assert.Nil(t, sym, "FindSymbolByName with wrong kind should return nil")

	sym = snapshot.FindSymbolByName(sourceID, "Unknown", symbols.SymbolType)
	assert.Nil(t, sym, "FindSymbolByName for unknown should return nil")
}

func TestSnapshot_ResolveTypeReference_Nil(t *testing.T) {
	t.Parallel()

	var snapshot *analysis.Snapshot
	sourceID := yammmtest.Must(location.NewSourceID("test://ref.yammm"))

	sym := snapshot.ResolveTypeReference(nil, sourceID)
	assert.Nil(t, sym, "ResolveTypeReference(nil) should return nil")
}

func TestSnapshot_ResolveTypeReference_Local(t *testing.T) {
	t.Parallel()

	sourceID := yammmtest.Must(location.NewSourceID("test://local.yammm"))
	typeSpan := location.Span{Source: sourceID, Start: location.Position{Line: 5, Column: 1}, End: location.Position{Line: 10, Column: 1}}

	idx := &symbols.SymbolIndex{
		Symbols: []symbols.Symbol{
			{Name: "Person", Kind: symbols.SymbolType, SourceID: sourceID, Range: typeSpan},
		},
		References: []symbols.ReferenceSymbol{},
	}

	snapshot := &analysis.Snapshot{
		SymbolsBySource: map[location.SourceID]*symbols.SymbolIndex{
			sourceID: idx,
		},
	}

	ref := &symbols.ReferenceSymbol{
		Kind:       symbols.RefExtends,
		TargetName: "Person",
		Qualifier:  "",
	}

	sym := snapshot.ResolveTypeReference(ref, sourceID)
	require.NotNil(t, sym, "ResolveTypeReference(local) returned nil")
	assert.Equal(t, "Person", sym.Name)
}

func TestSymbolKind_StringValues(t *testing.T) {
	t.Parallel()

	kinds := []struct {
		kind symbols.SymbolKind
		want string
	}{
		{symbols.SymbolSchema, "Schema"},
		{symbols.SymbolImport, "Import"},
		{symbols.SymbolType, "Type"},
		{symbols.SymbolDataType, "DataType"},
		{symbols.SymbolProperty, "Property"},
		{symbols.SymbolAssociation, "Association"},
		{symbols.SymbolComposition, "Composition"},
		{symbols.SymbolInvariant, "Invariant"},
	}

	for _, tt := range kinds {
		got := tt.kind.String()
		assert.Equal(t, tt.want, got, "SymbolKind(%d).String()", tt.kind)
	}
}

func TestSpanToLSPRange_Conversion(t *testing.T) {
	t.Parallel()

	sources := lsputil.NewTexts()
	sourceID := yammmtest.Must(location.NewSourceID("test://range.yammm"))
	span := location.Span{Source: sourceID, Start: location.Position{Line: 5, Column: 10}, End: location.Position{Line: 7, Column: 20}}

	// The source is not registered, so the rune columns are used.
	start, end, ok := lsputil.SpanToLSPRange(sources, span)
	require.True(t, ok, "SpanToLSPRange returned !ok")

	startLine, startChar := start[0], start[1]
	endLine, endChar := end[0], end[1]

	assert.Equal(t, 4, startLine, "Start.Line (0-based)")
	assert.Equal(t, 9, startChar, "Start.Character (0-based)")
	assert.Equal(t, 6, endLine, "End.Line (0-based)")
	assert.Equal(t, 19, endChar, "End.Character (0-based)")
}

func TestSnapshot_ResolveTypeReference_DataType(t *testing.T) {
	t.Parallel()

	sourceID := yammmtest.Must(location.NewSourceID("test://resolve.yammm"))
	dtSpan := location.Span{Source: sourceID, Start: location.Position{Line: 3, Column: 1}, End: location.Position{Line: 3, Column: 30}}

	idx := &symbols.SymbolIndex{
		Symbols: []symbols.Symbol{
			{Name: "ShortString", Kind: symbols.SymbolDataType, SourceID: sourceID, Range: dtSpan},
			{Name: "Person", Kind: symbols.SymbolType, SourceID: sourceID},
		},
		References: []symbols.ReferenceSymbol{},
	}

	snapshot := &analysis.Snapshot{
		SymbolsBySource: map[location.SourceID]*symbols.SymbolIndex{
			sourceID: idx,
		},
	}

	ref := &symbols.ReferenceSymbol{
		Kind:       symbols.RefDataType,
		TargetName: "ShortString",
		Qualifier:  "",
	}

	sym := snapshot.ResolveTypeReference(ref, sourceID)
	require.NotNil(t, sym, "ResolveTypeReference(datatype ref) returned nil")
	assert.Equal(t, "ShortString", sym.Name)
	assert.Equal(t, symbols.SymbolDataType, sym.Kind)
}

func TestSnapshot_ResolveTypeReference_DataType_NotType(t *testing.T) {
	// A datatype reference does not resolve to a type of the same name.
	t.Parallel()

	sourceID := yammmtest.Must(location.NewSourceID("test://nottype.yammm"))

	idx := &symbols.SymbolIndex{
		Symbols: []symbols.Symbol{
			{Name: "ShortString", Kind: symbols.SymbolType, SourceID: sourceID},
		},
		References: []symbols.ReferenceSymbol{},
	}

	snapshot := &analysis.Snapshot{
		SymbolsBySource: map[location.SourceID]*symbols.SymbolIndex{
			sourceID: idx,
		},
	}

	ref := &symbols.ReferenceSymbol{
		Kind:       symbols.RefDataType,
		TargetName: "ShortString",
		Qualifier:  "",
	}

	sym := snapshot.ResolveTypeReference(ref, sourceID)
	assert.Nil(t, sym, "RefDataType should not resolve to SymbolType")
}

func TestNewIndex_AnImportThatDeclaresNoAliasIsNamedByItsPath(t *testing.T) {
	t.Parallel()
	for _, path := range []string{`"./a?"`, `"./"`, `"./type"`} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			idx := index(t, "schema \"s\"\nimport "+path+"\n")
			imp := find(t, idx, path, symbols.SymbolImport)
			assert.Equal(t, "import "+path, imp.Detail)
		})
	}
}
