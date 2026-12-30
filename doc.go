// Package yammm provides schema definition and instance validation for Go applications.
//
// Schemas are written in a small DSL (.yammm files), which docs/SPEC.md defines, and validate Go data at runtime.
// Validated instances assemble into a graph that is checked and persisted.
//
// # Package Structure
//
// Foundation:
//
//   - [github.com/simon-lentz/yammm/location]: Source identities, positions and spans
//   - [github.com/simon-lentz/yammm/instance/path]: Instance path formatting
//   - [github.com/simon-lentz/yammm/diagnostic]: Structured diagnostics with stable error codes
//   - [github.com/simon-lentz/yammm/immutable]: Immutable collection primitives
//
// Primary API — the load, validate, assemble, persist pipeline:
//
//   - [github.com/simon-lentz/yammm/schema]: Type system, constraints, annotations, and schema loading
//   - [github.com/simon-lentz/yammm/instance]: Instance validation and constraint checking
//   - [github.com/simon-lentz/yammm/graph]: Instance graph construction and integrity checking
//   - [github.com/simon-lentz/yammm/graph/snapshot]: Graph snapshot persistence in the .ys format
//
// Generators — an artifact from a schema:
//
//   - [github.com/simon-lentz/yammm/schema/cypher]: Neo4j graph type, constraint and index DDL, and the storage mapping it shares with neo4j
//   - [github.com/simon-lentz/yammm/schema/gogen]: Go source generation from a schema
//   - [github.com/simon-lentz/yammm/schema/markdown]: Markdown + Mermaid documentation generation from a schema
//
// The Neo4j write path — a graph's data in Neo4j's form, and the drift diff:
//
//   - [github.com/simon-lentz/yammm/neo4j]: Cypher write queries, parameter coercion, introspection, and the diff of the graph type, constraints and indexes
//
// The formatter and the language server are internal packages. Their surfaces
// are the yammm CLI's fmt and lsp commands.
//
// Test helpers: [github.com/simon-lentz/yammm/graph/snapshot/snapshottest] builds
// snapshot fixtures.
//
// # Entry Points
//
// Schema loading:
//
//	s, err := schema.Load(ctx, "path/to/schema.yammm", schema.WithWarnings(func(w diagnostic.Issue) {
//	    // Each warning, as the load finds it
//	}))
//	if re, ok := errors.AsType[*diagnostic.ResultError](err); ok {
//	    // Schema compilation errors; re.Result.HasFatal() reports an I/O failure,
//	    // a path the load cannot begin from, a cancellation, a header that does
//	    // not parse, or an internal fault
//	} else if err != nil {
//	    // An option the load does not take
//	}
//
// Instance validation:
//
//	validator := instance.NewValidator(s)
//	valids, err := validator.Validate(ctx, "Person", records)
//	if err != nil {
//	    // Validation failures (type mismatch, missing required, etc.); a batch
//	    // that ran still returns one entry per raw instance
//	}
//	// valids holds the validated instances (the zero instance where one was refused)
//
// Graph construction:
//
//	g := graph.New(s)
//	for _, inst := range valids {
//	    if inst.IsZero() {
//	        continue
//	    }
//	    if err := g.Add(ctx, inst); err != nil {
//	        // Diagnostic issues (duplicate PK, etc.); errors.Is(err, graph.E_DUPLICATE_PK)
//	    }
//	}
//	if err := g.Check(ctx); err != nil {
//	    // An unresolved required association, or a cancellation
//	}
package yammm
