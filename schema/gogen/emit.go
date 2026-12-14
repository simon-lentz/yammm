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

func (g *generator) closureTypes() []schema.Type {
	var out []schema.Type
	for sc := range g.schema.Closure() {
		out = append(out, slices.Collect(sc.Types())...)
	}
	return out
}

// emitTypes writes one struct per type in the closure, abstract and part types included.
func (g *generator) emitTypes() error {
	for _, t := range g.closureTypes() {
		if err := g.emitType(t); err != nil {
			return err
		}
	}
	return nil
}

// emitNamedTypes emits a named Go type for every DataType and every inline-enum field, each enum with its
// value constants. An inline enum inherited by several types yields one named type per owner.
func (g *generator) emitNamedTypes() error {
	for sc := range g.schema.Closure() {
		for dt := range sc.DataTypes() {
			name, ok := g.names.goDataType(dt)
			if !ok {
				return fmt.Errorf("gogen: no Go name for datatype %q", dt.Name())
			}
			// A defined type over the Date struct would inherit no method, so a temporal DataType embeds
			// time.Time itself.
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

// inlineEnum returns the enum c declares inline: c itself, or the innermost element of the Lists it nests. A
// DataType reference at any depth is not inline.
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

func (g *generator) typeOwner(t schema.Type) fieldOwner {
	return fieldOwner{label: "type " + strconv.Quote(t.Name()), enum: enumOwner{key: typeKey(t)}}
}

func (g *generator) edgeOwner(e edgeRec) fieldOwner {
	return fieldOwner{label: "association " + strconv.Quote(e.rel.Name()), enum: enumOwner{key: edgeKey(e)}}
}

// fieldOwner is the struct a field is emitted into: a label for errors and the owner its inline enums are
// named for.
type fieldOwner struct {
	label string
	enum  enumOwner
}

// dataTypeBase returns the Go type a non-temporal DataType is defined over. A List keeps the Go name of an
// innermost DataType, resolved in sc, the schema that declares dt.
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

// dataTypeTarget returns the DataType ac names, resolved in sc, the schema whose declaration holds the
// reference.
func dataTypeTarget(sc schema.Schema, ac schema.AliasConstraint) (schema.DataType, error) {
	target, ok := sc.ResolveDataType(ac.DataTypeName())
	if !ok {
		return schema.DataType{}, fmt.Errorf("gogen: reference to unresolved datatype %q", ac.DataTypeName())
	}
	return target, nil
}

func (g *generator) dataTypeGoName(target schema.DataType) (string, error) {
	goName, ok := g.names.goDataType(target)
	if !ok {
		return "", fmt.Errorf("gogen: no Go name for datatype %q", target.Name())
	}
	return goName, nil
}

// listType renders a List: one "[]" per level around elemName's answer for an innermost DataType, elemEnum's
// for an inline enum, or else goBaseType's.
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

// emitEnumConsts emits one value constant per value, in declaration order, named by the table under enumKey,
// the enum's exact spelling.
func (g *generator) emitEnumConsts(enumGoName, enumKey string, values []string) {
	g.buf.WriteString("const (\n")
	for _, v := range values {
		constName := g.names.consts[constKey{enum: enumKey, value: v}]
		fmt.Fprintf(g.buf, "%s %s = %s\n", constName, enumGoName, strconv.Quote(v))
	}
	g.buf.WriteString(")\n\n")
}

// registerDataTypeFields records the DataType each type and edge property names, directly or as its innermost
// List element. It resolves in the declaring schema, since an inherited reference is relative to its parent's
// schema.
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
			for p := range t.Properties() {
				if err := record(sc, "type", t.Name(), p); err != nil {
					return err
				}
			}
			for rel := range t.Associations() {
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

// collectEdges records every declared association with its declaring type and its target, resolved in the
// declaring schema. Inheriting types share the relation, so each association is recorded once.
func (g *generator) collectEdges() error {
	for sc := range g.schema.Closure() {
		for t := range sc.Types() {
			for rel := range t.Associations() { // own associations only
				target, ok := sc.ResolveType(rel.Target())
				if !ok {
					return fmt.Errorf("gogen: association %q target %q unresolved", rel.Name(), rel.Target().String())
				}
				// A load refuses an association whose target has no primary key, so the EDGE_ struct always
				// has a key field.
				g.edges = append(g.edges, edgeRec{rel: rel, owner: t, target: target})
			}
		}
	}
	return nil
}

// emitComposition names the child by rel.TargetID, which is absolute, because an inherited composition's ref
// is relative to its declaring schema.
func (g *generator) emitComposition(rel schema.Relation, fields map[string]string) error {
	childName, ok := g.names.goType(rel.TargetID())
	if !ok {
		return fmt.Errorf("gogen: composition %q target %q has no Go name", rel.Name(), rel.TargetID().String())
	}
	field := fields[rel.FieldName()]
	// (one) is a slice too: an instance document holds an array for every multiplicity, and a composition
	// cycle stays a legal Go type.
	fmt.Fprintf(g.buf, "%s []*%s %s\n", field, childName, jsonTag(rel.FieldName(), relationOmit(rel)))
	return nil
}

func (g *generator) emitAssociation(rel schema.Relation, fields map[string]string) error {
	edgeName, ok := g.names.edges[rel]
	if !ok {
		return fmt.Errorf("gogen: association %q (owner %q) has no registered EDGE_ name", rel.Name(), schema.TagForm(g.schema, rel.OwnerID()))
	}
	field := fields[rel.FieldName()]
	star := "*"
	if rel.IsMany() {
		star = "[]*"
	}
	// A pointer even for a required (one): a cycle of value types is an illegal recursive Go type.
	fmt.Fprintf(g.buf, "%s %s%s %s\n", field, star, edgeName, jsonTag(rel.FieldName(), relationOmit(rel)))
	return nil
}

// emitGraph writes the Graph aggregate. It needs no key check, since a load refuses a concrete type with no
// primary key.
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

// emitEdgeStructs writes one struct per declared association: the target's primary keys as "_target_" fields,
// then the edge properties.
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

// emitSerializedModel embeds every source the load held under its key, then SchemaHash. It records the store,
// the entry key and the hash as emitted, which finish checks.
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
	for _, id := range ids {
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

// emitUniformSources writes the SerializedSources/SerializedEntry pair. The accessor copies the store on
// every call, so no caller can mutate it.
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

// embeddedKeys assigns every source of s its key under root. A source under two keys, or two sources under
// one key, is an error naming both, since the re-load reads the store as one map.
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

// keyRoot is the root embedded keys are written against: a synthetic root or a directory identity. Both are
// zero for a synthetic source loaded with no root.
type keyRoot struct {
	synthetic string
	dir       location.SourceID
}

// resolveKeyRoot reads the root from s, or takes [holdingDirectory] when the load recorded none. It derives a
// file root's identity again, since a host path's bytes can differ from it.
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

// errOutsideKeyRoot marks a source with no key under the root, which a wider root may hold.
var errOutsideKeyRoot = errors.New("the source lies outside the root")

// holdingDirectory returns the nearest directory, from a file entry's own up, under which [embeddedKeys]
// accepts every key and import. With none, it returns the nearest error a wider root cannot remove, or else
// the widest directory's.
func holdingDirectory(s schema.Schema) (location.SourceID, error) {
	p := filepath.FromSlash(path.Dir(s.SourceID().String()))
	entryDir, err := location.SourceIDFromPath(p)
	if err != nil {
		// A path error's own path is p's resolution, so the message names p once.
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
			// An ancestor with no identity holds nothing, so the widest root with one decides.
			return location.SourceID{}, cause
		}
		p = up
	}
}

func outsideRoot(err error) bool {
	return errors.Is(err, source.ErrKeyAboveRoot) || errors.Is(err, errOutsideKeyRoot)
}

// key returns id's key under the root, or the base name of a synthetic source loaded with no root. A key with
// no relative form, or one the re-load's key rule refuses, is an error naming its source.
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
	g.emitDoc(t.Documentation())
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

func (g *generator) propertyWires(wires []fieldWire, props []schema.Property) []fieldWire {
	for _, p := range props {
		wires = append(wires, fieldWire{wire: p.Name(), bare: g.names.ident(p.Name())})
	}
	return wires
}

func (g *generator) emitField(owner fieldOwner, p schema.Property, fields map[string]string) error {
	typ, err := g.goFieldType(owner, p)
	if err != nil {
		return fmt.Errorf("%s property %q: %w", owner.label, p.Name(), err)
	}
	g.emitDoc(p.Documentation())
	fmt.Fprintf(g.buf, "%s %s %s\n", fields[p.Name()], typ, jsonTag(p.Name(), propertyOmit(p)))
	return nil
}

// relationOmit returns rel's json option. A required relation is always written, so an unset one writes null,
// which instance validation reads as absent.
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

// propertyOmit returns p's json option. An optional slice takes omitzero, which writes back a present empty
// list where omitempty would drop it.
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

// goFieldType returns the Go type of p's field in owner's struct: a pointer for an optional non-slice, and a
// named DataType or an inline enum under its own name at any List depth.
func (g *generator) goFieldType(owner fieldOwner, p schema.Property) (string, error) {
	c := p.Constraint()
	resolved := schema.ResolveAlias(c)

	var typ string
	switch {
	case isAlias(c):
		// A property whose annotations merge across ancestors is a copy, and the table is keyed by Origin().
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

func isAlias(c schema.Constraint) bool {
	_, ok := c.(schema.AliasConstraint)
	return ok
}

func jsonTag(name, opt string) string {
	if opt != "" {
		name += "," + opt
	}
	return fmt.Sprintf("`json:%q`", name)
}

// emitDoc writes a doc comment as Go line comments, but a line Go would read as a build line as a one-line
// block comment in the same group. A form feed in such a line becomes a space, since go/printer ends the line
// there.
func (g *generator) emitDoc(doc string) {
	if doc == "" {
		return
	}
	for line := range strings.SplitSeq(doc, "\n") {
		if buildLineHazard(line) {
			fmt.Fprintf(g.buf, "/*%s*/\n", strings.ReplaceAll(line, "\f", " "))
			continue
		}
		fmt.Fprintf(g.buf, "// %s\n", line)
	}
}

// buildLineHazard reports whether "// "+line reads as a build line to go/printer, which moves "+build" lines
// into the file's constraints, or to go vet's buildtag check. Neither reads a one-line block comment.
func buildLineHazard(line string) bool {
	text := "// " + line
	if constraint.IsPlusBuild(text) {
		return true
	}
	return strings.Contains(text, "//go:build") && constraint.IsGoBuild("//"+strings.TrimSpace(text[2:]))
}
