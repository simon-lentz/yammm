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
	"github.com/simon-lentz/yammm/internal/module"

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
func (g *generator) emitTypes() {
	for _, t := range g.closureTypes() {
		g.emitType(t)
	}
}

// emitNamedTypes emits a named Go type for every DataType and every inline-enum field, each enum with its
// value constants. An inline enum inherited by several types yields one named type per owner.
func (g *generator) emitNamedTypes() {
	for sc := range g.schema.Closure() {
		for dt := range sc.DataTypes() {
			name := g.names.dataTypes[dt]
			switch c := dt.Constraint().(type) {
			case schema.DateConstraint:
				// A defined type over the Date struct would inherit no method, so a temporal DataType embeds
				// time.Time itself.
				g.dateCodec = true
				writeDateDecl(g.buf, name)
			case schema.TimestampConstraint:
				g.emitTimestampDecl(name)
			case schema.EnumConstraint:
				g.emitEnum(name, g.names.dtKeys[dt], c.Values())
			default:
				elem := g.names.elements[dt]
				if ec, ok := inlineEnum(c); ok {
					g.emitEnum(elem, g.names.elementKeys[dt], ec.Values())
				}
				innermost := g.dataTypeName(sc, c)
				fmt.Fprintf(g.buf, "type %s %s\n\n", name, g.goType(c, innermost, elem))
				if holdsTimeStruct(c) {
					fmt.Fprintf(g.buf, "func (v %s) %s() []any { return %s }\n\n", name, rawMethod, g.rawExpr(c, innermost, "v"))
				}
			}
		}
	}
	for _, t := range g.closureTypes() {
		g.emitInlineEnums(typeKey(t), slices.Collect(t.AllProperties()))
	}
	for _, e := range g.edges {
		g.emitInlineEnums(edgeKey(e), slices.Collect(e.rel.Properties()))
	}
}

