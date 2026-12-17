# DSL Syntax Reference

Rules for each declaration. `quick-reference.md` shows the syntax, the built-in types and the multiplicity forms.

## Names

| Name | Form | Otherwise |
| ---- | ---- | --------- |
| Schema, quoted | ASCII letter, then letters, digits, `_` | `E_INVALID_NAME` |
| Type, data type alias | Starts with an uppercase letter, and is not a built-in type name | `E_SYNTAX` |
| Property, edge property | Starts with a lowercase letter, and is not `as`, `part`, `in`, `true`, `false` or `nil` | `E_SYNTAX` |
| Property | Not `self` | `E_INVALID_NAME` |
| Relation | UPPER_SNAKE | `E_INVALID_NAME` |
| Import alias | Starts with a letter, not reserved | `E_SYNTAX` |

- Two property names of one type may not differ only by case (`E_CASE_COLLISION`).
- A property may not share a relation's lower-case name, as `owner` and `OWNER` do (`E_PROPERTY_RELATION_COLLISION`).
- Types and aliases share one namespace (`E_DUPLICATE_TYPE`).

Reserved as import aliases: `schema`, `import`, `as`, `type`, `datatype`, `abstract`, `part`, `extends`, `includes`, `required`, `primary`, `one`, `many`, `in`, `true`, `false`, `nil`, and the built-in type names.

## File Order

`schema "name"` comes first, then imports, then declarations in any order. A file holds one schema. A comment is `//`. A `/* */` documents the declaration right after it, and is `E_SYNTAX` anywhere else.

## Imports

```yammm-snippet
import "./sibling" as sibling         // relative to this file
import "../parent/schema" as parent
import "models/core/users" as users   // from the module root
import "./defaults"                   // alias is the last segment: defaults
```

- The `.yammm` extension is optional.
- Refer to an imported type or alias as `alias.Name`, everywhere.
- The module root is the nearest ancestor directory that holds a `yammm.mod` file, else the schema's own directory. `--module-root` and `schema.WithModuleRoot` set it.
- A `yammm.mod` file holds only blank lines and `#` comments.
- A path may not leave the module root (`E_PATH_ESCAPE`) or form a cycle (`E_IMPORT_CYCLE`).
- When the last segment is a reserved word, write `as` (`E_INVALID_ALIAS`).

## Data Type Aliases

```yammm-snippet
type Email = Pattern["^[^@]+@[^@]+\\.[^@]+$"]
type Percentage = Float[0.0, 100.0]
type Emails = List<Email>[1, 5]
```

The target is a built-in type. `type B = A` over an alias `A` is `E_SYNTAX`. Only a `List` element may name an alias.

## Types

| Declaration | In data | `primary` | Target of | May declare |
| ----------- | ------- | --------- | --------- | ----------- |
| `type` | Root instance | Required, own or inherited | `-->` | All members |
| `abstract type` | Never | Optional, inherited | Nothing | All members |
| `part type` | Nested in its parent | Optional | `*->` | All but `-->` |

Give a part type in a `(many)` composition a `primary`. Without one, a child's identity is its array position, so reordering changes it.

## Properties

`name Type [primary | required] [@annotation ...]`

- Several `primary` fields form a composite key.
- `primary required` is `E_SYNTAX`.
- Key types are `String`, `UUID`, `Date` and `Timestamp`, or an alias of one.

## Relationships

```yammm-snippet
--> WORKS_AT (one) Company {
    start_date Date required
}
--> KNOWS (many) people.Person
*-> ADDRESSES (one:many) Address
```

- An association (`-->`) targets a concrete type and may hold edge properties. An edge property takes `required` or no modifier, no annotation, and any type but `List` and `Vector`.
- A composition (`*->`) targets a part type and holds no edge properties.
- A relation to a supertype does not accept an instance of a subtype.

`cli.md` shows relations in a data file.

## Annotations

They declare indexes and write-once properties for Neo4j. They never affect which data is valid, and adding one keeps existing `.ys` snapshots readable.

| Annotation | Target |
| ---------- | ------ |
| `@index` | A scalar property, not the sole primary key |
| `@@index(a, b)` | Scalar properties, key members allowed, in query order |
| `@vector(cosine)`, `@vector(euclidean)` | A `Vector[N]` with N up to 4096 |
| `@fulltext` | A `String`, `Pattern` or `Enum`, keys allowed, never a `UUID` |
| `@@fulltext(a, b)` | The same types, in order |
| `@writeOnce` | Any property but a primary key, of a type that is not a `part` |

- `@` trails the property's modifier on the same line: `foo String required @index`.
- `@@` is a member of the type body.
- `@index()` is `E_SYNTAX`.
- A subtype that re-declares a property drops its inherited annotations unless it repeats them (`W_ANNOTATION_SHADOWED`).

## Invariants

`! "message" expression`, where the expression is a boolean. `expressions.md` holds the language.

- The message is the invariant's name, and a type declares it once (`E_DUPLICATE_INVARIANT`).
- A subtype that declares an inherited message overrides that invariant.
