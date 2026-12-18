package snapshot

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/internal/diagbuild"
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

	// keyPositions is the canonicalizing key positions per table row, built on first use
	// ([streamDecoder.rowKeyPositions]).
	keyPositions [][]wireKeyPosition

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

// newRevalidator returns the validator the revalidation walk runs, or nil when the call asked for none. It
// caps no issue, since the read's collector applies the read's limit and a root's findings name every
// repeated listing.
func newRevalidator(s schema.Schema, cfg config) *instance.Validator {
	if !cfg.revalidate {
		return nil
	}
	return instance.NewValidator(s, instance.WithIssueLimit(diag.NoLimit))
}

type revalidationTarget struct {
	v    *instance.Validator
	name string
}

// revalidatorFor returns the validator that judges a root of t and the name it resolves t by. The entry
// schema can have no name for t, and then a validator over t's declaring schema judges it.
func (sd *streamDecoder) revalidatorFor(t schema.Type) *revalidationTarget {
	id := t.ID()
	if target, ok := sd.revalidationTargets[id]; ok {
		return target
	}
	target := &revalidationTarget{v: sd.revalidator}
	if tag, ok := schema.AddressableTag(sd.schema, id); ok {
		target.name = tag
	} else {
		target.name = id.Name()
		for s := range sd.schema.Closure() {
			if s.SourceID() == id.SchemaPath() {
				target.v = newRevalidator(s, sd.loadCfg)
				break
			}
		}
	}
	if sd.revalidationTargets == nil {
		sd.revalidationTargets = make(map[schema.TypeID]*revalidationTarget)
	}
	sd.revalidationTargets[id] = target
	return target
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

// decodeHeader reads and validates the header and the types table. A JSON fault is returned, and any other is
// collected.
func (sd *streamDecoder) decodeHeader() error {
	var input io.Reader
	if sd.reader != nil {
		input = sd.reader
	} else {
		input = bytes.NewReader(sd.data)
	}
	dec := json.NewDecoder(input)
	dec.UseNumber()

	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("expected JSON object: %w", err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return fmt.Errorf("expected JSON object, got %s", diag.CutValue(fmt.Sprint(tok)))
	}

	tok, err = dec.Token()
	if err != nil {
		return fmt.Errorf("expected first key: %w", err)
	}
	firstKey, ok := tok.(string)
	if !ok || firstKey != "yammm_snapshot" {
		// Returned and not collected: each caller collects the returned error once.
		return fmt.Errorf("yammm_snapshot must be the first key in the top-level object; got %s", diag.QuoteValue(firstKey))
	}

	// The decoder stands just past the key's closing quote, before its colon.
	keyEnd := dec.InputOffset()
	if err := dec.Decode(&sd.header); err != nil {
		return fmt.Errorf("failed to decode header: %w", err)
	}
	sd.bodyOffset = dec.InputOffset()
	if sd.data != nil {
		sd.headerOffset = valueStart(sd.data, keyEnd)
	}

	if iss, ok := acceptVersion(sd.header.Version, minReadableVersion, currentVersion); !ok {
		sd.collector.Collect(iss)
		return nil
	}

	// Judged after the version, since an unknown version is refused for its version alone. Collected, so the
	// header's other faults are reported beside it.
	createdAt, err := parseCreatedAt(sd.header.CreatedAt)
	if err != nil {
		sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED, err.Error()).Build())
	}
	sd.createdAt = createdAt

	if sd.header.Features == nil {
		sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
			"features field is required (use empty array [] for V1)").Build())
		return nil
	}
	for _, f := range sd.header.Features {
		sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_UNSUPPORTED_FEATURE,
			"unrecognized feature "+diag.QuoteValue(f)).
			WithDetail(diag.DetailKeyFeature, f).
			Build())
	}

	// A read that trusts the body refuses an algorithm it cannot check. A header-only read draws nothing, and
	// [Header.SchemaHashMatches] then reports false.
	if sd.header.SchemaHashAlgorithm != schema.StructuralHashVersion && !sd.loadCfg.headerOnly {
		sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM,
			fmt.Sprintf("unrecognized schema hash algorithm version %d; the document cannot be checked against a schema", sd.header.SchemaHashAlgorithm)).
			WithDetail(diag.DetailKeyHashAlgorithm, strconv.Itoa(sd.header.SchemaHashAlgorithm)).
			Build())
	}

	if !sd.schema.IsZero() && sd.header.SchemaHashAlgorithm == schema.StructuralHashVersion {
		expectedHash := schema.StructuralHash(sd.schema)
		if expectedHash != sd.header.SchemaHash {
			sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_INCOMPATIBLE_SCHEMA,
				"schema structural hash mismatch for "+diag.QuoteValue(sd.header.SchemaName)).
				WithDetail(diag.DetailKeyExpectedHash, expectedHash).
				WithDetail(diag.DetailKeyGotHash, sd.header.SchemaHash).
				WithDetail(diag.DetailKeySchemaName, sd.header.SchemaName).
				Build())
		}
	}

	for dec.More() {
		tok, err = dec.Token()
		if err != nil {
			return fmt.Errorf("expected key: %w", err)
		}
		key, ok := tok.(string)
		if !ok {
			continue
		}
		if key == "types" {
			if err := dec.Decode(&sd.typeTable); err != nil {
				return fmt.Errorf("failed to decode types table: %w", err)
			}
			sd.typesEnd = dec.InputOffset()
			sd.resolveTypeTable()
			return nil
		}
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return fmt.Errorf("failed to skip key %s: %w", diag.QuoteValue(key), err)
		}
	}

	return errors.New("types key not found in document")
}

// parseCreatedAt reads a header's created_at. An absent or null one states none.
func parseCreatedAt(raw json.RawMessage) (time.Time, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return time.Time{}, nil
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return time.Time{}, fmt.Errorf("created_at %s is not a string", diag.CutValue(string(raw)))
	}
	t, err := createdAtTime(text)
	if err != nil {
		return time.Time{}, fmt.Errorf("created_at %s %w", diag.QuoteValue(text), err)
	}
	return t, nil
}

// rfc3339DateTime is RFC 3339's date-time production (section 5.6). Its groups are the year, month, day,
// hour, minute, second, offset hour and offset minute.
var rfc3339DateTime = regexp.MustCompile(
	`^(\d{4})-(\d{2})-(\d{2})[Tt](\d{2}):(\d{2}):(\d{2})(?:\.\d+)?(?:[Zz]|[+-](\d{2}):(\d{2}))$`)

// createdAtTime returns the time text states, or an error that completes "created_at <text> ...". The pattern
// is needed because time.Parse accepts a one-digit hour, a comma before the fraction and an offset of 24
// hours.
func createdAtTime(text string) (time.Time, error) {
	m := rfc3339DateTime.FindStringSubmatch(text)
	if m == nil {
		return time.Time{}, errors.New("is not an RFC 3339 time")
	}
	limits := []struct {
		field string
		max   int
	}{{m[4], 23}, {m[5], 59}, {m[6], 60}, {m[7], 23}, {m[8], 59}}
	for _, l := range limits {
		if n, err := strconv.Atoi(l.field); err == nil && n > l.max {
			return time.Time{}, errors.New("is not an RFC 3339 time")
		}
	}
	if m[6] == "60" {
		// RFC 3339 allows a 60th second at 23:59 UTC alone.
		if t, err := time.Parse(time.RFC3339, strings.ToUpper(text[:17]+"59"+text[19:])); err != nil || t.UTC().Hour() != 23 || t.UTC().Minute() != 59 {
			return time.Time{}, errors.New("is not an RFC 3339 time")
		}
		return time.Time{}, errors.New("states a leap second, which a time.Time cannot hold")
	}
	t, err := time.Parse(time.RFC3339Nano, strings.ToUpper(text))
	if err != nil {
		return time.Time{}, errors.New("is not an RFC 3339 time")
	}
	if t.IsZero() {
		return time.Time{}, errors.New("states the zero time, which reads as no created_at; omit the member to state none")
	}
	if _, offset := t.Zone(); offset == 0 {
		t = t.UTC()
	}
	return t, nil
}

// valueStart returns the offset of the value after an object key whose closing quote ends at keyEnd.
func valueStart(data []byte, keyEnd int64) int64 {
	i := keyEnd
	for i < int64(len(data)) && (isJSONSpace(data[i]) || data[i] == ':') {
		i++
	}
	return i
}

func isJSONSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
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

// slotCoord addresses one root's association, or the root itself when relation is empty.
type slotCoord struct {
	row      int
	key      string
	relation string
}

// edgeRef is an edge no check of its own refused, held for the reference check. index is its place in the
// source's list, own the source's ordinal ([oneCoord]), and one and many are both false on a schema-less
// read.
type edgeRef struct {
	targetRow int
	targetKey string
	slot      slotCoord
	index     int
	own       int
	one       bool
	many      bool
}

