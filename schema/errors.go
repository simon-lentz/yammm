package schema

import (
	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/moduleroot"
	"github.com/simon-lentz/yammm/internal/parse"
)

var (
	E_INHERIT_CYCLE = diagnostic.NewCode("E_INHERIT_CYCLE")

	E_UNKNOWN_PROPERTY = diagnostic.NewCode("E_UNKNOWN_PROPERTY")

	// E_DUPLICATE_PROPERTY indicates a property is defined more than once on a
	// type, or an edge property more than once on one relation.
	E_DUPLICATE_PROPERTY = diagnostic.NewCode("E_DUPLICATE_PROPERTY")

	// E_DUPLICATE_RELATION indicates a type declares two relations of one field: one name twice, or two
	// spellings that differ only by case.
	E_DUPLICATE_RELATION = diagnostic.NewCode("E_DUPLICATE_RELATION")

	// E_CASE_COLLISION indicates two property names of a type, or two edge property names of an association,
	// that differ only by case.
	E_CASE_COLLISION = diagnostic.NewCode("E_CASE_COLLISION")

	// E_PROPERTY_RELATION_COLLISION indicates a property name and a relation's field name that share one
	// lower-case spelling, such as owner and OWNER.
	E_PROPERTY_RELATION_COLLISION = diagnostic.NewCode("E_PROPERTY_RELATION_COLLISION")

	// E_INVALID_ASSOCIATION_TARGET indicates an association targets an invalid type, or a part type declares
	// or inherits an association.
	E_INVALID_ASSOCIATION_TARGET = diagnostic.NewCode("E_INVALID_ASSOCIATION_TARGET")

	// E_INVALID_COMPOSITION_TARGET indicates a composition targets an invalid type.
	E_INVALID_COMPOSITION_TARGET = diagnostic.NewCode("E_INVALID_COMPOSITION_TARGET")

	// E_COMPOSITION_CYCLE indicates a cycle whose every composition is required, so no instance on it is
	// finite.
	E_COMPOSITION_CYCLE = diagnostic.NewCode("E_COMPOSITION_CYCLE")

	// E_INVALID_SUPERTYPE indicates an extends clause names a type the subtype may not extend: a supertype is
	// abstract or of the subtype's own kind.
	E_INVALID_SUPERTYPE = diagnostic.NewCode("E_INVALID_SUPERTYPE")

	// E_INVALID_CONSTRAINT indicates a constraint definition the load refuses, or, at Warning, a minus sign
	// before the unbounded marker, which has no effect.
	E_INVALID_CONSTRAINT = parse.InvalidConstraint

	// E_INVALID_INVARIANT indicates an invariant's expression or message is invalid.
	E_INVALID_INVARIANT = parse.InvalidInvariant

	// E_DUPLICATE_INVARIANT indicates a type declares one invariant message twice.
	E_DUPLICATE_INVARIANT = diagnostic.NewCode("E_DUPLICATE_INVARIANT")

	// E_INVARIANT_CONFLICT indicates a type inherits two definitions of one invariant message with different
	// expressions. A literal with no value matches any literal of its kind.
	E_INVARIANT_CONFLICT = diagnostic.NewCode("E_INVARIANT_CONFLICT")

	// E_INVALID_NAME indicates a name the schema refuses: its format, a reserved spelling, or an invariant's
	// read of a relation in a casing other than its declared name.
	E_INVALID_NAME = parse.InvalidName

	// E_UPSTREAM_FAIL indicates an imported schema failed to compile.
	E_UPSTREAM_FAIL = diagnostic.NewCode("E_UPSTREAM_FAIL")

	E_PROPERTY_CONFLICT = diagnostic.NewCode("E_PROPERTY_CONFLICT")

	E_UNKNOWN_TYPE = diagnostic.NewCode("E_UNKNOWN_TYPE")

	// E_DUPLICATE_TYPE indicates a schema declares one name more than once. A schema's types and datatypes
	// share one namespace.
	E_DUPLICATE_TYPE = diagnostic.NewCode("E_DUPLICATE_TYPE")

	// E_DUPLICATE_SCHEMA indicates two schemas of one load that declare one name.
	E_DUPLICATE_SCHEMA = diagnostic.NewCode("E_DUPLICATE_SCHEMA")

	// E_RELATION_COLLISION indicates a type carries conflicting relation definitions under one name: an
	// inherited definition that differs from the type's own or from another inherited one, or an association
	// and a composition of one name, at least one of them inherited.
	E_RELATION_COLLISION = diagnostic.NewCode("E_RELATION_COLLISION")

	// E_INVALID_EDGE_PROPERTY_TYPE indicates a relationship property of a type an edge does not hold: a List
	// or a Vector, written or through a datatype.
	E_INVALID_EDGE_PROPERTY_TYPE = diagnostic.NewCode("E_INVALID_EDGE_PROPERTY_TYPE")

	// E_INVALID_PRIMARY_KEY_TYPE indicates a primary key that is not a String, UUID, Date or Timestamp.
	E_INVALID_PRIMARY_KEY_TYPE = diagnostic.NewCode("E_INVALID_PRIMARY_KEY_TYPE")

	// E_NO_PRIMARY_KEY indicates a type, neither abstract nor a part, that declares or inherits no primary
	// key.
	E_NO_PRIMARY_KEY = diagnostic.NewCode("E_NO_PRIMARY_KEY")

	// E_LOAD_IO_FAILURE indicates an I/O error during schema loading, or a load whose arguments or module
	// root the loader refuses.
	E_LOAD_IO_FAILURE = moduleroot.LoadIOFailure

	// E_LOAD_SOURCE_TOO_LARGE indicates a schema file over the source bound, 16 MiB. A source a caller hands
	// to a load in memory is not bounded.
	E_LOAD_SOURCE_TOO_LARGE = diagnostic.NewCode("E_LOAD_SOURCE_TOO_LARGE")

	// E_LOAD_MODULE_ROOT_MALFORMED indicates a yammm.mod marker that is not a regular file, is larger than
	// the marker bound, is a link that resolves to no file, or holds anything but blank lines and comment
	// lines.
	E_LOAD_MODULE_ROOT_MALFORMED = moduleroot.MalformedMarker

	// E_UNKNOWN_ANNOTATION indicates an annotation name yammm defines at neither placement. A name defined at
	// the other placement draws E_INVALID_ANNOTATION.
	E_UNKNOWN_ANNOTATION = diagnostic.NewCode("E_UNKNOWN_ANNOTATION")

	// E_UNKNOWN_ANNOTATION_TARGET indicates an annotation argument, such as a @@index member, that names no
	// property of the type.
	E_UNKNOWN_ANNOTATION_TARGET = diagnostic.NewCode("E_UNKNOWN_ANNOTATION_TARGET")

	// E_INVALID_ANNOTATION indicates a structural annotation violation: wrong placement, wrong arity, a bad
	// argument kind or keyword, a duplicate, a property-level annotation that begins a line, or two
	// supertypes whose annotations on one inherited property disagree.
	E_INVALID_ANNOTATION = diagnostic.NewCode("E_INVALID_ANNOTATION")

	// E_INVALID_ANNOTATION_TARGET indicates an annotation on an ineligible property, such as @index on a
	// non-scalar or sole primary key, @vector on a non-Vector, or @writeOnce on a primary-key member.
	E_INVALID_ANNOTATION_TARGET = diagnostic.NewCode("E_INVALID_ANNOTATION_TARGET")

	// W_ANNOTATION_SHADOWED indicates a type re-declares an inherited property without re-stating its
	// annotations, which drops them. A re-declaration draws at most one warning per direct supertype.
	W_ANNOTATION_SHADOWED = diagnostic.NewCode("W_ANNOTATION_SHADOWED")
)

