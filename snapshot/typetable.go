package snapshot

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

// tableMissError reports a type identity the writer denotes and the types table does not hold.
type tableMissError struct {
	id       schema.TypeID
	position string
}

func (e *tableMissError) Error() string {
	return fmt.Sprintf("type %s at %s position is absent from the types table", e.id, e.position)
}

// schemaNames maps the source identity of each schema in the import closure to its name, which the closure
// holds once.
type schemaNames map[location.SourceID]string

func newSchemaNames(s schema.Schema) schemaNames {
	names := make(schemaNames)
	for cs := range s.Closure() {
		names[cs.SourceID()] = cs.Name()
	}
	return names
}

// entry renders id as the document states it. The closure names id, since no snapshot holds an identity
// outside it.
func (n schemaNames) entry(id schema.TypeID) typeTableEntry {
	return typeTableEntry{Schema: n[id.SchemaPath()], Name: id.Name()}
}

// typeTable is the types section under construction: every type identity the document denotes, ordered by
// schema name and type name.
type typeTable struct {
	entries []typeTableEntry
	index   map[schema.TypeID]int
}

// ref renders id as "schema#name", or as itself when the table does not hold it.
func (tt *typeTable) ref(id schema.TypeID) string {
	if row, ok := tt.index[id]; ok {
		return TypeRef(tt.entries[row]).String()
	}
	return id.String()
}

// rowRef returns the table row of id. A miss means [buildTypeTable] did not reach a position the writer
// emits.
func (tt *typeTable) rowRef(id schema.TypeID, position string) (*int, error) {
	row, ok := tt.index[id]
	if !ok {
		return nil, &tableMissError{id: id, position: position}
	}
	return &row, nil
}

// buildTypeTable collects every type identity the view denotes. An unresolved target has no instance, so the
// table can hold a type no instance has.
func buildTypeTable(view *writerView, names schemaNames) *typeTable {
	seen := make(map[schema.TypeID]struct{})

	var collectInstance func(inst graph.Instance)
	collectInstance = func(inst graph.Instance) {
		seen[inst.TypeID()] = struct{}{}
		for _, relName := range inst.ComposedRelations() {
			for child := range inst.Composed(relName) {
				collectInstance(child)
			}
		}
	}

	for _, group := range view.groups {
		seen[group.id] = struct{}{}
		for _, inst := range group.instances {
			collectInstance(inst)
			for e := range view.snap.EdgesFrom(inst) {
				seen[e.Target().TypeID()] = struct{}{}
			}
		}
	}

	for _, d := range view.duplicates {
		collectInstance(d.Instance())
		seen[d.Conflict().TypeID()] = struct{}{}
	}

	for _, u := range view.unresolved {
		seen[u.Source().TypeID()] = struct{}{}
		seen[u.TargetType()] = struct{}{}
	}

	// Ordered by the rendered row: a TypeID holds a source path, so its order would change the bytes when one
	// schema text loads from another directory.
	ids := slices.SortedFunc(maps.Keys(seen), func(a, b schema.TypeID) int {
		ea, eb := names.entry(a), names.entry(b)
		if c := cmp.Compare(ea.Schema, eb.Schema); c != 0 {
			return c
		}
		return cmp.Compare(ea.Name, eb.Name)
	})

	tt := &typeTable{
		entries: make([]typeTableEntry, 0, len(ids)),
		index:   make(map[schema.TypeID]int, len(ids)),
	}
	for i, id := range ids {
		tt.entries = append(tt.entries, names.entry(id))
		tt.index[id] = i
	}
	return tt
}

// resolveTypeTable binds each table row to a schema type. A row the closure does not declare draws an Error,
// as does a second row carrying one identity.
func (sd *streamDecoder) resolveTypeTable() {
	sd.tableIDs = make([]schema.TypeID, len(sd.typeTable))

	// A repeated row binds as its first row does, so a row the closure does not declare draws one issue.
	firstRow := make([]int, len(sd.typeTable))
	seen := make(map[typeTableEntry]int, len(sd.typeTable))
	for i, e := range sd.typeTable {
		firstRow[i] = i
		if first, dup := seen[e]; dup {
			firstRow[i] = first
			sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
				fmt.Sprintf("types table rows %d and %d carry one identity %s", first, i, sd.duplicateEntryText(e))).Build())
			continue
		}
		seen[e] = i
	}

	if sd.schema.IsZero() {
		return
	}
	for i, e := range sd.typeTable {
		if first := firstRow[i]; first != i {
			sd.tableIDs[i] = sd.tableIDs[first]
			continue
		}
		if t, ok := typeByWireID(sd.schema, e.Schema, e.Name); ok {
			sd.tableIDs[i] = t.ID()
			continue
		}
		sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_UNKNOWN_TYPE,
			fmt.Sprintf("types table row %d names %s, which the import closure does not declare",
				i, sd.entryText(e))).
			WithDetail(diag.DetailKeyType, TypeRef(e).String()).
			Build())
	}
}