// docIndex holds the structural facts one walk of the instances section produces. A unit a check refused
// feeds no later check, so one break draws one issue.
type docIndex struct {
	// exists holds each address a root stands at. It is true where a sound root does: one of a type that can
	// hold a root, with a stored key [streamDecoder.checkStoredKey] accepts.
	exists map[int]map[string]bool
	refs   []edgeRef
	// ones counts the edges and unresolved records under each (one) association of each sound root, and order
	// holds the associations in the order met.
	ones  map[oneCoord]int
	order []oneCoord
	// pending holds each accepted unresolved record under a (one) association, until countPending counts it.
	pending []pendingOne
	// revalidate holds each root the walk accepted whole, in document order, when the read revalidates.
	revalidate []rootAt
	// soundRoots counts the sound roots at each address.
	soundRoots map[slotCoord]int
	// edges counts every edge of each root per association, a refused one too, and soundEdges the edges no
	// check refused. A refused edge is held, and is no record beside another.
	edges          map[slotCoord]int
	soundEdges     map[slotCoord]int
	refusedRecords map[int]bool
	// refusedRoots holds each root a later check refused an association of. danglingOnes counts the edges
	// under a (one) association that name no root.
	refusedRoots map[slotCoord]bool
	danglingOnes map[oneCoord]int
	// shared holds each address two roots stand at. An unresolved record there names the address and not a
	// root, so it counts toward no (one) association.
	shared map[slotCoord]bool
	// stated holds each address a refused unit states: by its stored key, or by its key properties. A
	// reference there that no root resolves draws no issue, since the refusal is the break's one issue.
	stated map[slotCoord]bool
	// unrowed holds each root of a group whose types row was refused, so it states its addresses at every
	// row. unrowedAt memoizes them per row.
	unrowed   []instWire
	unrowedAt map[int]map[string]bool
	// named holds the target keys met under each (many) association, refused units apart.
	named map[slotCoord]map[string]bool
}

// names records target under slot and reports whether an earlier record named it.
func (idx *docIndex) names(slot slotCoord, target string) bool {
	if idx.named[slot][target] {
		return true
	}
	if idx.named == nil {
		idx.named = make(map[slotCoord]map[string]bool)
	}
	if idx.named[slot] == nil {
		idx.named[slot] = make(map[string]bool)
	}
	idx.named[slot][target] = true
	return false
}

// rootExists reports whether a root stands at the address, its key sound or not.
func (idx *docIndex) rootExists(row int, key string) bool {
	_, ok := idx.exists[row][key]
	return ok
}

func markSlot(set *map[slotCoord]bool, slot slotCoord) {
	if *set == nil {
		*set = make(map[slotCoord]bool)
	}
	(*set)[slot] = true
}

// unjudged reports whether two roots stand at the address.
func (idx *docIndex) unjudged(row int, key string) bool {
	return idx.shared[slotCoord{row: row, key: key}]
}

// held reports whether a sound root holds the address alone.
func (idx *docIndex) held(row int, key string) bool {
	return idx.exists[row][key] && !idx.unjudged(row, key)
}

func (idx *docIndex) state(row int, key string) {
	if idx.stated == nil {
		idx.stated = make(map[slotCoord]bool)
	}
	idx.stated[slotCoord{row: row, key: key}] = true
}

// refusedAddress reports whether a refused unit states the address, so a reference there that resolves to no
// root is judged no further.
func (sd *streamDecoder) refusedAddress(idx *docIndex, row int, key string) bool {
	if idx.stated[slotCoord{row: row, key: key}] {
		return true
	}
	if len(idx.unrowed) == 0 {
		return false
	}
	at, ok := idx.unrowedAt[row]
	if !ok {
		at = make(map[string]bool, len(idx.unrowed))
		for _, inst := range idx.unrowed {
			at[formatWireKey(inst.Key)] = true
			if stated, ok := sd.statedKey(row, inst); ok {
				at[stated] = true
			}
		}
		if idx.unrowedAt == nil {
			idx.unrowedAt = make(map[int]map[string]bool)
		}
		idx.unrowedAt[row] = at
	}
	return at[key]
}

func (idx *docIndex) refuseRecord(ui int) {
	if idx.refusedRecords == nil {
		idx.refusedRecords = make(map[int]bool)
	}
	idx.refusedRecords[ui] = true
}

// oneCoord addresses a (one) association of one root. root is the root's ordinal among the sound roots at its
// address, and 0 is the one that holds it.
type oneCoord struct {
	slot slotCoord
	root int
}

func (idx *docIndex) countOne(at oneCoord) {
	if idx.ones == nil {
		idx.ones = make(map[oneCoord]int)
	}
	if idx.ones[at] == 0 {
		idx.order = append(idx.order, at)
	}
	idx.ones[at]++
}

type rootAt struct {
	row  int
	item *instWire
}

type pendingOne struct {
	ui int
	at oneCoord
}

func (idx *docIndex) countPending() {
	for _, p := range idx.pending {
		if !idx.refusedRecords[p.ui] {
			idx.countOne(p.at)
		}
	}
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

// walkInstances runs the structural pass over the instances section, and queues each root it accepts whole
// for revalidation.
func (sd *streamDecoder) walkInstances(ctx context.Context, groups []instanceGroupWire) (*docIndex, error) {
	idx := &docIndex{
		exists: make(map[int]map[string]bool, len(groups)),
	}

	seenRows := make(map[int]int, len(groups))
	for gi, g := range groups {
		if err := ctx.Err(); err != nil {
			sd.collector.Collect(diagbuild.Cancelled(err, err.Error()).Build())
			return nil, fmt.Errorf("context cancelled: %w", err)
		}
		row, ok := sd.requireRow(g.Type, func() string { return fmt.Sprintf("instances entry %d", gi) })
		if !ok {
			idx.unrowed = append(idx.unrowed, g.Items...)
			continue
		}
		if first, dup := seenRows[row]; dup {
			sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
				fmt.Sprintf("instances entries %d and %d both reference types-table row %d (%s)",
					first, gi, row, sd.refText(row))).Build())
			for _, item := range g.Items {
				idx.state(row, formatWireKey(item.Key))
				if stated, ok := sd.statedKey(row, item); ok {
					idx.state(row, stated)
				}
			}
			continue
		}
		seenRows[row] = gi
		eligible := sd.checkRootTypeEligible(row, fmt.Sprintf("instances entry %d", gi))
		if idx.exists[row] == nil {
			idx.exists[row] = make(map[string]bool, len(g.Items))
		}
		for ii := range g.Items {
			start := sd.mark()
			sd.walkInstance(row, g.Items[ii], 0, eligible, idx)
			// The validator would report a refused root's break again under another code.
			if sd.revalidator != nil && eligible && !sd.refusedSince(start) {
				idx.revalidate = append(idx.revalidate, rootAt{row: row, item: &g.Items[ii]})
			}
		}
	}
	return idx, nil
}

// checkRootTypeEligible refuses a type that cannot hold a root, once, at the first position that names it,
// and reports whether it can. An empty group is held to it too.
func (sd *streamDecoder) checkRootTypeEligible(row int, position string) bool {
	if sd.schema.IsZero() || row >= len(sd.tableIDs) {
		return true
	}
	t, ok := sd.schema.TypeByID(sd.tableIDs[row])
	if !ok {
		return true // resolveTypeTable reported the row
	}
	if sd.rootlessRows[row] {
		return false
	}
	refuse := func() {
		if sd.rootlessRows == nil {
			sd.rootlessRows = make(map[int]bool)
		}
		sd.rootlessRows[row] = true
	}
	// In the order of the graph package's "Root type eligibility" rules.
	var rule string
	switch {
	case !t.HasPrimaryKey():
		rule = "has no primary key"
	case t.IsPart():
		rule = "is a part type, which is reachable only as a composed child"
	case t.IsAbstract():
		rule = "is abstract"
	default:
		return true
	}
	refuse()
	sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_INVALID_ROOT,
		fmt.Sprintf("%s denotes %s, which %s", position, sd.refText(row), rule)).
		WithDetail(diag.DetailKeyType, sd.refAt(row)).
		Build())
	return false
}

// walkInstance validates one instance and indexes it, and reports whether a later check may compare its
// stored key. Each loop that can collect runs in a fixed order, so a capped collector keeps the same issues
// on every read.
func (sd *streamDecoder) walkInstance(row int, inst instWire, depth int, eligible bool, idx *docIndex) bool {
	if depth > maxComposedDepth {
		sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_DEPTH_EXCEEDED,
			fmt.Sprintf("composed nesting depth %d exceeds limit %d", depth, maxComposedDepth)).
			WithDetail(diag.DetailKeyDepth, strconv.Itoa(depth)).
			WithDetail(diag.DetailKeyType, sd.refAt(row)).
			Build())
		return false
	}

	if depth == 0 && inst.Type != nil && *inst.Type != row {
		sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_TYPE_MISMATCH,
			fmt.Sprintf("root instance %s declares type row %d (%s) inside the section entry of row %d (%s)",
				diag.CutValue(formatWireKey(inst.Key)), *inst.Type, sd.refText(*inst.Type), row, sd.refText(row))).Build())
	}

	if depth > 0 && len(inst.Edges) > 0 {
		sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_INVALID_COMPOSED,
			fmt.Sprintf("composed child %s has edges (composed children must not carry edges)", sd.refText(row))).
			WithDetail(diag.DetailKeyType, sd.refAt(row)).
			Build())
	}

	keyed := sd.checkStoredKey(row, inst)
	if keyed && depth > 0 {
		sd.checkKeylessPartKey(row, inst)
	}
	sd.checkDeclaredProperties(row, inst.Key, inst.Properties)

	keyStr := formatWireKey(inst.Key)
	if !keyed && depth == 0 {
		if stated, ok := sd.statedKey(row, inst); ok && stated != keyStr {
			idx.state(row, stated)
		}
	}
	// Every root stands at its address, and only a sound one holds it, whichever comes first. own is -1 for a
	// root that is not sound.
	sound := keyed && eligible
	own := -1
	if depth == 0 {
		addr := slotCoord{row: row, key: keyStr}
		holder, present := idx.exists[row][keyStr]
		if present {
			if idx.shared == nil {
				idx.shared = make(map[slotCoord]bool)
			}
			idx.shared[addr] = true
		}
		if sound {
			if idx.soundRoots == nil {
				idx.soundRoots = make(map[slotCoord]int)
			}
			own = idx.soundRoots[addr]
			idx.soundRoots[addr]++
		}
		switch {
		case !present:
			idx.exists[row][keyStr] = sound
		case !sound:
		case !holder:
			idx.exists[row][keyStr] = true
		default:
			sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_DUPLICATE_PK,
				fmt.Sprintf("duplicate primary key %s for type %s", diag.CutValue(keyStr), sd.refQuoted(row))).
				WithDetail(diag.DetailKeyType, sd.refAt(row)).
				WithDetail(diag.DetailKeyPK, keyStr).
				Build())
		}
	}

	if depth == 0 {
		sd.walkEdges(row, inst, keyStr, own, idx)
	}

	var relations [4]string
	for _, relName := range sortedNames(inst.Composed, relations[:0]) {
		children := inst.Composed[relName]
		start := sd.mark()
		target, judged := sd.checkComposedSlot(row, relName, len(children))
		slotRefused := sd.refusedSince(start)
		keyOK := make([]bool, len(children))
		for i, child := range children {
			childRow, ok := sd.requireRow(child.Type, func() string {
				return fmt.Sprintf("composed child under %s.%s", sd.refText(row), diag.CutValue(relName))
			})
			if ok && judged {
				sd.checkComposedChildType(row, relName, childRow, child.Key, target)
			}
			if !ok {
				continue
			}
			keyOK[i] = sd.walkInstance(childRow, child, depth+1, true, idx)
		}
		if judged && !slotRefused {
			sd.checkSiblingKeys(row, formatWireKey(inst.Key), relName, target, children, keyOK)
		}
	}
	return keyed
}

