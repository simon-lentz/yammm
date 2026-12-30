package neo4j

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/schema/cypher"
)

// GraphTypeDiff classifies the declared elements against those of the database's graph type. A database is in
// sync with the schema's graph type when Drift, Create and Drop are all empty.
type GraphTypeDiff struct {
	// Match contains the declared elements that the database holds as declared.
	Match []cypher.Element

	// Drift contains the declared elements that the database holds otherwise, or that something blocks.
	Drift []ElementDrift

	// Create contains the declared elements that nothing realises and nothing blocks.
	Create []cypher.Element

	// Drop contains the elements of the relationship types that the schema owns and declares no element for. An
	// element that a drift names among its Blockers is not also a Drop.
	Drop []RemoteElement

	// Excluded contains the elements the plan leaves alone, in [RemoteElements] order: each is on a label or
	// relationship type the schema does not own. Under [cypher.Community] it contains every element.
	Excluded []RemoteElement
}

// ElementDrift is a declared element with every database object standing in its way.
type ElementDrift struct {
	Desired cypher.Element

	// Blockers holds every object to drop before Desired can be added. When it is empty, the database has the
	// element, and [cypher.Element.AlterStatement] gives it the declared rules.
	Blockers Blockers

	// Reason has one clause per difference, or one per blocker.
	Reason string
}

// elementKey names one element. entityType is in upper case.
type elementKey struct{ entityType, name string }

func desiredElementKey(d cypher.Element) elementKey { return elementKey{d.EntityType, d.LabelOrType} }

func remoteElementKey(e RemoteElement) elementKey { return elementKey{e.EntityType, e.LabelOrType} }

// diffElements plans the graph type. Its blockers never realise a constraint or an index declaration, so the
// other two sides settle after it.
func diffElements(c cypher.Config, desired []cypher.Element, constraints []RemoteConstraint, owned *cypher.Ownership) GraphTypeDiff {
	remote := RemoteElements(constraints)
	if c.Edition == cypher.Community {
		return GraphTypeDiff{Excluded: remote}
	}
	f := newElementBlockerFinder(desired, remote, constraints)
	blocked := make(map[elementKey]Blockers)
	reasons := make(map[elementKey][]string)
	removed := make(map[elementKey]struct{})
	for _, d := range desired {
		key := desiredElementKey(d)
		if _, exists := f.byKey[key]; exists {
			continue
		}
		var bs Blockers
		bs, reasons[key] = f.blockers(d)
		blocked[key] = bs
		for _, e := range bs.Elements {
			removed[remoteElementKey(e)] = struct{}{}
		}
	}

	var r GraphTypeDiff
	declared := make(map[elementKey]struct{}, len(desired))
	for _, d := range desired {
		key := desiredElementKey(d)
		declared[key] = struct{}{}
		actual, exists := f.byKey[key]
		_, gone := removed[key]
		switch bs := blocked[key]; {
		case exists && gone:
			r.Drift = append(r.Drift, ElementDrift{
				Desired: d, Blockers: Blockers{Elements: []RemoteElement{actual}},
				Reason: "the plan drops this element with another that it names at an end; it is added again",
			})
		case exists:
			if differences := elementDifferences(d, actual); len(differences) > 0 {
				r.Drift = append(r.Drift, ElementDrift{Desired: d, Reason: strings.Join(differences, "; ")})
				continue
			}
			r.Match = append(r.Match, d)
		case bs.empty():
			r.Create = append(r.Create, d)
		default:
			r.Drift = append(r.Drift, ElementDrift{Desired: d, Blockers: bs, Reason: strings.Join(reasons[key], "; ")})
		}
	}
	for _, e := range remote {
		key := remoteElementKey(e)
		if _, gone := removed[key]; gone {
			continue
		}
		if _, known := declared[key]; known {
			continue
		}
		if _, isOwned := owned.Lookup(e.EntityType, []string{e.LabelOrType}); isOwned {
			r.Drop = append(r.Drop, e)
			continue
		}
		r.Excluded = append(r.Excluded, e)
	}
	return r
}

// elementBlockerFinder indexes every remote object that can keep an element from being added.
type elementBlockerFinder struct {
	byKey map[elementKey]RemoteElement
	// single holds the constraints that state one rule by themselves.
	single map[elementKey][]RemoteConstraint
	// implying maps a label to the elements of undeclared labels that imply it. A declared label's element is
	// altered, which removes the implication.
	implying map[string][]RemoteElement
	// naming maps a label to the relationship elements that have it at an end.
	naming map[string][]RemoteElement
}

