# YAMMM

[![Go Reference](https://pkg.go.dev/badge/github.com/simon-lentz/yammm.svg)](https://pkg.go.dev/github.com/simon-lentz/yammm)
[![Go Version](https://img.shields.io/badge/go-1.26.10+-blue.svg)](https://go.dev/)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

YAMMM is a Go library for defining schemas in a small DSL (`.yammm` files) and validating Go data against them at runtime. It provides post-validation services including graph traversal and integrity checking.

> **About the name** — YAMMM stands for *Yet Another Meta-Meta Model*, in the modeling-stack sense: your data is the model, the schema that describes it is the metamodel, and the language schemas are written in sits one tier above that. The third *m* is not a typo.

## Features

- **Schema DSL**: Define types, properties, relationships, and constraints in `.yammm` files
- **Runtime validation**: Validate Go maps against compiled schemas, and JSON data files with `yammm check`
- **Relationship modeling**: Associations (references) and compositions (ownership) with multiplicity
- **Invariants**: Boolean constraint expressions evaluated at validation time
- **Schema annotations**: Declare validated `@index` / `@@index` / `@vector` / `@fulltext` / `@@fulltext` metadata that generators turn into store DDL, and `@writeOnce` properties that the Neo4j write path sets once
- **Graph construction**: Build in-memory graphs from validated instances and check their integrity
- **Graph persistence**: Save, load, verify, inspect, and edit-metadata-in-place graph snapshots (`.ys` format)
- **Batch assembly**: Validate and add from many workers through one validator and one graph, merging a record listed under several parents, and resume a batch from a prior snapshot
- **Structured diagnostics**: Stable error codes with source location tracking
- **Cross-schema imports**: Modular schemas with sandboxed path resolution
- **Go code generation**: Generate Go structs from schemas with `yammm gen --to go`
- **Markdown documentation generation**: Render a schema as a Markdown reference document with a Mermaid class diagram via `yammm gen --to md`
- **CLI tool**: `yammm` binary for validation, formatting, data checking, snapshot management, generation, Neo4j DDL, and a diff against a live Neo4j database

## Installation

```bash
go get github.com/simon-lentz/yammm
```

Requires Go 1.26.10 or later.

## Quick Start

### Define a Schema

Create a file `vehicles.yammm`:

```yammm-schema
schema "Vehicles"

type Person {
    id UUID primary
    name String[1, 100] required
    age Integer[0, 150]
}

type Car {
    vin String primary
    model String required
    year Integer[1900, 2100] required

    --> OWNER (one) Person
}
```

### Load and Validate

```go
package main

import (
    "context"
    "fmt"
    "log"
    "os"

    "github.com/simon-lentz/yammm/diag"
    "github.com/simon-lentz/yammm/graph"
    "github.com/simon-lentz/yammm/instance"
    "github.com/simon-lentz/yammm/schema"
    "github.com/simon-lentz/yammm/snapshot"
)

func main() {
    ctx := context.Background()

    // Load schema from file; warnings go to the callback, never into err
    s, err := schema.Load(ctx, "vehicles.yammm", schema.WithWarnings(func(w diag.Issue) {
        log.Println("schema warning:", w.Message())
    }))
    if err != nil {
        log.Fatal("load schema: ", err)
    }

    // Create validator and graph
    validator := instance.NewValidator(s)
    g := graph.New(s)

    // Validate a person instance
    personRaw := instance.RawInstance{
        Properties: map[string]any{
            "id":   "550e8400-e29b-41d4-a716-446655440000",
            "name": "Alice",
            "age":  int64(30),
        },
    }

    person, err := validator.ValidateOne(ctx, "Person", personRaw)
    if err != nil {
        log.Fatal("validate: ", err)
    }

    // Add to graph
    if err := g.Add(ctx, person); err != nil {
        log.Fatal("add: ", err)
    }

    // Check graph integrity
    fmt.Println("Graph complete:", g.Check(ctx) == nil)

    // Save graph snapshot to .ys file
    snap := g.Snapshot()
    data, err := snapshot.Marshal(ctx, snap)
    if err != nil {
        log.Fatal("marshal: ", err)
    }
    if err := os.WriteFile("vehicles.ys", data, 0o644); err != nil {
        log.Fatal("write error:", err)
    }
    fmt.Println("Snapshot saved to vehicles.ys")
}
```

### Assemble Batches

One validator and one graph serve every worker, since both are safe for concurrent use. Each call returns its own error. At the end of the batch, wait for the workers, then check the graph and take its snapshot:

```go
v := instance.NewValidator(s)
g := graph.New(s)

for i, rec := range records { // rec is an instance.RawInstance
    valid, err := v.ValidateOne(ctx, "Person", rec)
    if err != nil {
        log.Fatalf("record %d: validate: %v", i, err)
    }
    if err := g.Add(ctx, valid); err != nil {
        log.Fatalf("record %d: add: %v", i, err)
    }
}

if err := g.Check(ctx); err != nil {
    log.Fatal("batch failed: ", err)
}
data, err := snapshot.Marshal(ctx, g.Snapshot())
```

`graph.Graph.AddOrMerge` takes a record that a source lists under several parents, `graph.NewFromSnapshot` resumes a batch from a saved snapshot, and `snapshot.UpdateMetadata` edits a snapshot's metadata in place.

### Build Instances Programmatically

`instance.BuilderFor` returns a builder for one type that enforces the schema's shape. `Build` reports each fault as a coded issue that names the call site:

```go
b, err := instance.BuilderFor(s, "Car")
if err != nil {
    log.Fatal(err)
}
raw, err := b.
    Property("vin", "1HGCM82633A004352").
    Property("model", "Accord").
    Property("year", int64(2003)).
    EdgeTo("OWNER", "550e8400-e29b-41d4-a716-446655440000").
    Build()
```

## Architecture

The module's packages, by role:

```text
Primary API              : schema, instance, graph, snapshot
Foundation               : location, instance/path, diag, immutable
Neo4j write path         : neo4j
Generator                : schema/cypher, schema/gogen, schema/markdown
CLI                      : cmd/yammm, cmd/yammm-lsp
Test helpers             : snapshot/snapshottest
Internal                 : internal/* (no compatibility guarantees), the formatter and the language server among them
```

### Key Packages

| Package | Purpose |
| ------- | ------- |
| `schema` | Type system, constraints, and schema loading |
| `instance` | Instance validation and constraint checking |
| `graph` | Instance graph construction and integrity checking |
| `snapshot` | Graph persistence as `.ys` files; its package doc lists what it does |
| `diag` | Structured diagnostics with stable error codes |
| `location` | Source identities, positions and spans |
| `instance/path` | Paths into instance data, as issues hold them |
| `immutable` | Immutable data structures for validated output |
| `schema/cypher` | The Neo4j mapping of a schema: labels, constraint and index DDL |
| `neo4j` | Neo4j write queries, parameter coercion, introspection and the drift diff |
| `schema/gogen` | Go source generation from a schema; its package doc lists what it emits |
| `schema/markdown` | Markdown + Mermaid documentation generation from a schema |
| `snapshot/snapshottest` | Snapshot fixtures for tests |

### Entry Point Pattern

A call that can fail returns `(T, error)`, or an `error` alone when it has no value.

- A call that judges its input returns its failures as one `*diag.ResultError`. Read it with `errors.AsType[*diag.ResultError](err)`, and test it by code with `errors.Is(err, diag.E_IMPORT_CYCLE)`.
- A warning is never in the error. A call that can draw one takes a `WithWarnings(func(diag.Issue))` option.

[docs/API.md](docs/API.md#error-handling-conventions) states the conventions in full.

## Schema Language

### Types and Properties

```yammm
type Person {
    id UUID primary              // primary key (implicitly required)
    name String[1, 100] required // required with length constraint
    email String                 // optional
    age Integer[0, 150]          // optional with bounds
}
```

### Relationships

Associations reference independent entities:

```yammm
type Person {
    id UUID primary              // primary key (implicitly required)
    name String[1, 100] required // required with length constraint
    email String                 // optional
    age Integer[0, 150]          // optional with bounds
}

type Car {
    vin String primary
    owner_name String required
    mechanic_name List<String>

    --> OWNER (one) Person              // required, single
    --> MECHANICS (many) Person         // optional, multiple
}
```

Compositions embed owned entities:

```yammm
part type Wheel {
    position Enum["FL", "FR", "RL", "RR"] required
}

type Car {
    vin String primary
    *-> WHEELS (one:many) Wheel         // required, at least one
}
```

### Invariants

Invariants are constraint expressions evaluated at validation time:

```yammm
type Person {
    id UUID primary
    name String required
    startDate Date required
    endDate Date required

    ! "end date must be after start date" endDate > startDate
    ! "name cannot be empty" name -> Len > 0
}
```

### Annotations

Annotations attach validated, store-agnostic metadata for the generators and the write path to read: `schema/cypher` turns the index annotations into DDL, and `neo4j` splits a write on `@writeOnce`. They do not change which instance data is valid, and they are excluded from the structural hash, so adding one never invalidates a persisted snapshot.

```yammm
type Document {
    content_hash String      primary
    state        String      @index
    title        String      @fulltext
    published_on Date
    embedding    Vector[768] @vector(cosine)
    first_seen   Timestamp   @writeOnce

    @@index(state, published_on)
    @@fulltext(title, state)
}
```

| Annotation | Placement | Meaning |
| ---------- | --------- | ------- |
| `@index` | property | Single-property range index on a scalar |
| `@@index(a, b, …)` | type | Composite range index; argument order is significant |
| `@vector(cosine\|euclidean)` | property | ANN vector index on a `Vector[N]` property |
| `@fulltext` | property | Single-property fulltext index on a text property (`String`, `Pattern`, `Enum`) |
| `@@fulltext(a, b, …)` | type | Fulltext index scored across the referenced text properties |
| `@writeOnce` | property | Set on node creation, never rewritten |

`yammm gen --to cypher <schema>` emits the constraint and index DDL; `yammm neo4j diff` compares it against a live database. See [SPEC.md](docs/SPEC.md#annotations) for eligibility rules and diagnostics.

### Data Types

| Type | Description |
| ---- | ----------- |
| `Integer[min, max]` | Signed integer with optional bounds |
| `Float[min, max]` | Floating-point with optional bounds |
| `Boolean` | True/false |
| `String[minLen, maxLen]` | UTF-8 string with optional length bounds |
| `Enum["a", "b", ...]` | Fixed set of string values |
| `Pattern["regex"]` | String matching a regular expression |
| `Timestamp` | Date-time in RFC 3339 |
| `Date` | Date without time component |
| `UUID` | Universally unique identifier |
| `Vector[dimensions]` | Fixed-dimension numeric vector |
| `List<T>[min, max]` | Ordered collection of typed values with optional length bounds |

Use `_` for unbounded limits: `Integer[0, _]` means non-negative.

### Imports

```yammm
schema "Main"

import "./common" as common

type Product {
    id UUID primary
    color common.Color required
}
```

## Diagnostics

The `diag` package provides structured diagnostics with stable error codes:

```go
if re, ok := errors.AsType[*diag.ResultError](err); ok {
    for issue := range re.Result.Issues() {
        fmt.Printf("[%s] %s: %s\n", issue.Severity(), issue.Code(), issue.Message())
    }
}
```

Diagnostic codes are stable identifiers for programmatic matching such as `E_TYPE_MISMATCH`, `E_MISSING_REQUIRED` and `E_INVARIANT_FAIL`.

## CLI

The `yammm` binary ([`cmd/yammm/`](cmd/yammm/)) provides commands for working with schemas and data:

```bash
yammm validate <schema>                                  # validate a schema, report diagnostics
yammm fmt [-l] [-w] <schema>...                          # canonical formatting (stdout; -l lists files that differ, -w rewrites)
yammm check <schema> <data...>                           # validate JSON data files, read as one document
yammm gen --to go <schema>                               # generate Go source from a schema
yammm gen --to md <schema>                               # generate Markdown docs with a Mermaid class diagram
yammm gen --to cypher <schema>                           # generate one Neo4j script: constraints, then indexes
yammm snapshot save <schema> <data...> -o <file.ys>      # build graph, persist
yammm snapshot save <schema> <data...> --into <file.ys>  # merge into an existing snapshot
yammm snapshot info <file.ys>                            # metadata + stats
yammm snapshot verify <schema> <file.ys>                 # schema-compatibility check
yammm snapshot update-metadata --set k=v <file.ys>       # rewrite metadata keys in place (--set/--unset)
yammm neo4j diff <schema>                                # compare schema constraints and indexes against a live database
```

Diagnostics go to **stderr**, at every severity, and stdout holds a command's own output. `yammm snapshot info --dir` reports each file's errors in that output. `yammm validate` exits `0` for a schema that draws only warnings.

## IDE Support

The `yammm-lsp` binary ([`cmd/yammm-lsp/`](cmd/yammm-lsp/)) is a Language Server Protocol server for YAMMM schema files, built from the internal package [`internal/lsp/`](internal/lsp/):

- Real-time diagnostics (parse errors, semantic errors, import issues)
- Go-to-definition for types, data types, and imports
- Hover information with documentation, constraints, and annotations
- Completion for keywords, types, snippets, and annotations (names and arguments, sourced from the annotations yammm defines)
- Document symbols for outline and breadcrumbs
- Formatting with canonical style

Install the [VS Code extension](https://marketplace.visualstudio.com/items?itemName=simon-lentz.yammm) or build the LSP binary from source with `make build`.

## Documentation

- **[Go Reference](https://pkg.go.dev/github.com/simon-lentz/yammm)**: API documentation on pkg.go.dev
- **[Language Specification](docs/SPEC.md)**: DSL reference — grammar, types, expressions, constraints, and diagnostic codes
- **[Library API Reference](docs/API.md)**: Go library reference and versioning policy

## License

This project is licensed under the MIT License - see the [LICENSE](LICENSE) file for details.
