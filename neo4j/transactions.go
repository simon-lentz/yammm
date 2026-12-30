package neo4j

import (
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/schema/cypher"
)

// Transactions returns the statements that apply p, in order. Run each inner slice in one transaction. When one
// fails, stop and make a new plan. To keep an object that is a Drop, remove it from its Drop first.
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
	run := func(statement string) {
		if fresh := once(statement); len(fresh) > 0 {
			transactions = append(transactions, fresh)
		}
	}
	// Stored data can break a create, so each one comes before the drops that it does not need. A refused create in
	// the transaction that dropped a node key of its name leaves an index that nothing owns.
	for _, c := range p.Constraints.Create {
		run(c.Statement)
	}
	for _, d := range p.Constraints.Drift {
		for _, statement := range d.Blockers.dropStatements() {
			run(statement)
		}
		run(d.Desired.Statement)
	}
	for _, rc := range p.Constraints.Drop {
		run(cypher.DropConstraintStatement(rc.Name))
	}
	// A declared index can have the definition or the name of a dropped constraint's backing index.
	for _, d := range p.Indexes.Drift {
		for _, statement := range d.Blockers.dropStatements() {
			run(statement)
		}
	}
	for _, ri := range p.Indexes.Drop {
		run(dropIndexStatement(ri))
	}
	for _, i := range p.Indexes.Create {
		run(i.Statement)
	}
	for _, d := range p.Indexes.Drift {
		run(d.Desired.Statement)
	}
	return transactions
}

// dropStatements returns the drops of b's constraints and indexes.
func (b Blockers) dropStatements() []string {
	var out []string
	for _, rc := range b.Constraints {
		out = append(out, cypher.DropConstraintStatement(rc.Name))
	}
	for _, ri := range b.Indexes {
		out = append(out, dropIndexStatement(ri))
	}
	return out
}

// dropIndexStatement drops the constraint that ri backs, or ri itself when it backs none.
func dropIndexStatement(ri RemoteIndex) string {
	if ri.OwningConstraint != "" {
		return cypher.DropConstraintStatement(ri.OwningConstraint)
	}
	return cypher.DropIndexStatement(ri.Name)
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
	for _, entityType := range []string{cypher.EntityRelationship, cypher.EntityNode} {
		for _, e := range elements {
			if strings.EqualFold(e.EntityType, entityType) {
				add(cypher.DropElementStatement(e.EntityType, e.LabelOrType))
			}
		}
	}
	for _, entityType := range []string{cypher.EntityNode, cypher.EntityRelationship} {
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
