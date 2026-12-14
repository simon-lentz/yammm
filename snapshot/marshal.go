package snapshot

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/schema"
)

// Marshal writes snap as a .ys document. The same snapshot and options always give the same bytes. It takes
// [WithIndent], [WithCreatedAt] and [WithMetadata], and refuses a provenance source name or path that is not
// valid UTF-8 with [diag.E_SNAPSHOT_MALFORMED]. It panics if snap is zero or ctx is nil.
func Marshal(ctx context.Context, snap graph.Snapshot, opts ...Option) ([]byte, error) {
	if snap.IsZero() {
		panic("snapshot.Marshal: zero Snapshot")
	}
	if ctx == nil {
		panic("snapshot.Marshal: nil context")
	}
	cfg := newConfig(opts)
	if err := cfg.refuse("Marshal", optIndent, optCreatedAt, optMetadata); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, cancelled(err)
	}

	s := snap.Schema()

	schemaHash := schema.StructuralHash(s)

	names := newSchemaNames(s)
	view := newWriterView(snap, names)
	tt := buildTypeTable(view, names)

	groups, err := marshalInstances(ctx, view, s, tt)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, cancelled(ctxErr)
		}
		return nil, marshalFatalErr("instances", err)
	}

	diagsWire, err := marshalDiagnostics(view, s, tt)
	if err != nil {
		return nil, marshalFatalErr("diagnostics", err)
	}

	typesJSON, marshalErr := marshalSection(tt.entries, cfg.indent)
	if marshalErr != nil {
		return nil, marshalFatalErr("types", marshalErr)
	}
	instancesJSON, marshalErr := marshalSection(groups, cfg.indent)
	if marshalErr != nil {
		return nil, marshalFatalErr("instances", marshalErr)
	}
	diagJSON, marshalErr := marshalSection(diagsWire, cfg.indent)
	if marshalErr != nil {
		return nil, marshalFatalErr("diagnostics", marshalErr)
	}

	features := []string{}
	var metadata map[string]string
	if len(cfg.metadata) > 0 {
		metadata = cfg.metadata
	}

	var attWire *attestationWire
	if att := snap.Attestation(); att != nil {
		attWire = &attestationWire{Values: att.Values, Associations: att.Associations}
	}

	return assembleDocument(
		schemaHash, s.Name(), cfg.createdAtMember, features, metadata,
		attWire,
		typesJSON, instancesJSON, diagJSON,
		cfg.indent, currentVersion,
	)
}

func marshalSection(v any, indent string) ([]byte, error) {
	var data []byte
	var err error
	if indent != "" {
		data, err = json.MarshalIndent(v, indent, indent)
	} else {
		data, err = json.Marshal(v)
	}
	if err != nil {
		return nil, fmt.Errorf("encode: %w", err)
	}
	return data, nil
}

type writerGroup struct {
	id        schema.TypeID
	instances []graph.Instance
}

// writerView holds what the table pass and the emit pass both read, in one order.
type writerView struct {
	snap       graph.Snapshot
	groups     []writerGroup
	duplicates []graph.Duplicate
	unresolved []graph.UnresolvedEdge
}

// newWriterView groups instances by their own TypeID. A type the snapshot holds with no instance keeps an
// empty group.
func newWriterView(snap graph.Snapshot, names schemaNames) *writerView {
	snapTypes := snap.Types()

	byID := make(map[schema.TypeID][]graph.Instance)
	order := make([]schema.TypeID, 0, len(snapTypes))

	addGroup := func(id schema.TypeID) {
		if _, ok := byID[id]; !ok {
			byID[id] = nil
			order = append(order, id)
		}
	}

	for _, typeID := range snapTypes {
		addGroup(typeID)
		for inst := range snap.InstancesOf(typeID) {
			id := inst.TypeID()
			addGroup(id)
			byID[id] = append(byID[id], inst)
		}
	}

	groups := make([]writerGroup, 0, len(order))
	for _, id := range order {
		insts := byID[id]
		slices.SortFunc(insts, func(a, b graph.Instance) int {
			return cmp.Compare(a.PrimaryKey().String(), b.PrimaryKey().String())
		})
		groups = append(groups, writerGroup{id: id, instances: insts})
	}
	// The order [buildTypeTable] gives the rows, for the same reason.
	slices.SortFunc(groups, func(a, b writerGroup) int {
		ea, eb := names.entry(a.id), names.entry(b.id)
		if c := cmp.Compare(ea.Schema, eb.Schema); c != 0 {
			return c
		}
		return cmp.Compare(ea.Name, eb.Name)
	})

	return &writerView{
		groups:     groups,
		snap:       snap,
		duplicates: slices.Collect(snap.Duplicates()),
		unresolved: slices.Collect(snap.Unresolved()),
	}
}

