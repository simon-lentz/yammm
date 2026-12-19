package cli

import (
	"errors"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/diagbuild"
	"github.com/simon-lentz/yammm/schema"
)

// The graph answers for the instances it was given, and a data command for the document it reads.

type heldKey struct {
	id  schema.TypeID
	key string
}

// holder is one root instance the document lists under a key the validator reads.
type holder struct {
	at       heldKey
	typeName string
	prov     instance.Provenance
	valid    instance.ValidInstance
	// Whether Add put the instance in the graph, or refused it as a duplicate and said so.
	installed      bool
	graphDuplicate bool
}

// verdict is what [documentVerdict] adds to and removes from a graph's answer.
type verdict struct {
	s schema.Schema
	// The keys of roots refused for a reason other than a duplicate.
	refused    map[heldKey]bool
	duplicates diag.Result
	// The instances whose Add duplicate names a later holder than the key's first. The verdict replaces it.
	renamed map[instance.ValidInstance]bool
	// Each closure type's identity by its [schema.TagForm] under s, the name the graph's issues carry.
	rendered map[string]schema.TypeID
}

// documentVerdict judges the document's roots against g once every valid one was added; added holds each Add
// error. fromBase reports that g held instances before the document's, which count as earlier holders of a
// key.
func documentVerdict(s schema.Schema, g *graph.Graph, fromBase bool, doc validatedDocument, added map[instance.ValidInstance]error) verdict {
	var holders []holder
	for _, b := range doc.batches {
		for i, raw := range b.raws {
			if i < len(b.valids) && !b.valids[i].IsZero() {
				valid := b.valids[i]
				err := added[valid]
				holders = append(holders, holder{
					at:             heldKey{id: valid.Type().ID(), key: valid.PrimaryKey().String()},
					typeName:       valid.TypeName(),
					prov:           valid.Provenance(),
					valid:          valid,
					installed:      err == nil,
					graphDuplicate: errors.Is(err, graph.E_DUPLICATE_PK),
				})
				continue
			}
			id, key, ok := doc.validator.PrimaryKeyOf(b.typeName, raw)
			if !ok {
				continue
			}
			holders = append(holders, holder{at: heldKey{id: id, key: key.String()}, typeName: b.typeName, prov: raw.Provenance})
		}
	}

	v := verdict{s: s, refused: make(map[heldKey]bool), renamed: make(map[instance.ValidInstance]bool)}
	fromDocument := make(map[heldKey]bool, len(holders))
	for _, h := range holders {
		if h.installed {
			fromDocument[h.at] = true
		} else if !h.graphDuplicate {
			v.refused[h.at] = true
		}
	}
	var snap graph.Snapshot
	if fromBase {
		snap = g.Snapshot()
	}
	// The graph names the holder it holds, which is not the key's first when the validator refused that one.
	first := make(map[heldKey]firstHolder, len(holders))
	collector := diag.NewCollector(diag.NoLimit)
	for _, h := range holders {
		earliest, earlier := first[h.at]
		if !earlier && !fromDocument[h.at] {
			var held graph.Instance
			if held, earlier = snap.InstanceByKey(h.at.id, h.at.key); earlier {
				earliest = firstHolder{prov: held.Provenance(), inGraph: true}
				first[h.at] = earliest
			}
		}
		switch {
		case !earlier:
			first[h.at] = firstHolder{prov: h.prov, inGraph: h.installed}
		case !h.graphDuplicate:
			collector.Collect(diagbuild.DuplicateRoot(h.typeName, h.at.key, h.prov, earliest.prov))
		case !earliest.inGraph:
			v.renamed[h.valid] = true
			collector.Collect(diagbuild.DuplicateRoot(h.typeName, h.at.key, h.prov, earliest.prov))
		}
	}
	v.duplicates = collector.Result()
	return v
}

type firstHolder struct {
	prov    instance.Provenance
	inGraph bool
}

// explain returns check without each E_UNRESOLVED_REQUIRED whose missing target is a root the document holds
// and the pipeline refused: the target's own refusal states the cause. A truncated result is returned whole.
func (v verdict) explain(check diag.Result) diag.Result {
	if len(v.refused) == 0 || !check.HasCode(graph.E_UNRESOLVED_REQUIRED) || check.LimitReached() {
		return check
	}
	v.rendered = make(map[string]schema.TypeID)
	for sc := range v.s.Closure() {
		for t := range sc.Types() {
			v.rendered[schema.TagForm(v.s, t.ID())] = t.ID()
		}
	}
	collector := diag.NewCollector(diag.NoLimit)
	for issue := range check.Issues() {
		if issue.Code() == graph.E_UNRESOLVED_REQUIRED && v.refused[v.missingTarget(issue)] {
			continue
		}
		collector.Collect(issue)
	}
	return collector.Result()
}

// withoutMissingTargets returns check without each E_UNRESOLVED_REQUIRED whose reason is target_missing. A
// truncated check is returned whole, since a filter cannot keep its dropped counts.
func withoutMissingTargets(check diag.Result) diag.Result {
	if !check.HasCode(graph.E_UNRESOLVED_REQUIRED) || check.LimitReached() {
		return check
	}
	collector := diag.NewCollector(diag.NoLimit)
	for issue := range check.Issues() {
		if issue.Code() == graph.E_UNRESOLVED_REQUIRED && reasonOf(issue) == "target_missing" {
			continue
		}
		collector.Collect(issue)
	}
	return collector.Result()
}

func reasonOf(issue diag.Issue) string {
	for _, d := range issue.Details() {
		if d.Key == diag.DetailKeyReason {
			return d.Value
		}
	}
	return ""
}

// missingTarget returns the target an E_UNRESOLVED_REQUIRED names as missing, typed by the relation it is
// reported under, or the zero key when it names none.
func (v verdict) missingTarget(issue diag.Issue) heldKey {
	details := make(map[string]string, len(issue.Details()))
	for _, d := range issue.Details() {
		details[d.Key] = d.Value
	}
	if details[diag.DetailKeyReason] != "target_missing" {
		return heldKey{}
	}
	id, ok := v.rendered[details[diag.DetailKeyType]]
	if !ok {
		return heldKey{}
	}
	source, _ := v.s.TypeByID(id)
	rel, ok := source.Relation(details[diag.DetailKeyRelation])
	if !ok {
		return heldKey{}
	}
	return heldKey{id: rel.TargetID(), key: details[diag.DetailKeyTargetPK]}
}
