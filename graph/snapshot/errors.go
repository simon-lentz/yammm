package snapshot

import "github.com/simon-lentz/yammm/diagnostic"

var (
	// E_SNAPSHOT_MALFORMED indicates a .ys document that is not valid JSON, has the wrong outer shape or
	// breaks a structural rule, or snapshot text that is not valid UTF-8.
	E_SNAPSHOT_MALFORMED = diagnostic.NewCode("E_SNAPSHOT_MALFORMED")

	// E_SNAPSHOT_UNSUPPORTED_VERSION indicates the format version is not recognized.
	E_SNAPSHOT_UNSUPPORTED_VERSION = diagnostic.NewCode("E_SNAPSHOT_UNSUPPORTED_VERSION")

	// E_SNAPSHOT_UNSUPPORTED_FEATURE indicates a feature flag in the header that this library does not know.
	// Each such flag draws one issue.
	E_SNAPSHOT_UNSUPPORTED_FEATURE = diagnostic.NewCode("E_SNAPSHOT_UNSUPPORTED_FEATURE")

	// E_SNAPSHOT_INCOMPATIBLE_SCHEMA indicates the .ys file's schema hash is not the provided schema's.
	E_SNAPSHOT_INCOMPATIBLE_SCHEMA = diagnostic.NewCode("E_SNAPSHOT_INCOMPATIBLE_SCHEMA")

	// E_SNAPSHOT_UNKNOWN_TYPE indicates a type name in the .ys file does not exist in the provided schema.
	E_SNAPSHOT_UNKNOWN_TYPE = diagnostic.NewCode("E_SNAPSHOT_UNKNOWN_TYPE")

	// E_SNAPSHOT_TYPE_MISMATCH indicates a type row that contradicts its position: a root's row that is not
	// its group's, a duplicate instance's that is not its record's, or a composed child's or an association
	// record's target row that is not the relation's declared target.
	E_SNAPSHOT_TYPE_MISMATCH = diagnostic.NewCode("E_SNAPSHOT_TYPE_MISMATCH")

	// E_SNAPSHOT_DANGLING_REFERENCE indicates an edge target, a duplicate's conflict, or an unresolved
	// record's source names no root instance.
	E_SNAPSHOT_DANGLING_REFERENCE = diagnostic.NewCode("E_SNAPSHOT_DANGLING_REFERENCE")

	// E_SNAPSHOT_INVALID_COMPOSED indicates a composed child that carries edges, which only a root instance
	// holds, or composed children under a name the parent's type does not declare as a composition.
	E_SNAPSHOT_INVALID_COMPOSED = diagnostic.NewCode("E_SNAPSHOT_INVALID_COMPOSED")

	// E_SNAPSHOT_INVALID_ROOT indicates an instances group, empty or not, or a duplicate record with no
	// parent names a type that cannot hold a root instance: an abstract type, a part type, or one with no
	// primary key. One type draws one issue, however many positions name it.
	E_SNAPSHOT_INVALID_ROOT = diagnostic.NewCode("E_SNAPSHOT_INVALID_ROOT")

	// E_SNAPSHOT_COMPOSED_ON_DUPLICATE indicates a duplicate record whose instance holds composed children.
	E_SNAPSHOT_COMPOSED_ON_DUPLICATE = diagnostic.NewCode("E_SNAPSHOT_COMPOSED_ON_DUPLICATE")

	// E_SNAPSHOT_EDGES_ON_DUPLICATE indicates a duplicate record whose instance holds edges.
	E_SNAPSHOT_EDGES_ON_DUPLICATE = diagnostic.NewCode("E_SNAPSHOT_EDGES_ON_DUPLICATE")

	// E_SNAPSHOT_DEPTH_EXCEEDED indicates composed nesting deeper than
	// [github.com/simon-lentz/yammm/instance.MaxComposedDepth].
	E_SNAPSHOT_DEPTH_EXCEEDED = diagnostic.NewCode("E_SNAPSHOT_DEPTH_EXCEEDED")

	// E_SNAPSHOT_INTEGRITY_MISMATCH indicates the integrity hash does not match the document content, or the
	// header holds none: an empty, null or absent integrity_hash.
	E_SNAPSHOT_INTEGRITY_MISMATCH = diagnostic.NewCode("E_SNAPSHOT_INTEGRITY_MISMATCH")

	// E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM indicates a schema hash algorithm version this library does not
	// implement. A call that reads the body raises it at Error. [ReadHeader] and [ScanDir] accept the header and
	// draw nothing.
	E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM = diagnostic.NewCode("E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM")

	// E_SNAPSHOT_IO indicates an I/O failure reading a snapshot: a file [ScanDir] cannot open, a reader that
	// fails under [ReadHeader], or a directory yammm snapshot info --dir cannot read. The underlying error's
	// text is the [diagnostic.DetailKeyDetail] detail. A header that ends early is E_SNAPSHOT_MALFORMED.
	E_SNAPSHOT_IO = diagnostic.NewCode("E_SNAPSHOT_IO")

	// W_SNAPSHOT_UNRESOLVED_REQUIRED indicates a loaded document carries an unresolved record for an
	// association the schema declares required. It is reported only under [WithRevalidation], at that
	// option's severity. A record a structural check refused draws that check's issue instead.
	W_SNAPSHOT_UNRESOLVED_REQUIRED = diagnostic.NewCode("W_SNAPSHOT_UNRESOLVED_REQUIRED")

	// E_GRAPH_UNKNOWN_RELATION indicates an association record, or an empty edge list, under a relation name
	// the type does not declare as an association.
	E_GRAPH_UNKNOWN_RELATION = diagnostic.NewCode("E_GRAPH_UNKNOWN_RELATION")
)