// walkEdges checks each edge of a root by itself and queues the accepted ones in refs. own is the root's
// ordinal ([oneCoord]).
func (sd *streamDecoder) walkEdges(row int, inst instWire, keyStr string, own int, idx *docIndex) {
	var relations [4]string
	for _, relName := range sortedNames(inst.Edges, relations[:0]) {
		slot := slotCoord{row: row, key: keyStr, relation: relName}
		if len(inst.Edges[relName]) == 0 {
			sd.checkEdgeListName(row, inst.Key, relName)
			continue
		}
		for ei, e := range inst.Edges[relName] {
			if idx.edges == nil {
				idx.edges = make(map[slotCoord]int)
			}
			idx.edges[slot]++
			start := sd.mark()
			sd.checkDeclaredEdgeProperties(row, inst.Key, relName, e.Properties)
			targetRow, _ := sd.requireRow(e.TargetType, func() string {
				return fmt.Sprintf("edge %d under %s.%s", ei, sd.refText(row), diag.CutValue(relName))
			})
			rel := sd.checkAssociation(fmt.Sprintf("edge %d", ei), row, inst.Key, relName, e.TargetType, e.TargetKey, "", !e.statesNothing())
			if sd.refusedSince(start) {
				continue
			}
			idx.refs = append(idx.refs, edgeRef{
				targetRow: targetRow,
				targetKey: formatWireKey(e.TargetKey),
				slot:      slot,
				index:     ei,
				own:       own,
				one:       !rel.IsZero() && !rel.IsMany(),
				many:      !rel.IsZero() && rel.IsMany(),
			})
		}
	}
}

// checkEdgeListName refuses an empty edge list under a name the root's type does not declare as an
// association. No edge in it reaches [streamDecoder.checkAssociation].
func (sd *streamDecoder) checkEdgeListName(row int, key []any, relation string) {
	if sd.schema.IsZero() || row < 0 || row >= len(sd.tableIDs) {
		return
	}
	t, ok := sd.schema.TypeByID(sd.tableIDs[row])
	if !ok {
		return
	}
	if rel, ok := t.Relation(relation); ok && rel.Kind() == schema.RelationAssociation {
		return
	}
	sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_GRAPH_UNKNOWN_RELATION,
		fmt.Sprintf("the empty edge list of %s[%s] under %s, which the type does not declare as an association",
			sd.refText(row), diag.CutValue(formatWireKey(key)), diag.QuoteValue(relation))).
		WithDetail(diag.DetailKeyType, sd.refAt(row)).
		WithDetail(diag.DetailKeyRelation, relation).
		Build())
}

// checkComposedSlot refuses a slot the parent's type does not declare as a composition, and a (one) slot that
// holds several children. It returns the declared target, or false when there is none to judge a child by.
func (sd *streamDecoder) checkComposedSlot(row int, relation string, occupants int) (schema.TypeID, bool) {
	if sd.schema.IsZero() || row < 0 || row >= len(sd.tableIDs) {
		return schema.TypeID{}, false
	}
	t, ok := sd.schema.TypeByID(sd.tableIDs[row])
	if !ok {
		return schema.TypeID{}, false
	}
	rel, ok := t.Relation(relation)
	if !ok || rel.Kind() != schema.RelationComposition {
		sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_INVALID_COMPOSED,
			fmt.Sprintf("%s holds composed children under %s, which the type does not declare as a composition",
				sd.refText(row), diag.QuoteValue(relation))).
			WithDetail(diag.DetailKeyType, sd.refAt(row)).
			WithDetail(diag.DetailKeyRelation, relation).
			Build())
		return schema.TypeID{}, false
	}
	if occupants > 1 && !rel.IsMany() {
		sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_DUPLICATE_COMPOSED_PK,
			fmt.Sprintf("composition %q under %s: (one) cardinality violated, got %d children",
				relation, sd.refText(row), occupants)).
			WithDetail(diag.DetailKeyType, sd.refAt(row)).
			WithDetail(diag.DetailKeyRelation, relation).
			WithDetail(diag.DetailKeyJSONField, rel.FieldName()).Build())
	}
	return rel.TargetID(), true
}

// checkSiblingKeys refuses two children of one (many) slot at one key. It skips a child another check
// reports: one of another type, or one keyOK does not vouch for.
func (sd *streamDecoder) checkSiblingKeys(row int, parentKey, relation string, target schema.TypeID, children []instWire, keyOK []bool) {
	if len(children) < 2 {
		return
	}
	t, ok := sd.schema.TypeByID(target)
	if !ok || !t.HasPrimaryKey() {
		return
	}
	seen := make(map[string]int, len(children))
	for i, child := range children {
		childRow, ok := sd.rowAt(child.Type)
		if !ok || !keyOK[i] || childRow >= len(sd.tableIDs) || sd.tableIDs[childRow] != target {
			continue
		}
		key := formatWireKey(child.Key)
		if first, dup := seen[key]; dup {
			sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_DUPLICATE_COMPOSED_PK,
				fmt.Sprintf("composition %q under %s[%s] holds children %d and %d at key %s",
					relation, sd.refText(row), diag.CutValue(parentKey), first, i, diag.CutValue(key))).
				WithDetail(diag.DetailKeyType, sd.refAt(row)).
				WithDetail(diag.DetailKeyRelation, relation).
				WithDetail(diag.DetailKeyPK, key).
				Build())
			continue
		}
		seen[key] = i
	}
}

// checkComposedChildType refuses a child whose type is not the composition's declared target, since a writer
// would retype it silently.
func (sd *streamDecoder) checkComposedChildType(parentRow int, relation string, childRow int, key []any, want schema.TypeID) {
	if childRow >= len(sd.tableIDs) {
		return
	}
	got := sd.tableIDs[childRow]
	if got.IsZero() || got == want {
		return
	}
	sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_TYPE_MISMATCH,
		fmt.Sprintf("composed child %s under %s.%s is typed %s, which the composition declares as %s",
			diag.CutValue(formatWireKey(key)), sd.refText(parentRow), relation, sd.refText(childRow), sd.identRef(want))).
		WithDetail(diag.DetailKeyType, sd.refAt(parentRow)).
		WithDetail(diag.DetailKeyRelation, relation).
		WithDetail(diag.DetailKeyExpected, sd.identRef(want)).
		WithDetail(diag.DetailKeyGot, sd.refAt(childRow)).
		Build())
}

// checkStoredKey refuses an instance whose stored key is not the one its properties state, by the graph
// package doc's Keys fact, and reports whether it accepted it. A schema-less read checks only that each
// component reads back.
func (sd *streamDecoder) checkStoredKey(row int, inst instWire) bool {
	if i := unreadableWireComponent(inst.Key); i >= 0 {
		sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
			fmt.Sprintf("instance of %s stores key %s, whose component %d is not a scalar graph.ParseKey reads back", sd.refText(row), diag.CutValue(literalWireKey(inst.Key)), i)).
			WithDetail(diag.DetailKeyType, sd.refAt(row)).
			WithDetail(diag.DetailKeyPK, literalWireKey(inst.Key)).
			Build())
		return false
	}
	if sd.schema.IsZero() || row < 0 || row >= len(sd.tableIDs) {
		return true
	}
	t, ok := sd.schema.TypeByID(sd.tableIDs[row])
	if !ok || !t.HasPrimaryKey() {
		return true
	}
	var reason string
	declared := keyArity(t)
	switch {
	case len(inst.Key) == 0:
		reason = "is empty"
	case len(inst.Key) != declared:
		reason = fmt.Sprintf("has %d components; the type declares %d", len(inst.Key), declared)
	default:
		positions := sd.rowKeyPositions(row)
		i := 0
		for pk := range t.PrimaryKeys() {
			prop := inst.Properties[pk.Name()]
			if prop == nil {
				reason = fmt.Sprintf("cannot agree with key property %q: it is absent or null", pk.Name())
				break
			}
			c := canonicalizingConstraint(positions, i)
			if !wireComponentAgrees(inst.Key[i], prop, c) {
				reason = fmt.Sprintf("component %d disagrees with property %q, which holds %s",
					i, pk.Name(), diag.CutValue(literalWireKey([]any{prop})))
				break
			}
			if text, ok := untextReason(i, inst.Key[i], pk.Name()); ok {
				reason = text
				break
			}
			if text, ok := respelled(inst.Key[i], c); ok {
				reason = respelledReason(wireKeyPosition{index: i, constraint: c, name: pk.Name()}, text)
				break
			}
			i++
		}
	}
	if reason == "" {
		return true
	}
	sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
		fmt.Sprintf("instance of %s stores key %s, which %s", sd.refText(row), diag.CutValue(formatWireKey(inst.Key)), reason)).
		WithDetail(diag.DetailKeyType, sd.refAt(row)).
		WithDetail(diag.DetailKeyPK, formatWireKey(inst.Key)).
		Build())
	return false
}

