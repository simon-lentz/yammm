// Package cypher maps a yammm schema to a Neo4j graph: the label each type is
// written under, and the constraint and index DDL that holds the graph to the
// schema. [github.com/simon-lentz/yammm/neo4j] holds the write path and the drift
// diff, which take the [Config] this package defines.
//
// [Config.Constraints] and [Config.Indexes] refuse a setting that [Config.Check]
// refuses with a plain error, and a schema with a *[diagnostic.ResultError]. A Config's
// methods write only to values they allocate, so one Config is safe for concurrent
// use.
//
// # One Schema Describes the Database
//
// The schema a generator, [Config.Ownership] or the neo4j diff receives describes
// the whole database: its import closure is the set of schemas that write it. A
// relationship type is not namespaced by schema, so every relation of the closure
// that writes it shares its constraints. A caller whose database several schemas
// write passes one schema that imports each of them. A schema that lacks one
// writer of a shared relationship type derives that type's constraints without it,
// and a diff of it can plan to drop a constraint the other writer relies on.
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
// # Constraint Generation
//
// Each non-abstract type gets NOT NULL on each required property, the property
// type constraints below, and UNIQUE on its primary key. A part type is keyed on
// its composed path instead: UNIQUE and NOT NULL on that path's property.
//
// No constraint holds a bound, an Enum's members, a Pattern, a UUID's form, a
// Vector's dimension, an invariant, or a relation's multiplicity or endpoint
// types. The validator and the graph judge these, and the database does not.
//
// Every constraint is named {label}_{props}_{kind}, or {type}_{prop}_rel_not_null
// and _rel_type for a relationship kind. Two constraints whose readable names
// collide are told apart with a short deterministic digest, since under IF NOT
// EXISTS the server silently skips a name in use.
//
// Generation is all-or-nothing: one property that cannot be emitted withholds every
// statement, since a partial script looks complete and silently drops the
// guarantees it omits.
//
// A list whose element resolves to a List or a Vector is valid yammm, but Neo4j has
// no nested collection property type, so the property is refused with
// [E_NEO4J_UNSUPPORTED_TYPE] whatever [Config.TypeConstraints] is. It is refused on
// every type that gets constraints, the types that inherit it included, and never on
// an abstract type. A model that must export to Neo4j represents the inner
// collection as a part type reached by a composition. A bare Vector maps to
// LIST<FLOAT NOT NULL>.
//
// # Property Type Constraints
//
// A property type constraint, REQUIRE n.`prop` IS :: T on a node and
// REQUIRE r.`p` IS :: T on a relationship, holds a property's stored values to the
// Neo4j type its yammm constraint maps to. [Config.TypeConstraints] selects the
// properties that get one.
//
// # Relationship Constraints
//
// The write path writes a relation's edges under its name as written, so a
// relationship type is database-wide. For each relationship type T,
// [Config.Constraints] reads every relation of the closure's non-abstract types
// that writes it, and derives:
//
//   - FOR ()-[r:`T`]-() REQUIRE r.`p` IS NOT NULL, when every relation that writes
//     T declares p required. When only some do, an edge of another can be written
//     without p, so the NOT NULL is omitted with a
//     [W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED].
//   - FOR ()-[r:`T`]-() REQUIRE r.`p` IS :: <type>, for each edge property
//     [Config.TypeConstraints] selects, where "required" means required by every
//     relation that writes T.
//
// When p's declarations map to two or more Neo4j types, <type> is their union, as
// STRING | INTEGER, so the constraint admits the edges of every relation that
// writes T. A union's members follow the order SHOW CONSTRAINTS reports them in.
//
// A composition writes its relationship type with no edge property. A type only
// compositions write is owned and derives nothing, and a composition that shares an
// association's name keeps every NOT NULL off the type.
//
// # Edition Gating
//
// [Community] holds UNIQUE constraints only. The other kinds are omitted, and
// [W_NEO4J_EDITION_CONSTRAINT_OMITTED] counts them. Under [Config.NodeKeys] a
// Community primary key gets UNIQUE, the half of NODE KEY that Community supports,
// and [W_NEO4J_NODE_KEY_UNSUPPORTED] reports it.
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
// order is the index its UNIQUE or NODE KEY constraint creates. Applied after the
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
// the Config names. A Community server refuses the NOT NULL, type and NODE KEY
// constraints an [Enterprise] Config emits.
package cypher
