// Package mapping holds the parts of the Neo4j storage mapping that schema/cypher and neo4j both read: the
// quoting of a name, the identifier rule and its diagnostic code, the walk over a schema's types, the identity
// keys that pair a declaration with a database object, and the names the DDL and the write path must agree
// on.
//
// # One Walk
//
// INVARIANT: the set [Types] yields is both the EMIT set and the OWN set. [Labels.LabeledTypes] labels it and
// [Relationships] reads the relationship types it writes. The constraint and index generators, the label
// check, the ownership set and the write path all reach their types through it. A label or a relationship
// type is owned exactly when the walk reaches it, so a change to the walk must reach every caller: a caller
// that walks less makes a plan DROP an object another still writes.
//
// The walk covers the import closure because the write path labels and writes nodes for every closure
// member's types. Every generator and write path calls [Labels.CheckIdentifiers] before it walks and refuses
// the whole schema on an error. schema/cypher's Ownership lists labels without judging them.
//
// # Identifier Rule
//
// A label is Prefix + S + separator + T, where S is the declaring schema's name and T the type's, each as
// written. A name that breaks the rule is refused:
//
//   - The prefix is empty, or an ASCII letter or underscore followed by ASCII letters, digits and
//     underscores. The separator is ASCII letters, digits and underscores; an empty separator is "__".
//   - S and T are each an ASCII letter or underscore, then ASCII letters, digits and underscores. A load
//     holds names to the DSL's stricter rule, so [Labels.CheckIdentifiers] does not judge this part.
//   - The separator neither occurs in S nor runs into it from its end, so a label decodes to one (S, T) pair.
//     Schema "a" with type B__C and schema "a__B" with type C would both write a__B__C; the rule refuses the
//     second, and "geo_" under "__" too.
//   - A label, a relationship type or a property key holds at most [MaxIdentifier] characters.
//
// A load holds one schema per name (E_DUPLICATE_SCHEMA) and one type per name within a schema, so under the
// rule two types never share a label.
package mapping