// checkKeylessPartKey refuses a key on a composed child whose type declares none. checkRootTypeEligible
// refuses a root of such a type.
func (sd *streamDecoder) checkKeylessPartKey(row int, inst instWire) {
	if len(inst.Key) == 0 || sd.schema.IsZero() || row < 0 || row >= len(sd.tableIDs) {
		return
	}
	t, ok := sd.schema.TypeByID(sd.tableIDs[row])
	if !ok || t.HasPrimaryKey() {
		return
	}
	sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
		fmt.Sprintf("composed child of %s stores key %s, which its type, declaring no primary key, cannot hold", sd.refText(row), diag.CutValue(literalWireKey(inst.Key)))).
		WithDetail(diag.DetailKeyType, sd.refAt(row)).
		WithDetail(diag.DetailKeyPK, literalWireKey(inst.Key)).
		Build())
}

// statedKey returns the address inst's key properties name, or false where the type declares no key or a key
// property is absent or unreadable.
func (sd *streamDecoder) statedKey(row int, inst instWire) (string, bool) {
	if sd.schema.IsZero() || row < 0 || row >= len(sd.tableIDs) {
		return "", false
	}
	t, ok := sd.schema.TypeByID(sd.tableIDs[row])
	if !ok || !t.HasPrimaryKey() {
		return "", false
	}
	var key []any
	for pk := range t.PrimaryKeys() {
		prop := inst.Properties[pk.Name()]
		if prop == nil {
			return "", false
		}
		key = append(key, readScalar(prop))
	}
	if unreadableWireComponent(key) >= 0 {
		return "", false
	}
	return sd.canonicalWireKey(row, key), true
}

// unreadableWireComponent returns the index of the first key component that [graph.ParseKey] does not read
// back as written, or -1.
func unreadableWireComponent(key []any) int {
	for i, v := range key {
		switch v := v.(type) {
		case []any, map[string]any:
			return i
		case json.Number:
			// An integer past int64 addresses nothing, and 1.0 renders as another address than the one the
			// document states.
			if !readsBack("[" + v.String() + "]") {
				return i
			}
		case float64:
			// A negative zero renders otherwise.
			written, err := json.Marshal([]any{v})
			if err != nil || !readsBack(string(written)) {
				return i
			}
		}
	}
	return -1
}

// literalWireKey renders key with each number as the document spells it.
func literalWireKey(key []any) string {
	if key == nil {
		return "[]"
	}
	literal, _ := json.Marshal(key) //nolint:errchkjson // a decoded key always marshals
	return string(literal)
}

// checkReferenceKey refuses a key a record states for a root of the type at row when a component does not
// read back or is respelled, and reports whether it stands. A row of -1 names no type.
func (sd *streamDecoder) checkReferenceKey(what string, row int, key []any) bool {
	if i := unreadableWireComponent(key); i >= 0 {
		sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
			fmt.Sprintf("%s %s, whose component %d is not a scalar graph.ParseKey reads back", what, diag.CutValue(literalWireKey(key)), i)).
			WithDetail(diag.DetailKeyPK, literalWireKey(key)).
			Build())
		return false
	}
	pos, text, ok := sd.respelledAt(row, key)
	if !ok {
		return true
	}
	sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
		fmt.Sprintf("%s %s, which %s", what, diag.CutValue(literalWireKey(key)), respelledReason(pos, text))).
		WithDetail(diag.DetailKeyType, sd.refAt(row)).
		WithDetail(diag.DetailKeyPK, literalWireKey(key)).
		Build())
	return false
}

// rowOr returns row where ok holds, else -1, the row of no type.
func rowOr(row int, ok bool) int {
	if ok {
		return row
	}
	return -1
}

// respelled returns the text c stores for a string component and whether the component is spelled otherwise.
// One c cannot render is not respelled, and revalidation judges its value.
func respelled(component any, c schema.Constraint) (string, bool) {
	written, ok := component.(string)
	if !ok {
		return "", false
	}
	stored, _ := value.Canonical(written, c) //nolint:errcheck // on error it returns written unchanged, which is no respelling
	text, isText := stored.(string)
	return text, isText && text != written
}

func respelledReason(pos wireKeyPosition, text string) string {
	return fmt.Sprintf("spells component %d in a form its %s key property %q does not store; it stores %s",
		pos.index, schema.ResolveAlias(pos.constraint).Kind(), pos.name, diag.QuoteValue(text))
}

// respelledAt returns the first key position of the type at row whose component in key is respelled, and its
// stored text.
func (sd *streamDecoder) respelledAt(row int, key []any) (wireKeyPosition, string, bool) {
	for _, pos := range sd.rowKeyPositions(row) {
		if pos.index >= len(key) {
			break
		}
		if text, ok := respelled(key[pos.index], pos.constraint); ok {
			return pos, text, true
		}
	}
	return wireKeyPosition{}, "", false
}

// untextReason states why key component i is refused when it is not a JSON string. Every primary-key kind
// stores text.
func untextReason(i int, component any, name string) (string, bool) {
	// A null, a list and a map are refused before this, so any other form is a number.
	form := "number"
	switch component.(type) {
	case string:
		return "", false
	case bool:
		form = "boolean"
	}
	return fmt.Sprintf("holds component %d as a JSON %s; its key property %q stores text", i, form, name), true
}

func readsBack(written string) bool {
	back, err := graph.ParseKey(written)
	return err == nil && graph.FormatKey(back...) == written
}

func keyArity(t schema.Type) int {
	n := 0
	for range t.PrimaryKeys() {
		n++
	}
	return n
}

func canonicalizingConstraint(positions []wireKeyPosition, i int) schema.Constraint {
	for _, pos := range positions {
		if pos.index == i {
			return pos.constraint
		}
	}
	return nil
}

// wireComponentAgrees reports whether a stored key component and its property hold one value in the form c
// stores, as graph's keyComponentAgrees decides it. An integer and a float never agree, though 1 and 1.0
// render alike.
func wireComponentAgrees(component, property any, c schema.Constraint) bool {
	x, y := readScalar(component), readScalar(property)
	if xs, ok := x.(string); ok {
		if ys, ok := y.(string); ok && xs == ys {
			return true
		}
	}
	if c != nil {
		if cx, err := value.Canonical(x, c); err == nil {
			x = cx
		}
		if cy, err := value.Canonical(y, c); err == nil {
			y = cy
		}
	}
	switch xv := x.(type) {
	case string:
		if yv, ok := y.(string); ok {
			return xv == yv
		}
	case int64:
		if yv, ok := y.(int64); ok {
			return xv == yv
		}
	case bool:
		if yv, ok := y.(bool); ok {
			return xv == yv
		}
	}
	kx, _ := value.Classify(x)
	ky, _ := value.Classify(y)
	return kx == ky && immutable.WrapKey([]any{x}).String() == immutable.WrapKey([]any{y}).String()
}

// readScalar reads a number by the value rule and returns any other value as held. It rewrites no list or
// map, since revalidation reads them as written.
func readScalar(v any) any {
	if _, ok := v.(json.Number); ok {
		return value.Read(v)
	}
	return v
}

// revalidate reports [WithRevalidation]'s findings, last, so a capped collector keeps each structural issue.
// It skips a root whose records are not all known: one with a refused association, record or possible record,
// or at a shared address.
func (sd *streamDecoder) revalidate(ctx context.Context, unresolved []unresolvedWire, idx *docIndex) error {
	if !sd.loadCfg.revalidate {
		return nil
	}
	for ui, u := range unresolved {
		if row, _ := sd.rowAt(u.SourceType); !idx.refusedRecords[ui] {
			sd.warnUnresolvedRequired(row, u)
		}
	}
	if len(idx.revalidate) == 0 {
		return nil
	}
	refused := maps.Clone(idx.refusedRoots)
	lost := make(map[slotCoord][]int)
	var unrowed []unresolvedWire
	for ui, u := range unresolved {
		row, ok := sd.rowAt(u.SourceType)
		if !ok {
			unrowed = append(unrowed, u)
			continue
		}
		source := slotCoord{row: row, key: formatWireKey(u.SourceKey)}
		switch {
		case idx.refusedRecords[ui]:
			markSlot(&refused, source)
		case u.Reason == "target_missing":
			lost[source] = append(lost[source], ui)
		}
	}
	names := recordNames{sd: sd, records: unrowed}
	for _, r := range idx.revalidate {
		if err := ctx.Err(); err != nil {
			if !sd.cancelReported {
				sd.collector.Collect(diagbuild.Cancelled(err, err.Error()).Build())
			}
			return fmt.Errorf("context cancelled: %w", err)
		}
		key := formatWireKey(r.item.Key)
		if address := (slotCoord{row: r.row, key: key}); !refused[address] && !idx.unjudged(r.row, key) &&
			!names.may(address) {
			sd.revalidateRoot(ctx, idx, r.row, *r.item, unresolved, lost[address])
		}
	}
	return nil
}

// refusedUnitAt reports whether a refused unit stands at the address or states it, so its refusal stands for
// a reference there.
func (sd *streamDecoder) refusedUnitAt(idx *docIndex, row int, key string) bool {
	if holder, present := idx.exists[row][key]; present {
		return !holder
	}
	return sd.refusedAddress(idx, row, key)
}

