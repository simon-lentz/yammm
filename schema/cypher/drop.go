package cypher

// DropConstraintStatement returns the Cypher that removes the constraint named name, quoted by
// [QuoteIdentifier]. An index with an OwningConstraint is dropped by dropping that constraint.
func DropConstraintStatement(name string) string {
	return dropStatement("CONSTRAINT", name)
}

// DropIndexStatement returns the Cypher that removes the index named name, quoted by [QuoteIdentifier].
func DropIndexStatement(name string) string {
	return dropStatement("INDEX", name)
}

func dropStatement(kind, name string) string {
	return "DROP " + kind + " " + QuoteIdentifier(name) + " IF EXISTS"
}
