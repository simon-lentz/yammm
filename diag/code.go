package diag

import "sync"

// Code is a stable identifier for an [Issue], which tools can match on when message text changes.
type Code struct {
	value string
}

// String returns the code's name, such as "E_CASE_COLLISION".
func (c Code) String() string {
	return c.value
}

// Error returns the code's name, as [Code.String] does. A Code is an error so that errors.Is(err, code) can
// read a [ResultError] by the codes it saw. No call returns a Code as an error.
func (c Code) Error() string {
	return c.value
}

// IsZero reports whether c is the zero Code, which no issue can carry.
func (c Code) IsZero() bool {
	return c.value == ""
}

var (
	mu       sync.Mutex
	registry = make(map[string]Code)
)

// NewCode registers a code and returns it. It panics on an empty value and on one already registered, so use
// a prefix of your own. Define a code as a package-level variable, so that it registers at program startup:
//
//	var E_MY_ERROR = diag.NewCode("E_MY_ERROR")
func NewCode(value string) Code {
	if value == "" {
		panic("diag.NewCode: empty code value")
	}
	mu.Lock()
	defer mu.Unlock()
	if _, dup := registry[value]; dup {
		panic("diag: duplicate code " + value)
	}
	c := Code{value: value}
	registry[value] = c
	return c
}

var (
	// E_INTERNAL indicates a broken invariant, which marks a library or CLI defect.
	E_INTERNAL = NewCode("E_INTERNAL")

	// E_CONTEXT_CANCELLED indicates the operation was cancelled via context.
	E_CONTEXT_CANCELLED = NewCode("E_CONTEXT_CANCELLED")
)

