package snapshot

import (
	"context"
	"fmt"
	"slices"
	"strconv"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagbuild"
	"github.com/simon-lentz/yammm/schema"
)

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
