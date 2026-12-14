# Diagnostics Reference

Every diagnostic code with its cause, and the fix where the cause does not give it. `common-mistakes.md` shows the frequent ones as wrong and right forms. `api-pipeline.md` reads a diagnostic in Go, `cli.md` gives the exit codes.

## Reading a Report

- A warning never stops a command or a call. Read the severity, not the prefix of the code.
- Fix an import failure or a schema-name error first. The errors behind it are not reported until then.
- The first declaration of a name stands, and each later one draws the duplicate error.
- A load reports at most 100 errors, and so does the validation of one instance. The report says how many it dropped.

## Syntax and Import

| Code | Cause and fix |
| ---- | ------------- |
| `E_SYNTAX` | The text does not parse |
| `E_IMPORT_RESOLVE` | No file at the import path. Check the module root |
| `E_IMPORT_CYCLE` | Schemas import each other. Move the shared types to a third schema |
| `E_INVALID_ALIAS` | The alias taken from the path is a reserved word. Add `as name` |
| `E_PATH_ESCAPE` | The path leaves the module root, or meets an absolute symbolic link. Set a higher root, or make the link relative |
| `E_IMPORT_NOT_ALLOWED` | `schema.LoadString` takes no imports. Use `LoadSourcesWithEntry` |
| `E_DUPLICATE_IMPORT` | One schema imported twice, or one alias used twice |
| `E_IMPORT_ALIAS_COLLISION` | An alias equals a local type's name |
| `E_UPSTREAM_FAIL` | The imported schema has errors of its own |

## Schema

| Code | Cause and fix |
| ---- | ------------- |
| `E_LOAD_IO_FAILURE` | A schema file or the module root cannot be read |
| `E_LOAD_SOURCE_TOO_LARGE` | A schema file over 16 MiB |
| `E_LOAD_MODULE_ROOT_MALFORMED` | `yammm.mod` holds more than blank lines and comments, or is no regular file |
| `E_DUPLICATE_SCHEMA` | Two schemas of one load have one name |
| `E_DUPLICATE_TYPE` | Two types or aliases of one name |
| `E_DUPLICATE_PROPERTY` | A property, or an edge property, declared twice |
| `E_DUPLICATE_RELATION` | A relation declared twice |
| `E_DUPLICATE_INVARIANT` | One message on two invariants of a type |
| `E_INVALID_NAME` | A schema or relation name of the wrong form, a property named `self`, or an invariant that reads a relation in another case |
| `E_CASE_COLLISION` | Two property names that differ only by case |
| `E_PROPERTY_RELATION_COLLISION` | A property and a relation with one lower-case name, as `owner` and `OWNER` |
| `E_UNKNOWN_TYPE` | No such type or alias. Qualify an imported one: `alias.Name` |
| `E_UNKNOWN_PROPERTY` | An invariant reads a property the type does not declare |
| `E_NO_PRIMARY_KEY` | A concrete type without a `primary` field |
| `E_INVALID_PRIMARY_KEY_TYPE` | A key that is not a `String`, `UUID`, `Date` or `Timestamp` |
| `E_INVALID_CONSTRAINT` | Inverted bounds, a one-value `Enum`, a regex that does not compile. As a warning: the `-` in `[-_, 5]` has no effect |
| `E_INVALID_ASSOCIATION_TARGET` | An association to an abstract or part type, or one that a part type declares or inherits |
| `E_INVALID_COMPOSITION_TARGET` | A composition of a type that is not a `part type` |
| `E_INVALID_EDGE_PROPERTY_TYPE` | A `List` or `Vector` edge property |
| `E_COMPOSITION_CYCLE` | A cycle of required compositions. Make one link optional |
| `E_INHERIT_CYCLE` | A type extends itself through others |
| `E_INVALID_SUPERTYPE` | A supertype is neither abstract nor of the subtype's kind |
| `E_PROPERTY_CONFLICT` | A re-declaration does not narrow the inherited property, or two supertypes disagree |
| `E_RELATION_COLLISION` | An inherited relation differs from another of the same name |
| `E_INVARIANT_CONFLICT` | Two supertypes give one message different expressions. Declare that message on the subtype |
| `E_INVALID_INVARIANT` | The expression has the wrong types, an unknown function or variable, or is no boolean |

## Annotations

| Code | Cause and fix |
| ---- | ------------- |
| `E_UNKNOWN_ANNOTATION` | No annotation of that name |
| `E_INVALID_ANNOTATION` | Wrong arguments, `@` for `@@`, an annotation on its own line, a duplicate, or supertypes that disagree |
| `E_UNKNOWN_ANNOTATION_TARGET` | An argument names no property of the type |
| `E_INVALID_ANNOTATION_TARGET` | The property cannot carry it, as `@index` on a list or on the sole primary key |
| `W_ANNOTATION_SHADOWED` | A re-declared property dropped its inherited annotations. Repeat them |

## Instance Data