// resolvedKey wraps each component of a copy of key in a [value.Resolved], so the validator takes the key
// unjudged.
func resolvedKey(key []any) []any {
	out := make([]any, len(key))
	for i, c := range key {
		out[i] = value.Resolved{Value: c}
	}
	return out
}

// revalidateRoot rebuilds one root's raw form and runs the validator over it. lost indexes the root's
// target_missing records, which join its edges, since the validator judged them as edges.
func (sd *streamDecoder) revalidateRoot(ctx context.Context, idx *docIndex, row int, inst instWire,
	unresolved []unresolvedWire, lost []int,
) {
	if sd.revalidator == nil {
		return
	}
	if row < 0 || row >= len(sd.tableIDs) {
		return
	}
	t, ok := sd.schema.TypeByID(sd.tableIDs[row])
	if !ok {
		return
	}
	keyStr := formatWireKey(inst.Key)
	edges := make(map[string][]edgeWire, len(inst.Edges)+len(lost))
	for relName, list := range inst.Edges {
		resolved := make([]edgeWire, len(list))
		for i, e := range list {
			e.TargetKey = resolvedKey(e.TargetKey)
			resolved[i] = e
		}
		edges[relName] = resolved
	}
	for _, ui := range lost {
		u := unresolved[ui]
		key := u.TargetKey
		if targetRow, _ := sd.rowAt(u.TargetType); sd.refusedUnitAt(idx, targetRow, formatWireKey(u.TargetKey)) {
			key = resolvedKey(key)
		}
		edges[u.Relation] = append(edges[u.Relation], edgeWire{TargetType: u.TargetType, TargetKey: key, Properties: u.Properties})
	}
	inst.Edges = edges
	target := sd.revalidatorFor(t)
	prov := storedProvenance(inst)
	res := rowFindings(target.v.ValidateOne(ctx, target.name, instance.RawInstance{Properties: sd.rebuildRawProperties(t, inst), Provenance: prov}))
	if res.CodeCounts(diag.Error)[diag.E_DUPLICATE_EDGE] > 0 {
		inst.Edges = withoutListings(t, inst.Edges, diagbuild.Base(prov), repeatedListings(res))
		res = rowFindings(target.v.ValidateOne(ctx, target.name, instance.RawInstance{Properties: sd.rebuildRawProperties(t, inst), Provenance: prov}))
	}
	// MergeRetag keeps the validator's order, so a capped collector evicts by when a finding was raised.
	sev := sd.loadCfg.revalidateSeverity
	root := diagbuild.Root{Name: sd.refText(row), Type: schema.TagForm(sd.schema, t.ID()), Judged: target.name, Key: keyStr}
	sd.collector.MergeRetag(res,
		func(s diag.Severity, code diag.Code) (diag.Severity, bool) {
			if code == diag.E_CONTEXT_CANCELLED {
				sd.cancelReported = true
			}
			if reportsTheRun(code) {
				return s, true
			}
			return sev, true
		},
		func(issue diag.Issue) diag.Issue {
			if reportsTheRun(issue.Code()) {
				return issue
			}
			return diagbuild.OnRoot(issue, sev, "revalidation of", root)
		})
}

// rowFindings returns the failures err holds. Every error of the validator is a *[diag.ResultError], so any
// other is this package's defect, a Fatal E_INTERNAL.
func rowFindings(_ instance.ValidInstance, err error) diag.Result {
	if err == nil {
		return diag.Result{}
	}
	if re, ok := errors.AsType[*diag.ResultError](err); ok {
		return re.Result
	}
	c := diag.NewCollector(diag.NoLimit)
	c.Collect(diag.NewIssue(diag.Fatal, diag.E_INTERNAL, err.Error()).Build())
	return c.Result()
}

// repeatedListings returns the path of each listing res refuses as a repeat.
func repeatedListings(res diag.Result) map[string]bool {
	var out map[string]bool
	for issue := range res.Issues() {
		if issue.Code() == diag.E_DUPLICATE_EDGE {
			if out == nil {
				out = make(map[string]bool)
			}
			out[issue.Path()] = true
		}
	}
	return out
}

// withoutListings returns a copy of edges without the listings at the paths in drop, each written as the
// validator writes it for an instance at base.
func withoutListings(t schema.Type, edges map[string][]edgeWire, base path.Path, drop map[string]bool) map[string][]edgeWire {
	out := make(map[string][]edgeWire, len(edges))
	for relation, list := range edges {
		rel, _ := t.Relation(relation)
		field := base.Key(rel.FieldName())
		kept := make([]edgeWire, 0, len(list))
		for i, e := range list {
			if !drop[field.Index(i).String()] {
				kept = append(kept, e)
			}
		}
		out[relation] = kept
	}
	return out
}

// reportsTheRun reports whether code states something about the run and not the data. Such an issue keeps its
// severity.
func reportsTheRun(code diag.Code) bool {
	return code == diag.E_CONTEXT_CANCELLED || code == diag.E_INTERNAL
}

// rebuildRawProperties inverts the wire encoding to the validator's input shape: edges become
// _target_<pk>-keyed objects and composed children nested arrays. The structural checks left the tree whole,
// so every lookup in it resolves.
func (sd *streamDecoder) rebuildRawProperties(t schema.Type, inst instWire) map[string]any {
	// A number stays a json.Number, so the validator judges it as written.
	props := make(map[string]any, len(inst.Properties)+len(inst.Edges)+len(inst.Composed))
	maps.Copy(props, inst.Properties)

	for _, relName := range slices.Sorted(maps.Keys(inst.Edges)) {
		rel, _ := t.Relation(relName)
		targetType, _ := sd.schema.TypeByID(rel.TargetID())
		pks := slices.Collect(targetType.PrimaryKeys())
		targets := inst.Edges[relName]
		arr := make([]any, 0, len(targets))
		for _, e := range targets {
			obj := make(map[string]any, len(pks)+len(e.Properties))
			for i, comp := range e.TargetKey {
				obj["_target_"+pks[i].Name()] = comp
			}
			maps.Copy(obj, e.Properties)
			arr = append(arr, obj)
		}
		if rel.IsMany() {
			props[rel.FieldName()] = arr
			continue
		}
		if len(arr) > 0 {
			props[rel.FieldName()] = arr[0]
		}
	}

	for _, relName := range slices.Sorted(maps.Keys(inst.Composed)) {
		rel, _ := t.Relation(relName)
		childType, _ := sd.schema.TypeByID(rel.TargetID())
		children := inst.Composed[relName]
		arr := make([]any, 0, len(children))
		for _, child := range children {
			arr = append(arr, sd.rebuildRawProperties(childType, child))
		}
		props[rel.FieldName()] = arr
	}

	return props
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

// checkDeclaredProperties refuses a stored property name the row's type does not declare, since every writer
// would drop the name or write it as another field.
func (sd *streamDecoder) checkDeclaredProperties(row int, key []any, props map[string]any) {
	if sd.schema.IsZero() || len(props) == 0 || row < 0 || row >= len(sd.tableIDs) {
		return
	}
	t, ok := sd.schema.TypeByID(sd.tableIDs[row])
	if !ok {
		return
	}
	for _, name := range undeclaredWireNames(props, func(n string) bool { _, ok := t.Property(n); return ok }) {
		sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
			fmt.Sprintf("instance %s[%s] holds property %s, which its type does not declare",
				sd.refText(row), diag.CutValue(formatWireKey(key)), diag.QuoteValue(name))).
			WithDetail(diag.DetailKeyType, sd.refAt(row)).
			WithDetail(diag.DetailKeyProperty, name).
			Build())
	}
}

// checkDeclaredEdgeProperties is checkDeclaredProperties for an edge's or an unresolved record's properties.
// [streamDecoder.checkAssociation] refuses a relation that is no association.
func (sd *streamDecoder) checkDeclaredEdgeProperties(row int, key []any, relation string, props map[string]any) {
	if sd.schema.IsZero() || len(props) == 0 || row < 0 || row >= len(sd.tableIDs) {
		return
	}
	t, ok := sd.schema.TypeByID(sd.tableIDs[row])
	if !ok {
		return
	}
	rel, ok := t.Relation(relation)
	if !ok || !rel.IsAssociation() {
		return
	}
	for _, name := range undeclaredWireNames(props, func(n string) bool { _, ok := rel.Property(n); return ok }) {
		sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
			fmt.Sprintf("edge %q of %s[%s] holds edge property %s, which the association does not declare",
				relation, sd.refText(row), diag.CutValue(formatWireKey(key)), diag.QuoteValue(name))).
			WithDetail(diag.DetailKeyType, sd.refAt(row)).
			WithDetail(diag.DetailKeyRelation, relation).
			WithDetail(diag.DetailKeyProperty, name).
			Build())
	}
}