// Schema codes.
var (
	E_INHERIT_CYCLE = NewCode("E_INHERIT_CYCLE")

	E_UNKNOWN_PROPERTY = NewCode("E_UNKNOWN_PROPERTY")

	// E_DUPLICATE_PROPERTY indicates a property is defined more than once on a
	// type, or an edge property more than once on one relation.
	E_DUPLICATE_PROPERTY = NewCode("E_DUPLICATE_PROPERTY")

	// E_DUPLICATE_RELATION indicates a type declares two relations of one field: one name twice, or two
	// spellings that differ only by case.
	E_DUPLICATE_RELATION = NewCode("E_DUPLICATE_RELATION")

	// E_CASE_COLLISION indicates two property names of a type, or two edge property names of an association,
	// that differ only by case.
	E_CASE_COLLISION = NewCode("E_CASE_COLLISION")

	// E_PROPERTY_RELATION_COLLISION indicates a property name and a relation's field name that share one
	// lower-case spelling, such as owner and OWNER.
	E_PROPERTY_RELATION_COLLISION = NewCode("E_PROPERTY_RELATION_COLLISION")

	// E_INVALID_ASSOCIATION_TARGET indicates an association targets an invalid type, or a part type declares
	// or inherits an association.
	E_INVALID_ASSOCIATION_TARGET = NewCode("E_INVALID_ASSOCIATION_TARGET")

	// E_INVALID_COMPOSITION_TARGET indicates a composition targets an invalid type.
	E_INVALID_COMPOSITION_TARGET = NewCode("E_INVALID_COMPOSITION_TARGET")

	// E_COMPOSITION_CYCLE indicates a cycle whose every composition is required, so no instance on it is
	// finite.
	E_COMPOSITION_CYCLE = NewCode("E_COMPOSITION_CYCLE")

	// E_INVALID_SUPERTYPE indicates an extends clause names a type the subtype may not extend: a supertype is
	// abstract or of the subtype's own kind.
	E_INVALID_SUPERTYPE = NewCode("E_INVALID_SUPERTYPE")

	// E_INVALID_CONSTRAINT indicates a constraint definition the load refuses, or, at Warning, a minus sign
	// before the unbounded marker, which has no effect.
	E_INVALID_CONSTRAINT = NewCode("E_INVALID_CONSTRAINT")

	// E_INVALID_INVARIANT indicates an invariant's expression or message is invalid.
	E_INVALID_INVARIANT = NewCode("E_INVALID_INVARIANT")

	// E_DUPLICATE_INVARIANT indicates a type declares one invariant message twice.
	E_DUPLICATE_INVARIANT = NewCode("E_DUPLICATE_INVARIANT")

	// E_INVARIANT_CONFLICT indicates a type inherits two definitions of one invariant message with different
	// expressions. A literal with no value matches any literal of its kind.
	E_INVARIANT_CONFLICT = NewCode("E_INVARIANT_CONFLICT")

	// E_INVALID_NAME indicates a name the schema refuses: its format, a reserved spelling, or an invariant's
	// read of a relation in a casing other than its declared name.
	E_INVALID_NAME = NewCode("E_INVALID_NAME")

	// E_UPSTREAM_FAIL indicates an imported schema failed to compile.
	E_UPSTREAM_FAIL = NewCode("E_UPSTREAM_FAIL")

	E_PROPERTY_CONFLICT = NewCode("E_PROPERTY_CONFLICT")

	E_UNKNOWN_TYPE = NewCode("E_UNKNOWN_TYPE")

	// E_DUPLICATE_TYPE indicates a schema declares one name more than once. A schema's types and datatypes
	// share one namespace.
	E_DUPLICATE_TYPE = NewCode("E_DUPLICATE_TYPE")

	// E_DUPLICATE_SCHEMA indicates two schemas of one load that declare one name.
	E_DUPLICATE_SCHEMA = NewCode("E_DUPLICATE_SCHEMA")

	// E_RELATION_COLLISION indicates a type carries conflicting relation definitions under one name: an
	// inherited definition that differs from the type's own or from another inherited one, or an association
	// and a composition of one name, at least one of them inherited.
	E_RELATION_COLLISION = NewCode("E_RELATION_COLLISION")

	// E_INVALID_EDGE_PROPERTY_TYPE indicates a relationship property of a type an edge does not hold: a List
	// or a Vector, written or through a datatype.
	E_INVALID_EDGE_PROPERTY_TYPE = NewCode("E_INVALID_EDGE_PROPERTY_TYPE")

	// E_INVALID_PRIMARY_KEY_TYPE indicates a primary key that is not a String, UUID, Date or Timestamp.
	E_INVALID_PRIMARY_KEY_TYPE = NewCode("E_INVALID_PRIMARY_KEY_TYPE")

	// E_NO_PRIMARY_KEY indicates a type, neither abstract nor a part, that declares or inherits no primary
	// key.
	E_NO_PRIMARY_KEY = NewCode("E_NO_PRIMARY_KEY")

	// E_LOAD_IO_FAILURE indicates an I/O error during schema loading, or a load whose arguments or module
	// root the loader refuses.
	E_LOAD_IO_FAILURE = NewCode("E_LOAD_IO_FAILURE")

	// E_LOAD_SOURCE_TOO_LARGE indicates a schema file over the source bound, 16 MiB. A source a caller hands
	// to a load in memory is not bounded.
	E_LOAD_SOURCE_TOO_LARGE = NewCode("E_LOAD_SOURCE_TOO_LARGE")

	// E_LOAD_MODULE_ROOT_MALFORMED indicates a yammm.mod marker that is not a regular file, is larger than
	// the marker bound, is a link that resolves to no file, or holds anything but blank lines and comment
	// lines.
	E_LOAD_MODULE_ROOT_MALFORMED = NewCode("E_LOAD_MODULE_ROOT_MALFORMED")

	// E_UNKNOWN_ANNOTATION indicates an annotation name yammm defines at neither placement. A name defined at
	// the other placement draws E_INVALID_ANNOTATION.
	E_UNKNOWN_ANNOTATION = NewCode("E_UNKNOWN_ANNOTATION")

	// E_UNKNOWN_ANNOTATION_TARGET indicates an annotation argument, such as a @@index member, that names no
	// property of the type.
	E_UNKNOWN_ANNOTATION_TARGET = NewCode("E_UNKNOWN_ANNOTATION_TARGET")

	// E_INVALID_ANNOTATION indicates a structural annotation violation: wrong placement, wrong arity, a bad
	// argument kind or keyword, a duplicate, a property-level annotation that begins a line, or two
	// supertypes whose annotations on one inherited property disagree.
	E_INVALID_ANNOTATION = NewCode("E_INVALID_ANNOTATION")

	// E_INVALID_ANNOTATION_TARGET indicates an annotation on an ineligible property, such as @index on a
	// non-scalar or sole primary key, @vector on a non-Vector, or @writeOnce on a primary-key member.
	E_INVALID_ANNOTATION_TARGET = NewCode("E_INVALID_ANNOTATION_TARGET")

	// W_ANNOTATION_SHADOWED indicates a type re-declares an inherited property without re-stating its
	// annotations, which drops them. A re-declaration draws at most one warning per direct supertype.
	W_ANNOTATION_SHADOWED = NewCode("W_ANNOTATION_SHADOWED")
)

