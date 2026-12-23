package snapshot

import (
	"fmt"
	"maps"
	"slices"
	"strconv"

	"github.com/simon-lentz/yammm/graph"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/schema"
)

// validateDiagnostics validates the duplicate and unresolved records against the walked index. A fact that
// reads what a check refused is not judged.
func (sd *streamDecoder) validateDiagnostics(diags diagWire, idx *docIndex) {
	for di, dup := range diags.Duplicates {
		if dup.statesNothing() {
			sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_MALFORMED,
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
			sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_MALFORMED,
				fmt.Sprintf("duplicate record %d states a parent or a relation; a duplicate records a rejected root, which has neither", di)).Build())
		}

		if rowOK && dup.Instance.Type != nil && *dup.Instance.Type != row {
			sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_TYPE_MISMATCH,
				fmt.Sprintf("duplicate instance %s[%s] declares type row %d (%s) but its record states row %d (%s)",
					sd.refText(row), diagnostic.CutValue(keyStr), *dup.Instance.Type, sd.refText(*dup.Instance.Type), row, sd.refText(row))).Build())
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
		if keyed && sd.checkReferenceKey(fmt.Sprintf("duplicate record %d states key", di), rowOr(row, rowOK), dup.Key) && stated != carried {
			sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_MALFORMED,
				fmt.Sprintf("duplicate record %d states key %s but its instance carries %s",
					di, diagnostic.CutValue(literalWireKey(dup.Key)), diagnostic.CutValue(literalWireKey(dup.Instance.Key)))).Build())
		}

		if len(dup.Instance.Composed) > 0 {
			b := diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_COMPOSED_ON_DUPLICATE,
				fmt.Sprintf("duplicate instance %s[%s] must not have composed children", dupText, diagnostic.CutValue(keyStr))).
				WithDetail(diagnostic.DetailKeyPK, keyStr)
			if rowOK {
				b = b.WithDetail(diagnostic.DetailKeyType, dupRef)
			}
			sd.collector.Collect(b.Build())
		}
		if len(dup.Instance.Edges) > 0 {
			b := diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_EDGES_ON_DUPLICATE,
				fmt.Sprintf("duplicate instance %s[%s] must not have edges", dupText, diagnostic.CutValue(keyStr))).
				WithDetail(diagnostic.DetailKeyPK, keyStr)
			if rowOK {
				b = b.WithDetail(diagnostic.DetailKeyType, dupRef)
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
			sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_MALFORMED,
				fmt.Sprintf("duplicate record %d (%s[%s]) carries no conflict block", di, dupText, diagnostic.CutValue(keyStr))).Build())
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
			sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_DANGLING_REFERENCE,
				fmt.Sprintf("duplicate conflict %s[%s] names no root instance",
					sd.refText(conflictRow), diagnostic.CutValue(conflictKey))).
				WithDetail(diagnostic.DetailKeyType, sd.refAt(conflictRow)).
				WithDetail(diagnostic.DetailKeyPK, conflictKey).
				Build())
			continue
		}
		// graph.Graph.Add records a duplicate against the root at its own type and key.
		if rowOK && (conflictRow != row || conflictKey != carried && conflictKey != stated) {
			sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_MALFORMED,
				fmt.Sprintf("duplicate record %d states conflict %s[%s]; a duplicate's conflict is the root at its own type and key, %s[%s]",
					di, sd.refText(conflictRow), diagnostic.CutValue(conflictKey), dupText, diagnostic.CutValue(carried))).Build())
		}
	}

	for ui, u := range diags.Unresolved {
		if u.statesNothing() {
			sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_MALFORMED,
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
			sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_DANGLING_REFERENCE,
				fmt.Sprintf("unresolved edge source %s[%s] names no root instance",
					sd.refText(sourceRow), diagnostic.CutValue(sourceKey))).
				WithDetail(diagnostic.DetailKeyType, sd.refAt(sourceRow)).
				WithDetail(diagnostic.DetailKeyPK, sourceKey).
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
	// rel is an association for each record checkRecord did not refuse.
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
		slot := slotCoord{row: row, key: formatWireKey(u.SourceKey), relation: u.Relation}
		records[ui] = record{slot: slot, rel: sd.relation(row, u.Relation), ok: true}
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
				sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_MALFORMED,
					fmt.Sprintf("unresolved record %d states reason %q under %q of %s[%s], which is optional, where graph.Add records none",
						ui, u.Reason, u.Relation, sd.refText(rec.slot.row), diagnostic.CutValue(rec.slot.key))).Build())
			} else if u.Reason == "empty" && !rec.rel.IsMany() {
				idx.refuseRecord(ui)
				sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_MALFORMED,
					fmt.Sprintf("unresolved record %d states reason \"empty\" under (one) association %q of %s[%s], where graph.Add records \"empty\" only under a (many) one",
						ui, u.Relation, sd.refText(rec.slot.row), diagnostic.CutValue(rec.slot.key))).Build())
			}
		case "target_missing":
			// A root whose key was refused is one graph.Graph.Add holds not, so a record that names it is no second
			// break.
			targetRow, _ := sd.rowAt(u.TargetType)
			key := formatWireKey(u.TargetKey)
			switch {
			case idx.exists[targetRow][key]:
				idx.refuseRecord(ui)
				sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_MALFORMED,
					fmt.Sprintf("unresolved record %d names target %s[%s], which a root holds, where graph.Add resolves an edge",
						ui, sd.refText(targetRow), diagnostic.CutValue(key))).Build())
			case rec.rel.IsMany() && !idx.rootExists(targetRow, key) && !sd.refusedAddress(idx, targetRow, key) &&
				idx.held(rec.slot.row, rec.slot.key) && idx.names(rec.slot, key):
				idx.refuseRecord(ui)
				sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_MALFORMED,
					fmt.Sprintf("unresolved record %d names target %s[%s] under %q of %s[%s], which a record before it names, where graph.Add records one per target",
						ui, sd.refText(targetRow), diagnostic.CutValue(key), u.Relation, sd.refText(rec.slot.row), diagnostic.CutValue(rec.slot.key))).
					WithDetail(diagnostic.DetailKeyType, sd.refAt(rec.slot.row)).
					WithDetail(diagnostic.DetailKeyPK, rec.slot.key).
					WithDetail(diagnostic.DetailKeyRelation, u.Relation).
					WithDetail(diagnostic.DetailKeyTargetPK, key).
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
			sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_MALFORMED,
				fmt.Sprintf("%q of %s[%s] holds an %s record beside another record, where graph.Add records it alone",
					u.Relation, sd.refText(rec.slot.row), diagnostic.CutValue(rec.slot.key), u.Reason)).Build())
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
		t, _ := sd.typeAt(row)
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
					sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_MALFORMED,
						fmt.Sprintf("root %s[%s] holds no edge and no record under the required association %q, where graph.Add records an absent one",
							sd.refText(row), diagnostic.CutValue(key), relation)).Build())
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
		sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_MALFORMED,
			fmt.Sprintf("unresolved record %d states no reason; it states one of target_missing, absent or empty", ui)).Build())
		return false
	}
	if !unresolvedReasons[u.Reason] {
		sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_MALFORMED,
			fmt.Sprintf("unresolved record %d states reason %s, which is not one of target_missing, absent or empty",
				ui, diagnostic.QuoteValue(u.Reason))).Build())
		return false
	}
	if u.Reason == "target_missing" {
		return true
	}
	if len(u.TargetKey) > 0 {
		sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_MALFORMED,
			fmt.Sprintf("unresolved record %d states reason %q but carries a target key %s",
				ui, u.Reason, diagnostic.CutValue(formatWireKey(u.TargetKey)))).Build())
	}
	if holdsAValue(u.Properties) {
		sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_MALFORMED,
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
	if sd.relation(sourceRow, u.Relation).IsOptional() {
		return
	}
	sd.collector.Collect(diagnostic.NewIssue(sd.loadCfg.revalidateSeverity, W_SNAPSHOT_UNRESOLVED_REQUIRED,
		fmt.Sprintf("required association %q of %s[%s] is unresolved (%s)",
			u.Relation, sd.refText(sourceRow), diagnostic.CutValue(formatWireKey(u.SourceKey)), u.Reason)).
		WithDetail(diagnostic.DetailKeyRelation, u.Relation).
		Build())
}

