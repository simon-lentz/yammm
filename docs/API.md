# YAMMM Go Library API Reference

This document states what no single package states: the conventions that every package follows, how one package feeds the next, and the versioning policy. The godoc on [pkg.go.dev](https://pkg.go.dev/github.com/simon-lentz/yammm) states each function, option and field. [SPEC.md](SPEC.md) specifies the schema language.

## Error Handling Conventions

A call that can fail returns `(T, error)`, or an `error` alone when it has no value to return.

**A failure is a `*diagnostic.ResultError`.** A call that judges its input returns every Fatal and Error issue it drew as one `*diagnostic.ResultError`. Any other failure is a plain error with no diagnostic code, such as:

- an option the call does not take, or an option or a `cypher.Edition` outside its domain
- a value or a snapshot that `neo4j` refuses, such as `neo4j.ErrUnrepresentable`
- a failure of a call that draws no issues, such as `neo4j.CoerceParams`

**Warnings go to a callback, never into the error.** A call that can draw a Warning, Info or Hint takes a `WithWarnings(func(diagnostic.Issue))` option. The callback runs on the calling goroutine, once for each issue in the order found, before the call returns. Without a callback the issues are discarded.

```go
var warnings []diagnostic.Issue
s, err := schema.Load(ctx, "schema.yammm", schema.WithWarnings(func(i diagnostic.Issue) {
    warnings = append(warnings, i)
}))
if errors.Is(err, schema.E_IMPORT_CYCLE) {
    // The load saw this code among its failures.
}
if re, ok := errors.AsType[*diagnostic.ResultError](err); ok {
    for issue := range re.Result.Issues() {
        fmt.Fprintln(os.Stderr, issue.Code(), issue.Message())
    }
}
if err != nil {
    return fmt.Errorf("load schema: %w", err)
}
```

Both reads pass through any number of `%w` tags and through `errors.Join`.

**An I/O failure and a cancellation keep the error behind them.** `errors.Is` finds that error, and `Issue.Cause` returns it. So `errors.Is(err, fs.ErrNotExist)` is true when `schema.Load` finds no file at its path. A cancelled call's error matches its context's error. It also holds a Fatal `E_CONTEXT_CANCELLED`, except from `snapshot.ScanDir` and the `neo4j` calls.

**Read the error first, then the value.** A value beside an error is a partial answer, and two calls return one:

- `instance.Validator.Validate` returns one slot for each input, with a zero instance for each refused one.
- `snapshot.Stat` returns its summary when only the document's body breaks a check.

`snapshot.ScanDir` reports a file's failure in that file's `ScanEntry.Err`, and yields an error only when the scan stops.

## Conventions

- **Settings and options.** A setting that every call of a package shares is a field of a config struct, such as `cypher.Config`. The struct's zero value is the default. A setting of one call is an option, with one `Option` type for each package.
- **Option refusals.** A call refuses an option it does not take, and a value outside an option's domain, with an error that names the option and the call. An option that takes a map or a slice copies it. A nil `Option` panics in the call that applies it.
- **Programmer errors panic.** A nil context, a nil receiver and a zero `Schema` or `Snapshot` are programmer errors, unless the call's doc says otherwise. A call that takes a context panics on a nil one at entry, as `os/exec` and `net` do.
- **Collections.** An accessor over records returns an `iter.Seq` or an `iter.Seq2`. Use `slices.Collect` for a slice. An accessor over plain values returns a fresh slice. A container names its iterators `All`, `Keys` and `Values`, and an indexed one adds `Len` and `At`.
- **Lookups.** A lookup that can miss returns `(T, bool)`.
- **Text.** A type with a display form implements `fmt.Stringer`. `snapshot.TypeRef` also writes its form as JSON text, and no call reads that form back.
- **Records are handles.** A `Schema`, a `Type`, a `Snapshot` and a `ValidInstance` are handles. `==` compares the records two handles name, so a handle can key a map. `encoding/json` writes a handle as `{}`.
- **Zero handles.** The zero handle names no record, and `IsZero` reports it. An accessor of a zero `schema` record panics, except on `schema.Sources`. A zero `graph` or `instance` record answers as one that holds nothing.
- **Exports.** A package exports its whole model: every concept a consumer reads, and the language's rules over them. `internal/` holds the steps that packages share to do their work, never a fact of the public model. A helper is exported only when a consumer needs it.
- **Concurrency.** A `Schema`, a `Validator`, a `Graph` and a `Snapshot` are safe for concurrent use. An `instance.SchemaBuilder` is not.
- **Type identity.** `schema.TypeID` identifies a type, and no lookup in `graph` takes a name. Use `schema.TagForm` to write a name for output.

### Values

`instance`, `graph`, `graph/snapshot` and `neo4j` read and store a property value by one set of rules. This table follows a value through them:

| Kind | `instance` accepts | Stored, and written to `.ys` | `neo4j` sends | `gogen` type |
| ---- | ------------------ | ---------------------------- | ------------- | ------------ |
| `Integer` | a Go integer or an integer literal, in the `int64` range | `int64` | `int64` | `int64` |
| `Float` | a number that a finite `float64` holds | nearest `float64` | `float64` | `float64` |
| `Boolean` | `bool` | `bool` | `bool` | `bool` |
| `String`, `Pattern` | `string` | `string` | `string` | `string` |
| `Enum` | `string` | `string` | `string` | a named `string` type |
| `UUID` | `string` or `uuid.UUID` | lower-case hyphenated text | that text | `string` |
| `Timestamp` | RFC 3339 text or `time.Time` | RFC 3339 text with its fraction and offset | `ZONED DATETIME` at that offset | `time.Time` |
| `Date` | `2006-01-02` text or `time.Time` | `2006-01-02` text | `DATE` | a generated `Date` |
| `Vector` | a slice of numbers | a list of `float64` | `VECTOR` of 64-bit floats | `[]float64` |
| `List` | a slice | a list of stored elements | a typed slice | a slice |

- A named type over a string, a bool or a number is read as its base value.
- A `json.Number` is read by its text. A literal with a `.`, an `e` or an `E` is a float. An `Integer` refuses every float, even a whole one such as `5.0`.
- A `time.Time` at a `Date` gives the calendar day in its own location.
- A list is a slice of any element type or an `immutable.Slice`. A Go array is not a list.
- The validator refuses a pointer, nil or not, so pass the value itself. It also refuses a struct other than `time.Time`, a map at a property, and a string that is not valid UTF-8.
- **Absent is not empty.** nil, a nil slice, a nil map and a nil `immutable` container are read as a member left out. `[]any{}` is an empty list.
- Every primary-key kind stores text, so each component of a key in a `.ys` document is a string.
- A `List` whose element is a `List` or a `Vector` passes the validator and the `.ys` format. `schema/cypher` and `neo4j` refuse it, since Neo4j has no nested collection type.
- `schema/cypher` and `neo4j` also refuse a `Vector` past 4,096 numbers, the most that Neo4j stores.
- `neo4j` refuses a `Timestamp` at a UTC offset past 18 hours, which the validator accepts.

## Loading Schemas

Package `schema` loads a `.yammm` file and its imports, and gives read access to the result. `Load` reads a file, `LoadSourcesWithEntry` reads sources held in memory, and `LoadString` reads one source with no imports.

```go
s, err := schema.Load(ctx, "vehicles.yammm")
if err != nil {
    return fmt.Errorf("load schema: %w", err)
}
for sc := range s.Closure() { // s, then every schema it imports, directly or not
    for t := range sc.Types() {
        fmt.Println(schema.TagForm(s, t.ID()))
    }
}
```

The loaded `Schema` is the input of every other package. A reference through a failed import draws no error of its own.

Load a schema once and share it. A graph accepts an instance only from a validator over the same load, and two loads of one file are different schemas.

### Module root discovery

A module-style import, such as `import "lib/dep"`, resolves against the module root, and no import can leave it. The root is the first of these:

| Source of the root | `module_root_origin` |
| ------------------ | -------------------- |
| `schema.WithModuleRoot`, the `--module-root` flag, or the language server's configured root | `explicit` |
| the nearest ancestor directory that holds a `yammm.mod` file | `discovered` |
| the entry schema's own directory | `default` |

A `yammm.mod` file gives imports read access to its directory's whole subtree. A file that holds anything but blank lines and `#` comment lines fails the load with `E_LOAD_MODULE_ROOT_MALFORMED`. An explicit root reads no marker. [SPEC.md](SPEC.md#imports) states the full rule.

Discovery is part of `Load`. The `yammm` command and the language server call it, so one schema gets one root in all three. `LoadSourcesWithEntry` discovers no root. Its origin is `explicit`, `synthetic` under `schema.WithSyntheticRoot`, or `none`.

An issue about import resolution holds the root and its origin as its `module_root` and `module_root_origin` details.

### Unsaved texts and a load's sources

`schema.WithOverlay(files)` gives `Load` texts that stand in for the files at their paths, such as an editor's unsaved documents. The overlay can hold the entry, and a path in it can name no file on disk.

`schema.WithSourcesTo(&src)` stores the load's `schema.Sources`, also for a load that fails. `src.Reads` names each source the load parsed or an import resolved to, also when the import finds no file.

### Synthetic source identities

A `TypeID` holds its schema's source path, which changes with the checkout and the machine. For sources that a binary embeds, `schema.WithSyntheticRoot` gives identities that do not change, and the load reads no disk. [Go Source Generation](#go-source-generation) shows a call.

A `.ys` document names a type by schema name and type name, not by path. So it reads under a schema loaded from another directory or under another root.

## Instance Validation

Package `instance` turns Go data into validated instances. A `RawInstance` holds one `map[string]any`, keyed by property name and by relation name in lower case. The map can come from decoded JSON, from your own code, or from `instance.BuilderFor`, which checks names as you add them.

```go
v := instance.NewValidator(s)
valid, err := v.ValidateOne(ctx, "Car", instance.RawInstance{
    Properties: map[string]any{
        "vin":   "ABC123",
        "owner": map[string]any{"_target_id": "p1"}, // association OWNER to a Person
    },
})
if err != nil {
    return fmt.Errorf("validate: %w", err)
}
```

The validator judges one instance at a time: its names, values, invariants and composed children. It does not look for an association's target. The graph does that.

A data document, as `yammm check` reads it, is an object that maps each type name to an array of instances:

```json
{
  "Person": [{ "id": "p1", "name": "Alice" }],
  "Car": [{ "vin": "ABC123", "owner": { "_target_id": "p1" } }]
}
```

## Graph Construction

Package `graph` assembles validated instances. It finds duplicate keys and resolves associations, whichever end arrives first. One validator and one graph serve every goroutine.

```go
g := graph.New(s)
for _, inst := range valids {
    if err := g.Add(ctx, inst); err != nil {
        return fmt.Errorf("add: %w", err) // no instance, child or edge was added
    }
}
if err := g.Check(ctx); err != nil { // required associations with no target
    return fmt.Errorf("check: %w", err)
}
snap := g.Snapshot()
```

A `Snapshot` is immutable and sorted, and it is what `graph/snapshot` and `neo4j` read. The graph keeps no errors, so a clean `Check` does not mean that every `Add` succeeded.

An instance's address is its type and its key as a JSON array, such as `["us","12345"]`. `immutable.Key.String`, `graph.FormatKey` and `Snapshot.InstanceByKey` share that form:

```go
inst, ok := snap.InstanceByKey(typeID, graph.FormatKey("ABC123"))
```

- `Graph.AddOrMerge` takes a record that a source lists under several parents.
- `graph.NewFromSnapshot` continues a batch from a loaded snapshot.

## Snapshot Persistence

Package `graph/snapshot` writes a graph snapshot as a `.ys` document and reads it back.

```go
data, err := snapshot.Marshal(ctx, snap)
if err != nil {
    return fmt.Errorf("marshal: %w", err)
}
if err := snapshot.WriteFile("vehicles.ys", data); err != nil { // atomic
    return fmt.Errorf("write: %w", err)
}

loaded, err := snapshot.Unmarshal(ctx, data, s)
if err != nil {
    return fmt.Errorf("read: %w", err)
}
g := graph.NewFromSnapshot(loaded) // add the records still outstanding
```

**What a document proves.** A read checks the document's structure, its keys and its references. It trusts the writer for values and invariants. Pass `snapshot.WithRevalidation` to run the validator over a document that you did not write.

**Schema compatibility.** A document records its schema's `schema.StructuralHash`, a `sha256:<hex>` digest. A read under a schema with another digest fails with `E_SNAPSHOT_INCOMPATIBLE_SCHEMA`. The digest covers every rule that decides which data is valid, and no annotation, comment or path. [SPEC.md](SPEC.md#schema-identity) states its input.

To classify many files without reading their bodies, use `snapshot.ScanDir` and `Header.SchemaHashMatches`. To change a document's metadata and nothing else, use `snapshot.UpdateMetadata`.

Package `graph/snapshot/snapshottest` builds, round-trips and compares snapshots in tests.

## Diagnostics

Package `diagnostic` holds the issues that every other package reports. An `Issue` has a severity, a stable code, a message and a place: a span in a schema, a path in instance data, or both. [SPEC.md](SPEC.md#diagnostics) lists the severities and the codes. Match on codes and details, since message text can change.

A code is a Go variable of the code's own name, in the lowest package that reports it:

| Package | Codes |
| ------- | ----- |
| `diagnostic` | `E_INTERNAL` and `E_CONTEXT_CANCELLED`, which every package can report |
| `schema` | The schema, syntax and import codes |
| `instance` | The instance codes |
| `graph` | The graph codes, except `E_GRAPH_UNKNOWN_RELATION` |
| `graph/snapshot` | The snapshot codes, and `E_GRAPH_UNKNOWN_RELATION` |
| `schema/cypher`, `neo4j` | The Neo4j codes: `E_NEO4J_INVALID_REMOTE_OBJECT` is in `neo4j`, and the others are in `schema/cypher` |

A package can also report a code that a package it imports declares, as `snapshot.Unmarshal` does with `graph.E_DUPLICATE_PK`.

A `diagnostic.Renderer` writes a failure for a person or as JSON:

```go
renderer := diagnostic.NewRenderer(
    diagnostic.WithSourceProvider(s.Sources()), // source text for excerpts
    diagnostic.WithExcerpts(true),
    diagnostic.WithModuleRoot("/project"), // paths relative to this directory
)
fmt.Fprintln(os.Stderr, renderer.FormatResult(re.Result))
os.Stdout.Write(renderer.FormatResultJSON(re.Result))
```

A load that fails returns no schema. Pass `schema.WithSourcesTo(&src)` to the load, and give `src` to `WithSourceProvider`.

A load, the validation of one instance and a snapshot read each store at most 100 failures by default, and keep the most severe. `Result.DroppedCount` states how many were dropped. `errors.Is` and the counts of a `Result` cover the dropped ones too, and `Result.HasCode` does not.

To log a failure, pass the `*diagnostic.ResultError` itself to `slog`. A tagged error logs as plain text:

```go
if re, ok := errors.AsType[*diagnostic.ResultError](err); ok {
    logger.Error("load failed", slog.Any("diagnostic", re))
}
```

A `Result` logs as its counts, the count of each code and at most five messages, the most severe first. So a call that draws thousands of warnings logs one short record:

```go
warnings := diagnostic.NewCollector(100)
s, err := schema.Load(ctx, "schema.yammm", schema.WithWarnings(warnings.Collect))
if r := warnings.Result(); r.HasWarnings() {
    logger.Warn("load", slog.Any("diagnostic", r))
}
```

Package `location` defines the source identities, positions and spans that issues hold. Package `instance/path` builds and formats the paths. Package `immutable` defines the containers that instances and snapshots return.

## Neo4j DDL and Mapping

Package `schema/cypher` maps a schema to Neo4j: the label of each type, and the statements for the graph type, the constraints and the indexes. It returns Cypher text and imports no driver.

```go
c := cypher.Config{LabelPrefix: "app_"}
elements, err := c.GraphType(s, cypher.WithWarnings(onWarning)) // none on cypher.Community
if err != nil {
    return fmt.Errorf("graph type: %w", err)
}
constraints, err := c.Constraints(s)
if err != nil {
    return fmt.Errorf("constraints: %w", err)
}
indexes, err := c.Indexes(s)
if err != nil {
    return fmt.Errorf("indexes: %w", err)
}
for _, e := range elements { // in this order
    run(e.Statement)
}
for _, k := range constraints { // every constraint before any index
    run(k.Statement)
}
for _, ix := range indexes {
    run(ix.Statement)
}
```

These statements provision a new database. For one that holds a graph type or constraints, run the plan of `neo4j.Diff`.

Pass one `cypher.Config` to the DDL, the write path and the diff. Under another label setting, a write creates new nodes, and a plan changes the ends of your relationship types to the new labels.

Pass one schema that describes the whole database. A relationship type carries no schema name, so two schemas that declare one relation name share its element. When several schemas write a database, pass a schema that imports all of them.

## Neo4j Write Path and Diff

Package `neo4j` builds the queries that write a snapshot, and plans the changes that bring a database's graph type, constraints and indexes to a schema. It opens no connection. The caller runs each statement with its own driver.

```go
nodes, err := neo4j.NodeQueries(ctx, c, snap)
if err != nil {
    return fmt.Errorf("node queries: %w", err)
}
edges, err := neo4j.EdgeQueries(ctx, c, snap)
if err != nil {
    return fmt.Errorf("edge queries: %w", err)
}
for _, q := range nodes { // in this order, in one transaction
    tx.Run(ctx, q.Statement, q.Params)
}
for _, q := range edges {
    records, err := collect(tx.Run(ctx, q.Statement, q.Params)) // each from Record.AsMap()
    if err != nil {
        return fmt.Errorf("%s edges: %w", q.RelationType, err)
    }
    result, err := q.ParseResult(records)
    if err != nil {
        return fmt.Errorf("%s edges: %w", q.RelationType, err)
    }
    fmt.Println(q.RelationType, result.Written, result.Missing, result.Refused)
}
```

A write adds and updates. It deletes nothing except the composed children of the roots it writes, which it replaces. The package doc's Write Surface section states how to detect a row that matched nothing.

An edge query draws no error for an edge that it does not write, so read each result. `Missing` counts the edges with an end that is not stored. `Refused` holds the edges that would give their source a second target of a `(one)` association. The package doc's Edge Results section states how to move such a source.

`neo4j.UnresolvedEdgeQueries` writes the edges whose target is in another snapshot. Run its queries after the nodes of that snapshot. `neo4j.CardinalityQuery` returns the statement that counts the sources with more than one edge of a `(one)` association, for a database that other programs write too.

When you write your own Cypher, pass its parameters through `neo4j.CoerceParams`, keys included. A `Date` key sent as a string matches no stored `DATE`, so a `MERGE` creates a second node.

### Introspection Queries

`neo4j.ShowConstraints` and `neo4j.ShowIndexes` are Cypher text. Run them unfiltered and parse the records, since an index of any kind can block a create:

```go
constraints, err := neo4j.ParseConstraints(constraintRecords) // each from Record.AsMap()
if err != nil {
    return fmt.Errorf("parse constraints: %w", err)
}
indexes, err := neo4j.ParseIndexes(indexRecords)
if err != nil {
    return fmt.Errorf("parse indexes: %w", err)
}
```

### Diffing and Applying a Plan

```go
plan, err := neo4j.Diff(c, s, constraints, indexes, neo4j.WithWarnings(onWarning))
if err != nil {
    return fmt.Errorf("diff: %w", err)
}
gt, cs, ix := plan.GraphType, plan.Constraints, plan.Indexes
inSync := len(gt.Drift)+len(gt.Create)+len(gt.Drop) == 0 &&
    len(cs.Drift)+len(cs.Create)+len(cs.Drop) == 0 &&
    len(ix.Drift)+len(ix.Create)+len(ix.Drop)+len(ix.Unverified) == 0
for _, statements := range plan.Transactions() {
    if err := runInOneTransaction(statements); err != nil {
        return fmt.Errorf("apply: %w", err)
    }
}
```

Apply a plan whole, since each part can need a drop in another. When a transaction fails, make the plan again. The package doc's Applying a Plan section states what the data must hold first, and how to change a property's type or rename a type.

## Go Source Generation

Package `schema/gogen` generates one Go package from a schema and its imports. The output holds a struct for each type, a `Graph` struct that an instance document decodes into, and the schema's own source. It imports the standard library alone.

```go
src, err := gogen.Marshal(s, gogen.WithPackageName("model"))
```

A program that uses the package loads the embedded schema with no file:

```go
s, err := schema.LoadSourcesWithEntry(ctx,
    model.SerializedSources(), model.SerializedEntry,
    schema.WithSyntheticRoot("embedded://app"))
```

`model.SchemaHash` is the schema's structural hash, so it does not change with an annotation or a comment. A test that compares hashes cannot see all stale code. Regenerate the file and compare its bytes.

The struct of a concrete type has a `RawProperties` method, whose map the validator reads. So a program that builds its instances in Go encodes no JSON:

```go
valid, err := validator.ValidateOne(ctx, "Person", instance.RawInstance{Properties: person.RawProperties()})
```

The validator refuses the struct itself. In a hand-built map, pass a generated `Date` as its `.Time`.

`gogen.WithLabels(c.Label)` adds a constant for each Neo4j label and relationship type, such as `LabelPerson` and `RelWorksAt`. `c` is the `cypher.Config` that the graph is written with.

## Markdown Documentation Generation

Package `schema/markdown` generates one Markdown document from a schema and its imports: a Mermaid class diagram, then the types and the data types.

```go
doc, err := markdown.Marshal(s)
```

The output is deterministic and holds no path, so a committed document can be checked by regeneration.

## Formatting

`yammm fmt` and the language server write one canonical layout. No public package formats a schema.

- Indentation is a tab for each level. One space separates tokens, except inside an invariant's expression, which keeps its own spacing.
- Each declaration and each type member starts a line. One blank line follows the schema header and the last import. Runs of blank lines collapse.
- An `Enum` outside a `List`, or an `extends` clause, stands on one line when that line fits 100 columns before alignment, and otherwise one item a line. A tab counts as 4 columns, and an East Asian wide character as 2. One that holds a blank line or a comment before its last line keeps its lines.
- A long invariant on one line wraps at its top-level logical operators. One written over several lines keeps its lines.
- The names, and the trailing comments, of neighbouring properties, relationships or data types align. So do the first annotations of neighbouring properties.
- Line endings become LF, a leading byte order mark and trailing white space go, and the file ends with a newline.

The formatter changes white space, a trailing comma in a list, and a leading byte order mark. It reorders nothing, and it keeps each block comment's documentation text. The output is deterministic, and formatting it again changes nothing.

A file that does not parse is refused and left as it is. A file that parses and does not load still formats.

## Versioning Policy

Each release states its changes in a GitHub release note, written once at the tag. `docs/VERSIONING.md` at tag `v0.21.1` holds the notes of earlier releases.

### Scope

One semver tag covers seven surfaces. Each has its own rules for a version bump:

1. **Schema language**: which schemas load, and which data is valid under each, as [SPEC.md](SPEC.md) states them.
2. **Go API**: every exported name, struct field and option, its signature and its documented behavior, in each package of the module outside `internal/`. A diagnostic code, a detail key and the failure that SPEC.md gives a code are part of it.
3. **`.ys` wire format**: the documents that `snapshot.Marshal` and `snapshot.UpdateMetadata` write, and that every read call of `graph/snapshot` reads. The header states the format's own version, currently `4`.
4. **Neo4j graph**: the labels, keys, stored types, constraints and indexes that `schema/cypher` and `neo4j` give a schema under a `cypher.Config`.
5. **Generated Go**: the source that `gogen.Marshal` emits for a schema and options.
6. **Emitted Markdown**: the document that `markdown.Marshal` emits for a schema and options.
7. **Command line**: the `yammm` command's commands, operands, flags, environment variables and exit codes, the codes that it alone reports, and the documents it writes.

A change is Breaking when it needs a major release after `v1.0.0`. Each release note names its Breaking changes, before `v1.0.0` too.

### Supported versions

`go.mod` states the oldest Go version, and the package doc of `schema/cypher` states the oldest Neo4j server. A minor release can raise either, before and after `v1.0.0`. A patch release can raise only the patch number of the Go version.

The effects of such a raise are not Breaking. The release note names the raise and each effect, such as newer Unicode tables behind a `Pattern`.

### Pre-1.0 policy (current)

Go's module conventions let a `v0` release break anything. These rules are narrower.

#### Minor releases (`v0.X.0 → v0.X+1.0`)

A minor release may make these changes:

- **Additive API changes**: new exported names, options and methods, and new fields at the end of a struct. Such a change can still break a consumer that:
  - builds the struct without field names
  - compares a struct that the new field makes non-comparable
  - implements an interface that gains the method
  - depends on how a type prints or encodes, when the type gains a `String` or a `MarshalJSON` method
- **Subtractive and breaking API changes**: the removal of an exported name, or a break of its signature, name or type. All of these conditions hold:
  - No known consumer depends on what changes. Or each one that does pins an older release, and its migration is tracked as that consumer's backlog item.
  - The release note lists every removed, renamed and re-signed name.
- **Behavior changes**: an unchanged name that no longer does what its doc stated, such as a call that refuses more input or a `String` method that writes another text. The release note states the old behavior and the new one.
- **Wire-format additions**: a new optional header or instance field, written under `omitempty`, whose absence in an older reader loses no data silently. An older reader skips the field, `snapshot.UpdateMetadata` keeps a header field it does not know, and a newer reader reads a missing one as its zero value. A new `features` entry or a new top-level key is not an addition, since older readers refuse it.
- **Wire-format narrowings**: a refusal of a record that an earlier release wrote at the same version, where a read would lose the record silently. The release note names the record.
- **Wire-format version bumps**, under the next section's rules.

#### Wire-format-incompatible changes

A wire-format change that an older reader would meet with **silent data loss** must do all of this:

1. Increment the header's `version` field.
2. Rely on older readers to refuse the document whole. When it keeps the old shape, they refuse it with `E_SNAPSHOT_UNSUPPORTED_VERSION`.
3. State in the release note which older versions read the new document, and which newer versions read the older one. A release reads only the version it writes.

#### Patch releases (`v0.X.Y → v0.X.Y+1`)

A patch release may make these changes:

- Bug fixes that preserve the public API and the wire format.
- Changes to documentation, tests, internals and dependencies.
- **Additive API changes**: new exported names that leave every existing signature and documented behavior unchanged. A new field at the end of a struct qualifies on two conditions:
  - A comparable struct stays comparable.
  - The library alone constructs the type, as its doc states, or no literal without field names exists in this module or a known consumer.

A patch release never removes or renames an exported name, changes a signature, tightens documented behavior or changes the wire format. Each of those needs at least a minor release.

### Schema-language surface

#### Breaking (major post-1.0; pre-1.0 minor under the standard subtractive rules)

- A refusal of a schema that loaded, unless SPEC.md at the last tag refused it. A new reserved word is such a refusal.
- A change to which data is valid under an unchanged schema, or to the value that validation stores. A correction (below) is not one.
- A change to the structural hash of an unchanged schema. It raises `schema.StructuralHashVersion`, and each call that reads a `.ys` document's body refuses one of another hash version.

#### Additive / behavioral (minor or patch, release-noted)

- A schema that was refused now loads, through new syntax, a new data type, a new built-in function, a new annotation or a raised limit. Each is a minor release.
- A new data type reserves no name. In a schema that declares a type of that name, the declaration keeps its meaning.
- A correction that makes yammm do what SPEC.md at the last tag states. The release note names the schemas or the data that it affects. A correction that refuses what was accepted is a minor release.

#### Explicitly uncommitted

- How many issues one refused schema or value draws, beyond at least one failure.

### Neo4j-graph surface (`schema/cypher`, `neo4j`)

These rules hold for an unchanged schema and `cypher.Config`, since a database outlives the release that wrote it. For a Breaking change, the release note states how to move a database that holds the old form.

#### Breaking (major post-1.0; pre-1.0 minor under the standard subtractive rules)

- A change to a label, a relationship type or a property key.
- A change to the Neo4j type or the value that a write stores.
- A change to the form of a part node's `_composed_key`.
- A change to what a write removes, replaces or keeps.
- A refusal of a schema or a value that the last release wrote.
- An element of the graph type, a constraint or an index that is added, removed or given another rule. `yammm neo4j diff` then exits 1 for a database that was in sync.

#### Additive / behavioral (minor or patch, release-noted)

- A constraint or an index that is renamed. `neo4j.Diff` pairs by definition, so its plan for a database that holds the old name is empty.
- A new kind of constraint or index that a schema can declare. It is a minor release. `neo4j.Diff` can then list an undeclared object of that kind as a `Drop`, where it listed the object in `Excluded`.

#### Explicitly uncommitted

- The text of a statement, beyond its parameters, the columns it returns and its effect on the database.
- How a write divides its rows among queries, beyond the order that the package doc of `neo4j` states and the chunk options.

### Generated-output surface (`schema/gogen`)

Generated Go is byte-identical when all of these are unchanged: the schema and the name it is loaded under, the options, the module root, the yammm version and the Go release that builds the generator.

The module root is an input because the keys of `SerializedSources` and `SerializedEntry` are relative to it. So a `yammm.mod` committed above a schema can move those keys. A generator that passes the root explicitly sees no change.

#### Breaking (major post-1.0; pre-1.0 minor under the standard subtractive rules)

- A renamed or removed package clause or exported identifier for an unchanged schema. The identifiers are the names of structs, fields, data types, enums and their constants, `EDGE_` structs and `Graph` fields, the constants of `WithLabels`, the method `RawProperties`, and `SerializedSources`, `SerializedEntry` and `SchemaHash`.
- A change to the type mapping, the pointer rules for optional fields, the JSON tags, the `_target_` fields of `EDGE_` structs, or the map that `RawProperties` returns.
- A change to how the embedded sources load again, through `LoadSourcesWithEntry` under `WithSyntheticRoot`, or to the meaning of `SchemaHash`.

#### Additive / behavioral (minor or patch, release-noted)

- A new emitted declaration. Its name is reserved, so a schema entity that holds the name moves to another identifier, and that move is Breaking.
- Identifier rules for new inputs. An existing input keeps its identifier, so an addition to the default initialisms that renames one is Breaking.
- A byte change that renames no exported identifier and changes no semantics: unexported helpers, comment text and formatting. The release note states it, since a consumer that pins the bytes must regenerate.

#### Explicitly uncommitted

- The prose of doc comments in generated files.
- The order of declarations, beyond deterministic for one yammm version.

The golden files under `schema/gogen/testdata/` are this contract in executable form. A golden changes only in a release whose note accounts for the change under these rules.

### Emitted-Markdown surface (`schema/markdown`)

The emitted document is byte-identical when the schema, the options, the yammm version and the Go release that builds the generator are unchanged. That release's Unicode tables decide how some characters are escaped and slugged, and its `go/doc/comment` how a doc comment is written.

No path, module root or source identity reaches the document.

#### Breaking (major post-1.0; pre-1.0 minor under the standard subtractive rules)

- A change to the text or the anchor of a heading that an unchanged schema produces: the title, a schema heading, a section heading or a type's display name. A link into the document targets an anchor.
- The removal of a section, a table or a column that an unchanged schema produces.
- A change to a table's columns or their order.
- A change to how a Type or Definition cell writes a constraint, which renders as the constraint's DSL form.

#### Additive / behavioral (minor or patch, release-noted)

- New sections, rows, bullets or diagram elements for a schema feature that the document did not render.
- New options whose default leaves the output unchanged.
- A correction that makes the document state the schema as written, and moves no heading's text or anchor. One that moves either is Breaking. The release note states it, since a consumer that pins the bytes must regenerate.
- A byte change that moves no heading, anchor, column or cell rule, such as diagram layout or white space between blocks. The release note states it too.

#### Explicitly uncommitted

- Doc-comment text, which the document carries as a Go doc comment that `go/doc/comment` writes as Markdown. A heading inside it takes an anchor too.
- The sentences that the generator writes, such as badges and the Mermaid version note.
- Mermaid class ids, and the order of the diagram's lines, beyond deterministic for one yammm version.

The golden files under `schema/markdown/testdata/` are this contract in executable form. A golden changes only in a release whose note accounts for the change under these rules.

### Command-line surface (`cmd/yammm`)

A payload another surface produces, such as `gen`'s output or a saved `.ys` file, follows that surface's rules.

#### Breaking (major post-1.0; pre-1.0 minor under the standard subtractive rules)

- The removal or rename of a command, a flag, a flag's value or an environment variable, a change to a command's operands, or a changed flag default.
- A change to the exit code of an unchanged invocation, unless this policy allows the cause in a minor or a patch release.
- A change to the shape of the `--json` document, of `snapshot info --json` or of the list that `fmt -l` writes.

#### Additive / behavioral (minor or patch, release-noted)

- New commands, flags and flag values.
- A JSON report on stdout under `--json`, from a command that wrote none.
- A change to the layout that `fmt` writes. It is a minor release, unless it corrects a departure from [Formatting](#formatting).
- A refusal, with exit 2, of an invocation that did something it should not. The release note names it.
- A new warning on a schema or a data file that drew none. A clean run is silent, so the release note states it.

#### Explicitly uncommitted

- The text of a message, of help, of rendered diagnostics and of the report that `neo4j diff` writes.
- The order of issues, beyond deterministic for one yammm version.
- What `yammm lsp` offers an editor beyond diagnostics and formatting, such as completions and hovers.

The golden file `internal/cli/root/testdata/command_tree.golden` is this contract in executable form, for the commands, operands, flags and values.

### Post-1.0 policy (future)

After `v1.0.0`, yammm commits to a stricter contract.

#### Major releases (`vN.X.Y → vN+1.0.0`)

Each of these changes needs a major release:

- A change that a surface's section above calls Breaking.
- The removal of an exported name.
- A change to an exported name's signature: parameter types, return types or method set.
- A change to documented behavior that a caller can rely on. Examples are an error that becomes silent, a nil return that becomes non-nil, and a success with other side effects.
- A bump of the `.ys` wire-format version.
- A new required field or option, or any other change that makes consumers update call sites.

#### Minor releases (`vN.X.Y → vN.X+1.0`)

- A change that a surface's section above calls additive.
- New exported names.
- New options whose default is the existing behavior.
- New wire-format fields under `omitempty` that cause no silent data loss in an older reader.
- Documentation, tests and internal changes that preserve the public API.

#### Patch releases (`vN.X.Y → vN.X.Y+1`)

The pre-1.0 patch rules apply unchanged.
