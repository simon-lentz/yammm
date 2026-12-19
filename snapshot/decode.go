package snapshot

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/internal/snapparts"
	"github.com/simon-lentz/yammm/internal/value"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

// maxComposedDepth is the validator's bound, so the reader accepts what the validator accepts.
const maxComposedDepth = instance.MaxComposedDepth

// streamDecoder is the state the package's readers share. A decoder over a reader can only run decodeHeader,
// since every other pass needs the whole document.
type streamDecoder struct {
	data      []byte    // nil for a decoder over a reader
	reader    io.Reader // set only when data is nil, and consumed once
	header    headerWire
	typeTable []typeTableEntry
	tableIDs  []schema.TypeID // identity per table row, zero where unresolved
	// rootlessRows holds each row [streamDecoder.checkRootTypeEligible] refused.
	rootlessRows map[int]bool
	collector    *diag.Collector

	// closureNames is built on first use ([streamDecoder.closureHolds]).
	closureNames map[string]struct{}

	loadCfg config

	// schema is zero for a reader that validates against none.
	schema schema.Schema

	// revalidator is nil unless [WithRevalidation] was passed.
	revalidator *instance.Validator

	// revalidationTargets memoizes [streamDecoder.revalidatorFor].
	revalidationTargets map[schema.TypeID]*revalidationTarget

	// cancelReported is set once a revalidated root has reported the cancellation, so revalidate reports it
	// once.
	cancelReported bool

	// headerOffset and bodyOffset bound the header's value: its opening brace, and the byte after its closing
	// one. Each is -1 until decodeHeader sets it.
	headerOffset, bodyOffset int64

	// createdAt is zero when the header states none.
	createdAt time.Time

	// typesEnd is the offset just past the types table, zero until decodeHeader decodes it.
	typesEnd int64
}

func newStreamDecoder(data []byte, s schema.Schema, cfg config) *streamDecoder {
	return &streamDecoder{
		data:         data,
		collector:    newDecodeCollector(cfg),
		loadCfg:      cfg,
		schema:       s,
		revalidator:  newRevalidator(s, cfg),
		headerOffset: -1,
		bodyOffset:   -1,
	}
}

// newDecodeCollector returns the collector a read reports to. It sends each issue below failure severity to
// cfg.warnings as it arrives.
func newDecodeCollector(cfg config) *diag.Collector {
	c := diag.NewCollector(cfg.issueLimit)
	c.RouteWarnings(cfg.warnings)
	return c
}

// newStreamDecoderFromReader returns a decoder that can only run decodeHeader, once.
func newStreamDecoderFromReader(r io.Reader, s schema.Schema, cfg config) *streamDecoder {
	return &streamDecoder{
		reader:       r,
		collector:    newDecodeCollector(cfg),
		loadCfg:      cfg,
		schema:       s,
		headerOffset: -1,
		bodyOffset:   -1,
	}
}

// decodeSections decodes the instances and diagnostics sections. Its callers run [checkDocument] first, since
// encoding/json would read a repeated, recased or invalid member as data Marshal never wrote.
func (sd *streamDecoder) decodeSections() ([]instanceGroupWire, diagWire, error) {
	dec := json.NewDecoder(bytes.NewReader(sd.data))
	dec.UseNumber()

	if _, err := dec.Token(); err != nil {
		return nil, diagWire{}, fmt.Errorf("expected opening brace: %w", err)
	}

	var groups []instanceGroupWire
	var diags diagWire

	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, diagWire{}, fmt.Errorf("expected key token: %w", err)
		}
		key, ok := tok.(string)
		if !ok {
			continue
		}

		switch key {
		case "instances":
			if err := dec.Decode(&groups); err != nil {
				return nil, diagWire{}, fmt.Errorf("failed to decode instances: %w", err)
			}
		case "diagnostics":
			if err := dec.Decode(&diags); err != nil {
				return nil, diagWire{}, fmt.Errorf("failed to decode diagnostics: %w", err)
			}
		default:
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil {
				return nil, diagWire{}, fmt.Errorf("failed to skip key %q: %w", key, err)
			}
		}
	}

	return groups, diags, nil
}

// mark is the collector's failure count at a point of the walk.
type mark int

func (sd *streamDecoder) mark() mark { return mark(sd.collector.ErrorCount()) }

func (sd *streamDecoder) refusedSince(m mark) bool { return sd.collector.ErrorCount() > int(m) }