// marshalInstances builds one entry per group. A type denoted only as a reference target has none.
func marshalInstances(ctx context.Context, view *writerView, s schema.Schema, tt *typeTable) ([]instanceGroupWire, error) {
	groups := make([]instanceGroupWire, 0, len(view.groups))
	for _, group := range view.groups {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("marshalling instances: %w", err)
		}
		row, err := tt.rowRef(group.id, "instance type")
		if err != nil {
			return nil, err
		}
		items := make([]instWire, 0, len(group.instances))
		for _, inst := range group.instances {
			w, err := marshalInstance(inst, view.snap, s, tt, false)
			if err != nil {
				return nil, err
			}
			items = append(items, w)
		}
		groups = append(groups, instanceGroupWire{Type: row, Items: items})
	}
	return groups, nil
}

// marshalInstance converts an instance to its wire form. carryType is false where the position denotes the
// type: a root, and a duplicate's rejected instance.
func marshalInstance(
	inst graph.Instance,
	snap graph.Snapshot,
	s schema.Schema,
	tt *typeTable,
	carryType bool,
) (instWire, error) {
	id := inst.TypeID()
	t, _ := s.TypeByID(id)
	w := instWire{
		Key:        inst.PrimaryKey().Clone(),
		Properties: wireProps(inst.Properties(), t),
	}

	if carryType {
		row, err := tt.rowRef(id, "instance type")
		if err != nil {
			return instWire{}, err
		}
		w.Type = row
	}

	var edgeMap map[string][]edgeWire
	for e := range snap.EdgesFrom(inst) {
		if edgeMap == nil {
			edgeMap = make(map[string][]edgeWire)
		}
		rel, _ := t.Relation(e.Relation())
		row, err := tt.rowRef(e.Target().TypeID(), "edge target")
		if err != nil {
			return instWire{}, err
		}
		ew := edgeWire{
			TargetType: row,
			TargetKey:  e.Target().PrimaryKey().Clone(),
			Properties: wireEdgeProps(e.Properties(), rel),
		}
		if ew.Properties == nil {
			ew.Properties = map[string]any{}
		}
		edgeMap[e.Relation()] = append(edgeMap[e.Relation()], ew)
	}
	w.Edges = edgeMap

	compRels := inst.ComposedRelations()
	if len(compRels) > 0 {
		compMap := make(map[string][]instWire, len(compRels))
		for _, relName := range compRels {
			childWires := make([]instWire, 0, inst.ComposedCount(relName))
			for child := range inst.Composed(relName) {
				cw, err := marshalInstance(child, snap, s, tt, true)
				if err != nil {
					return instWire{}, err
				}
				childWires = append(childWires, cw)
			}
			compMap[relName] = childWires
		}
		w.Composed = compMap
	}

	prov, err := marshalProvenance(inst)
	if err != nil {
		return instWire{}, err
	}
	w.Provenance = prov
	return w, nil
}

