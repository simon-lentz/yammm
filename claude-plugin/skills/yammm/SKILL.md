---
name: yammm
description: >-
  YAMMM schema DSL, Go library, and CLI. ALWAYS activate when
  working with .yammm files, writing Go code that imports yammm
  packages, running yammm CLI commands, or any question about
  yammm's type system, validation, graph construction, Neo4j,
  diagnostics, or expression language -- even for quick lookups.
  Triggers on "yammm schema", "yammm validate", ".yammm file",
  "yammm API", "yammm check", "yammm invariant".
allowed-tools: Read Grep Glob Bash(yammm *)
argument-hint: "[question about yammm]"
---

# yammm

A `.yammm` schema declares types, properties, relationships and invariants. The Go library and the CLI validate data against it, save the result as a `.ys` graph snapshot, and generate Go source, Markdown and Cypher DDL. The library also builds the Neo4j queries that write a graph.

## References

Read the file for the task before you write.

| Task | File |
| ---- | ---- |
| The syntax on one page | `references/quick-reference.md` |
| Write or change a schema | `references/dsl-syntax.md`, `references/common-mistakes.md` |
| Accepted values, inheritance, narrowing | `references/type-system.md` |
| Write an invariant | `references/expressions.md` |
| Model a domain | `references/patterns.md`, `examples/modeling-patterns.md`, `examples/schema-improvements.md` |
| Run a command, write a data file | `references/cli.md` |
| Write Go code | `references/api-pipeline.md` |
| Write to Neo4j, diff it, generate files in Go | `references/adapters.md` |
| Read a diagnostic code | `references/diagnostics.md` |

`/yammm:author-schema` writes a schema from requirements, `/yammm:review-schema` reviews one, and `/yammm:setup` installs the tools.

For a detail these files lack, fetch the language specification, the Go API reference, or the page on what yammm does not do:

- `https://raw.githubusercontent.com/simon-lentz/yammm/main/docs/SPEC.md`
- `https://raw.githubusercontent.com/simon-lentz/yammm/main/docs/API.md`
- `https://raw.githubusercontent.com/simon-lentz/yammm/main/docs/SCOPE.md`

## Before You Finish

1. Run `yammm validate <schema>` and read stderr: a warning still exits 0.
2. Run `yammm fmt -w <schema>`.
3. Run `yammm check <schema> <data>` when there is data.