// sortedNames appends m's keys to buf in order. A caller sizes buf on its stack, so a root with few relations
// allocates nothing.
func sortedNames[V any](m map[string]V, buf []string) []string {
	for k := range m {
		buf = append(buf, k)
	}
	slices.Sort(buf)
	return buf
}

// wireTypeMatches reports whether a row denotes want, by identity: the graph layer knows no subtype here. An
// unresolvable row matches, since it is reported where it stands.
func (sd *streamDecoder) wireTypeMatches(row *int, want schema.TypeID) bool {
	r, ok := sd.rowAt(row)
	if !ok || r >= len(sd.tableIDs) {
		return true
	}
	got := sd.tableIDs[r]
	if got.IsZero() {
		return true
	}
	return got == want
}

func (sd *streamDecoder) wireTypeRef(row *int) string {
	r, ok := sd.rowAt(row)
	if !ok {
		return "no types-table row"
	}
	return sd.refAt(r)
}

// wireTypeText is wireTypeRef rendered as [streamDecoder.refText] renders a row.
func (sd *streamDecoder) wireTypeText(row *int) string {
	r, ok := sd.rowAt(row)
	if !ok {
		return "no types-table row"
	}
	return sd.refText(r)
}

// identRef renders a schema identity as the document does. An identity the table does not hold is rendered
// from the closure, since [schema.TagForm] gives an entry-relative name.
func (sd *streamDecoder) identRef(id schema.TypeID) string {
	for i, tid := range sd.tableIDs {
		if tid == id {
			return sd.refAt(i)
		}
	}
	for cs := range sd.schema.Closure() {
		if cs.SourceID() == id.SchemaPath() {
			return TypeRef{Schema: cs.Name(), Name: id.Name()}.String()
		}
	}
	return TypeRef{Schema: id.SchemaPath().String(), Name: id.Name()}.String()
}

func (sd *streamDecoder) runPipeline(ctx context.Context) ([]instanceGroupWire, diagWire, bool) {
	groups, diags, err := sd.decodeSections()
	if err != nil {
		sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED, err.Error()).Build())
		return nil, diagWire{}, false
	}
	if _, err := sd.validateBody(ctx, groups, diags); err != nil {
		return nil, diagWire{}, false
	}
	if sd.collector.HasErrors() {
		return nil, diagWire{}, false
	}
	return groups, diags, true
}

// validateBody runs every structural check over a decoded body, then the integrity hash, then the
// revalidation. Unmarshal, Verify and Stat share it, so none reports clean what another refuses.
func (sd *streamDecoder) validateBody(ctx context.Context, groups []instanceGroupWire, diags diagWire) (IntegrityStatus, error) {
	idx, err := sd.walkInstances(ctx, groups)
	if err != nil {
		return 0, err
	}
	sd.validateDiagnostics(diags, idx)
	sd.validateEdgeRefs(idx)
	sd.checkRecordFacts(diags, idx)
	idx.countPending()
	sd.checkOnes(idx)
	integrity := sd.verifyIntegrity()
	return integrity, sd.revalidate(ctx, diags.Unresolved, idx)
}

// loadDocument materializes a document that passed every check, so it collects nothing.
func (sd *streamDecoder) loadDocument(groups []instanceGroupWire, diags diagWire) snapparts.Parts {
	types := make([]schema.TypeID, 0, len(groups))
	total := 0
	for _, g := range groups {
		total += len(g.Items)
	}
	instParts := make([]snapparts.Instance, 0, total)
	var edgeParts []snapparts.Edge

	for _, g := range groups {
		row := *g.Type
		id := sd.tableIDs[row]
		types = append(types, id)
		for _, item := range g.Items {
			ip := sd.instanceParts(row, item)
			instParts = append(instParts, ip)
			for relName, list := range item.Edges {
				for _, e := range list {
					edgeParts = append(edgeParts, snapparts.Edge{
						Relation:   relName,
						SourceType: id,
						SourceKey:  ip.PrimaryKey,
						TargetKey:  immutable.WrapKey(readWireKey(e.TargetKey)),
						Properties: immutable.WrapProperties(readEdgeProperties(e.Properties, sd.relation(row, relName))),
					})
				}
			}
		}
	}

	dupParts := make([]snapparts.Instance, 0, len(diags.Duplicates))
	for _, dw := range diags.Duplicates {
		dupParts = append(dupParts, sd.instanceParts(*dw.Type, dw.Instance))
	}

	unresParts := make([]snapparts.Unresolved, 0, len(diags.Unresolved))
	for _, uw := range diags.Unresolved {
		up := snapparts.Unresolved{
			SourceType: sd.tableIDs[*uw.SourceType],
			SourceKey:  immutable.WrapKey(readWireKey(uw.SourceKey)),
			Relation:   uw.Relation,
			Reason:     uw.Reason,
			Properties: immutable.WrapProperties(readEdgeProperties(uw.Properties, sd.relation(*uw.SourceType, uw.Relation))),
		}
		if uw.TargetKey != nil {
			up.TargetKey = immutable.WrapKey(readWireKey(uw.TargetKey))
		}
		unresParts = append(unresParts, up)
	}

	// Nil when the document states no claim, so the next Marshal writes none.
	var att *snapparts.Attestation
	if a := sd.header.Attestation; a != nil {
		att = &snapparts.Attestation{Values: a.Values, Associations: a.Associations}
	}

	return snapparts.Parts{
		Types:       types,
		Instances:   instParts,
		Edges:       edgeParts,
		Duplicates:  dupParts,
		Unresolved:  unresParts,
		Attestation: att,
	}
}

