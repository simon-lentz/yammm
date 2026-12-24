package neo4j

import (
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/schema/cypher"
)

// Transactions returns the statements that apply p, in order. Run each inner slice in one transaction. The
// first holds every change to the graph type, when p has one, and each other holds one statement. To keep an
// object that is a Drop, remove it from its Drop first.
func (p Plan) Transactions() [][]string {
	done := make(map[string]struct{})
	once := func(statement string) []string {
		if _, dup := done[statement]; dup {
			return nil
		}
		done[statement] = struct{}{}
		return []string{statement}
	}

	var transactions [][]string
	if graphType := p.GraphType.statements(once); len(graphType) > 0 {
		transactions = append(transactions, graphType)
	}
	alone := func(statement string) {
		if s := once(statement); s != nil {
			transactions = append(transactions, s)
		}
	}
	dropIndex := func(ri RemoteIndex) {
		if ri.OwningConstraint != "" {
			alone(cypher.DropConstraintStatement(ri.OwningConstraint))
			return
		}
		alone(cypher.DropIndexStatement(ri.Name))
	}
	dropBlockers := func(b Blockers) {
		for _, rc := range b.Constraints {
			alone(cypher.DropConstraintStatement(rc.Name))
		}
		for _, ri := range b.Indexes {
			dropIndex(ri)
		}
	}
	for _, d := range p.Constraints.Drift {
		dropBlockers(d.Blockers)
	}
	for _, d := range p.Indexes.Drift {
		dropBlockers(d.Blockers)
	}
	for _, rc := range p.Constraints.Drop {
		alone(cypher.DropConstraintStatement(rc.Name))
	}
	for _, ri := range p.Indexes.Drop {
		dropIndex(ri)
	}
	for _, c := range p.Constraints.Create {
		alone(c.Statement)
	}
	for _, d := range p.Constraints.Drift {
		alone(d.Desired.Statement)
	}
	for _, i := range p.Indexes.Create {
		alone(i.Statement)
	}
	for _, d := range p.Indexes.Drift {
		alone(d.Desired.Statement)
	}
	return transactions
}

// statements orders d's changes. A relationship's element goes before the node elements that it names and comes
// after them, and a node's element is altered before another is added, since an alteration can end an implied
// label.
func (d GraphTypeDiff) statements(once func(string) []string) []string {
	var out []string
	add := func(statement string) { out = append(out, once(statement)...) }

	elements := slices.Clone(d.Drop)
	for _, drift := range d.Drift {
		for _, rc := range drift.Blockers.Constraints {
			add(cypher.DropConstraintStatement(rc.Name))
		}
		elements = append(elements, drift.Blockers.Elements...)
	}
	for _, entityType := range []string{entityRelationship, entityNode} {
		for _, e := range elements {
			if strings.EqualFold(e.EntityType, entityType) {
				add(cypher.DropElementStatement(e.EntityType, e.LabelOrType))
			}
		}
	}
	for _, entityType := range []string{entityNode, entityRelationship} {
		for _, drift := range d.Drift {
			if drift.Desired.EntityType == entityType && drift.Blockers.empty() {
				add(drift.Desired.AlterStatement())
			}
		}
		for _, drift := range d.Drift {
			if drift.Desired.EntityType == entityType && !drift.Blockers.empty() {
				add(drift.Desired.Statement)
			}
		}
		for _, e := range d.Create {
			if e.EntityType == entityType {
				add(e.Statement)
			}
		}
	}
	return out
}
