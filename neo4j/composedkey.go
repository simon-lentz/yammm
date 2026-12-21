package neo4j

import "encoding/json"

// composedKey renders the [cypher.ComposedKeyProperty] value, whose shape the package doc's Composition
// Ownership section states. path holds one segment for each hop.
func composedKey(rootLabel string, rootKeyValues []any, path []any) string {
	data, err := json.Marshal(append([]any{rootLabel, rootKeyValues}, path...))
	if err != nil {
		// Every element is a string, an int or a stored key value.
		panic("neo4j: a composed key that JSON cannot write: " + err.Error())
	}
	return string(data)
}
