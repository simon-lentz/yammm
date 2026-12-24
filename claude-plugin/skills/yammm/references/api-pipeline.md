# Go API Pipeline Reference

Load a schema, validate instances, build a graph, then persist a snapshot. `adapters.md` covers Neo4j and the generators. `go doc github.com/simon-lentz/yammm/<package>` gives each call's contract.

## Whole Pipeline

```go
import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/schema"
)

func build(ctx context.Context, jsonData []byte) error {
	s, err := schema.Load(ctx, "inventory.yammm")
	if err != nil {
		return fmt.Errorf("load schema: %w", err)
	}

	// One array of objects per type name. UseNumber keeps 5 apart from 5.0.
	var doc map[string][]map[string]any
	dec := json.NewDecoder(bytes.NewReader(jsonData))
	dec.UseNumber()
	if err := dec.Decode(&doc); err != nil {
		return err
	}

	v := instance.NewValidator(s)
	g := graph.New(s)
	for typeName, objects := range doc {
		raws := make([]instance.RawInstance, len(objects))
		for i, props := range objects {
			raws[i] = instance.RawInstance{Properties: props}
		}
		valids, err := v.Validate(ctx, typeName, raws)
		if err != nil {
			return fmt.Errorf("validate %s: %w", typeName, err)
		}
		for _, valid := range valids {
			if err := g.Add(ctx, valid); err != nil {
				return err
			}
		}
	}

	// Check after the last Add: it reports required associations without a target.
	if err := g.Check(ctx); err != nil {
		return err
	}

	data, err := snapshot.Marshal(ctx, g.Snapshot())
	if err != nil {
		return err
	}
	return snapshot.WriteFile("inventory.ys", data)
}
```

- Build the validator and the graph from one `schema.Schema` value. `Add` panics on an instance another load validated.
- `cli.md` gives the shape of `Properties`: relation keys, `_target_` fields and nested parts.
- Schemas, validated instances and snapshots are immutable. One `Validator` and one `Graph` serve any number of goroutines.

## Errors

A call that judges its input returns its failures as one `*diagnostic.ResultError`. A code is a variable of the package that declares it, such as `schema.E_SYNTAX` or `graph.E_DUPLICATE_PK`.

```go
if errors.Is(err, instance.E_CONSTRAINT_FAIL) { /* one code */ }
if re, ok := errors.AsType[*diagnostic.ResultError](err); ok {
	for issue := range re.Result.Issues() {
		log.Println(issue.Code(), issue.Path(), issue.Span(), issue.Message())
	}
}
```

Warnings are never in the error, and are lost without a callback. Pass `WithWarnings(func(diagnostic.Issue))` from the call's package to the `schema` loads, `snapshot.Unmarshal`, `snapshot.Verify`, `cypher.Config.GraphType` and `neo4j.Diff`. The `Collect` method of a `diagnostic.NewCollector(100)` is such a callback, and `slog.Any("diagnostic", c.Result())` logs its counts, its codes and at most five messages.

## Load

| Call | Source |
| ---- | ------ |
| `schema.Load(ctx, path, opts...)` | A file and its imports |
| `schema.LoadString(ctx, text, name)` | One text, no imports |
| `schema.LoadSourcesWithEntry(ctx, sources, "main.yammm", opts...)` | A `map[string][]byte` of path to text |

`schema.WithModuleRoot(dir)` sets the root of module-style imports. For embedded sources, pass `schema.WithSyntheticRoot("embedded://app")` to `LoadSourcesWithEntry` in its place. `schema.WithOverlay(files)` gives `Load` texts that stand in for files on disk. `schema.WithSourcesTo(&src)` stores the sources of a load, also of one that fails.

Read a schema with `Name`, `Type(name)`, `Types`, `DataType(name)`, `DataTypes` and `Imports`.

## Validate

- `Validate(ctx, typeName, raws)` returns one entry per input, the zero instance where one was refused. The error holds every refusal.
- `ValidateOne(ctx, typeName, raw)` takes a single instance.
- An imported type's name is `alias.Type`.

`instance.BuilderFor` builds a `RawInstance` in code, and `Build` reports each wrong name with the line of its call. Compositions are out of its reach: write them as slices of maps.

```go
b, err := instance.BuilderFor(s, "Person")
if err != nil {
	return err
}
raw, err := b.
	Property("id", "p1").
	EdgeTo("works_at", "c1"). // one argument per key property of the target
	EdgeWith("knows", map[string]any{"since": "2026-01-31"}, "p2").
	Build()
```

## Graph

| Call | Use |
| ---- | --- |
| `Add(ctx, valid)` | Adds a root. A second instance of one key is `E_DUPLICATE_PK` |
| `AddOrMerge(ctx, valid)` | For a source that lists one record several times: adds the new associations to the first |
| `Check(ctx)` | Reports unresolved required associations, and invariants that a merge broke |
| `Snapshot()` | An immutable copy |
| `graph.NewFromSnapshot(snap)` | A graph that resumes from a snapshot |

```go
snap := g.Snapshot()
for inst := range snap.Instances() {
	name, ok := inst.Property("name")
	fmt.Println(inst.TypeName(), inst.PrimaryKey(), name, ok)
	for child := range inst.Composed("ITEMS") {
		fmt.Println(child.Properties())
	}
	for edge := range snap.EdgesFrom(inst) {
		fmt.Println(edge.Relation(), edge.Target().PrimaryKey())
	}
}
```

## Snapshot Files

| Call | Use |
| ---- | --- |
| `snapshot.Marshal(ctx, snap, opts...)` | Writes `.ys` bytes. Options: `WithMetadata(map)`, `WithCreatedAt(t)`, `WithIndent("  ")` |
| `snapshot.WriteFile(path, data)` | Replaces a file atomically |
| `snapshot.Unmarshal(ctx, data, s, opts...)` | Reads a snapshot under its schema |
| `snapshot.Verify(ctx, data, s, opts...)` | Checks one without building it |
| `snapshot.Stat(ctx, data)` | Counts and header, no schema needed |
| `snapshot.ReadHeader(ctx, r)` | The header alone |
| `snapshot.ScanDir(ctx, dir)` | Iterates the headers of a directory. Read each `ScanEntry.Err` |
| `snapshot.UpdateMetadata(ctx, data, func(meta map[string]string) error { … })` | Edits the metadata in place. An error from the function ends the call |

`WithIntegrityCheck(false)` accepts edited bytes, and `WithRevalidation(severity)` validates the instances again.

In tests, `graph/snapshot/snapshottest` offers `BuildSnapshot`, `AssertRoundTrip`, `AssertDeterministic` and `DiffSnapshots`.