// Syntax codes.
var (
	E_SYNTAX = NewCode("E_SYNTAX")
)

// Import codes.
var (
	// E_IMPORT_RESOLVE indicates an import path could not be resolved.
	E_IMPORT_RESOLVE = NewCode("E_IMPORT_RESOLVE")

	E_IMPORT_CYCLE = NewCode("E_IMPORT_CYCLE")

	// E_INVALID_ALIAS indicates an import with no as clause whose path derives a reserved keyword as its
	// alias. A written reserved alias is E_SYNTAX.
	E_INVALID_ALIAS = NewCode("E_INVALID_ALIAS")

	// E_PATH_ESCAPE indicates an import path that leaves the module root, by its text or through a symbolic
	// link, or that meets a symbolic link whose target is absolute, or more links than the root follows after
	// one that leads out.
	E_PATH_ESCAPE = NewCode("E_PATH_ESCAPE")

	// E_IMPORT_NOT_ALLOWED indicates imports are not allowed in this context.
	E_IMPORT_NOT_ALLOWED = NewCode("E_IMPORT_NOT_ALLOWED")

	// E_DUPLICATE_IMPORT indicates the same schema imported more than once, or two imports that share one
	// alias.
	E_DUPLICATE_IMPORT = NewCode("E_DUPLICATE_IMPORT")

	// E_IMPORT_ALIAS_COLLISION indicates an import alias collides with a local type or datatype name.
	E_IMPORT_ALIAS_COLLISION = NewCode("E_IMPORT_ALIAS_COLLISION")
)

// Instance validation codes.
var (
	// E_INSTANCE_TYPE_NOT_FOUND indicates a type referenced in instance data cannot be found.
	E_INSTANCE_TYPE_NOT_FOUND = NewCode("E_INSTANCE_TYPE_NOT_FOUND")

	// E_ABSTRACT_TYPE indicates an attempt to instantiate an abstract type, an empty batch under its name
	// included.
	E_ABSTRACT_TYPE = NewCode("E_ABSTRACT_TYPE")

	// E_PART_TYPE_DIRECT indicates an attempt to directly instantiate a part type, an empty batch under its
	// name included.
	E_PART_TYPE_DIRECT = NewCode("E_PART_TYPE_DIRECT")

	E_TYPE_MISMATCH = NewCode("E_TYPE_MISMATCH")

	E_MISSING_REQUIRED = NewCode("E_MISSING_REQUIRED")

	E_UNKNOWN_FIELD = NewCode("E_UNKNOWN_FIELD")

	E_CONSTRAINT_FAIL = NewCode("E_CONSTRAINT_FAIL")

	E_INVARIANT_FAIL = NewCode("E_INVARIANT_FAIL")

	E_EVAL_ERROR = NewCode("E_EVAL_ERROR")

	// E_MISSING_FK_TARGET indicates an edge object that holds none of its target's `_target_` foreign-key
	// fields.
	E_MISSING_FK_TARGET = NewCode("E_MISSING_FK_TARGET")

	E_PARTIAL_COMPOSITE_FK = NewCode("E_PARTIAL_COMPOSITE_FK")

	E_UNKNOWN_EDGE_FIELD = NewCode("E_UNKNOWN_EDGE_FIELD")

	// E_EDGE_SHAPE_MISMATCH indicates an edge's or a composition's value has a shape its relation does not
	// take.
	E_EDGE_SHAPE_MISMATCH = NewCode("E_EDGE_SHAPE_MISMATCH")

	E_UNRESOLVED_REQUIRED_COMPOSITION = NewCode("E_UNRESOLVED_REQUIRED_COMPOSITION")

	// E_COMPOSITION_DEPTH_EXCEEDED indicates composed nesting deeper than
	// [github.com/simon-lentz/yammm/instance.MaxComposedDepth].
	E_COMPOSITION_DEPTH_EXCEEDED = NewCode("E_COMPOSITION_DEPTH_EXCEEDED")
)