// emitInlineEnums emits the inline enums of the struct whose exact spelling is owner.
func (g *generator) emitInlineEnums(owner string, props []schema.Property) {
	for _, p := range props {
		if ec, ok := inlineEnum(p.Constraint()); ok {
			key := enumKey{owner: owner, property: p.Name()}
			g.emitEnum(g.names.inlineEnum[key], g.names.enumKeys[key], ec.Values())
		}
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

// dataTypeName returns the Go name of the DataType c names, directly or as the innermost element of a List, and
// "" when it names none. sc is the schema whose declaration holds c.
func (g *generator) dataTypeName(sc schema.Schema, c schema.Constraint) string {
	ac, ok := innermostDataType(c)
	if !ok {
		return ""
	}
	dt, _ := sc.ResolveDataType(ac.DataTypeName()) // a load resolves every reference
	return g.names.dataTypes[dt]
}

// emitEnum emits a string type and one constant per value, in declaration order, named by the table under
// enumKey, the enum's exact spelling.
func (g *generator) emitEnum(goName, enumKey string, values []string) {
	fmt.Fprintf(g.buf, "type %s string\n\nconst (\n", goName)
	for _, v := range values {
		constName := g.names.consts[constKey{enum: enumKey, value: v}]
		fmt.Fprintf(g.buf, "%s %s = %s\n", constName, goName, strconv.Quote(v))
	}
	g.buf.WriteString(")\n\n")
}

// nameDataTypeFields records the Go name of the DataType each type and edge property names. It resolves in the
// declaring schema, since an inherited reference is relative to its parent's schema.
func (g *generator) nameDataTypeFields() {
	for sc := range g.schema.Closure() {
		for t := range sc.Types() {
			for p := range t.Properties() {
				g.dtFields[p] = g.dataTypeName(sc, p.Constraint())
			}
			for rel := range t.Associations() {
				for p := range rel.Properties() {
					g.dtFields[p] = g.dataTypeName(sc, p.Constraint())
				}
			}
		}
	}
}

// collectEdges records every declared association with its declaring type and its target. Inheriting types
// share the relation, so each association is recorded once.
func (g *generator) collectEdges() {
	for _, t := range g.closureTypes() {
		for rel := range t.Associations() { // own associations only
			target, _ := g.schema.TypeByID(rel.TargetID()) // a load resolves every target
			// A load refuses an association whose target has no primary key, so the EDGE_ struct always
			// has a key field.
			g.edges = append(g.edges, edgeRec{rel: rel, owner: t, target: target})
		}
	}
}

// emitRelation writes rel's field. It names a child by rel.TargetID, which is absolute, because an inherited
// composition's ref is relative to its declaring schema.
func (g *generator) emitRelation(rel schema.Relation, fields map[string]string) {
	var typ string
	switch {
	case rel.Kind() == schema.RelationComposition:
		// (one) is a slice too: an instance document holds an array for every multiplicity, and a composition
		// cycle stays a legal Go type.
		typ = "[]*" + g.names.types[rel.TargetID()]
	case rel.IsMany():
		typ = "[]*" + g.names.edges[rel]
	default:
		// A pointer even for a required (one): a cycle of value types is an illegal recursive Go type.
		typ = "*" + g.names.edges[rel]
	}
	fmt.Fprintf(g.buf, "%s %s %s\n", fields[rel.FieldName()], typ, jsonTag(rel.FieldName(), relationOmit(rel)))
}

// emitGraph writes the Graph aggregate. It needs no key check, since a load refuses a concrete type with no
// primary key.
func (g *generator) emitGraph() {
	g.buf.WriteString("type Graph struct {\n")
	for _, t := range g.closureTypes() {
		if t.Kind() != schema.TypeConcrete {
			continue
		}
		key, ok := schema.AddressableTag(g.schema, t.ID())
		if !ok {
			continue
		}
		name := g.names.types[t.ID()]
		fmt.Fprintf(g.buf, "%s []*%s %s\n", name, name, jsonTag(key, "omitempty"))
	}
	g.buf.WriteString("}\n\n")
}

// emitEdgeStructs writes one struct per declared association: the target's primary keys as "_target_" fields,
// then the edge properties.
func (g *generator) emitEdgeStructs() {
	for _, e := range g.edges {
		fmt.Fprintf(g.buf, "type %s struct {\n", g.names.edges[e.rel])

		var wires []fieldWire
		for pk := range e.target.PrimaryKeys() {
			wires = append(wires, fieldWire{wire: "_target_" + pk.Name(), bare: "Target" + g.names.ident(pk.Name())})
		}
		wires = g.propertyWires(wires, slices.Collect(e.rel.Properties()))
		fields := fieldNames(wires)
		var entries []rawEntry
		for pk := range e.target.PrimaryKeys() {
			wire := "_target_" + pk.Name()
			fmt.Fprintf(g.buf, "%s %s %s\n", fields[wire], g.goFieldType(typeKey(e.target), pk), jsonTag(wire, ""))
			entries = append(entries, g.rawProperty(pk, wire, fields))
		}
		for p := range e.rel.Properties() {
			g.emitField(edgeKey(e), p, fields)
			entries = append(entries, g.rawProperty(p, p.Name(), fields))
		}
		g.buf.WriteString("}\n\n")
		g.emitRawMethod(g.names.edges[e.rel], rawMethod, entries)
	}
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
	keys[entry], owners[k], via[entry] = k, entry, "the entry"
	for queue := []schema.Schema{s}; len(queue) > 0; queue = queue[1:] {
		sch := queue[0]
		for imp := range sch.Imports() {
			target := imp.ResolvedSourceID()
			ik, err := module.SyntheticImportKey(keys[sch.SourceID()], imp.Path())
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
	return errors.Is(err, module.ErrKeyAboveRoot) || errors.Is(err, errOutsideKeyRoot)
}

// key returns id's key under the root, or the base name of a synthetic source loaded with no root. A key with
// no relative form, or one the re-load's key rule refuses, is an error naming its source.
func (k keyRoot) key(id location.SourceID) (string, error) {
	candidate, err := k.candidate(id)
	if err != nil {
		return "", err
	}
	key, err := module.NormalizeSyntheticKey(candidate)
	if err != nil {
		return "", fmt.Errorf("gogen: source %q has no key the re-load can read: %w", id, err)
	}
	return key, nil
}

// candidate is key before the re-load's key rule judges it.
func (k keyRoot) candidate(id location.SourceID) (string, error) {
	name := id.String()
	switch {
	case k.synthetic != "":
		return strings.TrimPrefix(name, k.synthetic+"/"), nil
	case !k.dir.IsZero():
		if key, ok := id.Rel(k.dir); ok {
			return key, nil
		}
		return "", fmt.Errorf("gogen: source %q has no key relative to the schema's root; generated keys are never generation-machine paths: %w", name, errOutsideKeyRoot)
	}
	base := name[strings.LastIndexAny(name, `/\`)+1:]
	if base == "" || base == "." || base == ".." {
		return "", fmt.Errorf("gogen: source %q names no file, so it has no key; load it under a name ending in a file name", name)
	}
	return base, nil
}

func (g *generator) emitType(t schema.Type) {
	g.emitDoc(t.Documentation())
	fmt.Fprintf(g.buf, "type %s struct {\n", g.names.types[t.ID()])
	// Properties and relations share one field namespace.
	wires := g.propertyWires(nil, slices.Collect(t.AllProperties()))
	rels := append(slices.Collect(t.AllCompositions()), slices.Collect(t.AllAssociations())...)
	for _, rel := range rels {
		wires = append(wires, fieldWire{wire: rel.FieldName(), bare: g.names.ident(rel.FieldName())})
	}
	var methods []string
	switch t.Kind() {
	case schema.TypeConcrete:
		methods = []string{rawPropertiesMethod}
	case schema.TypePart:
		methods = []string{rawMethod}
	}
	fields := fieldNames(wires, methods...)
	for p := range t.AllProperties() {
		g.emitField(typeKey(t), p, fields)
	}
	for _, rel := range rels {
		g.emitRelation(rel, fields)
	}
	g.buf.WriteString("}\n\n")
	for _, method := range methods {
		var entries []rawEntry
		for p := range t.AllProperties() {
			entries = append(entries, g.rawProperty(p, p.Name(), fields))
		}
		for _, rel := range rels {
			entries = append(entries, g.rawRelation(rel, fields))
		}
		g.emitRawMethod(g.names.types[t.ID()], method, entries)
	}
}

func (g *generator) propertyWires(wires []fieldWire, props []schema.Property) []fieldWire {
	for _, p := range props {
		wires = append(wires, fieldWire{wire: p.Name(), bare: g.names.ident(p.Name())})
	}
	return wires
}

func (g *generator) emitField(owner string, p schema.Property, fields map[string]string) {
	g.emitDoc(p.Documentation())
	fmt.Fprintf(g.buf, "%s %s %s\n", fields[p.Name()], g.goFieldType(owner, p), jsonTag(p.Name(), propertyOmit(p)))
}

// relationOmit returns rel's json option. A required relation is always written, so an unset one writes null,
// which instance validation reads as absent.
func relationOmit(rel schema.Relation) string {
	switch {
	case !rel.IsOptional():
		return ""
	case rel.Kind() == schema.RelationComposition || rel.IsMany():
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
	case isPointerField(p):
		return "omitempty"
	default:
		return "omitzero"
	}
}

// isPointerField reports whether p's field is a pointer. An optional slice needs none, since nil is its absence.
func isPointerField(p schema.Property) bool {
	return p.IsOptional() && !isSliceProperty(p)
}

func isSliceProperty(p schema.Property) bool {
	return isSliceKind(schema.ResolveAlias(p.Constraint()).Kind())
}

// goFieldType returns the Go type of p's field in the struct whose exact spelling is owner.
func (g *generator) goFieldType(owner string, p schema.Property) string {
	// A property whose annotations merge across ancestors is a copy, and the table is keyed by Origin().
	typ := g.goType(p.Constraint(), g.dtFields[p.Origin()], g.names.inlineEnum[enumKey{owner: owner, property: p.Name()}])
	if isPointerField(p) {
		return "*" + typ
	}
	return typ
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
