package symbols

import (
	"cmp"
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/internal/typekind"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

type SymbolKind int

const (
	SymbolSchema SymbolKind = iota
	SymbolImport
	SymbolType
	SymbolDataType
	SymbolProperty
	SymbolAssociation
	SymbolComposition
	SymbolInvariant
)

func (k SymbolKind) String() string {
	switch k {
	case SymbolSchema:
		return "Schema"
	case SymbolImport:
		return "Import"
	case SymbolType:
		return "Type"
	case SymbolDataType:
		return "DataType"
	case SymbolProperty:
		return "Property"
	case SymbolAssociation:
		return "Association"
	case SymbolComposition:
		return "Composition"
	case SymbolInvariant:
		return "Invariant"
	default:
		return "Unknown"
	}
}

type Symbol struct {
	Name      string
	Kind      SymbolKind
	SourceID  location.SourceID
	Range     location.Span // the declaration, its doc comment included for the schema
	Selection location.Span // the name alone
	Parent    *Symbol       // the enclosing symbol, nil for one at the top
	TypeKind  typekind.Kind // a type's kind as declared
	Detail    string
	Data      any // the loaded schema's record, such as a schema.Type; nil when the load failed
}

type ReferenceKind int

const (
	RefExtends  ReferenceKind = iota // extends Foo
	RefTarget                        // a relation's target
	RefDataType                      // a property's datatype
)

func (k ReferenceKind) String() string {
	switch k {
	case RefExtends:
		return "extends"
	case RefTarget:
		return "target"
	case RefDataType:
		return "datatype"
	default:
		return "unknown"
	}
}

type ReferenceSymbol struct {
	Kind       ReferenceKind
	Span       location.Span
	TargetName string
	Qualifier  string // the import alias, "" for a local type
}

// SymbolIndex holds the symbols and references of one source.
type SymbolIndex struct {
	// Symbols are in preorder, each level by position, and References by position.
	Symbols    []Symbol
	References []ReferenceSymbol
	// nameIndex maps a name to its symbols. It is nil for an index built by hand.
	nameIndex map[string][]*Symbol
}

// node is one symbol and the symbols it encloses.
type node struct {
	sym      Symbol
	children []*node
}

// NewIndex indexes the declarations of src as the parser reads them, so a source that does not load keeps its
// outline. s is the source's loaded schema, zero when the load failed, and gives each symbol its Data.
func NewIndex(src []byte, id location.SourceID, s schema.Schema) *SymbolIndex {
	file, tokens, _ := parse.LexAndParse(string(src), id)
	b := indexer{src: src, id: id, s: s}
	idx := &SymbolIndex{}
	var parents []int
	var flatten func(nodes []*node, parent int)
	flatten = func(nodes []*node, parent int) {
		slices.SortStableFunc(nodes, func(a, b *node) int {
			return cmp.Compare(a.sym.Range.Start.Offset, b.sym.Range.Start.Offset)
		})
		for _, n := range nodes {
			idx.Symbols = append(idx.Symbols, n.sym)
			parents = append(parents, parent)
			flatten(n.children, len(idx.Symbols)-1)
		}
	}
	flatten(b.file(file, tokens), -1)
	// The pointers are taken once the slice no longer grows.
	for i, p := range parents {
		if p >= 0 {
			idx.Symbols[i].Parent = &idx.Symbols[p]
		}
	}

	idx.nameIndex = make(map[string][]*Symbol, len(idx.Symbols))
	for i := range idx.Symbols {
		sym := &idx.Symbols[i]
		idx.nameIndex[sym.Name] = append(idx.nameIndex[sym.Name], sym)
	}
	idx.References = b.refs
	slices.SortStableFunc(idx.References, func(a, b ReferenceSymbol) int {
		return cmp.Compare(a.Span.Start.Offset, b.Span.Start.Offset)
	})
	return idx
}

type indexer struct {
	src  []byte
	id   location.SourceID
	s    schema.Schema
	refs []ReferenceSymbol
}

func (b *indexer) file(f *parse.File, tokens []parse.Token) []*node {
	var top []*node
	for _, imp := range f.Imports {
		top = appendNode(top, b.importNode(imp))
	}
	for _, dt := range f.DataTypes {
		top = appendNode(top, b.dataTypeNode(dt))
	}
	for _, t := range f.Types {
		top = appendNode(top, b.typeNode(t))
	}
	if f.SchemaNameFailed || f.Name == "" {
		return top
	}
	// The range runs to the end of the file, so it holds every declaration under it.
	return []*node{{sym: Symbol{
		Name:      f.Name,
		Kind:      SymbolSchema,
		SourceID:  b.id,
		Range:     location.Span{Source: b.id, Start: b.position(docStart(f, tokens)), End: b.position(len(b.src))},
		Selection: f.NameSpan,
		Detail:    fmt.Sprintf("schema %q", f.Name),
	}, children: top}}
}

// docStart returns the offset of the schema's doc comment, the last one before its header, or of the header.
func docStart(f *parse.File, tokens []parse.Token) int {
	start := f.Span.Start.Offset
	if f.Doc == "" {
		return start
	}
	for _, t := range slices.Backward(tokens) {
		if t.End <= start && t.Kind == "DOC_COMMENT" {
			return t.Start
		}
	}
	return start
}

// position returns the position of a byte offset of the source, counted as the parser counts it.
func (b *indexer) position(offset int) location.Position {
	head := b.src[:offset]
	lineStart := 0
	line := 1
	for i, c := range head {
		if c == '\n' {
			line++
			lineStart = i + 1
		}
	}
	return location.Position{Line: line, Column: utf8.RuneCount(head[lineStart:]) + 1, Offset: offset}
}

// text returns the source the span covers.
func (b *indexer) text(span location.Span) string {
	if span.Start.Offset < 0 || span.End.Offset > len(b.src) || span.Start.Offset > span.End.Offset {
		return ""
	}
	return string(b.src[span.Start.Offset:span.End.Offset])
}

// appendNode leaves out a symbol with no name, which the protocol refuses.
func appendNode(nodes []*node, n *node) []*node {
	if n.sym.Name == "" {
		return nodes
	}
	return append(nodes, n)
}

func (b *indexer) symbol(name string, kind SymbolKind, span, selection location.Span, detail string) Symbol {
	if selection.IsZero() {
		selection = span
	}
	return Symbol{Name: name, Kind: kind, SourceID: b.id, Range: span, Selection: selection, Detail: detail}
}

func (b *indexer) importNode(imp *parse.Import) *node {
	name, declared := imp.DeclaredAlias()
	sym := b.symbol(name, SymbolImport, imp.Span, imp.AliasSpan, fmt.Sprintf("import %q as %s", imp.Path, name))
	if !declared {
		sym = b.symbol(imp.PathRaw, SymbolImport, imp.Span, imp.PathSpan, "import "+imp.PathRaw)
	}
	if !imp.HasAlias {
		sym.Selection = cmp.Or(imp.PathSpan, imp.Span)
	}
	if declared && !b.s.IsZero() {
		for loaded := range b.s.Imports() {
			if loaded.Alias() == name {
				sym.Data = loaded
			}
		}
	}
	return &node{sym: sym}
}

func (b *indexer) dataTypeNode(dt *parse.DataTypeDecl) *node {
	var constraint string
	if dt.Constraint != nil {
		constraint = b.text(dt.Constraint.Span)
		b.constraintRefs(dt.Constraint)
	}
	sym := b.symbol(dt.Name, SymbolDataType, dt.Span, dt.NameSpan, "datatype "+dt.Name+" = "+constraint)
	if !b.s.IsZero() {
		if loaded, ok := b.s.DataType(dt.Name); ok {
			sym.Data = loaded
		}
	}
	return &node{sym: sym}
}

func (b *indexer) typeNode(t *parse.TypeDecl) *node {
	detail := "type " + t.Name
	if t.IsAbstract {
		detail = "abstract " + detail
	}
	if t.IsPart {
		detail = "part " + detail
	}
	n := &node{sym: b.symbol(t.Name, SymbolType, t.Span, t.NameSpan, detail)}
	n.sym.TypeKind = typekind.Of(t.IsAbstract, t.IsPart)
	loaded, ok := schema.Type{}, false
	if !b.s.IsZero() {
		loaded, ok = b.s.Type(t.Name)
	}
	if ok {
		n.sym.Data = loaded
	}

	for _, ref := range t.Extends {
		b.refs = append(b.refs, reference(RefExtends, ref))
	}
	for _, p := range t.Properties {
		pn := b.propertyNode(p)
		if ok {
			if lp, found := loaded.Property(p.Name); found {
				pn.sym.Data = lp
			}
		}
		n.children = appendNode(n.children, pn)
	}
	for _, r := range t.Relations {
		rn := b.relationNode(r)
		if ok {
			if lr, found := loaded.Relation(r.Name); found {
				rn.sym.Data = lr
				for _, child := range rn.children {
					if lp, found := lr.Property(child.sym.Name); found {
						child.sym.Data = lp
					}
				}
			}
		}
		n.children = appendNode(n.children, rn)
	}
	for _, inv := range t.Invariants {
		in := &node{sym: b.symbol(inv.Message, SymbolInvariant, inv.Span, inv.MessageSpan, "invariant: "+inv.Message)}
		if ok {
			for li := range loaded.Invariants() {
				if li.Name() == inv.Message {
					in.sym.Data = li
				}
			}
		}
		n.children = appendNode(n.children, in)
	}
	return n
}

// propertyNode writes the property as declared: its constraint and the one modifier the grammar allows.
func (b *indexer) propertyNode(p *parse.Property) *node {
	detail := p.Name
	if p.Constraint != nil {
		detail += " " + b.text(p.Constraint.Span)
		b.constraintRefs(p.Constraint)
	}
	switch {
	case p.IsPrimaryKey:
		detail += " primary"
	case p.IsRequired:
		detail += " required"
	}
	return &node{sym: b.symbol(p.Name, SymbolProperty, p.Span, p.NameSpan, detail)}
}

func (b *indexer) relationNode(r *parse.Relation) *node {
	kind, arrow := SymbolAssociation, "-->"
	if r.Kind == parse.RelationComposition {
		kind, arrow = SymbolComposition, "*->"
	}
	var target string
	if r.Target != nil {
		target = b.text(r.Target.Span)
		b.refs = append(b.refs, reference(RefTarget, r.Target))
	}
	detail := fmt.Sprintf("%s %s (%s) %s", arrow, r.Name, parse.Multiplicity(r.Optional, r.Many), target)
	n := &node{sym: b.symbol(r.Name, kind, r.Span, r.NameSpan, detail)}
	for _, p := range r.Properties {
		n.children = appendNode(n.children, b.propertyNode(p))
	}
	return n
}

// constraintRefs records the datatype a constraint names, and that of a list's element.
func (b *indexer) constraintRefs(c *parse.Constraint) {
	for ; c != nil; c = c.Elem {
		if c.Alias != nil {
			b.refs = append(b.refs, reference(RefDataType, c.Alias))
		}
	}
}

func reference(kind ReferenceKind, ref *parse.TypeRef) ReferenceSymbol {
	return ReferenceSymbol{Kind: kind, Span: ref.Span, TargetName: ref.Name, Qualifier: ref.Qualifier}
}

// FindByName returns the symbol of the given name and kind, or nil.
func (idx *SymbolIndex) FindByName(name string, kind SymbolKind) *Symbol {
	if idx == nil || len(idx.Symbols) == 0 {
		return nil
	}

	if idx.nameIndex != nil {
		for _, sym := range idx.nameIndex[name] {
			if sym.Kind == kind {
				return sym
			}
		}
		return nil
	}

	for i := range idx.Symbols {
		sym := &idx.Symbols[i]
		if sym.Name == name && sym.Kind == kind {
			return sym
		}
	}
	return nil
}

// SymbolAtPosition returns the innermost symbol whose Range contains pos, or nil when none does. The schema
// symbol, whose range is the file, answers only on its name.
func (idx *SymbolIndex) SymbolAtPosition(pos location.Position) *Symbol {
	if idx == nil || len(idx.Symbols) == 0 {
		return nil
	}

	var best *Symbol
	for i := range idx.Symbols {
		sym := &idx.Symbols[i]
		within := sym.Range
		if sym.Kind == SymbolSchema {
			within = sym.Selection
		}
		if within.Contains(pos) && (best == nil || IsSmaller(sym.Range, best.Range)) {
			best = sym
		}
	}
	return best
}

func (idx *SymbolIndex) ReferenceAtPosition(pos location.Position) *ReferenceSymbol {
	if idx == nil || len(idx.References) == 0 {
		return nil
	}

	for i := range idx.References {
		ref := &idx.References[i]
		if ref.Span.Contains(pos) {
			return ref
		}
	}
	return nil
}

// IsSmaller reports whether a covers fewer bytes than b.
func IsSmaller(a, b location.Span) bool {
	return a.End.Offset-a.Start.Offset < b.End.Offset-b.Start.Offset
}
