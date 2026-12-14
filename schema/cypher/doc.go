// Package cypher maps a yammm schema to a Neo4j 5 graph: the label each type is
// written under, and the constraint and index DDL that holds the graph to the
// schema. It also quotes a name for Cypher and builds the DROP statements a
// diff's plan applies.
//
// # Architectural Position
//
// Package cypher is a generator: a schema goes in and Cypher text comes out. It
// reads no instance data, opens no connection and imports no Neo4j driver
// package. The write path, the introspection queries and the drift diff are
// [github.com/simon-lentz/yammm/neo4j]'s. Its write calls and its diff take the
// [Config] this package defines, so a caller that passes one value to both diffs
// a graph under the mapping it was written with.
//
// # One Schema Describes the Database
//
// The schema a generator, [Config.Ownership] or the neo4j diff receives
// describes the whole database: its import closure is the set of schemas that
// write it. Node labels are namespaced by schema name, so a type's guarantees
// are its own; a relationship type is not, so every relation of the closure
// that writes it shares its constraints (Relationship Constraints, below). A
// caller whose database several schemas write passes one schema that imports
// each of them, so the closure holds every writer. A schema whose closure holds
// one writer of a shared relationship type derives that type's constraints from
// that writer alone, and a diff of it owns, and can plan to drop, a constraint
// another writer relies on.
//
// # Configuration
//
// A [Config] is the storage mapping, and its zero value is the default mapping:
//
//   - [Config.LabelPrefix]: a prefix for every label
//   - [Config.LabelSeparator]: the separator between the schema name and the
//     type name in a label; "" means "__"
//   - [Config.Edition]: the target Neo4j edition, [Enterprise] or [Community]
//   - [Config.NodeKeys]: one NODE KEY in place of UNIQUE and NOT NULL for a
//     primary key
//   - [Config.TypeConstraints]: which properties get a property type
//     constraint
//
// [Config.Constraints] and [Config.Indexes] refuse an Edition or a
// TypeConstraints that is none of its constants.
//
// A Config is a value. Every method reads it and writes only to values it
// allocates, so one Config is safe for concurrent use.
//
// # Errors and Warnings
//
// A method that refuses a schema returns a *[diag.ResultError] holding every
// failure as an issue with a stable code: read it with errors.AsType, and test
// it for a code with errors.Is. A Config is the setting every call shares, and
// an [Option] is a knob of one call: [Config.Constraints], the one method that
// can draw a warning, takes [WithWarnings], which receives each warning as it is
// found and never sees a failure.
//
// # Labels
//
// [Config.Label] composes a type's label as LabelPrefix, the name of the
// schema that declares the type, LabelSeparator and the type name, each as
// written: "book_catalog__Publisher". An imported type keeps the label its own
// schema gives it, which is the label its nodes are written under. Nothing is
// rewritten; a label that breaks the rule below is refused, never repaired.
//
// [Config.CheckLabels] judges the label settings and the name of every schema of
// the import closure that labels a type, as its doc states, and every generator and the neo4j write path refuse the schema on its error,
// each break one [E_NEO4J_INVALID_IDENTIFIER]. The rule:
//
//   - LabelPrefix is empty or starts an identifier, and LabelSeparator is ASCII
//     letters, digits and underscores; a setting that breaks this is reported
//     once.
//   - The schema name and the type name are each an ASCII letter or
//     underscore, then ASCII letters, digits and underscores; a load holds
//     both to the stricter DSL rule.
//   - The separator neither occurs in the schema name nor runs into it from
//     its end, so a label decodes to one (schema, type) pair: schema "a" with
//     type B__C writes a__B__C, so schema "a__B" is refused under "__", and so
//     is "geo_". A schema name that breaks this is reported once.
//
// A label that keeps the rule can spell a Cypher keyword, as schema "O",
// separator "R" and type DER spell ORDER; it is written as any other label is
// (Quoted Names, below).
//
// A load holds one schema per name and one type per name in a schema, so two
// types whose labels keep the rule never share one.
//
// # Ownership
//
// [Config.Ownership] returns what a schema owns, which a diff scopes itself by:
// the label of every non-abstract type in the import closure, and every
// relationship type those types write. [Ownership.Lookup] resolves a remote
// object in the namespace its entity type names, so a label and a relationship
// type of one spelling are never mixed.
//
// Ownership is set membership, never a rule read from a label string. A remote
// label can be composed under another prefix or separator, or written by
// another tool, so any rule that reads a schema back out of a label is
// satisfied by a label that does not belong to the schema. The set comes from
// the schema in hand: an object a since deleted or renamed type left behind is
// on a label nothing current writes, so a diff never plans its Drop, and unless
// a drift names it as a blocker, it is Excluded. A relationship type is not
// namespaced, so one a since deleted or renamed relation left behind is owned
// while another relation of the closure still writes it, and a relationship NOT
// NULL or TYPE constraint no relation declares there is a Drop under
// [Enterprise], unless a drift names it as a blocker.
//
// # Constraint Generation
//
// Each non-abstract type gets NOT NULL on each required property, the property
// type constraints below, and UNIQUE on its primary key. A part type is keyed on
// its composed path instead: UNIQUE and NOT NULL on that path's property.
//
// [Config.Constraints] returns [Constraint] values: name, kind, label or
// relationship type, properties, type expression and the CREATE CONSTRAINT IF
// NOT EXISTS statement. The node kinds are [ConstraintUnique],
// [ConstraintNotNull], [ConstraintType] and [ConstraintNodeKey]; the
// relationship kinds are [ConstraintRelationshipNotNull] and
// [ConstraintRelationshipType]; the zero ConstraintKind names no kind. Each
// kind's String is its SHOW CONSTRAINTS type under CYPHER 5; CYPHER 25 spells
// [ConstraintUnique]'s NODE_PROPERTY_UNIQUENESS. Every constraint carries a name,
// {label}_{props}_{kind}, or {type}_{prop}_rel_not_null and _rel_type for a
// relationship kind, and two constraints whose readable names collide are told
// apart with a short deterministic digest.
//
// Generation is ALL-OR-NOTHING: any validation error returns (nil, err), so
// one property that cannot be emitted withholds every statement. That is
// deliberate — a partial script looks complete and silently drops the
// guarantees it omits — but it means the diagnostic is all the user gets, so
// each one names what it refuses and why: a property; for a schema name, the
// schema; for a prefix or separator, the setting, in its message.
//
// Beside a label that breaks the label rule (Labels, above), the one shape a
// valid schema can hit here is a list whose ELEMENT resolves to a collection: a List
// or a Vector, written directly or through an alias. Those are legal yammm and validate
// normally, but Neo4j has no nested collection property type, so the property is
// refused with [E_NEO4J_UNSUPPORTED_TYPE] under every Config whose labels keep
// the label rule, [NoProperties] included. Beyond its label settings, the
// Config never decides whether a nested collection is refused.
// The pass judges such a property on every type it emits constraints for, the
// types and part types that inherit it included. It judges none when a label
// breaks the label rule, since the pass then returns the label rule's
// [E_NEO4J_INVALID_IDENTIFIER] alone, and none on an abstract type, which no
// node carries. A model that must export to Neo4j
// represents the inner collection as a part type reached by a composition
// instead. (A bare Vector is fine — it maps to LIST<FLOAT NOT NULL>; it is only
// a Vector nested INSIDE a list that has no expression.)
//
// # Property Type Constraints
//
// A property type constraint, REQUIRE n.`prop` IS :: T on a node and
// REQUIRE r.`p` IS :: T on a relationship, holds a property's stored values to
// the Neo4j type its yammm constraint maps to; on a relationship, T is the union
// of the types every relation's declaration of p maps to (Relationship
// Constraints, below). [Config.TypeConstraints] selects
// the properties, node and edge alike, that get one:
//
//   - [AllProperties], the default: every scalar, List and Vector property
//   - [RequiredProperties]: required properties alone
//   - [NoProperties]: none, list-shaped and scalar alike
//
// # Relationship Constraints
//
// The write path writes a relation's edges under its name as written, so a
// relationship type is database-wide: every relation of the closure's
// non-abstract types that one name declares writes it. For each relationship
// type, [Config.Constraints] derives from all of those relations:
//
//   - FOR ()-[r:`T`]-() REQUIRE r.`p` IS NOT NULL, when every relation that
//     writes T declares p required. When one declaration requires p and another
//     relation omits it or holds it optional, an edge of the second can be
//     written without it, so the NOT NULL is omitted and
//     [W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED] names the first such relation.
//   - FOR ()-[r:`T`]-() REQUIRE r.`p` IS :: <type>, for each edge property
//     [Config.TypeConstraints] selects, where "required" means required on the
//     type as the line above reads it.
//
// <type> is the Neo4j type p's declarations map to. When they map to two or
// more, it is their union, as STRING | INTEGER: the server holds one
// relationship type's edges with different types under one property, and the
// constraint admits the edges of every relation that writes T. An Enum and a
// String are both STRING. A union's members follow the order SHOW CONSTRAINTS
// reports them in, and neo4j.Diff compares them as a set.
// A composition writes its relationship type with no edge property. A type
// only compositions write is owned and derives nothing; a composition that
// shares an association's name omits each of its properties, so it keeps every
// NOT NULL off the type.
//
// # Edition Gating
//
// [Config.Edition] decides which constraint kinds are emitted. Enterprise holds
// every kind (UNIQUE, NOT NULL, NODE KEY, PROPERTY_TYPE, and the relationship
// NOT NULL and PROPERTY_TYPE). Community holds UNIQUE constraints only; the
// other kinds are omitted, having no Community equivalent, and
// [W_NEO4J_EDITION_CONSTRAINT_OMITTED] reports once per call how many of each
// were dropped, so the guarantees the database will not hold are named rather
// than silently absent from the script.
//
// NODE KEY is not omitted but DEGRADED. It is an encoding of UNIQUE + NOT NULL
// rather than a guarantee of its own, so dropping it whole would discard the
// UNIQUE half Community supports — which is what once left primary keys with no
// constraint at all under [Config.NodeKeys] plus [Community], since the primary
// key's NOT NULL is skipped whenever a NODE KEY is meant to cover it. Under
// Community the kind is chosen as UNIQUE up front and
// [W_NEO4J_NODE_KEY_UNSUPPORTED] reports the substitution, so NodeKeys cannot
// change Community output.
//
// # Index Generation
//
// [Config.Indexes] returns [Index] values derived from a schema's @index,
// @@index, @vector, @fulltext and @@fulltext annotations: name, kind, label,
// properties, vector configuration and the statement.
//
// A property-level @index yields a single-property [IndexRange]; a type-level
// @@index yields a composite range index (declared property order is
// significant); a property-level @vector yields an [IndexVector] ANN index whose
// dimension comes from the property's Vector[N] constraint; @fulltext and
// @@fulltext yield an [IndexFulltext]. Load-time validation guarantees
// eligibility for every schema a public entry point returns — dangling
// references are rejected at construction — and the generator still re-checks,
// with [E_NEO4J_UNKNOWN_PROPERTY] for a property that does not exist and
// [E_NEO4J_INVALID_INDEX_TARGET] for one whose type cannot carry the index. No
// schema those entry points return draws either code.
//
// Index names are always emitted — {label}_{props}_idx for range,
// {label}_{prop}_vector_idx for vector, {label}_{props}_fulltext_idx for
// fulltext — because diff and DROP tooling need stable names. Because
// statements carry IF NOT EXISTS, two indexes sharing an emitted name would make
// the database silently skip the second. The readable name is not injective —
// property names may contain the underscore it joins on — so names that would
// collide are disambiguated with a short deterministic digest rather than
// reported as an error, since index emission is all-or-nothing and an error
// would suppress every index in the schema. Disambiguation is
// index-set-internal; it does not cross-check emitted constraint names, whose
// disjoint suffixes make an index-vs-constraint collision negligible.
//
// Unlike constraints, indexes are emitted for every edition: range, vector and
// fulltext indexes are core query features on both Community and Enterprise.
// Abstract types are skipped; part types are not (they receive a label and
// constraints, so they receive index DDL too).
//
// Apply every constraint statement before every index statement. A range index
// over a primary key's properties in their order is the index a UNIQUE or NODE
// KEY constraint creates. Applied after the constraint, its statement creates
// nothing and the constraint's backing index serves it; applied first, the index
// makes the server refuse the constraint with IndexAlreadyExists.
//
// # Quoted Names
//
// Every name a statement writes — the constraint's or index's name, the label
// or relationship type and each property key — goes through [QuoteIdentifier],
// as the neo4j write path's labels, keys and relationship types do. No name is refused for being a
// Cypher keyword: a property named "match", a type named "MATCH" and a label
// that spells ORDER are each valid yammm, and each is written as any other name
// is.
// The DROP builders quote the name they take the same way, a name a person or
// another tool chose included — see [DropConstraintStatement].
//
// # Neo4j Version
//
// The supported floor is Neo4j 5.26, the oldest server the integration suite
// runs. Every statement a Config emits runs on it in the edition the Config
// names: the PROPERTY_TYPE constraints for scalar, List and Vector properties,
// the relationship existence and PROPERTY_TYPE constraints, NODE KEY, and the
// CREATE VECTOR INDEX ... OPTIONS form. A Community server refuses the
// existence, type and NODE KEY constraints an Enterprise Config emits;
// [Community] emits none of them.
//
// # Sealed Schemas
//
// A schema comes only from [github.com/simon-lentz/yammm/schema.Load],
// [github.com/simon-lentz/yammm/schema.LoadString] or
// [github.com/simon-lentz/yammm/schema.LoadSourcesWithEntry], and each returns
// it sealed. Sealed schemas guarantee that alias chains are fully resolved,
// inheritance is linearized, and type identities are assigned.
//
// # Dependencies
//
//	schema/cypher  ──imports──▶  schema, diag, internal/mapping, internal/parse
package cypher
