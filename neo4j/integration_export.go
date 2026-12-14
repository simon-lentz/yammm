//go:build neo4j_integration

package neo4j

// BuildBatchNodeMergeQuery exports the builder to the integration tests alone.
var BuildBatchNodeMergeQuery = buildBatchNodeMergeQuery

type KeyMutability = keyMutability

const (
	MutableKeys   = mutableKeys
	ImmutableKeys = immutableKeys
)
