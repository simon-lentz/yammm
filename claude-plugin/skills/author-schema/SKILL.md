---
name: author-schema
description: >-
  Designs and writes .yammm schema files from requirements.
  Use when creating a new schema, designing a data model in
  yammm, or scaffolding types and relationships from data
  descriptions.
allowed-tools: Read Write Edit Grep Glob Bash(yammm *)
argument-hint: "[description of what to model]"
---

# Schema Authoring

Write a `.yammm` schema from the description in `$ARGUMENTS`, or ask for one.

1. **Understand.** Find the entities, their identifying fields, which fields can be absent, and how many of each relation there are. Ask when the description leaves one open.
2. **Read** `${CLAUDE_PLUGIN_ROOT}/skills/yammm/references/quick-reference.md` and `${CLAUDE_PLUGIN_ROOT}/skills/yammm/references/dsl-syntax.md`. Read `${CLAUDE_PLUGIN_ROOT}/skills/yammm/references/expressions.md` for invariants and `${CLAUDE_PLUGIN_ROOT}/skills/yammm/references/patterns.md` for modeling.
3. **Write** the file where the user wants it, or propose a path.
4. **Verify.** Run `yammm validate <file>` and fix every error and warning on stderr. A warning still exits 0. Then run `yammm fmt -w <file>`.

## Choices

- **Key**: the domain's own stable identifier, else a `UUID`.
- **Optional or `required`**: `required` only when an absent value is never valid.
- **Bounds**: bound each `String` and `List` whose limit the domain gives. Name a repeated type with an alias.
- **Association or composition**: a composition when the child has no life outside its parent, else an association.
- **Shared fields**: an `abstract type`.
- **Invariants**: one for each rule across fields. Guard every optional field against nil.
- **Annotations**: only for a stated need, since each index costs writes.
  - `@index` for a property that queries filter or sort on, `@@index(a, b)` in the order they narrow.
  - `@fulltext` for text that users search by content.
  - `@vector(cosine)` or `@vector(euclidean)` for embeddings. Match `Vector[N]` to the embedding model.
  - `@writeOnce` for a value set at creation, as `created_at`.
