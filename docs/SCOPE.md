# What yammm does not do

yammm goes one way: from a schema to checked data, a snapshot file, generated code and a Neo4j database. This page names what it leaves to you or to another tool. [SPEC.md](SPEC.md) and [API.md](API.md) state what it does.

## Sources and targets

- **It reads a schema from `.yammm` text alone.** It derives none from a database, from Go types or from JSON Schema.
- **It generates Go, Markdown and Cypher**, and no other format.
- **Neo4j is the only database that it writes for.**
- **Data files are JSON.** It reads no CSV and no YAML.

## The database

- **It runs no write.** The library returns statements and parameters, and your driver runs them. The `yammm` command loads no data, and `yammm neo4j diff` changes nothing.
- **It reads no records back.** No query returns stored records, and it builds no snapshot from a database.
- **It migrates no data.** A diff covers the graph type, constraints and indexes. A renamed type is a new type, and the nodes of the old one stay.
- **It deletes nothing that a snapshot leaves out**, except the parts of a root that it writes again.
- **The database does not hold every rule.** yammm checks bounds, patterns, enum members, invariants and multiplicities before a write. Another program can break them, and so can two valid snapshots written in turn. The Community edition holds unique keys alone.

## Validation

- **An invariant sees one instance:** its properties, its parts and the keys of its associations' targets. It reads no edge property, no other instance and no clock.
- **Only the primary key of a root is unique.** No rule makes another of its properties unique.
- **A missing target is an error for a required association alone.** `yammm snapshot info` counts the others as unresolved.
- **It fills nothing in.** There are no default values, no computed properties and no generated keys.
- **It converts no text to a number**, and it refuses a field that the schema does not declare.

## The language

- **A primary key is a `String`, a `UUID`, a `Date` or a `Timestamp`.** An `Integer` is not one.
- **An association names one concrete type.** It takes no union and no abstract type, and a subtype does not stand in for its supertype.
- **A multiplicity says optional or required, and one or many.** An invariant on `Len` sets any other count. Nothing limits how many instances share one target.
- **There is no map, decimal, duration, point or binary type.**

## Snapshots

- **A `.ys` file belongs to the rules of one schema.** After a rule changes, build the file again from its data. An added optional property is such a change, and an index is not.
- **`yammm snapshot save --into` updates no saved record.** It adds records, and refuses one whose key the file holds.
- **Everything is held in memory:** a data file, a graph and a snapshot, each whole.
- **The integrity hash finds damage, not tampering.** Anyone can compute it.

## Compatibility

yammm is before `v1.0.0`, and a minor release can break an API. The [Versioning Policy](API.md#versioning-policy) states the rules.
