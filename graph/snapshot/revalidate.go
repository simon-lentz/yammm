package snapshot

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/internal/diagnosticbuild"
	"github.com/simon-lentz/yammm/internal/value"
	"github.com/simon-lentz/yammm/schema"
)

// newRevalidator returns the validator the revalidation walk runs, or nil when the call asked for none. It
// caps no issue, since the read's collector applies the read's limit and a root's findings name every
// repeated listing.
func newRevalidator(s schema.Schema, cfg config) *instance.Validator {
	if !cfg.revalidate {
		return nil
	}
	return instance.NewValidator(s, instance.WithIssueLimit(diagnostic.NoLimit))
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
			if s.SourceID() == id.SourceID() {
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
				sd.collector.Collect(diagnosticbuild.Cancelled(err, err.Error()).Build())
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
	t, _ := sd.typeAt(row)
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
	if res.CodeCounts(diagnostic.Error)[instance.E_DUPLICATE_EDGE] > 0 {
		inst.Edges = withoutListings(t, inst.Edges, diagnosticbuild.Base(prov), repeatedListings(res))
		res = rowFindings(target.v.ValidateOne(ctx, target.name, instance.RawInstance{Properties: sd.rebuildRawProperties(t, inst), Provenance: prov}))
	}
	// MergeRetag keeps the validator's order, so a capped collector evicts by when a finding was raised.
	sev := sd.loadCfg.revalidateSeverity
	root := diagnosticbuild.Root{Name: sd.refText(row), Type: schema.TagForm(sd.schema, t.ID()), Judged: target.name, Key: keyStr}
	sd.collector.MergeRetag(res,
		func(s diagnostic.Severity, code diagnostic.Code) (diagnostic.Severity, bool) {
			if code == diagnostic.E_CONTEXT_CANCELLED {
				sd.cancelReported = true
			}
			if reportsTheRun(code) {
				return s, true
			}
			return sev, true
		},
		func(issue diagnostic.Issue) diagnostic.Issue {
			if reportsTheRun(issue.Code()) {
				return issue
			}
			return diagnosticbuild.OnRoot(issue, sev, "revalidation of", root)
		})
}

// rowFindings returns the failures err holds. Every error of the validator is a *[diagnostic.ResultError], so
// any other is this package's defect, a Fatal E_INTERNAL.
func rowFindings(_ instance.ValidInstance, err error) diagnostic.Result {
	if err == nil {
		return diagnostic.Result{}
	}
	if re, ok := errors.AsType[*diagnostic.ResultError](err); ok {
		return re.Result
	}
	c := diagnostic.NewCollector(diagnostic.NoLimit)
	c.Collect(diagnostic.NewIssue(diagnostic.Fatal, diagnostic.E_INTERNAL, err.Error()).Build())
	return c.Result()
}

// repeatedListings returns the path of each listing res refuses as a repeat.
func repeatedListings(res diagnostic.Result) map[string]bool {
	var out map[string]bool
	for issue := range res.Issues() {
		if issue.Code() == instance.E_DUPLICATE_EDGE {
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
func reportsTheRun(code diagnostic.Code) bool {
	return code == diagnostic.E_CONTEXT_CANCELLED || code == diagnostic.E_INTERNAL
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
