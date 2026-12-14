package neo4j

// keyMutability selects the SET clause of the node-merge template.
type keyMutability int

const (
	// mutableKeys emits `SET n += row.props`.
	mutableKeys keyMutability = iota

	// immutableKeys emits `ON CREATE SET n += row.props` and `ON MATCH SET n += row.update_props`. A row
	// without update_props fails only once its node exists, since ON MATCH alone reads the key.
	immutableKeys
)
