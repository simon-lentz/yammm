package cypher

import "github.com/simon-lentz/yammm/internal/mapping"

// DropConstraintStatement returns the Cypher that removes the constraint named name, quoted by
// [QuoteIdentifier]. An index with an OwningConstraint is dropped by dropping that constraint.
func DropConstraintStatement(name string) string {
	return dropStatement("CONSTRAINT", name)
}

// DropIndexStatement returns the Cypher that removes the index named name, quoted by [QuoteIdentifier].
func DropIndexStatement(name string) string {
	return dropStatement("INDEX", name)
}

// DropStatement returns the Cypher that removes this constraint.
func (c Constraint) DropStatement() string {
	return DropConstraintStatement(c.Name)
}

// DropStatement returns the Cypher that removes this index.
func (i Index) DropStatement() string {
	return DropIndexStatement(i.Name)
}

func dropStatement(kind, name string) string {
	return "DROP " + kind + " " + mapping.QuoteIdentifier(name) + " IF EXISTS"
}
