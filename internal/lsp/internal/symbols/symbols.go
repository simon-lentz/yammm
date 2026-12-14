package symbols

import (
	"cmp"
	"fmt"
	"slices"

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
	Name       string
	Kind       SymbolKind
	SourceID   location.SourceID
	Range      location.Span // the whole declaration
	Selection  location.Span // the name alone
	ParentName string        // the owning schema or type
	Detail     string
	Data       any // the schema record: a handle such as schema.Type, or schema.Property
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

// SymbolIndex holds the symbols and references of one schema.
type SymbolIndex struct {
	// Symbols and References are sorted by start position.
	Symbols    []Symbol
	References []ReferenceSymbol
	// nameIndex maps a name to its symbols. It is nil for an index built by hand.
	nameIndex map[string][]*Symbol
}

func ExtractSymbols(s schema.Schema) []Symbol {
	if s.IsZero() {
		return nil
	}

	var symbols []Symbol
	schemaName := s.Name()
	sourceID := s.SourceID()

	symbols = append(symbols, Symbol{
		Name:      schemaName,
		Kind:      SymbolSchema,
		SourceID:  sourceID,
		Range:     s.Span(),
		Selection: s.Span(), // the schema has no span for its name alone
		Detail:    fmt.Sprintf("schema %q", schemaName),
	})

	for imp := range s.Imports() {
		symbols = append(symbols, Symbol{
			Name:       imp.Alias(),
			Kind:       SymbolImport,
			SourceID:   sourceID,
			Range:      imp.Span(),
			Selection:  imp.Span(),
			ParentName: schemaName,
			Detail:     fmt.Sprintf("import %q as %s", imp.Path(), imp.Alias()),
			Data:       imp,
		})
	}

	for dt := range s.DataTypes() {
		name := dt.Name()
		symbols = append(symbols, Symbol{
			Name:       name,
			Kind:       SymbolDataType,
			SourceID:   sourceID,
			Range:      dt.Span(),
			Selection:  dt.Span(),
			ParentName: schemaName,
			Detail:     fmt.Sprintf("datatype %s = %s", name, dt.Constraint().String()),
			Data:       dt,
		})
	}

	for t := range s.Types() {
		symbols = append(symbols, extractTypeSymbols(t, schemaName, sourceID)...)
	}

	sortSymbolsByPosition(symbols)

	return symbols
}

func extractTypeSymbols(t schema.Type, schemaName string, sourceID location.SourceID) []Symbol {
	var symbols []Symbol

	detail := "type " + t.Name()
	if t.IsAbstract() {
		detail = "abstract " + detail
	}
	if t.IsPart() {
		detail = "part " + detail
	}

	symbols = append(symbols, Symbol{
		Name:       t.Name(),
		Kind:       SymbolType,
		SourceID:   sourceID,
		Range:      t.Span(),
		Selection:  t.NameSpan(),
		ParentName: schemaName,
		Detail:     detail,
		Data:       t,
	})

	typeName := t.Name()

	for prop := range t.Properties() {
		symbols = append(symbols, Symbol{
			Name:       prop.Name(),
			Kind:       SymbolProperty,
			SourceID:   sourceID,
			Range:      prop.Span(),
			Selection:  prop.Span(),
			ParentName: typeName,
			Detail:     FormatPropertyDetail(prop),
			Data:       prop,
		})
	}

	for rel := range t.Associations() {
		symbols = append(symbols, Symbol{
			Name:       rel.Name(),
			Kind:       SymbolAssociation,
			SourceID:   sourceID,
			Range:      rel.Span(),
			Selection:  rel.Span(),
			ParentName: typeName,
			Detail:     formatRelationDetail(rel, "-->"),
			Data:       rel,
		})
	}

	for rel := range t.Compositions() {
		symbols = append(symbols, Symbol{
			Name:       rel.Name(),
			Kind:       SymbolComposition,
			SourceID:   sourceID,
			Range:      rel.Span(),
			Selection:  rel.Span(),
			ParentName: typeName,
			Detail:     formatRelationDetail(rel, "*->"),
			Data:       rel,
		})
	}

	for inv := range t.Invariants() {
		symbols = append(symbols, Symbol{
			Name:       inv.Name(),
			Kind:       SymbolInvariant,
			SourceID:   sourceID,
			Range:      inv.Span(),
			Selection:  inv.Span(),
			ParentName: typeName,
			Detail:     "invariant: " + inv.Name(),
			Data:       inv,
		})
	}

	return symbols
}

func ExtractReferences(s schema.Schema) []ReferenceSymbol {
	if s.IsZero() {
		return nil
	}

	var refs []ReferenceSymbol

	for t := range s.Types() {
		// One per spelling, so each answers at its own position.
		for ref := range t.ExtendsClause() {
			refs = append(refs, ReferenceSymbol{
				Kind:       RefExtends,
				Span:       ref.Span(),
				TargetName: ref.Name(),
				Qualifier:  ref.Qualifier(),
			})
		}

		for prop := range t.Properties() {
			dtRef := prop.DataTypeRef()
			if !dtRef.IsZero() {
				refs = append(refs, ReferenceSymbol{
					Kind:       RefDataType,
					Span:       dtRef.Span(),
					TargetName: dtRef.Name(),
					Qualifier:  dtRef.Qualifier(),
				})
			}
		}

		for rel := range t.Associations() {
			target := rel.Target()
			refs = append(refs, ReferenceSymbol{
				Kind:       RefTarget,
				Span:       target.Span(),
				TargetName: target.Name(),
				Qualifier:  target.Qualifier(),
			})
			for prop := range rel.Properties() {
				dtRef := prop.DataTypeRef()
				if !dtRef.IsZero() {
					refs = append(refs, ReferenceSymbol{
						Kind:       RefDataType,
						Span:       dtRef.Span(),
						TargetName: dtRef.Name(),
						Qualifier:  dtRef.Qualifier(),
					})
				}
			}
		}
		for rel := range t.Compositions() {
			target := rel.Target()
			refs = append(refs, ReferenceSymbol{
				Kind:       RefTarget,
				Span:       target.Span(),
				TargetName: target.Name(),
				Qualifier:  target.Qualifier(),
			})
		}
	}

	sortReferencesByPosition(refs)

	return refs
}

func BuildSymbolIndex(s schema.Schema) *SymbolIndex {
	syms := ExtractSymbols(s)

	nameIdx := make(map[string][]*Symbol, len(syms))
	for i := range syms {
		sym := &syms[i]
		nameIdx[sym.Name] = append(nameIdx[sym.Name], sym)
	}

	return &SymbolIndex{
		Symbols:    syms,
		References: ExtractReferences(s),
		nameIndex:  nameIdx,
	}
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

// SymbolAtPosition returns the smallest symbol whose Range contains pos, or nil when none does.
func (idx *SymbolIndex) SymbolAtPosition(pos location.Position) *Symbol {
	if idx == nil || len(idx.Symbols) == 0 {
		return nil
	}

	var best *Symbol
	for i := range idx.Symbols {
		sym := &idx.Symbols[i]
		if sym.Range.Contains(pos) {
			if best == nil || IsSmaller(sym.Range, best.Range) {
				best = sym
			}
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

func FormatPropertyDetail(p schema.Property) string {
	var detail string
	if c := p.Constraint(); c != nil {
		detail = p.Name() + " " + c.String()
	} else {
		detail = p.Name() + " <unknown>"
	}
	if p.IsPrimaryKey() {
		detail += " primary"
	}
	if p.IsRequired() {
		detail += " required"
	}
	return detail
}

func formatRelationDetail(r schema.Relation, arrow string) string {
	mult := "one"
	if r.IsMany() {
		mult = "many"
	}
	return fmt.Sprintf("%s %s (%s) %s", arrow, r.Name(), mult, r.Target().String())
}

func sortSymbolsByPosition(symbols []Symbol) {
	slices.SortFunc(symbols, func(a, b Symbol) int {
		return positionCompare(a.Range.Start, b.Range.Start)
	})
}

func sortReferencesByPosition(refs []ReferenceSymbol) {
	slices.SortFunc(refs, func(a, b ReferenceSymbol) int {
		return positionCompare(a.Span.Start, b.Span.Start)
	})
}

func positionCompare(a, b location.Position) int {
	return cmp.Or(
		cmp.Compare(a.Line, b.Line),
		cmp.Compare(a.Column, b.Column),
	)
}

// IsSmaller reports whether a covers fewer lines than b, or fewer columns when each is on one line.
func IsSmaller(a, b location.Span) bool {
	aLines := a.End.Line - a.Start.Line
	bLines := b.End.Line - b.Start.Line
	if aLines != bLines {
		return aLines < bLines
	}
	if a.Start.Line == a.End.Line && b.Start.Line == b.End.Line {
		return (a.End.Column - a.Start.Column) < (b.End.Column - b.Start.Column)
	}
	return false
}