func newElementBlockerFinder(desired []cypher.Element, remote []RemoteElement, constraints []RemoteConstraint) elementBlockerFinder {
	f := elementBlockerFinder{
		byKey:    make(map[elementKey]RemoteElement, len(remote)),
		single:   make(map[elementKey][]RemoteConstraint),
		implying: make(map[string][]RemoteElement),
		naming:   make(map[string][]RemoteElement),
	}
	declared := make(map[elementKey]struct{}, len(desired))
	for _, d := range desired {
		declared[desiredElementKey(d)] = struct{}{}
	}
	for _, e := range remote {
		f.byKey[remoteElementKey(e)] = e
		if _, known := declared[remoteElementKey(e)]; !known {
			for _, label := range e.ImpliedLabels {
				f.implying[label] = append(f.implying[label], e)
			}
		}
		for _, label := range slices.Compact([]string{e.Source, e.Target}) {
			if label != "" {
				f.naming[label] = append(f.naming[label], e)
			}
		}
	}
	for _, rc := range constraints {
		if rc.isSingleRule() && rc.hasElementKind() && len(rc.LabelsOrTypes) == 1 {
			key := elementKey{strings.ToUpper(rc.EntityType), rc.LabelsOrTypes[0]}
			if _, known := declared[key]; known {
				f.single[key] = append(f.single[key], rc)
			}
		}
	}
	return f
}

// blockers returns what keeps d from being added, with one clause for each. The server drops no element that a
// relationship's element names, so those come with it.
func (f elementBlockerFinder) blockers(d cypher.Element) (Blockers, []string) {
	var bs Blockers
	var reasons []string
	for _, rc := range f.single[desiredElementKey(d)] {
		bs.Constraints = append(bs.Constraints, rc)
		reasons = append(reasons, fmt.Sprintf("%s is on %s; the server holds no element beside a constraint that states one rule of its own, so drop it before this element can be added",
			describeConstraint(rc), describeLabels(rc.EntityType, rc.LabelsOrTypes)))
	}
	if d.EntityType != cypher.EntityNode {
		return bs, reasons
	}
	named := make(map[elementKey]struct{})
	for _, e := range f.implying[d.LabelOrType] {
		bs.Elements = append(bs.Elements, e)
		reasons = append(reasons, fmt.Sprintf("the element of label %q implies label %q; the server lets no element have a label that another implies, so drop it before this element can be added",
			e.LabelOrType, d.LabelOrType))
		for _, r := range f.naming[e.LabelOrType] {
			if _, dup := named[remoteElementKey(r)]; dup {
				continue
			}
			named[remoteElementKey(r)] = struct{}{}
			bs.Elements = append(bs.Elements, r)
			reasons = append(reasons, fmt.Sprintf("the element of relationship type %q names label %q at an end, so drop it before that label's element",
				r.LabelOrType, e.LabelOrType))
		}
	}
	return bs, reasons
}

// elementDifferences returns one clause for each rule that differs, in a fixed order.
func elementDifferences(d cypher.Element, actual RemoteElement) []string {
	var out []string
	end := func(which, declared, held string) {
		if declared != held {
			out = append(out, fmt.Sprintf("%s: schema %s, database %s", which, describeEnd(declared), describeEnd(held)))
		}
	}
	end("source", d.Source, actual.Source)
	end("target", d.Target, actual.Target)
	if len(actual.ImpliedLabels) > 0 {
		out = append(out, "the database's element implies "+strings.Join(actual.ImpliedLabels, "&")+", and a schema declares no implied label")
	}

	declared, held := propertiesByName(d.Properties), propertiesByName(actual.Properties)
	names := maps.Clone(declared)
	maps.Copy(names, held)
	for _, name := range slices.Sorted(maps.Keys(names)) {
		dp, inSchema := declared[name]
		hp, inDatabase := held[name]
		if inSchema && inDatabase && dp.Required == hp.Required && sameTypeExpr(dp.TypeExpr, hp.TypeExpr) {
			continue
		}
		out = append(out, fmt.Sprintf("property %q: schema %s, database %s", name, describeRule(dp, inSchema), describeRule(hp, inDatabase)))
	}
	return out
}

func propertiesByName(properties []cypher.ElementProperty) map[string]cypher.ElementProperty {
	m := make(map[string]cypher.ElementProperty, len(properties))
	for _, p := range properties {
		m[p.Name] = p
	}
	return m
}

func describeEnd(label string) string {
	if label == "" {
		return "any node"
	}
	return label
}

func describeRule(p cypher.ElementProperty, stated bool) string {
	switch {
	case !stated:
		return "no rule"
	case p.Required:
		return "required " + p.TypeExpr
	default:
		return "optional " + p.TypeExpr
	}
}

// sameTypeExpr reports whether two property type expressions admit the same types. The server writes a
// union's members in its own order.
func sameTypeExpr(a, b string) bool {
	return slices.Equal(typeMembers(a), typeMembers(b))
}

// typeMembers returns expr's members split at "|", as a sorted set. No emitted expression holds a "|" inside
// a LIST<...>, so a split there only keeps a remote expression from matching.
func typeMembers(expr string) []string {
	members := strings.Split(expr, "|")
	for i, m := range members {
		members[i] = strings.ToUpper(strings.TrimSpace(m))
	}
	slices.Sort(members)
	return slices.Compact(members)
}