// Syntax and import codes.
var (
	E_SYNTAX = parse.InvalidSyntax

	// E_IMPORT_RESOLVE indicates an import path could not be resolved.
	E_IMPORT_RESOLVE = diagnostic.NewCode("E_IMPORT_RESOLVE")

	E_IMPORT_CYCLE = diagnostic.NewCode("E_IMPORT_CYCLE")

	// E_INVALID_ALIAS indicates an import with no as clause whose path derives a reserved keyword as its
	// alias. A written reserved alias is E_SYNTAX.
	E_INVALID_ALIAS = diagnostic.NewCode("E_INVALID_ALIAS")

	// E_PATH_ESCAPE indicates an import path that leaves the module root, by its text or through a symbolic
	// link, or that meets a symbolic link whose target is absolute, or more links than the root follows after
	// one that leads out.
	E_PATH_ESCAPE = diagnostic.NewCode("E_PATH_ESCAPE")

	// E_IMPORT_NOT_ALLOWED indicates imports are not allowed in this context.
	E_IMPORT_NOT_ALLOWED = diagnostic.NewCode("E_IMPORT_NOT_ALLOWED")

	// E_DUPLICATE_IMPORT indicates the same schema imported more than once, or two imports that share one
	// alias.
	E_DUPLICATE_IMPORT = diagnostic.NewCode("E_DUPLICATE_IMPORT")

	// E_IMPORT_ALIAS_COLLISION indicates an import alias collides with a local type or datatype name.
	E_IMPORT_ALIAS_COLLISION = diagnostic.NewCode("E_IMPORT_ALIAS_COLLISION")
)
