---
name: review-schema
description: >-
  Reviews .yammm schema files for quality, consistency, and
  common mistakes. Use when reviewing a schema, checking for
  best practices, or asking for feedback on schema design.
allowed-tools: Read Grep Glob Bash(yammm validate *) Bash(yammm check *)
argument-hint: "[schema-file-path]"
---

# Schema Quality Review

Review the schema in `$ARGUMENTS`, or ask which one.

1. Run `yammm validate <file>`, and `yammm check <file> <data>` when there is data. Report every diagnostic on stderr. A warning still exits 0.
2. Read the schemas it imports.
3. Apply the checklist. The compiler already judges syntax, names, keys, targets and narrowing, so do not repeat those by hand.
4. Write the report.

When `yammm` is not installed, also check the schema against `${CLAUDE_PLUGIN_ROOT}/skills/yammm/references/common-mistakes.md`. Read `${CLAUDE_PLUGIN_ROOT}/skills/yammm/references/expressions.md` before you judge an invariant.

## Checklist

**Types**

- A field that always has a value is `required`, and one that can be absent is not.
- A `String`, `List` or number with a known domain has bounds, a `Pattern` or an `Enum`.
- A `Pattern` is anchored with `^` and `$` when the whole value must match.
- Fields repeated across types are in an `abstract type`.

**Relationships**

- The multiplicity fits the domain. `(many)` accepts none, `(one:many)` does not.
- A type that exists only inside another is a `part type` under a composition.
- A part type in a `(many)` composition has a `primary`. Without one, reordering changes each child's identity. Report this as a suggestion.

**Invariants**

- Related fields have a rule: date order, a status and its date, fields that come together.
- Every optional field is guarded against nil.
- No rule repeats a constraint the type already states.
- `Timestamp` values are compared only when all share one UTC offset and hold whole seconds, since they compare as text.

**Annotations**

- Each index serves a query that someone names. Ask when none is stated.
- `@@index` arguments stand in the order queries narrow.
- `@index` serves exact filters and sorting, `@fulltext` a search of content.
- `N` of a `Vector[N]` with `@vector` equals the embedding model's dimension.
- `@writeOnce` is on every creation-time field outside a `part` type, and on none that is updated.
- `W_ANNOTATION_SHADOWED` is an error in this review: a re-declared property lost its annotations.

Adding or removing an annotation never invalidates a `.ys` snapshot.

## Report

Write all four sections, with "None." in an empty one.

```md
## Schema Review: <file path>

### Errors -- Must fix
- [E1] <type or line>: <problem and fix>

### Warnings -- Likely mistakes
- [W1] <type or line>: <problem and fix>

### Suggestions -- Improvement opportunities
- [S1] <type or line>: <problem and fix>

### Summary
<Counts and one sentence on quality.>
```