func marshalDiagnostics(view *writerView, s schema.Schema, tt *typeTable) (diagWire, error) {
	dupWires := make([]dupWire, 0, len(view.duplicates))
	for _, d := range view.duplicates {
		row, err := tt.rowRef(d.Instance().TypeID(), "duplicate type")
		if err != nil {
			return diagWire{}, err
		}
		inst, err := marshalInstance(d.Instance(), view.snap, s, tt, false)
		if err != nil {
			return diagWire{}, err
		}
		conflictRow, err := tt.rowRef(d.Conflict().TypeID(), "duplicate conflict type")
		if err != nil {
			return diagWire{}, err
		}
		dupWires = append(dupWires, dupWire{
			Type:     row,
			Key:      d.Instance().PrimaryKey().Clone(),
			Instance: inst,
			Conflict: &conflictWire{Type: conflictRow, Key: d.Conflict().PrimaryKey().Clone()},
		})
	}

	unresWires := make([]unresolvedWire, 0, len(view.unresolved))
	for _, u := range view.unresolved {
		sourceID := u.Source().TypeID()
		sourceRow, err := tt.rowRef(sourceID, "unresolved source type")
		if err != nil {
			return diagWire{}, err
		}
		targetRow, err := tt.rowRef(u.TargetType(), "unresolved target type")
		if err != nil {
			return diagWire{}, err
		}
		uw := unresolvedWire{
			SourceType: sourceRow,
			SourceKey:  u.Source().PrimaryKey().Clone(),
			Relation:   u.Relation(),
			TargetType: targetRow,
			Required:   u.Required(),
			Reason:     u.Reason().String(),
		}
		switch u.Reason() {
		case graph.ReasonAbsent, graph.ReasonEmpty:
			uw.TargetKey = nil
		default:
			key, err := parseTargetKey(u.TargetKey())
			if err != nil {
				return diagWire{}, fmt.Errorf("unresolved record %s[%s].%s: %w",
					tt.ref(sourceID), diag.CutValue(u.Source().PrimaryKey().String()), u.Relation(), err)
			}
			uw.TargetKey = key
			var rel schema.Relation
			if srcType, ok := s.TypeByID(sourceID); ok {
				rel, _ = srcType.Relation(u.Relation())
			}
			uw.Properties = wireEdgeProps(u.Properties(), rel)
		}
		unresWires = append(unresWires, uw)
	}

	return diagWire{Duplicates: dupWires, Unresolved: unresWires}, nil
}

var errInvalidProvenance = errors.New("provenance text is not valid UTF-8")

func marshalProvenance(inst graph.Instance) (*provenanceWire, error) {
	prov := inst.Provenance()
	if prov.IsZero() {
		return nil, nil //nolint:nilnil // an instance with no provenance writes none, which is no failure
	}
	pathStr := prov.Path().String()
	if !utf8.ValidString(prov.SourceName()) || !utf8.ValidString(pathStr) {
		return nil, fmt.Errorf("%w: source name %s, path %s of %s[%s]", errInvalidProvenance,
			diag.QuoteValue(prov.SourceName()), diag.QuoteValue(pathStr), inst.TypeName(), diag.CutValue(inst.PrimaryKey().String()))
	}
	return &provenanceWire{SourceName: prov.SourceName(), Path: pathStr}, nil
}

func assembleDocument(
	schemaHash, schemaName string, createdAt json.RawMessage,
	features []string, metadata map[string]string,
	attestation *attestationWire,
	typesJSON, instancesJSON, diagJSON []byte,
	indent string, version int,
) ([]byte, error) {
	canonBytes := buildDocument(
		schemaHash, schemaName, createdAt, features, metadata,
		attestation,
		"",
		typesJSON, instancesJSON, diagJSON,
		indent, version,
	)

	integrityHash := sha256Sum(canonBytes)

	finalBytes := buildDocument(
		schemaHash, schemaName, createdAt, features, metadata,
		attestation,
		integrityHash,
		typesJSON, instancesJSON, diagJSON,
		indent, version,
	)

	return finalBytes, nil
}