// typeAt returns the type at a row of the types table, or false on a read without a schema. A read with one
// stops before the body when a row resolves to no type.
func (sd *streamDecoder) typeAt(row int) (schema.Type, bool) {
	if sd.schema.IsZero() {
		return schema.Type{}, false
	}
	return sd.schema.TypeByID(sd.tableIDs[row])
}

// rowAt resolves a nullable row reference without reporting it.
func (sd *streamDecoder) rowAt(row *int) (int, bool) {
	if row == nil || *row < 0 || *row >= len(sd.typeTable) {
		return 0, false
	}
	return *row, true
}

// requireRow is rowAt with a diagnostic. position runs only when the reference does not resolve, since the
// walk asks for a row per edge and per composed child.
func (sd *streamDecoder) requireRow(row *int, position func() string) (int, bool) {
	if r, ok := sd.rowAt(row); ok {
		return r, true
	}
	if row == nil {
		sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
			position()+" carries no types-table row").Build())
		return 0, false
	}
	sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
		fmt.Sprintf("%s references types table row %d, which holds %d rows",
			position(), *row, len(sd.typeTable))).Build())
	return 0, false
}

func (sd *streamDecoder) refAt(row int) string {
	if row < 0 || row >= len(sd.typeTable) {
		return fmt.Sprintf("types[%d]", row)
	}
	return TypeRef(sd.typeTable[row]).String()
}

// refText is refAt for a message. A row the schema does not resolve is the document's text, so it is cut
// ([streamDecoder.entryText]).
func (sd *streamDecoder) refText(row int) string {
	if !sd.rowWritten(row) {
		return sd.refAt(row)
	}
	return sd.entryText(sd.typeTable[row])
}

// refQuoted is refText for a message that quotes the identity. A cut row quotes each part, so the type name
// survives.
func (sd *streamDecoder) refQuoted(row int) string {
	if !sd.rowWritten(row) {
		return strconv.Quote(sd.refAt(row))
	}
	e := sd.typeTable[row]
	if whole := TypeRef(e).String(); diag.QuoteValue(whole) == strconv.Quote(whole) {
		return strconv.Quote(whole)
	}
	return diag.QuoteValue(e.Schema) + "#" + diag.QuoteValue(e.Name)
}

// rowWritten reports whether row is a types-table row the schema does not resolve.
func (sd *streamDecoder) rowWritten(row int) bool {
	if row < 0 || row >= len(sd.typeTable) {
		return false
	}
	return sd.tableIDs[row].IsZero()
}

// entryText renders a row the schema does not resolve: the schema name whole when the import closure holds
// it, and each other part cut.
func (sd *streamDecoder) entryText(e typeTableEntry) string {
	schemaName := diag.CutValue(e.Schema)
	if sd.closureHolds(e.Schema) {
		schemaName = e.Schema
	}
	return schemaName + "#" + diag.CutValue(e.Name)
}

func (sd *streamDecoder) closureHolds(name string) bool {
	if sd.schema.IsZero() {
		return false
	}
	if sd.closureNames == nil {
		closure := slices.Collect(sd.schema.Closure())
		sd.closureNames = make(map[string]struct{}, len(closure))
		for _, cs := range closure {
			sd.closureNames[cs.Name()] = struct{}{}
		}
	}
	_, ok := sd.closureNames[name]
	return ok
}

// duplicateEntryText renders a repeated row before the table is resolved: whole where the schema declares it.
func (sd *streamDecoder) duplicateEntryText(e typeTableEntry) string {
	if !sd.schema.IsZero() {
		if _, ok := typeByWireID(sd.schema, e.Schema, e.Name); ok {
			return TypeRef(e).String()
		}
	}
	return sd.entryText(e)
}

func (sd *streamDecoder) typeRefs() []TypeRef {
	refs := make([]TypeRef, len(sd.typeTable))
	for i, e := range sd.typeTable {
		refs[i] = TypeRef(e)
	}
	return refs
}