| Code | Cause and fix |
| ---- | ------------- |
| `E_DATA_PARSE` | The file is not one JSON object of type names and arrays of objects, repeats a key, or is not valid UTF-8 |
| `E_INVALID_TYPE_TAG` | A top-level key has not the form of a type name |
| `E_INSTANCE_TYPE_NOT_FOUND` | No such type. Write an imported one as `alias.Type` |
| `E_ABSTRACT_TYPE` | Data for an abstract type |
| `E_PART_TYPE_DIRECT` | Top-level data for a part type. Nest it in its parent |
| `E_UNKNOWN_FIELD` | No such property or relation. Names match exactly, and a relation's key is lower case |
| `E_MISSING_REQUIRED` | A required property is absent or null |
| `E_TYPE_MISMATCH` | A value of the wrong type, as `5.0` at an `Integer` |
| `E_CONSTRAINT_FAIL` | A value outside its bounds, enum, pattern or format |
| `E_INVARIANT_FAIL` | An invariant is false. Guard optional fields against nil |
| `E_EVAL_ERROR` | An invariant could not be evaluated, most often on nil |
| `E_EDGE_SHAPE_MISMATCH` | An object where the relation takes an array, or the reverse |
| `E_MISSING_FK_TARGET` | An edge object without its `_target_` fields |
| `E_PARTIAL_COMPOSITE_FK` | An edge object with only some of the target's key fields |
| `E_UNKNOWN_EDGE_FIELD` | No such edge property or `_target_` field |
| `E_DUPLICATE_EDGE` | A `(many)` association names one target twice |
| `E_UNRESOLVED_REQUIRED_COMPOSITION` | A required composition is absent or empty |
| `E_DUPLICATE_COMPOSED_PK` | Two children with one key, or several children in a `(one)` composition |
| `E_COMPOSITION_DEPTH_EXCEEDED` | Parts nested deeper than 32 |

## Graph

| Code | Cause and fix |
| ---- | ------------- |
| `E_DUPLICATE_PK` | Two instances of one type and key. `Graph.AddOrMerge` merges the associations of a repeated record |
| `E_UNRESOLVED_REQUIRED` | A required association is absent, or its target is not in the graph |
| `E_GRAPH_CARDINALITY` | A merge gives a `(one)` association a second target |
| `E_GRAPH_MISSING_PK`, `E_GRAPH_INVALID_COMPOSITION` | A part added to the graph as a root. Add its parent |
| `E_GRAPH_UNKNOWN_RELATION` | A `.ys` file holds an association the type does not declare |

## Snapshot

When a document is refused, save the snapshot again from its source data, unless the table gives another fix.

| Code | Cause and fix |
| ---- | ------------- |
| `E_SNAPSHOT_INCOMPATIBLE_SCHEMA` | The schema changed after the snapshot was saved |
| `E_SNAPSHOT_INTEGRITY_MISMATCH` | The file was edited. `--skip-integrity-check` or `WithIntegrityCheck(false)` skips the check |
| `E_SNAPSHOT_IO` | The file or directory cannot be read |
| `E_SNAPSHOT_UNSUPPORTED_VERSION`, `E_SNAPSHOT_UNSUPPORTED_FEATURE`, `E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM` | Another yammm version wrote the file |
| `E_SNAPSHOT_MALFORMED` | Not a `.ys` document, or a broken structural rule |
| `E_SNAPSHOT_UNKNOWN_TYPE` | A type the schema does not declare |
| `E_SNAPSHOT_TYPE_MISMATCH` | An instance whose type contradicts its place |
| `E_SNAPSHOT_DANGLING_REFERENCE` | An edge or record names no instance |
| `E_SNAPSHOT_INVALID_ROOT` | A root of an abstract, part or keyless type |
| `E_SNAPSHOT_INVALID_COMPOSED` | A child with edges, or under no composition of its parent |
| `E_SNAPSHOT_COMPOSED_ON_DUPLICATE`, `E_SNAPSHOT_EDGES_ON_DUPLICATE` | A duplicate record with children or edges |
| `E_SNAPSHOT_DEPTH_EXCEEDED` | Parts nested deeper than 32 |
| `W_SNAPSHOT_UNRESOLVED_REQUIRED` | Revalidation found an unresolved required association |
| `W_SNAPSHOT_PATH_EXTENSION` | The output name does not end in `.ys`, so a directory scan misses it |

## Neo4j

| Code | Cause and fix |
| ---- | ------------- |
| `E_NEO4J_INVALID_IDENTIFIER` | The prefix, separator or schema name breaks the label rule of `adapters.md` |
| `E_NEO4J_UNSUPPORTED_TYPE` | A list of lists or of vectors. Model the inner list as a part type |
| `E_NEO4J_UNKNOWN_PROPERTY`, `E_NEO4J_INVALID_INDEX_TARGET` | A bad index annotation. A loaded schema never draws them |
| `E_NEO4J_INVALID_REMOTE_OBJECT` | A `SHOW` row the diff cannot read. Pass every row of `neo4j.ShowConstraints` and `neo4j.ShowIndexes` |
| `W_NEO4J_EDITION_CONSTRAINT_OMITTED` | Community holds only UNIQUE, so the other constraints were left out |
| `W_NEO4J_NODE_KEY_UNSUPPORTED` | Node keys need Enterprise, so UNIQUE was written |
| `W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED` | Two relations share a name and only one requires the property |

## General

| Code | Cause and fix |
| ---- | ------------- |
| `E_COMMAND_FAILED` | A CLI failure that is no other diagnostic, in a `--json` document. Its `exit_code` detail is the exit code |
| `E_CONTEXT_CANCELLED` | The context was cancelled |
| `E_INTERNAL` | A yammm defect. Report it |
