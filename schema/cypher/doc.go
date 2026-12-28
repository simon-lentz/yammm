// Package cypher maps a yammm schema to a Neo4j graph: the label each type is
// written under, and the graph type, constraint and index DDL that holds the graph
// to the schema. [github.com/simon-lentz/yammm/neo4j] holds the write path and the
// drift diff, which take the [Config] this package defines.
//
// [Config.GraphType], [Config.Constraints] and [Config.Indexes] refuse a setting
// that [Config.Check] refuses with a plain error, and a schema with a
// *[diagnostic.ResultError]. A Config's methods write only to values they allocate,
// so one Config is safe for concurrent use.
//
// # One Schema Describes the Database
//
// The schema a generator, [Config.Ownership] or the neo4j diff receives describes
// the whole database: its import closure is the set of schemas that write it. A
// relationship type is not namespaced by schema, so every relation of the closure
// that writes it shares its element. A caller whose database several schemas
// write passes one schema that imports each of them. A schema that lacks one
// writer of a shared relationship type derives that type's element without it, and
// the server can then refuse the other writer's edges.
//
// The database takes one label setting too. An element names the labels at the ends
// of its relationship type, so two graphs that write one type under different
// prefixes or separators cannot share an Enterprise database.
//
// # Identifiers
//
// [Config.Label] composes a type's label from the name of the schema that declares
// the type, so an imported type keeps the label its own schema gives it. Every
// generator and the neo4j write path refuse a schema whose names break this rule,
// which [Config.CheckIdentifiers] judges:
//
//   - LabelPrefix is empty, or an ASCII letter or underscore followed by ASCII
//     letters, digits and underscores. LabelSeparator is ASCII letters, digits and
//     underscores.
//   - The schema name and the type name are each an ASCII letter or underscore,
//     then ASCII letters, digits and underscores. A load holds both to the
//     stricter DSL rule.
//   - The separator neither occurs in the schema name nor runs into it from its
//     end, so a label decodes to one (schema, type) pair. Schema "a" with type
//     B__C writes a__B__C, so schema "a__B" is refused under "__", and so is
//     "geo_".
//   - A label, a relationship type or a property key holds at most 16,383
//     characters, the most that Neo4j's block store format holds.
//
// A constraint or index name is derived, never refused.
//
// # Ownership
//
// Ownership is set membership, never a rule read from a label string: a remote
// label can be composed under another prefix or separator, or written by another
// tool. The set comes from the schema in hand, so it lacks the label of a since
// deleted or renamed type. A relationship type is owned while any relation of the
// closure still writes it.
//
// # Graph Type
//
// [Config.GraphType] returns one [Element] for each label and each relationship
// type, and an Enterprise server holds every node and edge to it. A node's element
// holds each property to the Neo4j type that [PropertyType] gives, and a required
// one to be present.
//
// The write path writes a relation's edges under its name as written, so a
// relationship type is database-wide. Its element is derived from every relation
// of the closure's non-abstract types that writes it:
//
//   - An end holds a label when those relations have one type there. With several
//     the end is open, since the server takes one label at an end.
//   - An edge property's type is the union of the types that its declarations map
//     to, as STRING | INTEGER, in the order the server reports them.
//   - An edge property is required when every relation declares it required. When
//     only some do, it is optional, with a [W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED].
//     A composition declares no edge property, so one that shares an association's
//     name makes each optional.
//   - A relationship type with two open ends and no edge property is owned and has
//     no element, since the server refuses one that states no rule.
//
// No element holds a bound, an Enum's members, a Pattern, a UUID's form, an
// invariant or a relation's multiplicity. The validator and the graph judge these,
// and the database does not.
//
// Generation is all-or-nothing: one property that cannot be emitted withholds every
// statement, since a partial script looks complete and silently drops the
// guarantees it omits.
//
// Two types are valid yammm that Neo4j cannot store: a list whose element resolves to
// a List or a Vector, and a Vector past 4,096 numbers. GraphType refuses a property
// of one with [E_NEO4J_UNSUPPORTED_TYPE] on either edition, on every type that has a
// label. A model that must export to Neo4j represents the inner collection as a part
// type reached by a composition.
//
// # Constraint Generation
//
// Each label gets one uniqueness constraint over its key, named
// {label}_{props}_unique. Two constraints whose readable names collide are told
// apart with a short deterministic digest, since under IF NOT EXISTS the server
// silently skips a name in use.
//
// # Index Generation
//
// A property-level @index yields a single-property [IndexRange], and a type-level
// @@index a composite one, whose property order is significant. @vector yields an
// [IndexVector] whose dimension comes from the property's Vector[N] constraint.
// @fulltext and @@fulltext yield an [IndexFulltext]. A part type gets its indexes
// like any other, and an abstract type gets none.
//
// An index is named {label}_{props}_idx for range, {label}_{prop}_vector_idx for
// vector, and {label}_{props}_fulltext_idx for fulltext. Colliding names take a
// digest as constraint names do. An index name is not checked against a
// constraint's.
//
// Apply every constraint statement before every index statement. For a type
// that is not a part, a range index over the primary key's properties in their
// order is the index its constraint creates. Applied after the
// constraint, its statement creates nothing and the constraint's backing index
// serves it. Applied first, the index makes the server refuse the constraint with
// IndexAlreadyExists.
//
// # Quoted Names
//
// Every name a statement writes goes through [QuoteIdentifier], as the neo4j write
// path's labels, keys and relationship types do, so no name is refused for being a
// Cypher keyword.
//
// # Neo4j Version
//
// The supported floor is Neo4j 2026.11 with Cypher 25, the oldest that the
// integration suite runs. Every statement a Config emits runs on it in the edition
// the Config names. A Community server refuses the elements that an [Enterprise]
// Config emits.
package cypher
