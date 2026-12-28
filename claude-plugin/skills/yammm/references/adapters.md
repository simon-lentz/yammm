# Neo4j and Generator Reference

`schema/cypher` derives labels and DDL from a schema. `neo4j` builds the queries that write a snapshot, and diffs a database. `schema/gogen` and `schema/markdown` generate files. None of them opens a connection: run what they return through `neo4j-go-driver/v6`, against Neo4j 2026.11 or later with Cypher 25.

## Write a Graph

```go
import (
	"context"
	"fmt"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/neo4j"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
)

// run executes one statement through the driver, and returns the Record.AsMap() of each record.
type run func(statement string, params map[string]any) ([]map[string]any, error)

func write(ctx context.Context, s schema.Schema, snap graph.Snapshot, warn func(diagnostic.Issue), run run) error {
	c := cypher.Config{} // Enterprise; set Edition: cypher.Community for a Community server

	elements, err := c.GraphType(s, cypher.WithWarnings(warn)) // none on Community
	if err != nil {
		return err
	}
	for _, e := range elements { // in order
		if _, err := run(e.Statement, nil); err != nil {
			return err
		}
	}
	constraints, err := c.Constraints(s)
	if err != nil {
		return err
	}
	for _, k := range constraints { // before the indexes
		if _, err := run(k.Statement, nil); err != nil {
			return err
		}
	}
	indexes, err := c.Indexes(s)
	if err != nil {
		return err
	}
	for _, x := range indexes {
		if _, err := run(x.Statement, nil); err != nil {
			return err
		}
	}

	nodes, err := neo4j.NodeQueries(ctx, c, snap, neo4j.WithNodeChunkSize(5000))
	if err != nil {
		return err
	}
	for _, q := range nodes { // in order, before the edges
		if _, err := run(q.Statement, q.Params); err != nil {
			return err
		}
	}
	edges, err := neo4j.EdgeQueries(ctx, c, snap, neo4j.WithEdgeChunkSize(5000))
	if err != nil {
		return err
	}
	for _, q := range edges {
		records, err := run(q.Statement, q.Params)
		if err != nil {
			return err
		}
		result, err := q.ParseResult(records)
		if err != nil {
			return err
		}
		if result.Missing > 0 || len(result.Refused) > 0 {
			return fmt.Errorf("%s: %d edges with an end that is not stored, %d refused", q.RelationType, result.Missing, len(result.Refused))
		}
	}
	return nil
}
```

The DDL provisions a new database. For one that holds a graph type or constraints, run the plan of `neo4j.Diff`.

Give one `cypher.Config` to the DDL, the writes and the diff.

| Field | Default | Meaning |
| ----- | ------- | ------- |
| `Edition` | `cypher.Enterprise` | `cypher.Community` has no graph type: UNIQUE constraints and indexes only |
| `LabelSeparator` | `__` | Between schema and type |
| `LabelPrefix` | none | Before every label |

What an Enterprise database then enforces:

- Each property's type, each required property and each key.
- The label at each end of a relationship, when every relation of that name has one type there.
- Not a bound, an enum's members, a pattern, an invariant or a relation's multiplicity. The validator and the graph check those.

What an edge query does, which `ParseResult` returns:

- It writes no edge with an end that is not stored. `Missing` counts these.
- It refuses a second target of a `(one)` association, and the source keeps its edge. `Refused` holds the keys. To move the source, delete the held edge and run the query again, in one transaction.
- `neo4j.UnresolvedEdgeQueries` takes the same arguments. It writes the edges whose target is in another snapshot, so run it after that snapshot's nodes.
- `neo4j.CardinalityQuery(c, s)` returns the statement that counts the sources with more than one edge of a `(one)` association. Its rows are `label`, `type` and `sources`, zeros included.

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
g, k, x := plan.GraphType, plan.Constraints, plan.Indexes
inSync := len(g.Drift)+len(g.Create)+len(g.Drop)+
	len(k.Drift)+len(k.Create)+len(k.Drop)+
	len(x.Drift)+len(x.Create)+len(x.Drop)+len(x.Unverified) == 0
```

| Set | Meaning |
| --- | ------- |
| `Match` | In the schema and the database |
| `Create` | Missing from the database. A constraint whose name another object still holds at its create gets a free name, such as `app__Doc_id_unique_2` |
| `Drop` | Undeclared. On a label of the schema: a uniqueness constraint, a node key, a constraint of one rule, or an index of a kind it can declare. On a relationship type of the schema: an element or a constraint of one rule. Under `cypher.Community`: uniqueness constraints and indexes alone |
| `Drift` | Blocked by other objects, named in `Blockers`. An element with no blockers is altered in place |
| `Unverified` | Indexes only: still populating, or a vector setting not reported. Not in sync |
| `Served` | Indexes only: realised by a declared constraint over the same properties in the same order. Never created |
| `Excluded` | The other objects, which the plan leaves alone. A constraint of a kind that yammm does not know is here, unless it holds a declared index's name |

Apply a plan whole, each slice in one transaction:

```go
for _, statements := range plan.Transactions() {
	if err := runInOneTransaction(statements); err != nil {
		return err
	}
}
```

The first slice holds every change to the graph type. A constraint is created before the plan drops the undeclared ones, so a refused create leaves the keys that the database had. A constraint in `Drift` is created after its blockers are dropped, and a refused create then leaves neither. Look for nodes that share its key before you apply such a plan.

When stored data breaks a rule, the server refuses that slice, and the slices before it stay applied. Repair the data and plan again. Do not run the rest of the old plan.

- A property that changes type: alter its element to hold both types, as `INTEGER | FLOAT`. If the drift names a constraint that states the old type alone, drop that constraint instead. Convert the values, then plan again.
- A renamed type at the end of a relationship: add the new label to its nodes, apply the plan, then remove the old label.

The schema describes the whole database, under one prefix and one separator. When several schemas write it, diff one schema that imports them all, or the plan drops what the others need.

## Go Source

`gogen.Marshal(s, gogen.WithPackageName("models"), gogen.WithInitialisms("JWT"))` returns one file that covers the schema and its imports:

- a struct per type, with `json` tags that match a data file
- a `RawProperties` method on each concrete type's struct: `instance.RawInstance{Properties: person.RawProperties()}` validates the value with no JSON
- a named string type and constants per `Enum`
- an `EDGE_` struct per association
- a `Graph` struct that decodes a whole data file
- the schema's source and its `SchemaHash`
- under `gogen.WithLabels(c.Label)`, with `c` the graph's `cypher.Config`, a constant per label and relationship type: `LabelPerson`, `RelWorksAt`

Optional scalar fields are pointers. A `Date` is a generated type: build one as `Date{Time: t}`. Two types of one name in different schemas become `Type_<schema>__<Name>`.

## Markdown

`markdown.Marshal(s)` returns one document: a Mermaid class diagram, a section per type and a table of data types. `markdown.WithClassDiagram(false)` omits the diagram, and `markdown.WithClassMembers(false)` shortens it.