func undeclaredWireNames(props map[string]any, declared func(string) bool) []string {
	var out []string
	for name := range props {
		if !declared(name) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// validateDiagnostics validates the duplicate and unresolved records against the walked index. A fact that
// reads what a check refused is not judged.
func (sd *streamDecoder) validateDiagnostics(diags diagWire, idx *docIndex) {
	for di, dup := range diags.Duplicates {
		if dup.statesNothing() {
			sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
				fmt.Sprintf("duplicate record %d states nothing", di)).Build())
			continue
		}
		row, rowOK := sd.requireRow(dup.Type, func() string { return fmt.Sprintf("duplicate record %d", di) })
		keyStr := formatWireKey(dup.Key)
		dupRef, dupText := "(no types-table row)", "(no types-table row)"
		if rowOK {
			dupRef, dupText = sd.refAt(row), sd.refText(row)
		}

		// The one refusal stands for the record's position, so no root rule judges it.
		statesParent := dup.ParentType != nil || len(dup.ParentKey) > 0 || dup.Relation != ""
		if statesParent {
			sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
				fmt.Sprintf("duplicate record %d states a parent or a relation; a duplicate records a rejected root, which has neither", di)).Build())
		}

		if rowOK && dup.Instance.Type != nil && *dup.Instance.Type != row {
			sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_TYPE_MISMATCH,
				fmt.Sprintf("duplicate instance %s[%s] declares type row %d (%s) but its record states row %d (%s)",
					sd.refText(row), diag.CutValue(keyStr), *dup.Instance.Type, sd.refText(*dup.Instance.Type), row, sd.refText(row))).Build())
		}

		// Marshal writes the record's key from its instance, so a disagreement is an address the next write
		// would drop.
		stated, carried := keyStr, formatWireKey(dup.Instance.Key)

		// keyed reports that a conflict can be compared with the instance's stored key.
		eligible, keyed := true, true
		if rowOK {
			sd.checkDeclaredProperties(row, dup.Instance.Key, dup.Instance.Properties)
			keyed = sd.checkStoredKey(row, dup.Instance)
			if !statesParent {
				eligible = sd.checkRootTypeEligible(row, fmt.Sprintf("duplicate record %d", di))
			}
		}
		if keyed {
			keyed = sd.checkReferenceKey(fmt.Sprintf("duplicate record %d states key", di), rowOr(row, rowOK), dup.Key)
		}
		if keyed && stated != carried {
			sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
				fmt.Sprintf("duplicate record %d states key %s but its instance carries %s",
					di, diag.CutValue(literalWireKey(dup.Key)), diag.CutValue(literalWireKey(dup.Instance.Key)))).Build())
		}

		if len(dup.Instance.Composed) > 0 {
			b := diag.NewIssue(diag.Error, diag.E_SNAPSHOT_COMPOSED_ON_DUPLICATE,
				fmt.Sprintf("duplicate instance %s[%s] must not have composed children", dupText, diag.CutValue(keyStr))).
				WithDetail(diag.DetailKeyPK, keyStr)
			if rowOK {
				b = b.WithDetail(diag.DetailKeyType, dupRef)
			}
			sd.collector.Collect(b.Build())
		}
		if len(dup.Instance.Edges) > 0 {
			b := diag.NewIssue(diag.Error, diag.E_SNAPSHOT_EDGES_ON_DUPLICATE,
				fmt.Sprintf("duplicate instance %s[%s] must not have edges", dupText, diag.CutValue(keyStr))).
				WithDetail(diag.DetailKeyPK, keyStr)
			if rowOK {
				b = b.WithDetail(diag.DetailKeyType, dupRef)
			}
			sd.collector.Collect(b.Build())
		}

		var conflictRow int
		var conflictKey string
		conflictOK := dup.Conflict != nil
		if conflictOK {
			conflictRow, conflictOK = sd.requireRow(dup.Conflict.Type, func() string {
				return fmt.Sprintf("duplicate record %d conflict", di)
			})
			if conflictOK {
				conflictKey = formatWireKey(dup.Conflict.Key)
			}
		} else {
			sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
				fmt.Sprintf("duplicate record %d (%s[%s]) carries no conflict block", di, dupText, diag.CutValue(keyStr))).Build())
		}

		// Judged whatever the record's other breaks are.
		if conflictOK {
			conflictOK = sd.checkReferenceKey(fmt.Sprintf("duplicate record %d states conflict key", di), conflictRow, dup.Conflict.Key)
		}
		if statesParent || !eligible || !keyed || !conflictOK {
			continue
		}
		// A refused unit excuses the conflict's existence alone.
		if !idx.rootExists(conflictRow, conflictKey) && !sd.refusedAddress(idx, conflictRow, conflictKey) {
			sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_DANGLING_REFERENCE,
				fmt.Sprintf("duplicate conflict %s[%s] names no root instance",
					sd.refText(conflictRow), diag.CutValue(conflictKey))).
				WithDetail(diag.DetailKeyType, sd.refAt(conflictRow)).
				WithDetail(diag.DetailKeyPK, conflictKey).
				Build())
			continue
		}
		// graph.Graph.Add records a duplicate against the root at its own type and key.
		if rowOK && (conflictRow != row || conflictKey != carried && conflictKey != stated) {
			sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
				fmt.Sprintf("duplicate record %d states conflict %s[%s]; a duplicate's conflict is the root at its own type and key, %s[%s]",
					di, sd.refText(conflictRow), diag.CutValue(conflictKey), dupText, diag.CutValue(carried))).Build())
		}
	}

	for ui, u := range diags.Unresolved {
		if u.statesNothing() {
			sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
				fmt.Sprintf("unresolved record %d states nothing", ui)).Build())
			idx.refuseRecord(ui)
			continue
		}
		slot, rel, refused := sd.checkRecord(ui, u, idx)
		switch {
		case refused:
			idx.refuseRecord(ui)
		case !rel.IsZero() && !rel.IsMany() && idx.held(slot.row, slot.key):
			// A record at an address no sound root holds alone counts toward no (one) association.
			idx.pending = append(idx.pending, pendingOne{ui: ui, at: oneCoord{slot: slot}})
		}
	}
}

// checkRecord holds unresolved record ui to every fact it shows by itself, and reports its place, its
// association and whether it was refused.
func (sd *streamDecoder) checkRecord(ui int, u unresolvedWire, idx *docIndex) (slotCoord, schema.Relation, bool) {
	start := sd.mark()
	documented := sd.checkUnresolvedReason(ui, u)
	sourceRow, ok := sd.requireRow(u.SourceType, func() string {
		return fmt.Sprintf("unresolved record %d source", ui)
	})
	sd.requireRow(u.TargetType, func() string { return fmt.Sprintf("unresolved record %d target", ui) })
	sd.checkReferenceKey(fmt.Sprintf("unresolved record %d states source key", ui), rowOr(sourceRow, ok), u.SourceKey)
	var slot slotCoord
	var rel schema.Relation
	if ok {
		sd.checkDeclaredEdgeProperties(sourceRow, u.SourceKey, u.Relation, u.Properties)
		sourceKey := formatWireKey(u.SourceKey)
		slot = slotCoord{row: sourceRow, key: sourceKey, relation: u.Relation}
		rel = sd.checkAssociation(fmt.Sprintf("unresolved record %d", ui), sourceRow, u.SourceKey,
			u.Relation, u.TargetType, u.TargetKey, u.Reason, documented)
		// A refused record names no reference to resolve, and a refused unit excuses the source's existence
		// alone.
		if !sd.refusedSince(start) && !idx.rootExists(sourceRow, sourceKey) &&
			!sd.refusedAddress(idx, sourceRow, sourceKey) {
			sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_DANGLING_REFERENCE,
				fmt.Sprintf("unresolved edge source %s[%s] names no root instance",
					sd.refText(sourceRow), diag.CutValue(sourceKey))).
				WithDetail(diag.DetailKeyType, sd.refAt(sourceRow)).
				WithDetail(diag.DetailKeyPK, sourceKey).
				Build())
		}
	}
	return slot, rel, sd.refusedSince(start)
}