// createdAtMember returns the created_at member's JSON text for t, or nil for a zero t. It refuses a time
// that has no RFC 3339 form.
func createdAtMember(t time.Time) (json.RawMessage, error) {
	if t.IsZero() {
		return nil, nil
	}
	// Format drops an offset's seconds, so the time a reader returned would not equal t.
	if _, offset := t.Zone(); offset%60 != 0 {
		return nil, fmt.Errorf("its offset of %d seconds is no whole number of minutes", offset)
	}
	member, err := json.Marshal(t)
	if err != nil {
		return nil, err //nolint:wrapcheck // the option's refusal names the call and the time
	}
	return member, nil
}

func buildDocument(
	schemaHash, schemaName string, createdAt json.RawMessage,
	features []string, metadata map[string]string,
	attestation *attestationWire,
	integrityHash string,
	typesJSON, instancesJSON, diagJSON []byte,
	indent string, version int,
) []byte {
	hdr := marshalHeaderWire{
		SchemaName:    schemaName,
		SchemaHash:    schemaHash,
		IntegrityHash: integrityHash,
		Features:      features,
		CreatedAt:     createdAt,
		Metadata:      metadata,
		Attestation:   attestation,
	}

	headerJSON := buildHeaderBytes(hdr, indent, version, currentHashAlgoVersion)

	if indent != "" {
		return assembleIndented(headerJSON, typesJSON, instancesJSON, diagJSON, indent)
	}
	return assembleCompact(headerJSON, typesJSON, instancesJSON, diagJSON)
}

// buildHeaderBytes returns the header as JSON. version and hashAlgo are parameters because [UpdateMetadata]
// keeps its input's body, so the current constants would relabel it.
func buildHeaderBytes(hdr marshalHeaderWire, indent string, version, hashAlgo int) []byte {
	if indent != "" {
		return buildHeaderIndented(hdr, indent, version, hashAlgo)
	}
	return buildHeaderCompact(hdr, version, hashAlgo)
}

// buildHeaderCompact writes the members in [headerWire]'s order.
func buildHeaderCompact(hdr marshalHeaderWire, version, hashAlgo int) []byte {
	var b strings.Builder
	b.WriteByte('{')

	b.WriteString(`"version":`)
	fmt.Fprintf(&b, "%d", version)

	b.WriteString(`,"schema_name":`)
	writeJSONString(&b, hdr.SchemaName)

	b.WriteString(`,"schema_hash":`)
	writeJSONString(&b, hdr.SchemaHash)

	b.WriteString(`,"schema_hash_algorithm":`)
	fmt.Fprintf(&b, "%d", hashAlgo)

	b.WriteString(`,"integrity_hash":`)
	writeJSONString(&b, hdr.IntegrityHash)

	b.WriteString(`,"features":`)
	featJSON, _ := json.Marshal(hdr.Features)
	b.Write(featJSON)

	if len(hdr.CreatedAt) > 0 {
		b.WriteString(`,"created_at":`)
		b.Write(hdr.CreatedAt)
	}

	if len(hdr.Metadata) > 0 {
		b.WriteString(`,"metadata":`)
		metaJSON, _ := json.Marshal(hdr.Metadata)
		b.Write(metaJSON)
	}

	if hdr.Attestation != nil {
		b.WriteString(`,"attestation":`)
		attJSON, _ := json.Marshal(hdr.Attestation)
		b.Write(attJSON)
	}

	b.WriteByte('}')
	return []byte(b.String())
}

