# Neo4j and Generator Reference

`schema/cypher` derives labels and DDL from a schema. `neo4j` builds the queries that write a snapshot, and diffs a database. `schema/gogen` and `schema/markdown` generate files. None of them opens a connection: run what they return through `neo4j-go-driver/v6`, against Neo4j 2026.11 or later with Cypher 25.

## Write a Graph

```go
import (
	"context"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/neo4j"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

// run executes one statement through the driver.
type run func(statement string, params map[string]any) error

func write(ctx context.Context, s schema.Schema, snap graph.Snapshot, warn func(diagnostic.Issue), run run) error {
	c := cypher.Config{Edition: cypher.Community} // the zero Config is Enterprise

	constraints, err := c.Constraints(s, cypher.WithWarnings(warn))
	if err != nil {
		return err
	}
	for _, k := range constraints { // before the indexes
		if err := run(k.Statement, nil); err != nil {
			return err
		}
	}
	indexes, err := c.Indexes(s)
	if err != nil {
		return err
	}
	for _, x := range indexes {
		if err := run(x.Statement, nil); err != nil {
			return err
		}
	}

	nodes, err := neo4j.NodeQueries(ctx, c, snap, neo4j.WithNodeChunkSize(5000))
	if err != nil {
		return err
	}
	for _, q := range nodes { // in order, before the edges
		if err := run(q.Statement, q.Params); err != nil {
			return err
		}
	}
	edges, err := neo4j.EdgeQueries(ctx, c, snap, neo4j.WithEdgeChunkSize(5000))
	if err != nil {
		return err
	}
	for _, q := range edges {
		if err := run(q.Statement, q.Params); err != nil {
			return err
		}
	}
	return nil
}
```

Give one `cypher.Config` to the DDL, the writes and the diff.

| Field | Default | Meaning |
| ----- | ------- | ------- |
| `Edition` | `cypher.Enterprise` | `cypher.Community` gets UNIQUE constraints only |
| `NodeKeys` | `false` | NODE KEY in place of UNIQUE and NOT NULL |
| `TypeConstraints` | `cypher.AllProperties` | Or `cypher.RequiredProperties`, `cypher.NoProperties` |
| `LabelSeparator` | `__` | Between schema and type |
| `LabelPrefix` | none | Before every label |

How the graph is stored:

- A type's label is prefix, schema name, separator, type name: `shop__Order`. `c.Label(t)` returns it.
- A relation's name is the relationship type, shared by every schema that writes the database.
- A part is a node of its own, linked by its composition. Writing a parent replaces its parts.
- A `@writeOnce` property is set when its node is created, and kept after that.
- `Date` and `Timestamp` values become Neo4j temporal values, and a `Vector` becomes a native `VECTOR` of 64-bit floats.

Identifier rule (`c.CheckIdentifiers(s)`), else `E_NEO4J_INVALID_IDENTIFIER`:

- The prefix starts with a letter or `_`. Prefix and separator hold only ASCII letters, digits and `_`.
- The schema name does not contain the separator, or end with the start of it, as `geo_` does before `__`.
- A label, a relationship type or a property key holds at most 16,383 characters.

## Values Neo4j Cannot Store

- A `List` of `List` or `Vector`: the DDL fails as a whole with `E_NEO4J_UNSUPPORTED_TYPE`. Model the inner list as a `part type`.
- A `Vector` past 4,096 numbers: the same code, and nothing is generated.
- A `Timestamp` with an offset past 18 hours.

A write refuses such a value with an error that matches `neo4j.ErrUnrepresentable`.

## Hand-Written Cypher

```go
params, err := neo4j.CoerceParams(map[string]any{"placed_on": "2026-01-31"}, neo4j.ParamTypesForType(t))
```

`CoerceParams` converts one flat map to driver values, so call it on each row of a batch. Quote names with `cypher.QuoteIdentifier`.

## Diffing Against a Live Database

Read all rows of `neo4j.ShowConstraints` and `neo4j.ShowIndexes`, one `map[string]any` per row.

```go
remoteConstraints, err := neo4j.ParseConstraints(constraintRows)
if err != nil {
	return err
}
remoteIndexes, err := neo4j.ParseIndexes(indexRows)
if err != nil {
	return err
}
plan, err := neo4j.Diff(c, s, remoteConstraints, remoteIndexes, neo4j.WithWarnings(warn))
if err != nil {
	return err
}
k, x := plan.Constraints, plan.Indexes
inSync := len(k.Drift)+len(k.Create)+len(k.Drop)+
	len(x.Drift)+len(x.Create)+len(x.Drop)+len(x.Unverified) == 0
```

| Set | Meaning |
| --- | ------- |
| `Match` | In the schema and the database |
| `Create` | Missing from the database |
| `Drop` | On a label or relationship type of the schema, of a kind it can declare, but not declared |
| `Drift` | Blocked by other objects, named in `Blockers` |
| `Unverified` | Indexes only: still populating, or a vector setting not reported. Not in sync |
| `Served` | Indexes only: realised by a declared UNIQUE or NODE KEY constraint over the same properties in the same order. Never created |
| `Excluded` | A count of the other objects, which the plan leaves alone |

Apply a plan in this order:

1. Drop every drift's `Blockers` and each `Drop` you accept, each object once. Use `cypher.DropConstraintStatement` and `cypher.DropIndexStatement`. Drop an index that has an `OwningConstraint` by dropping that constraint.
2. Create `Constraints.Create` and the `Desired` of each constraint drift.
3. Create `Indexes.Create` and the `Desired` of each index drift.

Check the data before step 1: a constraint's create fails when existing data breaks it.

The schema describes the whole database. When several schemas write it, diff one schema that imports them all, or the plan drops what the others need.

## Go Source

`gogen.Marshal(s, gogen.WithPackageName("models"), gogen.WithInitialisms("JWT"))` returns one file that covers the schema and its imports:

- a struct per type, with `json` tags that match a data file
- a named string type and constants per `Enum`
- an `EDGE_` struct per association
- a `Graph` struct that decodes a whole data file
- the schema's source and its `SchemaHash`

Optional scalar fields are pointers. A `Date` is a generated type: build one as `Date{Time: t}`. Two types of one name in different schemas become `Type_<schema>__<Name>`.

## Markdown

`markdown.Marshal(s)` returns one document: a Mermaid class diagram, a section per type and a table of data types. `markdown.WithClassDiagram(false)` omits the diagram, and `markdown.WithClassMembers(false)` shortens it.
