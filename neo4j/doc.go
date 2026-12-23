// Package neo4j builds the writes of a yammm graph to Neo4j and plans a
// database's constraints and indexes against a schema. It produces Cypher and
// driver-compatible parameters, and opens no connection: the caller supplies the
// driver and executes the output. Every function reads its arguments and writes
// only to values it allocates, so concurrent calls are safe.
//
// # Write Surface
//
// [NodeQueries] and [EdgeQueries] write a [graph.Snapshot]'s instances and edges
// in batches. An association in [graph.Snapshot.Unresolved] is not written and
// draws no error. The package has no single-item write: hand-built Cypher uses
// [BuildBatchRelationshipMergeQuery] and [CoerceParams].
//
// Each call derives every type's label, primary keys and @writeOnce keys from the
// snapshot's own schema under the [cypher.Config]'s label settings, and refuses a
// closure [cypher.Config.CheckIdentifiers] refuses, with its
// [cypher.E_NEO4J_INVALID_IDENTIFIER] issues. A @writeOnce property, own or
// inherited, is set when its node is created and never rewritten by a later
// MERGE.
//
// A merge adds and updates, and removes nothing: a root, an edge or a property
// that the snapshot leaves out stays in the database. So two valid snapshots can
// together leave two edges under a (one) association, or a node that breaks an
// invariant. Only a composed subtree is replaced (Composition Ownership, below).
//
// Every statement but a node merge returns [MatchedRowsColumn], the count of rows
// whose endpoint, parent or root node was found. A row whose node is missing writes
// nothing and draws no error, so compare the count with the rows sent.
//
// An error marked [ErrUnrepresentable] refuses one of these values, and no other
// error carries the mark:
//
//   - a value its constraint's coercion refuses (Parameter Coercion, below);
//   - a value at a List whose element is a List or a Vector, an empty list
//     included, since Neo4j has no nested collection property type. The error
//     matches [ErrUnsupportedListElem] too;
//   - a value at a Vector past 4,096 numbers, the most that Neo4j stores.
//
// The validator accepts three such values, so a validated snapshot can hold them: a
// nested collection's value, a Vector past 4,096 numbers, and an instant at a UTC
// offset past 18 hours. Any other is held only by a snapshot whose values no
// validator refused at Error.
//
// # Parameter Coercion
//
// One rule converts a value to the driver-native type its [schema.Constraint]
// requires, on the write path and in [CoerceParams]:
//
//   - Float: a float64. Integer: an int64. Boolean: a bool. String, Enum and
//     Pattern: a string.
//   - UUID: a string in the stored form, lower case with hyphens.
//   - Timestamp: an RFC 3339 string in the stored form -> time.Time (Neo4j ZONED
//     DATETIME). The instant goes as its offset and never under a zone name, since
//     the server holds one instant under a zone name and under that zone's offset
//     as two unequal values. An offset past 18 hours is refused, as the server
//     holds no wider one.
//   - Date: a "2006-01-02" string -> dbtype.Date (Neo4j DATE).
//   - List: a []any -> a typed slice, each element by the rules above.
//   - Vector: a []any or a []float64 -> dbtype.Vector[float64] (Neo4j VECTOR). A
//     list of another length than the Vector's dimension is refused, as the
//     dimension is part of the Neo4j type.
//
// Any other value is refused, and a map is refused under every constraint.
//
// [CoerceParams] returns a value that holds none, nil, a nil slice, a nil map or a
// nil immutable container, as nil, which the driver writes as null. A nil
// constraint passes any other value through unchanged. It first reads each value as
// [github.com/simon-lentz/yammm/instance.Validator] reads a property value. A Go
// integer of any width, a named type, and a time.Time at a Timestamp or a Date are
// therefore accepted, and a value the validator refuses (a wrong kind, a bound, a
// member, a pattern) is an error. At a key that holds a constraint it refuses a
// pointer, a nil one included, a dbtype.Date and a dbtype.Vector. A time.Time goes
// through the text the validator stores, which holds an offset in whole minutes, so
// one whose offset holds seconds moves by those seconds. CoerceParams walks no value:
// to coerce a nested map or a row, call it on that map.
//
// The write path judges a value's form and never its bounds, members or pattern.
//
// # Composition Ownership
//
// [NodeQueries] returns every node merge, then every composition replace, then
// every composition create, parent first by depth. Executing the slice in order is
// correct. The guarantee is about order, not atomicity: a caller that runs each
// query in its own transaction and fails partway leaves a subtree deleted and not
// yet rebuilt. To make a root's replace and create all-or-nothing, run the slice
// in one transaction.
//
// A parent write replaces its composed subtree. The replace phase deletes every
// part reachable from each written root through the schema's compositions, so a
// write with no children still removes stale ones. The create phase rebuilds the
// tree from the snapshot's instances.
//
// A part node's address is its _composed_key property, a flat JSON array: the
// root's label, the root's key values, then one segment per composition hop. A
// segment holds the relation and the part's key values, or its position for a
// keyless part. A (one) composition's segment is the relation alone.
//
//	["shop__Order",["o1"],["SECTIONS",["s1"]],["NOTES",0]]
//
// A position is not a stable identity across writes. The array is flat because
// nesting one level's JSON in the next would compound the escapes. It leads with
// the root's label because a nested parent is matched under its part label alone,
// so two root types could otherwise mint one address. It names no source path, so
// moving a schema file changes no address.
//
// # Diff Scope
//
// [Diff] compares what a schema declares under a [cypher.Config] with a database's
// constraints and indexes, and returns one [Plan] over both. The schema describes
// the whole database, as the cypher package doc's One Schema Describes the
// Database section states:
//
//	plan, err := neo4j.Diff(c, s, constraints, indexes, neo4j.WithWarnings(warn))
//
// An option Diff does not take, or a [cypher.Edition] or [cypher.TypeConstraints]
// that is none of its constants, is refused with an error that names it. Any other
// refusal is one *[diagnostic.ResultError]. It holds one
// [E_NEO4J_INVALID_REMOTE_OBJECT] for each break in the remote rows, and the
// constraint generation's failures.
//
// Only a remote object that [cypher.Config.Ownership] covers is paired with a
// declaration or is a Drop. Any remote object, owned or not, can block a
// declaration's create, and the plan then drops it.
//
// # One Plan Over Both Sides
//
// Index and constraint names share one Neo4j namespace, and every create carries
// IF NOT EXISTS:
//
//   - A create over a name that an object of its own kind holds does nothing.
//     Neither does an index create over the name of a UNIQUE or NODE KEY
//     constraint, whose backing index holds that name.
//   - The server refuses a constraint create over an index's name, and an index
//     create over a NOT NULL or TYPE constraint's name.
//   - A constraint's drop also removes its backing index.
//
// A drop that one side needs can therefore remove an object that the other side
// matched, so [Diff] settles both sides together and its plan converges in one
// apply.
//
// Each remote row has a drop target, the object that one DROP removes. A backing
// index's target is its constraint. When a drift's Blockers name the realisation
// of a Match or an Unverified declaration, that declaration moves to Drift too,
// with the realisation as its first blocker. When the plan drops a constraint
// whose online or POPULATING backing index serves an index declaration, that
// declaration becomes a Create, unless another blocker makes it a Drift. If the
// caller leaves such a Drop unapplied, the server takes the create as a no-op.
//
// Each row is in one place: the Actual of a Match or an Unverified, a Drop, a row
// whose drop target a drift names or a Drop removes, or the count in Excluded.
//
// An object that a deleted or renamed type or relation left behind is on a name
// nothing current declares. It is Excluded, unless it holds a declared name and so
// is a blocker. While another relation still writes the relationship type, the type
// is owned, and a relationship NOT NULL or TYPE constraint no relation declares
// there is a Drop under Enterprise.
//
// The plan does not depend on the order of the rows passed in: among equal
// candidates the first by name wins. Match, Unverified, Create and Drift keep the
// declarations' order.
//
// # Constraint Diffing
//
// A declaration drifts when a CREATE alone cannot realise it.
// [ConstraintDrift.Blockers] names every object its create needs dropped:
//
//   - a TYPE constraint that pairs with the declaration and enforces other types,
//     a union's members compared as a set;
//   - a constraint or an index, on any label, that holds the declaration's name. A
//     declaration that another object realises stays a Match beside it;
//   - for a UNIQUE or NODE KEY declaration, a plain RANGE index over its label and
//     properties in its order, under any name;
//   - for a UNIQUE or NODE KEY declaration, a constraint of the other of those two
//     kinds over its label and properties in its order. The server refuses the two
//     side by side;
//   - the object that realises the declaration, when its backing index is FAILED,
//     since only the constraint's drop removes that index, or when a drift on
//     either side needs it dropped.
//
// Pairing goes in phases: name and identity together, then the definition with its
// properties in the declared order, then identity alone, then name alone.
//
// # Index Diffing
//
// An index is Unverified when it is present but still populating, or reports no
// vector setting the declaration holds, as an index created without
// vector.dimensions does. Unverified is neither in sync nor drifted, so a caller
// that asks whether a database is in sync must read it too.
//
// A declaration drifts when a CREATE alone cannot realise it.
// [IndexDrift.Blockers] names every object its create needs dropped:
//
//   - a paired vector index that differs in dimension or similarity, or a paired
//     index in the FAILED state;
//   - an index of any kind, on any label, that holds the declaration's name. A
//     constraint's backing index stands for its constraint;
//   - a plain index over the same label, kind and properties in the same order,
//     under another name;
//   - a constraint with no backing index that holds the declaration's name;
//   - the index that realises the declaration, when a drift on either side needs
//     it dropped.
//
// A remote index over the same properties in another order is a distinct index. An
// owned remote index that [RemoteIndex.Declarable] accepts, that no declaration
// matches and that no drift names is a Drop.
//
// A schema declares no fulltext analyzer, so a create takes the server's default and
// the diff does not compare a remote index's analyzer.
//
// A RANGE declaration over the label and properties, in order, of a declared UNIQUE
// or NODE KEY constraint is Served, never paired, when pairing leaves the constraint
// to be created, or pairs it with a database constraint in that order whose backing
// index is online or unlisted. Its create would be a no-op beside the constraint, and
// would make the server refuse a constraint created after it.
//
// A constraint's backing index is never a Drop, and can serve a declaration that
// no index of its own realises. While the plan keeps the constraint, that row is
// the declaration's Match where it serves queries ([RemoteIndex.IsOnline]), its
// Unverified where it is POPULATING, and its first blocker where it is FAILED.
//
// # Applying a Plan
//
// A [Plan] converges in one apply, in this order:
//
//  1. Drop every object that a constraint drift or an index drift names among its
//     Blockers, and each Drop that the caller applies. Drop each drop target once:
//     an index with a non-empty OwningConstraint is dropped by dropping that
//     constraint.
//  2. Create every constraint in Constraints.Create and every constraint drift's
//     Desired.
//  3. Create every index in Indexes.Create and every index drift's Desired.
//
// A constraint's create succeeds only when the data meets it. A refused create
// after step 1 leaves the label or relationship type without the dropped object's
// guarantee. Before step 1, compare each create's precondition with the data:
//
//   - UNIQUE: no two nodes on the label hold one tuple of the properties;
//   - NOT NULL: every node on the label holds the property;
//   - TYPE: every value of the property on the label is of the declared type;
//   - relationship NOT NULL and TYPE: the same, over every relationship of the
//     type;
//   - NODE KEY: both the UNIQUE and the NOT NULL preconditions, for every key
//     property.
//
// A list of floats is not of a Vector's type. After step 1, convert such values, here
// at a Vector[768]:
//
//	CYPHER 25 MATCH (n:`shop__Item`) WHERE valueType(n.embedding) STARTS WITH 'LIST'
//	SET n.embedding = vector(n.embedding, 768, FLOAT64)
//
// A plan reports these lists only where the Config declares the property's TYPE
// constraint.
//
// # Neo4j Version
//
// The supported floor is Neo4j 2026.11 with Cypher 25, the oldest that the
// integration suite runs. A Vector's value needs a database in the block store
// format, the default for a new one. In the aligned format the server accepts the
// Vector's TYPE constraint and refuses each write of a value. SHOW DATABASES YIELD
// name, store reports the format, and neo4j-admin database migrate changes it.
package neo4j
