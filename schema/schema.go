package schema

import (
	"iter"
	"slices"
	"strings"
	"sync"

	"github.com/simon-lentz/yammm/location"
)

// Schema is a compiled schema. It is immutable and safe for concurrent use.
type Schema struct{ *schemaState }

// IsZero reports whether the handle names no record.
func (s Schema) IsZero() bool { return s.schemaState == nil }

type schemaState struct {
	name          string
	sourceID      location.SourceID
	span          location.Span
	doc           string
	types         []Type
	dataTypes     []DataType
	imports       []Import
	sources       Sources
	moduleRoot    string
	typeByName    map[string]Type
	dataByName    map[string]DataType
	importByAlias map[string]Import
	sealed        bool

	// Set by ensureClosure.
	closureOnce sync.Once
	closure     []Schema
	typeByID    map[TypeID]Type
}

func newSchema(
	name string,
	sourceID location.SourceID,
	span location.Span,
	doc string,
) Schema {
	return Schema{&schemaState{
		name:          name,
		sourceID:      sourceID,
		span:          span,
		doc:           doc,
		typeByName:    make(map[string]Type),
		dataByName:    make(map[string]DataType),
		importByAlias: make(map[string]Import),
	}}
}

func (s Schema) Name() string {
	return s.name
}

func (s Schema) SourceID() location.SourceID {
	return s.sourceID
}

func (s Schema) Span() location.Span {
	return s.span
}

func (s Schema) Documentation() string {
	return s.doc
}

// Type returns the type this schema declares under name. [Schema.ResolveType] also finds an imported type.
func (s Schema) Type(name string) (Type, bool) {
	t, ok := s.typeByName[name]
	return t, ok
}

// Types returns an iterator over the types this schema declares, in declaration order.
func (s Schema) Types() iter.Seq[Type] {
	return slices.Values(s.types)
}

// ResolveTypeName resolves a bare name to a type this schema declares, and "alias.Name" to a type of a schema
// this schema imports directly. A transitively imported type has no name this resolves, and [Schema.TypeByID]
// addresses it.
func (s Schema) ResolveTypeName(name string) (Type, bool) {
	return s.ResolveType(typeRefFromName(name))
}

// typeRefFromName reads a name holding a dot after its first byte as "alias.Name". Any other spelling, one
// with a leading dot included, is local.
func typeRefFromName(name string) TypeRef {
	if idx := strings.Index(name, "."); idx > 0 {
		return newTypeRef(name[:idx], name[idx+1:], location.Span{})
	}
	return localTypeRef(name, location.Span{})
}

// ResolveType resolves an unqualified reference to a type this schema declares, and a qualified one to a type
// of the schema imported under that alias.
func (s Schema) ResolveType(ref TypeRef) (Type, bool) {
	if ref.qualifier == "" {
		return s.Type(ref.name)
	}
	imp, ok := s.ImportByAlias(ref.qualifier)
	if !ok {
		return Type{}, false
	}
	return imp.Schema().Type(ref.name)
}

// DataType returns the data type this schema declares under name. [Schema.ResolveDataType] also finds an
// imported one.
func (s Schema) DataType(name string) (DataType, bool) {
	d, ok := s.dataByName[name]
	return d, ok
}

// DataTypes returns an iterator over the data types this schema declares, in declaration order.
func (s Schema) DataTypes() iter.Seq[DataType] {
	return slices.Values(s.dataTypes)
}

// ResolveDataType resolves a datatype name as [Schema.ResolveTypeName] resolves a type name.
func (s Schema) ResolveDataType(name string) (DataType, bool) {
	ref := typeRefFromName(name)
	if ref.qualifier == "" {
		return s.DataType(ref.name)
	}
	imp, ok := s.ImportByAlias(ref.qualifier)
	if !ok {
		return DataType{}, false
	}
	return imp.Schema().DataType(ref.name)
}

func (s Schema) Imports() iter.Seq[Import] {
	return slices.Values(s.imports)
}

func (s Schema) ImportByAlias(alias string) (Import, bool) {
	i, ok := s.importByAlias[alias]
	return i, ok
}

// FindImportAlias returns the alias of the import that resolves to path, and false if none does.
func (s Schema) FindImportAlias(path location.SourceID) (string, bool) {
	for _, imp := range s.imports {
		if imp.resolvedSourceID == path {
			return imp.alias, true
		}
	}
	return "", false
}

// Sources returns the source content a load held, for diagnostic rendering.
func (s Schema) Sources() Sources {
	return s.sources
}

// ModuleRoot returns the canonical root the load resolved module-style imports against, which every schema of
// one load records. Under [WithSyntheticRoot] it is the synthetic root. It is "" when no root was in play,
// for [LoadString] and for a [LoadSourcesWithEntry] given no root.
func (s Schema) ModuleRoot() string {
	return s.moduleRoot
}

func (s Schema) seal() {
	if s.sealed {
		panic("schema: sealed twice")
	}
	s.sealed = true
}

func (s Schema) setTypes(types []Type) {
	if s.sealed {
		panic("schema: cannot mutate sealed schema")
	}
	s.types = types
	clear(s.typeByName)
	for _, t := range types {
		s.typeByName[t.name] = t
	}
}

func (s Schema) setDataTypes(dataTypes []DataType) {
	if s.sealed {
		panic("schema: cannot mutate sealed schema")
	}
	s.dataTypes = dataTypes
	clear(s.dataByName)
	for _, d := range dataTypes {
		s.dataByName[d.name] = d
	}
}

func (s Schema) setImports(imports []Import) {
	if s.sealed {
		panic("schema: cannot mutate sealed schema")
	}
	s.imports = imports
	clear(s.importByAlias)
	for _, i := range imports {
		s.importByAlias[i.alias] = i
	}
}

func (s Schema) setSources(sources Sources) {
	if s.sealed {
		panic("schema: cannot mutate sealed schema")
	}
	s.sources = sources
}

func (s Schema) setModuleRoot(root string) {
	if s.sealed {
		panic("schema: cannot mutate sealed schema")
	}
	s.moduleRoot = root
}
