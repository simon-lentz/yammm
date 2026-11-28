package gogen

import (
	"errors"
	"fmt"
	"go/build/constraint"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/simon-lentz/yammm/internal/hostpath"
	"github.com/simon-lentz/yammm/internal/source"

	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

// closureTypes returns every type across the schema closure (entry + imports),
// so emission is identical for single-file and imported schemas.
func (g *generator) closureTypes() []schema.Type {
	var out []schema.Type
	for sc := range g.schema.Closure() {
		out = append(out, slices.Collect(sc.Types())...)
	}
	return out
}

// emitTypes writes one struct per type in the closure, deterministic order.
// Abstract and part types are emitted too (part types are referenced by
// compositions; abstract types document the schema even though inheritance is
// flattened, so no field embeds them).
func (g *generator) emitTypes() error {
	for _, t := range g.closureTypes() {
		if err := g.emitType(t); err != nil {
			return err
		}
	}
	return nil
}

// emitNamedTypes emits a named Go type for every DataType,
// and one for every inline-enum field, each enum with its value constants. An
// inline enum inherited by several types yields one named type per owner.
func (g *generator) emitNamedTypes() error {
	for sc := range g.schema.Closure() {
		for dt := range sc.DataTypes() {
			name, ok := g.names.goDataType(dt)
			if !ok {
				return fmt.Errorf("gogen: no Go name for datatype %q", dt.Name())
			}
			// A temporal DataType is its own carrier: a defined type over the
			// Date struct would inherit no method, so it embeds time.Time itself.
			if _, isDate := dt.Constraint().(schema.DateConstraint); isDate {
				g.dateCodec = true
				writeDateDecl(g.buf, name)
				continue
			}
			if _, isTimestamp := dt.Constraint().(schema.TimestampConstraint); isTimestamp {
				g.emitTimestampDecl(name)
				continue
			}
			if lc, isList := dt.Constraint().(schema.ListConstraint); isList {
				if ec, ok := inlineEnum(lc); ok {
					elem, ok := g.names.goDataTypeElement(dt)
					if !ok {
						return fmt.Errorf("gogen: no Go name for datatype %q", dt.Name())
					}
					fmt.Fprintf(g.buf, "type %s string\n\n", elem)
					g.emitEnumConsts(elem, g.names.elementKeys[dt], ec.Values())
				}
			}
			base, err := g.dataTypeBase(sc, dt)
			if err != nil {
				return fmt.Errorf("gogen: datatype %q: %w", dt.Name(), err)
			}
			fmt.Fprintf(g.buf, "type %s %s\n\n", name, base)
			if resolved := schema.ResolveAlias(dt.Constraint()); resolved.Kind() == schema.KindEnum {
				ec, ok := resolved.(schema.EnumConstraint)
				if !ok {
					return fmt.Errorf("gogen: datatype %q has Enum kind without EnumConstraint", dt.Name())
				}
				g.emitEnumConsts(name, g.names.dtKeys[dt], ec.Values())
			}
		}
	}
	for _, t := range g.closureTypes() {
		g.emitInlineEnums(g.typeOwner(t), slices.Collect(t.AllProperties()))
	}
	for _, e := range g.edges {
		g.emitInlineEnums(g.edgeOwner(e), slices.Collect(e.rel.Properties()))
	}
	return nil
}

// emitInlineEnums emits the named type and value constants of every property
// in props that declares an enum inline, as its own constraint or as the
// innermost element of the Lists it nests.
func (g *generator) emitInlineEnums(owner fieldOwner, props []schema.Property) {
	for _, p := range props {
		ec, ok := inlineEnum(p.Constraint())
		if !ok {
			continue
		}
		key := enumKey{owner: owner.enum.key, property: p.Name()}
		name := g.names.inlineEnum[key]
		fmt.Fprintf(g.buf, "type %s string\n\n", name)
		g.emitEnumConsts(name, g.names.enumKeys[key], ec.Values())
	}
}

// inlineEnum returns the enum c declares inline: c itself, or the innermost
// element of the Lists it nests. A DataType reference at any depth is not
// inline, whatever it resolves to.
func inlineEnum(c schema.Constraint) (schema.EnumConstraint, bool) {
	for {
		lc, ok := c.(schema.ListConstraint)
		if !ok {
			ec, ok := c.(schema.EnumConstraint)
			return ec, ok
		}
		c = lc.Element()
	}
}

// typeOwner is the owner of a type's struct fields.
func (g *generator) typeOwner(t schema.Type) fieldOwner {
	return fieldOwner{label: "type " + strconv.Quote(t.Name()), enum: enumOwner{key: typeKey(t)}}
}

// edgeOwner is the owner of an association's EDGE_ struct fields.
func (g *generator) edgeOwner(e edgeRec) fieldOwner {
	return fieldOwner{label: "association " + strconv.Quote(e.rel.Name()), enum: enumOwner{key: edgeKey(e)}}
}

// fieldOwner is the struct a field is emitted into: a label for errors and
// the owner its inline enums are named for.
type fieldOwner struct {
	label string
	enum  enumOwner
}

// dataTypeBase returns the Go type a non-temporal DataType is defined over. A
// List whose innermost element names another DataType keeps that DataType's Go
// name at every depth, resolved in sc, the schema that declares dt.
func (g *generator) dataTypeBase(sc schema.Schema, dt schema.DataType) (string, error) {
	lc, ok := dt.Constraint().(schema.ListConstraint)
	if !ok {
		return g.goBaseType(dt.Constraint())
	}
	elemEnum := func() (string, error) {
		name, ok := g.names.goDataTypeElement(dt)
		if !ok {
			return "", fmt.Errorf("gogen: no Go name for datatype %q", dt.Name())
		}
		return name, nil
	}
	return g.listType(lc, elemEnum, func(ac schema.AliasConstraint) (string, error) {
		target, err := dataTypeTarget(sc, ac)
		if err != nil {
			return "", err
		}
		return g.dataTypeGoName(target)
	})
}

// dataTypeTarget returns the DataType ac names, resolved in sc, the schema
// whose declaration holds the reference.
func dataTypeTarget(sc schema.Schema, ac schema.AliasConstraint) (schema.DataType, error) {
	target, ok := sc.ResolveDataType(ac.DataTypeName())
	if !ok {
		return schema.DataType{}, fmt.Errorf("gogen: reference to unresolved datatype %q", ac.DataTypeName())
	}
	return target, nil
}

// dataTypeGoName returns target's Go name.
func (g *generator) dataTypeGoName(target schema.DataType) (string, error) {
	goName, ok := g.names.goDataType(target)
	if !ok {
		return "", fmt.Errorf("gogen: no Go name for datatype %q", target.Name())
	}
	return goName, nil
}

// listType renders a List: one "[]" per level around elemName's answer for an
// innermost DataType, or elemEnum's for an inline enum; else goBaseType's.
func (g *generator) listType(lc schema.ListConstraint, elemEnum func() (string, error), elemName func(schema.AliasConstraint) (string, error)) (string, error) {
	depth := 1
	elem := lc.Element()
	for {
		inner, ok := elem.(schema.ListConstraint)
		if !ok {
			break
		}
		depth++
		elem = inner.Element()
	}
	var name string
	switch e := elem.(type) {
	case schema.AliasConstraint:
		n, err := elemName(e)
		if err != nil {
			return "", err
		}
		name = n
	case schema.EnumConstraint:
		n, err := elemEnum()
		if err != nil {
			return "", err
		}
		name = n
	default:
		return g.goBaseType(lc)
	}
	return strings.Repeat("[]", depth) + name, nil
}

// emitEnumConsts emits one value constant of type enumGoName per value, in
// declaration order, each under the name the table gave it for enumKey, the
// enum's exact spelling.
func (g *generator) emitEnumConsts(enumGoName, enumKey string, values []string) {
	g.buf.WriteString("const (\n")
	for _, v := range values {
		constName := g.names.consts[constKey{enum: enumKey, value: v}]
		fmt.Fprintf(g.buf, "%s %s = %s\n", constName, enumGoName, strconv.Quote(v))
	}
	g.buf.WriteString(")\n\n")
}

// registerDataTypeFields records the DataType each type and edge property
// names, directly or as its innermost List element, resolved from the
// constraint in the declaring schema: an inherited reference is relative to
// its parent's schema.
func (g *generator) registerDataTypeFields() error {
	record := func(sc schema.Schema, kind, owner string, p schema.Property) error {
		ac, ok := innermostDataType(p.Constraint())
		if !ok {
			return nil
		}
		target, err := dataTypeTarget(sc, ac)
		if err != nil {
			return fmt.Errorf("gogen: %s %q property %q: %w", kind, owner, p.Name(), err)
		}
		g.dtFields[p] = target
		return nil
	}
	for sc := range g.schema.Closure() {
		for t := range sc.Types() {
			for p := range t.Properties() { // OWN type properties
				if err := record(sc, "type", t.Name(), p); err != nil {
					return err
				}
			}
			for rel := range t.Associations() { // OWN associations' edge properties
				for ep := range rel.Properties() {
					if err := record(sc, "edge", rel.Name(), ep); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

// collectEdges records every declared association with its declaring type and
// its target, which resolves in the declaring schema, where the relation's ref
// is written. An inheriting type shares the relation record, so each
// association is recorded once.
func (g *generator) collectEdges() error {
	for sc := range g.schema.Closure() {
		for t := range sc.Types() {
			for rel := range t.Associations() { // OWN associations only
				target, ok := sc.ResolveType(rel.Target())
				if !ok {
					return fmt.Errorf("gogen: association %q target %q unresolved", rel.Name(), rel.Target().String())
				}
				// The target is guaranteed to have a primary key: schema completion rejects
				// both a PK-less concrete type and an association whose target has no primary
				// key (diag.E_NO_PRIMARY_KEY), so an association never resolves to a PK-less
				// target here — the EDGE_ Where block always has at least one field.
				g.edges = append(g.edges, edgeRec{rel: rel, owner: t, target: target})
			}
		}
	}
	return nil
}

// emitComposition writes a composition's field. The child is named by
// rel.TargetID, which is absolute, because an inherited composition's syntactic
// ref is relative to its declaring schema.
func (g *generator) emitComposition(rel schema.Relation, fields map[string]string) error {
	childName, ok := g.names.goType(rel.TargetID())
	if !ok {
		return fmt.Errorf("gogen: composition %q target %q has no Go name", rel.Name(), rel.TargetID().String())
	}
	field := fields[rel.FieldName()]
	// Every composition is a slice, (one) included: an instance document holds
	// an array for every multiplicity, and a slice also keeps a composition
	// cycle legal as a Go type.
	fmt.Fprintf(g.buf, "%s []*%s %s\n", field, childName, jsonTag(rel.FieldName(), relationOmit(rel)))
	return nil
}

// emitAssociation writes an association's field, which points at the EDGE_
// struct its declaring type emits.
func (g *generator) emitAssociation(rel schema.Relation, fields map[string]string) error {
	edgeName, ok := g.names.edges[rel]
	if !ok {
		return fmt.Errorf("gogen: association %q (owner %q) has no registered EDGE_ name", rel.Name(), rel.Owner())
	}
	field := fields[rel.FieldName()]
	star := "*"
	if rel.IsMany() {
		star = "[]*"
	}
	// A pointer even for a required (one): a required-one relation cycle
	// rendered as a value type would be an illegal recursive Go type.
	fmt.Fprintf(g.buf, "%s %s%s %s\n", field, star, edgeName, jsonTag(rel.FieldName(), relationOmit(rel)))
	return nil
}

// emitGraph writes the Graph aggregate: one slice field per concrete type the
// entry schema can name, keyed by its [schema.AddressableTag], which no two such
// types share. It needs no key check, since a load refuses a concrete type with
// no primary key, so every field's type can hold a root.
func (g *generator) emitGraph() error {
	g.buf.WriteString("type Graph struct {\n")
	for _, t := range g.closureTypes() {
		if t.IsAbstract() || t.IsPart() {
			continue
		}
		key, ok := schema.AddressableTag(g.schema, t.ID())
		if !ok {
			continue
		}
		name, ok := g.names.goType(t.ID())
		if !ok {
			return fmt.Errorf("gogen: no Go name for type %q", t.Name())
		}
		fmt.Fprintf(g.buf, "%s []*%s %s\n", name, name, jsonTag(key, "omitempty"))
	}
	g.buf.WriteString("}\n\n")
	return nil
}

// emitEdgeStructs writes one struct per declared association: the target's
// primary keys as flattened "_target_" fields, then the edge properties, the
// shape an instance document gives an edge.
func (g *generator) emitEdgeStructs() error {
	for _, e := range g.edges {
		fmt.Fprintf(g.buf, "type %s struct {\n", g.names.edges[e.rel])

		var wires []fieldWire
		for pk := range e.target.PrimaryKeys() {
			wires = append(wires, fieldWire{wire: "_target_" + pk.Name(), bare: "Target" + g.names.ident(pk.Name())})
		}
		wires = g.propertyWires(wires, slices.Collect(e.rel.Properties()))
		fields := fieldNames(wires)
		for pk := range e.target.PrimaryKeys() {
			typ, err := g.goFieldType(g.typeOwner(e.target), pk)
			if err != nil {
				return err
			}
			fmt.Fprintf(g.buf, "%s %s %s\n", fields["_target_"+pk.Name()], typ, jsonTag("_target_"+pk.Name(), ""))
		}
		owner := g.edgeOwner(e)
		for p := range e.rel.Properties() {
			if err := g.emitField(owner, p, fields); err != nil {
				return err
			}
		}
		g.buf.WriteString("}\n\n")
	}
	return nil
}

// emitSerializedModel embeds every source the load held under its key, the
// SerializedSources/SerializedEntry pair and SchemaHash. It records the store,
// the entry key and the hash as emitted, which is what finish checks.
func (g *generator) emitSerializedModel() error {
	srcs := g.schema.Sources()
	ids := srcs.SourceIDs()
	keys, err := embeddedKeys(g.schema, g.keys, ids)
	if err != nil {
		return err
	}
	g.entryKey = keys[g.schema.SourceID()]
	g.embedded = make(map[string][]byte, len(ids))

	g.buf.WriteString("// serializedSources holds every source the schema's load held, keyed by\n")
	g.buf.WriteString("// the name the re-load registers it under, as verbatim .yammm text. Read\n")
	g.buf.WriteString("// it through SerializedSources below.\n")
	g.buf.WriteString("var serializedSources = map[string]string{\n")
	for _, id := range ids { // SourceIDs() is sorted/deterministic
		content, _ := srcs.ContentBySource(id)
		key := keys[id]
		g.embedded[key] = content
		fmt.Fprintf(g.buf, "%s: %s,\n", strconv.Quote(key), strconv.Quote(string(content)))
	}
	g.buf.WriteString("}\n\n")

	g.emitUniformSources(g.entryKey)

	g.schemaHash = schema.StructuralHash(g.schema)
	fmt.Fprintf(g.buf, "const SchemaHash = %q\n", g.schemaHash)
	return nil
}

// emitUniformSources writes the SerializedSources/SerializedEntry pair. The
// accessor copies the store on every call, so no caller can mutate it.
func (g *generator) emitUniformSources(entryKey string) {
	g.buf.WriteString("// SerializedEntry is the entry-point key into SerializedSources.\n")
	fmt.Fprintf(g.buf, "const SerializedEntry = %s\n\n", strconv.Quote(entryKey))

	g.buf.WriteString("// SerializedSources returns every source the schema's load held, keyed by\n")
	g.buf.WriteString("// the name the re-load registers it under. Re-load with:\n")
	g.buf.WriteString("//\n")
	g.buf.WriteString("//\tschema.LoadSourcesWithEntry(ctx, SerializedSources(), SerializedEntry,\n")
	g.buf.WriteString("//\t\tschema.WithSyntheticRoot(" + strconv.Quote(recipeRoot) + "))\n")
	g.buf.WriteString("//\n")
	g.buf.WriteString("// The synthetic root keeps the loaded type identities stable: no working\n")
	g.buf.WriteString("// directory, checkout or mount point enters them. Any root WithSyntheticRoot\n")
	g.buf.WriteString("// accepts serves; generation verified this one.\n")
	g.buf.WriteString("func SerializedSources() map[string][]byte {\n")
	g.buf.WriteString("m := make(map[string][]byte, len(serializedSources))\n")
	g.buf.WriteString("for k, v := range serializedSources {\n")
	g.buf.WriteString("m[k] = []byte(v)\n")
	g.buf.WriteString("}\n")
	g.buf.WriteString("return m\n")
	g.buf.WriteString("}\n\n")
}

// embeddedKeys assigns every source of s its key under root; the package doc's
// Embedded Source section states the rule. A source under two keys, or two
// sources under one key, is an error naming both, since the re-load reads the
// store as one map.
func embeddedKeys(s schema.Schema, root keyRoot, ids []location.SourceID) (map[location.SourceID]string, error) {
	keys := map[location.SourceID]string{}
	owners := map[string]location.SourceID{}
	via := map[location.SourceID]string{}
	assign := func(id location.SourceID, key, how string) error {
		if other, taken := owners[key]; taken {
			return fmt.Errorf("gogen: sources %q (%s) and %q (%s) both take the embedded key %q; an embedded model holds one source per key", other, via[other], id, how, key)
		}
		keys[id], owners[key], via[id] = key, id, how
		return nil
	}
	entry := s.SourceID()
	k, err := root.key(entry)
	if err != nil {
		return nil, err
	}
	if err := assign(entry, k, "the entry"); err != nil {
		return nil, err
	}
	for queue := []schema.Schema{s}; len(queue) > 0; queue = queue[1:] {
		sch := queue[0]
		for imp := range sch.Imports() {
			target := imp.ResolvedSourceID()
			ik, err := source.SyntheticImportKey(keys[sch.SourceID()], imp.Path())
			if err != nil {
				return nil, fmt.Errorf("gogen: import %q in %q: %w", imp.Path(), sch.SourceID(), err)
			}
			how := fmt.Sprintf("imported as %q by %q", imp.Path(), sch.SourceID())
			if have, seen := keys[target]; seen {
				if have != ik {
					return nil, fmt.Errorf("gogen: source %q is %s under the key %q and %s under the key %q; an embedded model re-loads a source under one key, so import it by one path", target, via[target], have, how, ik)
				}
				continue
			}
			if err := assign(target, ik, how); err != nil {
				return nil, err
			}
			// A schema a load returned has every import wired.
			queue = append(queue, imp.Schema())
		}
	}
	for _, id := range ids {
		if _, ok := keys[id]; ok {
			continue
		}
		k, err := root.key(id)
		if err != nil {
			return nil, err
		}
		if err := assign(id, k, "under the root"); err != nil {
			return nil, err
		}
	}
	return keys, nil
}

// keyRoot is the root embedded keys are written against: a synthetic root, or
// a directory identity. Both are zero for a synthetic source loaded with no root.
type keyRoot struct {
	synthetic string
	dir       location.SourceID
}

// resolveKeyRoot reads the root from s, or takes a file entry's directory when
// the load recorded none ([holdingDirectory]). A file root is recorded as a
// host path and is re-derived as an identity, since a host path's bytes can
// differ from it.
func resolveKeyRoot(s schema.Schema) (keyRoot, error) {
	root := s.ModuleRoot()
	if root == "" {
		if !s.SourceID().IsFilePath() {
			return keyRoot{}, nil
		}
		dir, err := holdingDirectory(s)
		if err != nil {
			return keyRoot{}, err
		}
		return keyRoot{dir: dir}, nil
	}
	if _, err := location.NewSourceID(root); err == nil {
		return keyRoot{synthetic: root}, nil
	}
	dir, err := location.SourceIDFromPath(root)
	if err != nil {
		return keyRoot{}, fmt.Errorf("gogen: module root %q: %w", root, err)
	}
	return keyRoot{dir: dir}, nil
}

// errOutsideKeyRoot is what [keyRoot.candidate] wraps for a source with no key
// under the root: a wider root may hold it.
var errOutsideKeyRoot = errors.New("the source lies outside the root")

// holdingDirectory returns the directory a file entry loaded with no root keys
// against: the entry's own directory, or the nearest ancestor of it under which
// the re-load's lookup accepts every key and every import ([embeddedKeys]), so
// that no import climbs above the root the re-load bounds imports by. Each
// directory is its identity's text cut and resolved as a host path, so a link
// or a descriptor path in it gets the directory's own identity.
//
// With no such ancestor it returns the nearest directory's error that a wider
// root cannot remove, and the widest directory's when every one names a key
// outside its root ([outsideRoot]).
func holdingDirectory(s schema.Schema) (location.SourceID, error) {
	p := filepath.FromSlash(path.Dir(s.SourceID().String()))
	entryDir, err := location.SourceIDFromPath(p)
	if err != nil {
		// The message names p once: a path error's own path is p's resolution.
		if pe, ok := errors.AsType[*fs.PathError](err); ok {
			err = pe.Err
		}
		return location.SourceID{}, fmt.Errorf("gogen: the entry's directory %q: %w", p, err)
	}
	ids := s.Sources().SourceIDs()
	var cause error
	for dir := entryDir; ; {
		_, keyErr := embeddedKeys(s, keyRoot{dir: dir}, ids)
		if keyErr == nil {
			return dir, nil
		}
		if cause == nil || outsideRoot(cause) {
			cause = keyErr
		}
		up := hostpath.Parent(p)
		if up == p {
			return location.SourceID{}, cause
		}
		if dir, err = location.SourceIDFromPath(up); err != nil {
			// An ancestor with no identity holds nothing: the widest root
			// with one decides.
			return location.SourceID{}, cause
		}
		p = up
	}
}

// outsideRoot reports whether err names a key outside the root it was taken
// under, which a wider root may hold.
func outsideRoot(err error) bool {
	return errors.Is(err, source.ErrKeyAboveRoot) || errors.Is(err, errOutsideKeyRoot)
}

// key returns id's key under the root, or its base name for a synthetic source
// loaded with no root, judged by the key rule the re-load reads a key by. A key with no relative form or one that rule refuses
// is an error naming its source, since a key is never a machine path.
func (k keyRoot) key(id location.SourceID) (string, error) {
	candidate, err := k.candidate(id)
	if err != nil {
		return "", err
	}
	key, err := source.NormalizeSyntheticKey(candidate)
	if err != nil {
		return "", fmt.Errorf("gogen: source %q has no key the re-load can read: %w", id, err)
	}
	return key, nil
}

// candidate is key before the re-load's key rule judges it.
func (k keyRoot) candidate(id location.SourceID) (string, error) {
	switch {
	case k.synthetic != "":
		if key, ok := strings.CutPrefix(id.String(), k.synthetic+"/"); ok {
			return key, nil
		}
	case !k.dir.IsZero():
		if key, ok := id.Rel(k.dir); ok {
			return key, nil
		}
	case !id.IsFilePath():
		name := id.String()
		base := name[strings.LastIndexAny(name, `/\`)+1:]
		if base != "" && base != "." && base != ".." {
			return base, nil
		}
		return "", fmt.Errorf("gogen: source %q names no file, so it has no key; load it under a name ending in a file name", name)
	}
	return "", fmt.Errorf("gogen: source %q has no key relative to the schema's root; generated keys are never generation-machine paths: %w", id, errOutsideKeyRoot)
}

func (g *generator) emitType(t schema.Type) error {
	goName, ok := g.names.goType(t.ID())
	if !ok {
		return fmt.Errorf("gogen: no Go name for type %q", t.Name())
	}
	g.emitDoc(t.Documentation()) // schema doc-comment -> Go doc-comment, where present
	fmt.Fprintf(g.buf, "type %s struct {\n", goName)
	// Properties and relations share one field namespace.
	wires := g.propertyWires(nil, slices.Collect(t.AllProperties()))
	for _, rel := range append(slices.Collect(t.AllCompositions()), slices.Collect(t.AllAssociations())...) {
		wires = append(wires, fieldWire{wire: rel.FieldName(), bare: g.names.ident(rel.FieldName())})
	}
	fields := fieldNames(wires)
	owner := g.typeOwner(t)
	for p := range t.AllProperties() {
		if err := g.emitField(owner, p, fields); err != nil {
			return err
		}
	}
	for rel := range t.AllCompositions() {
		if err := g.emitComposition(rel, fields); err != nil {
			return err
		}
	}
	for rel := range t.AllAssociations() {
		if err := g.emitAssociation(rel, fields); err != nil {
			return err
		}
	}
	g.buf.WriteString("}\n\n")
	return nil
}

// propertyWires appends each property's wire key and bare field spelling to
// wires.
func (g *generator) propertyWires(wires []fieldWire, props []schema.Property) []fieldWire {
	for _, p := range props {
		wires = append(wires, fieldWire{wire: p.Name(), bare: g.names.ident(p.Name())})
	}
	return wires
}

// emitField writes one property's struct field into owner's struct, under the
// name fields holds for its wire key.
func (g *generator) emitField(owner fieldOwner, p schema.Property, fields map[string]string) error {
	typ, err := g.goFieldType(owner, p)
	if err != nil {
		return fmt.Errorf("%s property %q: %w", owner.label, p.Name(), err)
	}
	g.emitDoc(p.Documentation())
	fmt.Fprintf(g.buf, "%s %s %s\n", fields[p.Name()], typ, jsonTag(p.Name(), propertyOmit(p)))
	return nil
}

// relationOmit returns rel's json option by propertyOmit's rule: a required
// relation's field is always written, so an unset one writes null, which
// instance validation reads as absent. An optional relation whose field is a
// slice, a composition or a (many) association, takes omitzero, so a present
// empty list, which the library keeps, is written back.
func relationOmit(rel schema.Relation) string {
	switch {
	case !rel.IsOptional():
		return ""
	case rel.IsComposition() || rel.IsMany():
		return "omitzero"
	default:
		return "omitempty"
	}
}

// propertyOmit returns p's json option. An optional slice takes omitzero, so a
// present empty list, which the library keeps, is written back rather than
// dropped as omitempty would.
func propertyOmit(p schema.Property) string {
	switch {
	case !p.IsOptional():
		return ""
	case isSliceKind(schema.ResolveAlias(p.Constraint()).Kind()):
		return "omitzero"
	default:
		return "omitempty"
	}
}

// goFieldType returns the Go type of p's field in owner's struct: a pointer for
// an optional non-slice, a named DataType under its own name at any List depth,
// and an inline enum under its own name at any List depth.
func (g *generator) goFieldType(owner fieldOwner, p schema.Property) (string, error) {
	c := p.Constraint()
	resolved := schema.ResolveAlias(c)

	var typ string
	switch {
	case isAlias(c):
		// A property whose annotations merge across ancestors reaches emission
		// as a copy in no type's own slice, so the table is read by Origin().
		target, ok := g.dtFields[p.Origin()]
		if !ok {
			dtName := "?"
			if ac, isA := c.(schema.AliasConstraint); isA {
				dtName = ac.DataTypeName()
			}
			return "", fmt.Errorf("gogen: no registered Go name for datatype property %q (%s)", p.Name(), dtName)
		}
		name, err := g.dataTypeGoName(target)
		if err != nil {
			return "", err
		}
		typ = name
	case resolved.Kind() == schema.KindEnum:
		typ = g.names.goInlineEnum(owner.enum, p)
	case resolved.Kind() == schema.KindList:
		lc, ok := resolved.(schema.ListConstraint)
		if !ok {
			return "", errors.New("gogen: List kind without ListConstraint")
		}
		elemEnum := func() (string, error) {
			return g.names.goInlineEnum(owner.enum, p), nil
		}
		t, err := g.listType(lc, elemEnum, func(ac schema.AliasConstraint) (string, error) {
			// registerDataTypeFields records, for a List property, its
			// innermost element's DataType.
			if target, ok := g.dtFields[p.Origin()]; ok {
				return g.dataTypeGoName(target)
			}
			return "", fmt.Errorf("gogen: no registered Go name for list element datatype %q of property %q", ac.DataTypeName(), p.Name())
		})
		if err != nil {
			return "", err
		}
		typ = t
	default:
		base, err := g.goBaseType(c)
		if err != nil {
			return "", err
		}
		typ = base
	}

	if p.IsOptional() && !isSliceKind(resolved.Kind()) {
		return "*" + typ, nil
	}
	return typ, nil
}

// innermostDataType returns the DataType reference c names, directly or as the
// innermost element of its List layers.
func innermostDataType(c schema.Constraint) (schema.AliasConstraint, bool) {
	for {
		switch x := c.(type) {
		case schema.ListConstraint:
			c = x.Element()
		case schema.AliasConstraint:
			return x, true
		default:
			return schema.AliasConstraint{}, false
		}
	}
}

// isAlias reports whether a constraint is a DataType reference (AliasConstraint).
func isAlias(c schema.Constraint) bool {
	_, ok := c.(schema.AliasConstraint)
	return ok
}

// jsonTag builds a json struct tag carrying the wire name and, when opt is
// set, that option.
func jsonTag(name, opt string) string {
	if opt != "" {
		name += "," + opt
	}
	return fmt.Sprintf("`json:%q`", name)
}

// docLineEnds makes every CR LF and every lone CR an LF, since a doc's lines end
// at each, as the parser splits them.
var docLineEnds = strings.NewReplacer("\r\n", "\n", "\r", "\n")

// emitDoc writes a yammm doc-comment as Go line comments, one per line. A line
// Go would read as a build line ([buildLineHazard]) is written as a one-line
// block comment instead, in the same comment group, so go/doc reads the doc's
// words unchanged. No doc of a loaded schema holds "*/".
//
// A form feed in such a line is written as a space. go/printer counts a form
// feed in a comment's text as a line end, so after a block comment holding
// one it writes what follows on the comment's own line: the next comment of
// the group, or the field, which then has no doc comment. Go's build-line
// readers read a form feed as white space too.
func (g *generator) emitDoc(doc string) {
	if doc == "" {
		return
	}
	for line := range strings.SplitSeq(docLineEnds.Replace(doc), "\n") {
		line = strings.TrimRight(line, " \t")
		if buildLineHazard(line) {
			fmt.Fprintf(g.buf, "/*%s*/\n", strings.ReplaceAll(line, "\f", " "))
			continue
		}
		fmt.Fprintf(g.buf, "// %s\n", line)
	}
}

// buildLineHazard reports whether "// "+line is a comment Go reads as a build
// line: go/printer moves a "+build" line, wherever it stands, into the file's
// build constraints, and go vet's buildtag check refuses a "+build" line or a
// "//go:build" line out of place, and one it reads as a "//go:build" line
// written with a space. Neither reads a one-line block comment.
func buildLineHazard(line string) bool {
	text := "// " + line
	if constraint.IsPlusBuild(text) {
		return true
	}
	return strings.Contains(text, "//go:build") && constraint.IsGoBuild("//"+strings.TrimSpace(text[2:]))
}
