package graph

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/diagbuild"
	"github.com/simon-lentz/yammm/internal/value"
	"github.com/simon-lentz/yammm/schema"
)

// judgeTarget is the validator a root's type is judged by and the name it resolves the type by.
type judgeTarget struct {
	v    *instance.Validator
	name string
}

// noteMerged records held, a root a merge grew, for [Graph.Check] to judge when its type has an
// invariant. The caller holds g.mu.
func (g *Graph) noteMerged(typ schema.Type, held Instance) {
	if !hasInvariant(typ) {
		return
	}
	if g.merged == nil {
		g.merged = make(map[Instance]struct{})
		g.judges = make(map[schema.TypeID]judgeTarget)
	}
	if _, ok := g.judges[typ.ID()]; !ok {
		g.judges[typ.ID()] = g.judgeFor(typ)
	}
	g.merged[held] = struct{}{}
}

func hasInvariant(typ schema.Type) bool {
	for range typ.AllInvariants() {
		return true
	}
	return false
}

// judgeFor returns the validator and name that judge a root of t, as the snapshot reader's revalidation
// chooses them. A type the graph's schema cannot name is judged over its declaring schema.
func (g *Graph) judgeFor(t schema.Type) judgeTarget {
	id := t.ID()
	if tag, ok := schema.AddressableTag(g.schema, id); ok {
		if g.judge == nil {
			g.judge = instance.NewValidator(g.schema, instance.WithIssueLimit(diag.NoLimit))
		}
		return judgeTarget{v: g.judge, name: tag}
	}
	for s := range g.schema.Closure() {
		if s.SourceID() == id.SchemaPath() {
			return judgeTarget{v: instance.NewValidator(s, instance.WithIssueLimit(diag.NoLimit)), name: id.Name()}
		}
	}
	// The closure holds t, so it holds t's declaring schema.
	panic("graph: no schema of the closure declares " + g.tagForm(id))
}

const mergedRoot = "merged root"

// judgeMerged validates each merged root's held form, in (type name, key) order, and adds what it finds to c.
// It reports false when ctx is cancelled, having added the cancellation.
func (g *Graph) judgeMerged(ctx context.Context, c *diag.Collector) bool {
	if len(g.merged) == 0 {
		return true
	}
	roots := slices.SortedFunc(maps.Keys(g.merged), func(a, b Instance) int {
		return cmp.Or(cmp.Compare(a.typeName, b.typeName), cmp.Compare(a.primaryKey.String(), b.primaryKey.String()))
	})
	for _, root := range roots {
		typ, _ := g.schema.TypeByID(root.typeID)
		target := g.judges[root.typeID]
		_, err := target.v.ValidateOne(ctx, target.name, instance.RawInstance{
			Properties: g.heldForm(typ, root),
			Provenance: root.provenance,
		})
		if ctxErr := ctx.Err(); ctxErr != nil {
			c.Collect(diagbuild.Cancelled(ctxErr, "graph.Check cancelled: "+ctxErr.Error()).Build())
			return false
		}
		if err == nil {
			continue
		}
		judged := diagbuild.Root{Name: root.typeName, Type: root.typeName, Judged: target.name, Key: root.primaryKey.String()}
		re, ok := errors.AsType[*diag.ResultError](err)
		if !ok {
			internal := diag.NewIssue(diag.Fatal, diag.E_INTERNAL, err.Error()).WithDetail(diag.DetailKeyType, target.name)
			c.Collect(diagbuild.OnRoot(diagbuild.Place(internal, root.provenance).Build(), diag.Fatal, mergedRoot, judged))
			continue
		}
		c.MergeFunc(re.Result, func(issue diag.Issue) diag.Issue {
			return diagbuild.OnRoot(issue, issue.Severity(), mergedRoot, judged)
		})
	}
	return true
}

// heldForm returns inst as raw input, in the form the snapshot reader rebuilds a root it revalidates. An
// edge's key is taken as judged, and a "target_missing" record's is judged, since an unrevalidated document
// may have seeded it.
func (g *Graph) heldForm(typ schema.Type, inst Instance) map[string]any {
	props := inst.properties.Clone()
	if props == nil {
		props = make(map[string]any)
	}
	for rel := range typ.AllAssociations() {
		h := g.bySource[recordSlot{inst, rel.Name()}]
		if h.targets() == 0 {
			continue
		}
		target, _ := g.schema.TypeByID(rel.TargetID())
		pks := slices.Collect(target.PrimaryKeys())
		listing := make([]any, 0, h.targets())
		for _, key := range slices.Sorted(maps.Keys(h.edges)) {
			e := h.edges[key]
			listing = append(listing, targetObject(pks, resolved(e.target.primaryKey.Clone()), e.properties.Clone()))
		}
		for _, key := range slices.Sorted(maps.Keys(h.pending)) {
			p := h.pending[key]
			components, err := ParseKey(p.targetKey)
			if err != nil {
				panic("graph: a held target key does not parse: " + err.Error())
			}
			listing = append(listing, targetObject(pks, components, p.properties.Clone()))
		}
		if rel.IsMany() {
			props[rel.FieldName()] = listing
		} else {
			props[rel.FieldName()] = listing[0]
		}
	}
	for rel := range typ.AllCompositions() {
		kids := inst.composed[rel.Name()]
		if len(kids) == 0 {
			continue
		}
		childType, _ := g.schema.TypeByID(rel.TargetID())
		arr := make([]any, 0, len(kids))
		for _, kid := range kids {
			arr = append(arr, g.heldForm(childType, kid))
		}
		props[rel.FieldName()] = arr
	}
	return props
}

// targetObject adds each key component to obj under the name the validator reads a target key by.
func targetObject(pks []schema.Property, components []any, obj map[string]any) map[string]any {
	if obj == nil {
		obj = make(map[string]any, len(pks))
	}
	for i, comp := range components {
		obj["_target_"+pks[i].Name()] = comp
	}
	return obj
}

// resolved wraps each component as one the validator takes as judged.
func resolved(components []any) []any {
	for i, comp := range components {
		components[i] = value.Resolved{Value: comp}
	}
	return components
}