// checkRecordFacts holds the unresolved records to the rules [graph.Graph.Add] derives them by. Each rule
// refuses the records it reports, so no later rule or (one) count reads them.
func (sd *streamDecoder) checkRecordFacts(diags diagWire, idx *docIndex) {
	if sd.schema.IsZero() {
		return
	}
	// rel is zero for a record checkRecord refused for naming no association.
	type record struct {
		slot slotCoord
		rel  schema.Relation
		ok   bool
	}
	records := make([]record, len(diags.Unresolved))
	for ui, u := range diags.Unresolved {
		row, ok := sd.rowAt(u.SourceType)
		if !ok {
			continue
		}
		records[ui] = record{slot: slotCoord{row: row, key: formatWireKey(u.SourceKey), relation: u.Relation}, ok: true}
		if rel, ok := sd.associationAt(row, u.Relation); ok {
			records[ui].rel = rel
		}
	}
	// The rules that judge one record run first, so the rules over a slot read no record they refuse.
	for ui, u := range diags.Unresolved {
		rec := records[ui]
		if idx.refusedRecords[ui] {
			continue
		}
		switch u.Reason {
		case "absent", "empty":
			if rec.rel.IsOptional() {
				idx.refuseRecord(ui)
				sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
					fmt.Sprintf("unresolved record %d states reason %q under %q of %s[%s], which is optional, where graph.Add records none",
						ui, u.Reason, u.Relation, sd.refText(rec.slot.row), diag.CutValue(rec.slot.key))).Build())
			} else if u.Reason == "empty" && !rec.rel.IsMany() {
				idx.refuseRecord(ui)
				sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
					fmt.Sprintf("unresolved record %d states reason \"empty\" under (one) association %q of %s[%s], where graph.Add records \"empty\" only under a (many) one",
						ui, u.Relation, sd.refText(rec.slot.row), diag.CutValue(rec.slot.key))).Build())
			}
		case "target_missing":
			// A root whose key was refused is one graph.Graph.Add holds not, so a record that names it is no second
			// break.
			targetRow, _ := sd.rowAt(u.TargetType)
			key := formatWireKey(u.TargetKey)
			switch {
			case idx.exists[targetRow][key]:
				idx.refuseRecord(ui)
				sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
					fmt.Sprintf("unresolved record %d names target %s[%s], which a root holds, where graph.Add resolves an edge",
						ui, sd.refText(targetRow), diag.CutValue(key))).Build())
			case rec.rel.IsMany() && !idx.rootExists(targetRow, key) && !sd.refusedAddress(idx, targetRow, key) &&
				idx.held(rec.slot.row, rec.slot.key) && idx.names(rec.slot, key):
				idx.refuseRecord(ui)
				sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
					fmt.Sprintf("unresolved record %d names target %s[%s] under %q of %s[%s], which a record before it names, where graph.Add records one per target",
						ui, sd.refText(targetRow), diag.CutValue(key), u.Relation, sd.refText(rec.slot.row), diag.CutValue(rec.slot.key))).
					WithDetail(diag.DetailKeyType, sd.refAt(rec.slot.row)).
					WithDetail(diag.DetailKeyPK, rec.slot.key).
					WithDetail(diag.DetailKeyRelation, u.Relation).
					WithDetail(diag.DetailKeyTargetPK, key).
					Build())
			}
		}
	}
	// held and missing count every record where it stands, for the required rule. beside counts the records
	// no check refused, for the rule that an absent or empty one stands alone.
	held := make(map[slotCoord]int, len(idx.edges)+len(diags.Unresolved))
	for slot, n := range idx.edges {
		held[slot] += n
	}
	beside := make(map[slotCoord]int, len(idx.soundEdges)+len(diags.Unresolved))
	for slot, n := range idx.soundEdges {
		beside[slot] += n
	}
	missing := make(map[slotCoord]int)
	for ui, u := range diags.Unresolved {
		if !records[ui].ok {
			continue
		}
		slot := records[ui].slot
		if u.Reason == "absent" || u.Reason == "empty" {
			missing[slot]++
		} else {
			held[slot]++
		}
		if !idx.refusedRecords[ui] {
			beside[slot]++
		}
	}
	reported := make(map[slotCoord]bool)
	for ui, u := range diags.Unresolved {
		rec := records[ui]
		if idx.refusedRecords[ui] || (u.Reason != "absent" && u.Reason != "empty") {
			continue
		}
		if beside[rec.slot] < 2 || !idx.held(rec.slot.row, rec.slot.key) {
			continue
		}
		idx.refuseRecord(ui)
		if !reported[rec.slot] {
			reported[rec.slot] = true
			sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
				fmt.Sprintf("%q of %s[%s] holds an %s record beside another record, where graph.Add records it alone",
					u.Relation, sd.refText(rec.slot.row), diag.CutValue(rec.slot.key), u.Reason)).Build())
		}
	}
	// A record whose source row resolves to none can name any root at its key, so no such root draws the
	// required rule.
	var unrowed []unresolvedWire
	for ui, u := range diags.Unresolved {
		if !records[ui].ok {
			unrowed = append(unrowed, u)
		}
	}
	names := recordNames{sd: sd, records: unrowed}
	for _, row := range slices.Sorted(maps.Keys(idx.exists)) {
		if row >= len(sd.tableIDs) {
			continue
		}
		t, ok := sd.schema.TypeByID(sd.tableIDs[row])
		if !ok {
			continue
		}
		var required []string
		for rel := range t.AllAssociations() {
			if !rel.IsOptional() {
				required = append(required, rel.Name())
			}
		}
		if len(required) == 0 {
			continue
		}
		for _, key := range slices.Sorted(maps.Keys(idx.exists[row])) {
			if !idx.exists[row][key] {
				continue
			}
			for _, relation := range required {
				if slot := (slotCoord{row: row, key: key, relation: relation}); held[slot]+missing[slot] == 0 &&
					!names.may(slot) {
					markSlot(&idx.refusedRoots, slotCoord{row: row, key: key})
					sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
						fmt.Sprintf("root %s[%s] holds no edge and no record under the required association %q, where graph.Add records an absent one",
							sd.refText(row), diag.CutValue(key), relation)).Build())
				}
			}
		}
	}
}

// recordNames answers for records whose source rows resolve to none, and reads them once per row and
// relation.
type recordNames struct {
	sd      *streamDecoder
	records []unresolvedWire
	keys    map[slotCoord]map[string]bool
}

// may reports whether one of the records could stand at slot, under any relation when slot leaves it empty.
func (n *recordNames) may(slot slotCoord) bool {
	at := slotCoord{row: slot.row, relation: slot.relation}
	keys, read := n.keys[at]
	if !read {
		keys = make(map[string]bool)
		for _, u := range n.records {
			if slot.relation == "" || u.Relation == slot.relation {
				keys[formatWireKey(u.SourceKey)] = true
			}
		}
		if n.keys == nil {
			n.keys = make(map[slotCoord]map[string]bool)
		}
		n.keys[at] = keys
	}
	return keys[slot.key]
}

var unresolvedReasons = map[string]bool{"target_missing": true, "absent": true, "empty": true}

// checkUnresolvedReason refuses an undocumented reason, and a target key or an edge property under a reason
// that names no target. It reports whether the reason is documented.
func (sd *streamDecoder) checkUnresolvedReason(ui int, u unresolvedWire) bool {
	if u.Reason == "" {
		sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
			fmt.Sprintf("unresolved record %d states no reason; it states one of target_missing, absent or empty", ui)).Build())
		return false
	}
	if !unresolvedReasons[u.Reason] {
		sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
			fmt.Sprintf("unresolved record %d states reason %s, which is not one of target_missing, absent or empty",
				ui, diag.QuoteValue(u.Reason))).Build())
		return false
	}
	if u.Reason == "target_missing" {
		return true
	}
	if len(u.TargetKey) > 0 {
		sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
			fmt.Sprintf("unresolved record %d states reason %q but carries a target key %s",
				ui, u.Reason, diag.CutValue(formatWireKey(u.TargetKey)))).Build())
	}
	if holdsAValue(u.Properties) {
		sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
			fmt.Sprintf("unresolved record %d states reason %q but carries edge properties",
				ui, u.Reason)).Build())
	}
	return true
}

// holdsAValue reports whether a member of m holds a value. A null is the member left out.
func holdsAValue(m map[string]any) bool {
	for _, v := range m {
		if v != nil {
			return true
		}
	}
	return false
}

// warnUnresolvedRequired reports an unresolved record under a required association at the revalidation
// severity. The schema decides whether it is required, never the record's own field.
func (sd *streamDecoder) warnUnresolvedRequired(sourceRow int, u unresolvedWire) {
	rel, ok := sd.associationAt(sourceRow, u.Relation)
	if !ok || rel.IsOptional() {
		return
	}
	sd.collector.Collect(diag.NewIssue(sd.loadCfg.revalidateSeverity, diag.W_SNAPSHOT_UNRESOLVED_REQUIRED,
		fmt.Sprintf("required association %q of %s[%s] is unresolved (%s)",
			u.Relation, sd.refText(sourceRow), diag.CutValue(formatWireKey(u.SourceKey)), u.Reason)).
		WithDetail(diag.DetailKeyRelation, u.Relation).
		Build())
}

// associationAt returns relation as an association of the type at row. Its callers run only on a read with a
// schema.
func (sd *streamDecoder) associationAt(row int, relation string) (schema.Relation, bool) {
	if row < 0 || row >= len(sd.tableIDs) {
		return schema.Relation{}, false
	}
	t, ok := sd.schema.TypeByID(sd.tableIDs[row])
	if !ok {
		return schema.Relation{}, false
	}
	rel, ok := t.Relation(relation)
	if !ok || !rel.IsAssociation() {
		return schema.Relation{}, false
	}
	return rel, true
}

// checkAssociation holds an edge or an unresolved record to what [graph.Graph.Add] stages, and reports the
// first fact it breaks, in graph's order. It returns the association, or the zero Relation where there is
// none to read.
func (sd *streamDecoder) checkAssociation(what string, sourceRow int, sourceKey []any, relation string,
	targetRow *int, targetKey []any, reason string, documented bool,
) schema.Relation {
	namesTarget := documented && reason != "absent" && reason != "empty"
	// Cut until the schema declares the association, since the name is the document's text.
	relationText := diag.QuoteValue(relation)
	scalarKey := func() bool {
		if i := unreadableWireComponent(targetKey); namesTarget && i >= 0 {
			sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
				fmt.Sprintf("%s of %s under %s carries target key %s, whose component %d is not a scalar graph.ParseKey reads back",
					what, diag.CutValue(literalWireKey(sourceKey)), relationText, diag.CutValue(literalWireKey(targetKey)), i)).
				WithDetail(diag.DetailKeyRelation, relation).
				Build())
			return false
		}
		return true
	}
	if sd.schema.IsZero() || sourceRow < 0 || sourceRow >= len(sd.tableIDs) {
		scalarKey()
		return schema.Relation{}
	}
	t, ok := sd.schema.TypeByID(sd.tableIDs[sourceRow])
	if !ok {
		scalarKey()
		return schema.Relation{}
	}
	source := sd.refAt(sourceRow)
	at := fmt.Sprintf("%s of %s[%s] under ", what, sd.refText(sourceRow), diag.CutValue(formatWireKey(sourceKey)))
	rel, ok := t.Relation(relation)
	if !ok || !rel.IsAssociation() {
		sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_GRAPH_UNKNOWN_RELATION,
			at+relationText+", which the type does not declare as an association").
			WithDetail(diag.DetailKeyType, source).
			WithDetail(diag.DetailKeyRelation, relation).
			Build())
		return schema.Relation{}
	}
	relationText = strconv.Quote(relation)
	at += relationText
	if !sd.wireTypeMatches(targetRow, rel.TargetID()) {
		sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_TYPE_MISMATCH,
			fmt.Sprintf("%s targets %s, which the association declares as %s",
				at, sd.wireTypeText(targetRow), sd.identRef(rel.TargetID()))).
			WithDetail(diag.DetailKeyType, source).
			WithDetail(diag.DetailKeyRelation, relation).
			WithDetail(diag.DetailKeyExpected, sd.identRef(rel.TargetID())).
			WithDetail(diag.DetailKeyGot, sd.wireTypeRef(targetRow)).
			Build())
		return rel
	}
	target, ok := sd.schema.TypeByID(rel.TargetID())
	if !ok || !namesTarget {
		return rel
	}
	if declared := keyArity(target); len(targetKey) != declared {
		sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
			fmt.Sprintf("%s carries a %d-part target key; the target declares %d", at, len(targetKey), declared)).
			WithDetail(diag.DetailKeyType, source).
			WithDetail(diag.DetailKeyRelation, relation).
			Build())
		return rel
	}
	if !scalarKey() {
		return rel
	}
	if row, ok := sd.rowAt(targetRow); ok {
		if pos, text, ok := sd.respelledAt(row, targetKey); ok {
			sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
				fmt.Sprintf("%s carries target key %s, which %s", at, diag.CutValue(literalWireKey(targetKey)), respelledReason(pos, text))).
				WithDetail(diag.DetailKeyType, source).
				WithDetail(diag.DetailKeyRelation, relation).
				WithDetail(diag.DetailKeyTargetPK, literalWireKey(targetKey)).
				Build())
		}
	}
	return rel
}

