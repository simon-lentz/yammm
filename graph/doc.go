// Package graph builds an in-memory graph from validated instances. It finds duplicate keys, resolves each
// association whichever end is added first, and takes a sorted [Snapshot] to read or to persist.
//
// # Usage
//
// A validator and a graph are both safe for concurrent use, so one of each serves every goroutine:
//
//	v := instance.NewValidator(s)
//	g := graph.New(s)
//	for i, rec := range records {
//	    valid, err := v.ValidateOne(ctx, "TypeName", buildRawInstance(rec))
//	    if err != nil {
//	        return fmt.Errorf("record %d: validate: %w", i, err)
//	    }
//	    if err := g.Add(ctx, valid); err != nil {
//	        return fmt.Errorf("record %d: add: %w", i, err)
//	    }
//	}
//	if err := g.Check(ctx); err != nil {
//	    return fmt.Errorf("batch: check: %w", err)
//	}
//	snap := g.Snapshot() // pass it to snapshot.Marshal
//
// [Graph.AddOrMerge] takes Add's place for a source that lists one record under several parents. To resume a
// persisted batch, seed the graph with [NewFromSnapshot] and add the records still outstanding.
//
// # Errors
//
// [Graph.Add], [Graph.AddOrMerge] and [Graph.Check] return a refusal as a *[diag.ResultError]. A call that
// returns an error installs nothing of the record. The graph and its [Snapshot] keep no issue, so a caller
// that needs every refusal keeps the errors. No call draws an issue below failure severity.
//
// [Graph.Add] draws:
//
//   - E_GRAPH_MISSING_PK or E_GRAPH_INVALID_COMPOSITION: the instance is a keyless or a keyed part read out
//     of [instance.ValidInstance.Composed]
//   - E_DUPLICATE_PK: the graph holds a root of this type at this key, which the related location names when
//     it has a provenance
//   - E_CONTEXT_CANCELLED: the context was cancelled
//
// [Graph.AddOrMerge] draws the same codes, but at a held key it draws E_DUPLICATE_PK only for an instance
// with composed children. It adds E_GRAPH_CARDINALITY for a merge that would give a (one) association a
// second target.
//
// [Graph.Check] draws E_UNRESOLVED_REQUIRED, E_CONTEXT_CANCELLED, and each failure a validator draws on a
// root a merge grew, when its type declares or inherits an invariant.
//
// # Type names
//
// A type is identified by its [schema.TypeID], which holds its declaring schema and its name, and no lookup
// in this package takes a rendered name. [Instance.TypeName] and the graph's issues render the identity with
// [schema.TagForm]: "Person" for a local type, "c.Entity" for one of a directly imported schema, and
// "deep#Beacon" for one the schema reaches only through an intermediate import.
// [schema.Schema.ResolveTypeName] resolves the first two forms and not the third.
//
// # Root type eligibility
//
// A root's type can be any type of the schema's import closure that is not abstract, is not a part type, and
// declares or inherits a primary key. A composed child's type is its relation's declared target, and the
// child has no address: a part instance is found through its parent. Its key, where its type declares one,
// only tells siblings apart.
//
// # Structural facts
//
// [Graph.Add] never builds a snapshot that breaks the facts below, and the snapshot package's reader refuses
// a document that does. A shape they do not name, such as a property value its constraint refuses, can pass
// the reader. A type that cannot hold a root is one break, however many positions name it, and a root of it
// holds no address: it owes no required association, it is in no (one) count, and a second root at its key is
// no duplicate.
//
//   - Identity. Every type identity resolves in the schema.
//   - Root and denoted types. Every type in [Snapshot.Types] can hold a root.
//   - Composition slots. A slot is a composition its parent's type declares, holds instances of its declared
//     target, holds one child at most under a (one) composition, and holds each canonical key of a keyed part
//     once.
//   - Keys. A keyed instance's stored key has one component per declared primary key, and a keyless part
//     stores none. Each component agrees with its key property, which is present and not null, in value and
//     in kind: the integer 1 and the float 1.0 disagree. Each is a scalar that [ParseKey] reads back at the
//     rendering every writer writes, so a list, a map, a number no int64 or finite float64 holds, 1.0 and a
//     negative zero are refused. A root's key holds only strings, since every primary-key kind stores text. A
//     Timestamp, Date or UUID component that its kind can render is the text its kind stores, in a reference
//     as in a key. Two roots of one type never share a canonical address.
//   - Names. Every stored property and edge property name is declared.
//   - Associations. Every edge and unresolved record is under an association its source's type declares, and
//     its target is of that association's declared target type. A record's target key has the target's arity
//     and components the Keys fact admits. An "absent" or "empty" record carries no target key and no edge
//     properties. A (one) association holds one edge or record at most, and no two of a source's edges and
//     "target_missing" records under one association name one target.
//   - References. An edge's source and target and a record's source each name a root. A reference to the
//     address a root's key properties state, where the key rule refuses its stored key, is that root's break.
//   - Records. Every root holds an edge or a record under each required association of its type. An "absent"
//     or "empty" record stands alone, once, and only under a required association, and an "empty" record only
//     under a (many) association. A "target_missing" record names a target no root holds.
//   - Duplicates. A duplicate's instance holds no composed children, and its conflict is the root at its own
//     type and key.
//
// A stored value is nil, a bool, a string of valid UTF-8, an int64, a finite float64, a json.Number (an
// integer literal past int64 where the type is neither a Float nor a Vector element, or a literal no finite
// float64 holds), or a list or a string-keyed map of those. [github.com/simon-lentz/yammm/snapshot.Marshal]
// writes every one. A data writer can still refuse one, as the neo4j package does.
//
// # Merge on a Duplicate Key
//
// When the graph already holds a root of the instance's type at its primary key, [Graph.AddOrMerge] gives the
// incoming association records to the held root. The held root's properties and provenance stand, and no
// [Duplicate] is recorded.
//
//   - A record naming a target the held root already names under that association, by an edge or an
//     unresolved record, adds nothing.
//   - A record that would leave the held root two targets under a (one) association refuses the whole merge,
//     with an E_GRAPH_CARDINALITY for each such association.
//   - Every other record naming a target installs on the held root, with the incoming edge properties. It
//     retires the held root's "absent" or "empty" record under that association.
//   - An incoming "absent" or "empty" record adds nothing.
//
// An incoming instance with composed children is refused as [Graph.Add] refuses a duplicate.
//
// A validator judges each listing alone, so a merge can grow a root past an invariant no listing breaks: two
// listings of one vendor each pass `VENDORS -> Len <= 1`, and the root holds two. [Graph.Check] judges each
// such root.
//
// # Ordering Guarantees
//
// Every collection accessor of [Snapshot] yields sorted output, and no caller pre-sorts.
//
//   - [Snapshot.Types]: by schema name, then type name, as every arm below that names a type compares it. A
//     [schema.TypeID] holds a source path, so an order by it would move with the directory.
//   - [Snapshot.InstancesOf]: by primary key string
//   - [Snapshot.Instances]: by type, then primary key string
//   - [Snapshot.Edges] and [Snapshot.Unresolved]: (sourceType, sourceKey, relation, targetType, targetKey),
//     which no two edges and no two records share
//   - [Snapshot.EdgesFrom]: the order of [Snapshot.Edges], over one source
//   - [Snapshot.Duplicates]: (type, primaryKey, rejected instance's properties, rejected instance's
//     provenance)
//
// Two property sets tie only when a snapshot writes them the same. A number ranks by the exact value of the
// text a snapshot writes for it, then by that text, so 1 sorts before 1.0 and -0.0 before 0. A nil list or
// map ranks as null. A provenance ranks by its source name, its path and its span.
//
// # Dependencies
//
//	graph  ──imports──▶  schema, instance, diag, immutable
//	graph  ──imports──▶  internal/value, internal/snapparts, internal/typeorder, internal/diagbuild
package graph