// checkAssociation holds an edge or an unresolved record to what [graph.Graph.Add] stages, and reports the
// first fact it breaks, in graph's order. It returns the association, or the zero Relation where there is
// none to read.
func (sd *streamDecoder) checkAssociation(what string, sourceRow int, sourceKey []any, relation string,
	targetRow *int, targetKey []any, reason string, documented bool,
) schema.Relation {
	namesTarget := documented && reason != "absent" && reason != "empty"
	// Cut until the schema declares the association, since the name is the document's text.
	relationText := diagnostic.QuoteValue(relation)
	scalarKey := func() bool {
		if i := unreadableWireComponent(targetKey); namesTarget && i >= 0 {
			sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_MALFORMED,
				fmt.Sprintf("%s of %s under %s carries target key %s, whose component %d is not a scalar graph.ParseKey reads back",
					what, diagnostic.CutValue(literalWireKey(sourceKey)), relationText, diagnostic.CutValue(literalWireKey(targetKey)), i)).
				WithDetail(diagnostic.DetailKeyRelation, relation).
				Build())
			return false
		}
		return true
	}
	t, ok := sd.typeAt(sourceRow)
	if !ok {
		scalarKey()
		return schema.Relation{}
	}
	source := sd.refAt(sourceRow)
	at := fmt.Sprintf("%s of %s[%s] under ", what, sd.refText(sourceRow), diagnostic.CutValue(formatWireKey(sourceKey)))
	rel, ok := t.Relation(relation)
	if !ok || rel.Kind() != schema.RelationAssociation {
		sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_GRAPH_UNKNOWN_RELATION,
			at+relationText+", which the type does not declare as an association").
			WithDetail(diagnostic.DetailKeyType, source).
			WithDetail(diagnostic.DetailKeyRelation, relation).
			Build())
		return schema.Relation{}
	}
	relationText = strconv.Quote(relation)
	at += relationText
	if !sd.wireTypeMatches(targetRow, rel.TargetID()) {
		sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_TYPE_MISMATCH,
			fmt.Sprintf("%s targets %s, which the association declares as %s",
				at, sd.refText(*targetRow), sd.identRef(rel.TargetID()))).
			WithDetail(diagnostic.DetailKeyType, source).
			WithDetail(diagnostic.DetailKeyRelation, relation).
			WithDetail(diagnostic.DetailKeyExpected, sd.identRef(rel.TargetID())).
			WithDetail(diagnostic.DetailKeyGot, sd.refAt(*targetRow)).
			Build())
		return rel
	}
	if !namesTarget {
		return rel
	}
	target, _ := sd.schema.TypeByID(rel.TargetID())
	if declared := keyArity(target); len(targetKey) != declared {
		sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_MALFORMED,
			fmt.Sprintf("%s carries a %d-part target key; the target declares %d", at, len(targetKey), declared)).
			WithDetail(diagnostic.DetailKeyType, source).
			WithDetail(diagnostic.DetailKeyRelation, relation).
			Build())
		return rel
	}
	if !scalarKey() {
		return rel
	}
	if reason, ok := keyFault(target, targetKey); ok {
		sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_MALFORMED,
			fmt.Sprintf("%s carries target key %s, which %s", at, diagnostic.CutValue(literalWireKey(targetKey)), reason)).
			WithDetail(diagnostic.DetailKeyType, source).
			WithDetail(diagnostic.DetailKeyRelation, relation).
			WithDetail(diagnostic.DetailKeyTargetPK, literalWireKey(targetKey)).
			Build())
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
			sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, graph.E_GRAPH_CARDINALITY,
				fmt.Sprintf("(one) association %q of %s[%s] holds %d records",
					slot.relation, sd.refText(slot.row), diagnostic.CutValue(slot.key), n)).
				WithDetail(diagnostic.DetailKeyType, sd.refAt(slot.row)).
				WithDetail(diagnostic.DetailKeyPK, slot.key).
				WithDetail(diagnostic.DetailKeyRelation, slot.relation).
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
				sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_MALFORMED,
					fmt.Sprintf("edge %d under %q of %s[%s] names target %s[%s], which an edge before it names, where graph.Add records one edge per target",
						ref.index, ref.slot.relation, sd.refText(ref.slot.row), diagnostic.CutValue(ref.slot.key),
						sd.refText(ref.targetRow), diagnostic.CutValue(ref.targetKey))).
					WithDetail(diagnostic.DetailKeyType, sd.refAt(ref.slot.row)).
					WithDetail(diagnostic.DetailKeyPK, ref.slot.key).
					WithDetail(diagnostic.DetailKeyRelation, ref.slot.relation).
					WithDetail(diagnostic.DetailKeyTargetPK, ref.targetKey).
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
		sd.collector.Collect(diagnostic.NewIssue(diagnostic.Error, E_SNAPSHOT_DANGLING_REFERENCE,
			fmt.Sprintf("edge target %s[%s] in %s[%s] names no root instance",
				sd.refText(ref.targetRow), diagnostic.CutValue(ref.targetKey), sd.refText(ref.slot.row), diagnostic.CutValue(ref.slot.key))).
			WithDetail(diagnostic.DetailKeyType, sourceRef).
			WithDetail(diagnostic.DetailKeyPK, ref.slot.key).
			WithDetail(diagnostic.DetailKeyTargetType, targetRef).
			WithDetail(diagnostic.DetailKeyTargetPK, ref.targetKey).
			WithHint("ensure the target instance is included in the snapshot").
			Build())
	}
}