// Graph codes.
var (
	// E_DUPLICATE_PK indicates one primary key stated by two root instances of one type, in a graph, in a
	// snapshot or in the input of a yammm data command.
	E_DUPLICATE_PK = NewCode("E_DUPLICATE_PK")

	// E_DUPLICATE_COMPOSED_PK indicates two children of one (many) composition that share a primary key, or a
	// (one) composition given several children. The validator, snapshot.Unmarshal and snapshot.Verify raise
	// it. snapshot.Stat reads no schema and does not judge it.
	E_DUPLICATE_COMPOSED_PK = NewCode("E_DUPLICATE_COMPOSED_PK")

	// E_DUPLICATE_EDGE indicates a (many) association that names one target twice for one source. The
	// validator raises it. The .ys reader reports a repeat as E_SNAPSHOT_MALFORMED.
	E_DUPLICATE_EDGE = NewCode("E_DUPLICATE_EDGE")

	// E_UNRESOLVED_REQUIRED indicates a required association is unresolved.
	E_UNRESOLVED_REQUIRED = NewCode("E_UNRESOLVED_REQUIRED")

	// E_GRAPH_INVALID_COMPOSITION indicates a part type with a primary key added to a graph directly.
	E_GRAPH_INVALID_COMPOSITION = NewCode("E_GRAPH_INVALID_COMPOSITION")

	// E_GRAPH_MISSING_PK indicates an instance added at a root whose type has no primary key.
	E_GRAPH_MISSING_PK = NewCode("E_GRAPH_MISSING_PK")

	// E_GRAPH_CARDINALITY indicates a (one) association holding more than one record, after a merge at
	// graph.Graph.AddOrMerge or in a .ys document.
	E_GRAPH_CARDINALITY = NewCode("E_GRAPH_CARDINALITY")

	// E_GRAPH_UNKNOWN_RELATION indicates an association record, or an empty edge list, under a relation name
	// the type does not declare as an association. The .ys reader reports it.
	E_GRAPH_UNKNOWN_RELATION = NewCode("E_GRAPH_UNKNOWN_RELATION")
)