func buildHeaderIndented(hdr marshalHeaderWire, indent string, version, hashAlgo int) []byte {
	var b strings.Builder
	pfx := indent + indent // header fields are nested inside yammm_snapshot
	b.WriteString("{\n")

	b.WriteString(pfx)
	b.WriteString(`"version": `)
	fmt.Fprintf(&b, "%d", version)

	b.WriteString(",\n")
	b.WriteString(pfx)
	b.WriteString(`"schema_name": `)
	writeJSONString(&b, hdr.SchemaName)

	b.WriteString(",\n")
	b.WriteString(pfx)
	b.WriteString(`"schema_hash": `)
	writeJSONString(&b, hdr.SchemaHash)

	b.WriteString(",\n")
	b.WriteString(pfx)
	b.WriteString(`"schema_hash_algorithm": `)
	fmt.Fprintf(&b, "%d", hashAlgo)

	b.WriteString(",\n")
	b.WriteString(pfx)
	b.WriteString(`"integrity_hash": `)
	writeJSONString(&b, hdr.IntegrityHash)

	b.WriteString(",\n")
	b.WriteString(pfx)
	b.WriteString(`"features": `)
	featJSON, _ := json.Marshal(hdr.Features)
	b.Write(featJSON)

	if len(hdr.CreatedAt) > 0 {
		b.WriteString(",\n")
		b.WriteString(pfx)
		b.WriteString(`"created_at": `)
		b.Write(hdr.CreatedAt)
	}

	if len(hdr.Metadata) > 0 {
		b.WriteString(",\n")
		b.WriteString(pfx)
		b.WriteString(`"metadata": `)
		metaJSON, _ := json.MarshalIndent(hdr.Metadata, pfx, indent)
		b.Write(metaJSON)
	}

	if hdr.Attestation != nil {
		b.WriteString(",\n")
		b.WriteString(pfx)
		b.WriteString(`"attestation": `)
		attJSON, _ := json.MarshalIndent(hdr.Attestation, pfx, indent)
		b.Write(attJSON)
	}

	b.WriteString("\n")
	b.WriteString(indent)
	b.WriteByte('}')
	return []byte(b.String())
}

func assembleCompact(headerJSON, typesJSON, instancesJSON, diagJSON []byte) []byte {
	var b []byte
	b = append(b, `{"yammm_snapshot":`...)
	b = append(b, headerJSON...)
	b = append(b, `,"types":`...)
	b = append(b, typesJSON...)
	b = append(b, `,"instances":`...)
	b = append(b, instancesJSON...)
	b = append(b, `,"diagnostics":`...)
	b = append(b, diagJSON...)
	b = append(b, '}')
	return b
}

func assembleIndented(headerJSON, typesJSON, instancesJSON, diagJSON []byte, indent string) []byte {
	var b []byte
	b = append(b, "{\n"...)
	b = append(b, indent...)
	b = append(b, `"yammm_snapshot": `...)
	b = append(b, headerJSON...)
	b = append(b, ",\n"...)
	b = append(b, indent...)
	b = append(b, `"types": `...)
	b = append(b, typesJSON...)
	b = append(b, ",\n"...)
	b = append(b, indent...)
	b = append(b, `"instances": `...)
	b = append(b, instancesJSON...)
	b = append(b, ",\n"...)
	b = append(b, indent...)
	b = append(b, `"diagnostics": `...)
	b = append(b, diagJSON...)
	b = append(b, '\n')
	b = append(b, '}')
	return b
}

// parseTargetKey parses an unresolved record's target key, and gives nil for the keyless forms "" and "[]". A
// failure is the writer's own invariant broken, since the graph writes a key [graph.ParseKey] reads.
func parseTargetKey(keyStr string) ([]any, error) {
	if keyStr == "" || keyStr == "[]" {
		return nil, nil
	}
	values, err := graph.ParseKey(keyStr)
	if err != nil {
		return nil, fmt.Errorf("target key %s: graph.ParseKey: %w", diag.CutValue(keyStr), err)
	}
	return values, nil
}

func writeJSONString(b *strings.Builder, s string) {
	encoded, _ := json.Marshal(s)
	b.Write(encoded)
}

// marshalFatalErr reports a marshal failure. Invalid provenance text is the caller's to correct, and any
// other failure is a broken invariant of the snapshot.
func marshalFatalErr(section string, err error) error {
	if errors.Is(err, errInvalidProvenance) {
		return failure(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED, "snapshot.Marshal: "+err.Error()).Build())
	}
	return failure(diag.NewIssue(diag.Fatal, diag.E_INTERNAL,
		fmt.Sprintf("snapshot.Marshal: failed to serialize %s: %v", section, err)).Build())
}