// checkOnes refuses each (one) association that holds more than one record. An edge that names no root is no
// count, but beside another record it stops the root's revalidation.
func (sd *streamDecoder) checkOnes(idx *docIndex) {
	for at, n := range idx.danglingOnes {
		if n+idx.ones[at] > 1 {
			markSlot(&idx.refusedRoots, slotCoord{row: at.slot.row, key: at.slot.key})
		}
	}
	for _, at := range idx.order {
		if n, slot := idx.ones[at], at.slot; n > 1 {
			markSlot(&idx.refusedRoots, slotCoord{row: slot.row, key: slot.key})
			sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_GRAPH_CARDINALITY,
				fmt.Sprintf("(one) association %q of %s[%s] holds %d records",
					slot.relation, sd.refText(slot.row), diag.CutValue(slot.key), n)).
				WithDetail(diag.DetailKeyType, sd.refAt(slot.row)).
				WithDetail(diag.DetailKeyPK, slot.key).
				WithDetail(diag.DetailKeyRelation, slot.relation).
				Build())
		}
	}
}

// validateEdgeRefs refuses an edge that names no root, and the second of two that name one target under a
// (many) association. A target a refused unit states is that unit's break.
func (sd *streamDecoder) validateEdgeRefs(idx *docIndex) {
	for _, ref := range idx.refs {
		if idx.rootExists(ref.targetRow, ref.targetKey) || sd.refusedAddress(idx, ref.targetRow, ref.targetKey) {
			if ref.many && idx.held(ref.targetRow, ref.targetKey) && idx.held(ref.slot.row, ref.slot.key) &&
				idx.names(ref.slot, ref.targetKey) {
				markSlot(&idx.refusedRoots, slotCoord{row: ref.slot.row, key: ref.slot.key})
				sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_MALFORMED,
					fmt.Sprintf("edge %d under %q of %s[%s] names target %s[%s], which an edge before it names, where graph.Add records one edge per target",
						ref.index, ref.slot.relation, sd.refText(ref.slot.row), diag.CutValue(ref.slot.key),
						sd.refText(ref.targetRow), diag.CutValue(ref.targetKey))).
					WithDetail(diag.DetailKeyType, sd.refAt(ref.slot.row)).
					WithDetail(diag.DetailKeyPK, ref.slot.key).
					WithDetail(diag.DetailKeyRelation, ref.slot.relation).
					WithDetail(diag.DetailKeyTargetPK, ref.targetKey).
					Build())
				continue
			}
			if idx.soundEdges == nil {
				idx.soundEdges = make(map[slotCoord]int)
			}
			idx.soundEdges[ref.slot]++
			if ref.own >= 0 && ref.one {
				idx.countOne(oneCoord{slot: ref.slot, root: ref.own})
			}
			continue
		}
		if ref.own >= 0 && ref.one {
			if idx.danglingOnes == nil {
				idx.danglingOnes = make(map[oneCoord]int)
			}
			idx.danglingOnes[oneCoord{slot: ref.slot, root: ref.own}]++
		}
		sourceRef := sd.refAt(ref.slot.row)
		targetRef := sd.refAt(ref.targetRow)
		sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_DANGLING_REFERENCE,
			fmt.Sprintf("edge target %s[%s] in %s[%s] names no root instance",
				sd.refText(ref.targetRow), diag.CutValue(ref.targetKey), sd.refText(ref.slot.row), diag.CutValue(ref.slot.key))).
			WithDetail(diag.DetailKeyType, sourceRef).
			WithDetail(diag.DetailKeyPK, ref.slot.key).
			WithDetail(diag.DetailKeyTargetType, targetRef).
			WithDetail(diag.DetailKeyTargetPK, ref.targetKey).
			WithHint("ensure the target instance is included in the snapshot").
			Build())
	}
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

// verifyIntegrity returns zero when the caller skips the check. A header that holds no hash is a mismatch.
func (sd *streamDecoder) verifyIntegrity() IntegrityStatus {
	if sd.loadCfg.skipIntegrityCheck {
		return 0
	}

	// The header decoded as an object, so a miss means it has no integrity_hash.
	prefix, suffix, ok := integrityHashSpans(sd.data)
	if !ok || sd.header.IntegrityHash == "" {
		issue := diag.NewIssue(diag.Error, diag.E_SNAPSHOT_INTEGRITY_MISMATCH,
			"integrity_hash holds no hash, so nothing attests the document's content").
			WithDetail(diag.DetailKeyExpectedHash, "")
		if ok {
			issue = issue.WithDetail(diag.DetailKeyGotHash, sha256Sum(prefix, emptyJSONString, suffix))
		}
		sd.collector.Collect(issue.
			WithHint("a writer stores the hash it computed; skip the check to read an unsigned document").
			Build())
		return IntegrityMismatch
	}

	h := sha256Sum(prefix, emptyJSONString, suffix)
	if h != sd.header.IntegrityHash {
		sd.collector.Collect(diag.NewIssue(diag.Error, diag.E_SNAPSHOT_INTEGRITY_MISMATCH,
			"integrity hash does not match document content").
			WithDetail(diag.DetailKeyExpectedHash, sd.header.IntegrityHash).
			WithDetail(diag.DetailKeyGotHash, h).
			WithHint("the file may be corrupted, truncated, or modified").
			Build())
		return IntegrityMismatch
	}

	return IntegrityOK
}

// emptyJSONString is the integrity_hash value the canonical form carries.
var emptyJSONString = []byte(`""`)

// integrityHashSpans returns the bytes on either side of the header's integrity_hash value. It reads the
// members by name, since a schema name or a metadata key can hold the same bytes.
func integrityHashSpans(data []byte) (prefix, suffix []byte, ok bool) {
	dec := json.NewDecoder(bytes.NewReader(data))
	// The document's brace, the header's name and the header's brace.
	for range 3 {
		if _, err := dec.Token(); err != nil {
			return nil, nil, false
		}
	}
	for dec.More() {
		name, err := dec.Token()
		if err != nil {
			return nil, nil, false
		}
		var member json.RawMessage
		if err := dec.Decode(&member); err != nil {
			return nil, nil, false
		}
		if name == "integrity_hash" {
			end := dec.InputOffset()
			return data[:end-int64(len(member))], data[end:], true
		}
	}
	return nil, nil, false
}

func sha256Sum(segments ...[]byte) string {
	h := sha256.New()
	for _, seg := range segments {
		h.Write(seg)
	}
	return fmt.Sprintf("sha256:%x", h.Sum(nil))
}

// formatWireKey renders a wire key as [immutable.Key.String] does.
func formatWireKey(key []any) string {
	if key == nil {
		return "[]"
	}
	k := immutable.WrapKey(readWireKey(key))
	return k.String()
}

// canonicalWireKey renders key property values as the address they name, each in the text its kind stores. A
// component the constraint cannot render stays as written.
func (sd *streamDecoder) canonicalWireKey(row int, key []any) string {
	if key == nil {
		return "[]"
	}
	components := readWireKey(key)
	for _, pos := range sd.rowKeyPositions(row) {
		if pos.index >= len(components) {
			break
		}
		if canonical, err := value.Canonical(components[pos.index], pos.constraint); err == nil {
			components[pos.index] = canonical
		}
	}
	return immutable.WrapKey(components).String()
}

// wireKeyPosition is one key component whose kind has a canonical form.
type wireKeyPosition struct {
	index      int
	constraint schema.Constraint
	name       string
}

// rowKeyPositions returns the canonicalizing key positions of a table row, building the whole table on first
// use.
func (sd *streamDecoder) rowKeyPositions(row int) []wireKeyPosition {
	if sd.schema.IsZero() || row < 0 || row >= len(sd.tableIDs) {
		return nil
	}
	if sd.keyPositions == nil {
		sd.keyPositions = make([][]wireKeyPosition, len(sd.tableIDs))
		for r, id := range sd.tableIDs {
			t, ok := sd.schema.TypeByID(id)
			if !ok {
				continue
			}
			i := 0
			for pk := range t.PrimaryKeys() {
				if value.Canonicalizes(pk.Constraint()) {
					sd.keyPositions[r] = append(sd.keyPositions[r], wireKeyPosition{index: i, constraint: pk.Constraint(), name: pk.Name()})
				}
				i++
			}
		}
	}
	return sd.keyPositions[row]
}

// readWireKey reads a copy of key by the value rule, so a later refusal can still quote the document's own
// numbers.
func readWireKey(s []any) []any {
	if s == nil {
		return nil
	}
	result := make([]any, len(s))
	for i, v := range s {
		result[i] = value.Read(copyWireValue(v))
	}
	return result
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

func (sd *streamDecoder) relation(row int, name string) schema.Relation {
	t, _ := sd.schema.TypeByID(sd.tableIDs[row])
	rel, _ := t.Relation(name)
	return rel
}