// Snapshot codes.
var (
	// E_SNAPSHOT_MALFORMED indicates a .ys document that is not valid JSON, has the wrong outer shape or
	// breaks a structural rule, or snapshot text that is not valid UTF-8.
	E_SNAPSHOT_MALFORMED = NewCode("E_SNAPSHOT_MALFORMED")

	// E_SNAPSHOT_UNSUPPORTED_VERSION indicates the format version is not recognized.
	E_SNAPSHOT_UNSUPPORTED_VERSION = NewCode("E_SNAPSHOT_UNSUPPORTED_VERSION")

	// E_SNAPSHOT_UNSUPPORTED_FEATURE indicates a feature flag in the header that this library does not know.
	// Each such flag draws one issue.
	E_SNAPSHOT_UNSUPPORTED_FEATURE = NewCode("E_SNAPSHOT_UNSUPPORTED_FEATURE")

	// E_SNAPSHOT_INCOMPATIBLE_SCHEMA indicates the .ys file's schema hash is not the provided schema's.
	E_SNAPSHOT_INCOMPATIBLE_SCHEMA = NewCode("E_SNAPSHOT_INCOMPATIBLE_SCHEMA")

	// E_SNAPSHOT_UNKNOWN_TYPE indicates a type name in the .ys file does not exist in the provided schema.
	E_SNAPSHOT_UNKNOWN_TYPE = NewCode("E_SNAPSHOT_UNKNOWN_TYPE")

	// E_SNAPSHOT_TYPE_MISMATCH indicates a type row that contradicts its position: a root's row that is not
	// its group's, a duplicate instance's that is not its record's, or a composed child's or an association
	// record's target row that is not the relation's declared target.
	E_SNAPSHOT_TYPE_MISMATCH = NewCode("E_SNAPSHOT_TYPE_MISMATCH")

	// E_SNAPSHOT_DANGLING_REFERENCE indicates an edge target, a duplicate's conflict, or an unresolved
	// record's source names no root instance.
	E_SNAPSHOT_DANGLING_REFERENCE = NewCode("E_SNAPSHOT_DANGLING_REFERENCE")

	// E_SNAPSHOT_INVALID_COMPOSED indicates a composed child that carries edges, which only a root instance
	// holds, or composed children under a name the parent's type does not declare as a composition.
	E_SNAPSHOT_INVALID_COMPOSED = NewCode("E_SNAPSHOT_INVALID_COMPOSED")

	// E_SNAPSHOT_INVALID_ROOT indicates an instances group, empty or not, or a duplicate record with no
	// parent names a type that cannot hold a root instance: an abstract type, a part type, or one with no
	// primary key. One type draws one issue, however many positions name it.
	E_SNAPSHOT_INVALID_ROOT = NewCode("E_SNAPSHOT_INVALID_ROOT")

	// E_SNAPSHOT_COMPOSED_ON_DUPLICATE indicates a duplicate record whose instance holds composed children.
	E_SNAPSHOT_COMPOSED_ON_DUPLICATE = NewCode("E_SNAPSHOT_COMPOSED_ON_DUPLICATE")

	// E_SNAPSHOT_EDGES_ON_DUPLICATE indicates a duplicate record whose instance holds edges.
	E_SNAPSHOT_EDGES_ON_DUPLICATE = NewCode("E_SNAPSHOT_EDGES_ON_DUPLICATE")

	// E_SNAPSHOT_DEPTH_EXCEEDED indicates composed nesting deeper than
	// [github.com/simon-lentz/yammm/instance.MaxComposedDepth].
	E_SNAPSHOT_DEPTH_EXCEEDED = NewCode("E_SNAPSHOT_DEPTH_EXCEEDED")

	// E_SNAPSHOT_INTEGRITY_MISMATCH indicates the integrity hash does not match the document content, or the
	// header holds none: an empty, null or absent integrity_hash.
	E_SNAPSHOT_INTEGRITY_MISMATCH = NewCode("E_SNAPSHOT_INTEGRITY_MISMATCH")

	// E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM indicates a schema hash algorithm version this library does not
	// implement. A call that reads the body raises it at Error. snapshot.ReadHeader and snapshot.ScanDir
	// accept the header and draw nothing.
	E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM = NewCode("E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM")

	// E_SNAPSHOT_IO indicates an I/O failure reading a snapshot: a file snapshot.ScanDir cannot open, a
	// reader that fails under snapshot.ReadHeader, or a directory yammm snapshot info --dir cannot read. The
	// underlying error's text is the [DetailKeyDetail] detail. A header that ends early is
	// E_SNAPSHOT_MALFORMED.
	E_SNAPSHOT_IO = NewCode("E_SNAPSHOT_IO")

	// W_SNAPSHOT_UNRESOLVED_REQUIRED indicates a loaded document carries an unresolved record for an
	// association the schema declares required. It is reported only under snapshot.WithRevalidation, at that
	// option's severity. A record a structural check refused draws that check's issue instead.
	W_SNAPSHOT_UNRESOLVED_REQUIRED = NewCode("W_SNAPSHOT_UNRESOLVED_REQUIRED")
)
