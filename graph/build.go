package graph

import (
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/schema"
)

// stagedEdge is one association record resolved against the schema and not yet against the graph. Its reason
// is [ReasonTargetMissing] for each record that names a target.
type stagedEdge struct {
	relation   string
	jsonField  string
	targetType schema.TypeID
	targetKey  string
	properties immutable.Properties
	isRequired bool
	reason     UnresolvedReason
}

// build returns the Instance tree of inst and stages the root's association records. The validator has judged
// every member, multiplicity, key and value, and a load refuses a part type that carries an association.
func (g *Graph) build(typ schema.Type, inst instance.ValidInstance, stage *[]stagedEdge) Instance {
	id := typ.ID()
	graphInst := newInstance(g.tagForm(id), id, inst.PrimaryKey(), inst.Properties(), inst.Provenance(), true)

	for rel := range typ.AllAssociations() {
		stageRelation(rel, inst, stage)
	}

	for rel := range typ.AllCompositions() {
		for child := range inst.Composed(rel.Name()) {
			graphInst.addComposed(rel.Name(), g.build(child.Type(), child, stage))
		}
	}

	return graphInst
}

// stageRelation stages each target rel names, or the "empty" or "absent" record of a required association
// that names none.
func stageRelation(rel schema.Relation, inst instance.ValidInstance, stage *[]stagedEdge) {
	isRequired := !rel.IsOptional()
	edgeData, present := inst.Edge(rel.Name())
	for target := range edgeData.Targets() {
		*stage = append(*stage, stagedEdge{
			relation:   rel.Name(),
			jsonField:  rel.FieldName(),
			targetType: rel.TargetID(),
			targetKey:  target.TargetKey().String(),
			properties: target.Properties(),
			isRequired: isRequired,
			reason:     ReasonTargetMissing,
		})
	}
	if !isRequired || !edgeData.IsEmpty() {
		return
	}
	reason := ReasonAbsent
	if present {
		reason = ReasonEmpty
	}
	*stage = append(*stage, stagedEdge{
		relation:   rel.Name(),
		jsonField:  rel.FieldName(),
		targetType: rel.TargetID(),
		isRequired: true,
		reason:     reason,
	})
}