func (sd *streamDecoder) instanceParts(row int, inst instWire) snapparts.Instance {
	id := sd.tableIDs[row]
	t, _ := sd.schema.TypeByID(id)
	ip := snapparts.Instance{
		TypeID:     id,
		PrimaryKey: immutable.WrapKey(readWireKey(inst.Key)),
		Properties: immutable.WrapProperties(readProperties(inst.Properties, t)),
	}

	if len(inst.Composed) > 0 {
		ip.Composed = make(map[string][]snapparts.Instance, len(inst.Composed))
		for relName, children := range inst.Composed {
			childParts := make([]snapparts.Instance, 0, len(children))
			for _, child := range children {
				childParts = append(childParts, sd.instanceParts(*child.Type, child))
			}
			ip.Composed[relName] = childParts
		}
	}

	ip.Provenance = storedProvenance(inst)
	return ip
}

// storedProvenance returns the provenance inst stores, the zero one when it stores none. A document records
// no span.
func storedProvenance(inst instWire) instance.Provenance {
	if inst.Provenance == nil {
		return instance.Provenance{}
	}
	return instance.NewProvenance(inst.Provenance.SourceName, path.Path(inst.Provenance.Path), location.Span{})
}

// countInstances keys each count by the row's identity, so two same-named types stay apart. It reports
// nothing, since validateBody has judged the document.
func (sd *streamDecoder) countInstances(groups []instanceGroupWire) (map[TypeRef]int, int) {
	counts := make(map[TypeRef]int, len(groups))
	totalEdges := 0

	for _, g := range groups {
		row, ok := sd.rowAt(g.Type)
		if !ok {
			continue
		}
		counts[TypeRef(sd.typeTable[row])] += len(g.Items)
		for _, inst := range g.Items {
			for _, targets := range inst.Edges {
				totalEdges += len(targets)
			}
		}
	}

	return counts, totalEdges
}

func copyWireValue(v any) any {
	switch val := v.(type) {
	case []any:
		elems := make([]any, len(val))
		for i, elem := range val {
			elems[i] = copyWireValue(elem)
		}
		return elems
	case map[string]any:
		members := make(map[string]any, len(val))
		for k, elem := range val {
			members[k] = copyWireValue(elem)
		}
		return members
	default:
		return v
	}
}

// readProperties reads each property at the constraint t declares for it, and leaves out a null one. It
// rewrites a list or a map in m in place.
func readProperties(m map[string]any, t schema.Type) map[string]any {
	if m == nil {
		return nil
	}
	result := make(map[string]any, len(m))
	for k, v := range m {
		if v == nil {
			continue
		}
		p, _ := t.Property(k)
		result[k] = value.ReadAt(v, p.Constraint())
	}
	return result
}

// readEdgeProperties is readProperties for an edge's or a record's properties.
func readEdgeProperties(m map[string]any, rel schema.Relation) map[string]any {
	if m == nil {
		return nil
	}
	result := make(map[string]any, len(m))
	for k, v := range m {
		if v == nil {
			continue
		}
		p, _ := rel.Property(k)
		result[k] = value.ReadAt(v, p.Constraint())
	}
	return result
}

// relation returns the named relation of the type at row, or the zero Relation. Its callers run only on a read
// with a schema, which stops before the body when a types row resolves to no type.
func (sd *streamDecoder) relation(row int, name string) schema.Relation {
	t, _ := sd.schema.TypeByID(sd.tableIDs[row])
	rel, _ := t.Relation(name)
	return rel
}
