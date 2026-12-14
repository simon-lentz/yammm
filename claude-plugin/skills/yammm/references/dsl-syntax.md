# DSL Syntax Reference

Full grammar reference for `.yammm` schema files. For a compact overview, see `quick-reference.md`.

---

## Schema Declaration

Every `.yammm` file begins with a schema declaration:

```yammm-snippet
schema "inventory"
```

The name is a quoted identifier: an ASCII letter, then ASCII letters, digits and underscores (`E_INVALID_NAME` otherwise). One schema per file.

---

## Imports

```yammm-snippet
import "./sibling_schema" as sibling       // relative path, explicit alias
import "../parent/schema" as parent        // relative path (up)
import "models/core/users" as users        // module path (from module root)
import "./defaults"                        // alias auto-derived as "defaults"
```

### Rules

- The `as alias` clause is optional. When omitted, the alias is auto-derived from the last path segment of the import path; a path the import-path rule refuses derives none and draws `E_IMPORT_RESOLVE`, and a reference through the alias it would derive is skipped silently when it names a file: one that names no file (an empty path, one ending in `/`, or one whose last segment is `.` or `..`, such as `./a/..`), and one holding a backslash, a control character or any of `: * ? " < > |`, or one where an element of the file it names (the path with `.yammm` added) ends in `.` or a space, or is a Windows device name before its first `.`, less trailing spaces.
- Aliases must start with a letter (a-z, A-Z).
- Reserved keywords cannot be used as aliases: `schema`, `import`, `as`, `type`, `datatype`, `abstract`, `part`, `extends`, `includes`, `required`, `primary`, `one`, `many`, `in`. The literals `true`, `false`, and `nil` are also reserved. Built-in type names (`Integer`, `Float`, `Boolean`, `String`, `Enum`, `Pattern`, `Timestamp`, `Date`, `UUID`, `Vector`, `List`) are reserved too. The lexer reads every keyword as a plain word: the grammar refuses a written alias that spells one (`E_SYNTAX`), and a derived alias that spells one draws `E_INVALID_ALIAS`. Either import declares no alias, written or derived, and its file is still loaded and judged.
- Circular imports are detected and rejected.
- Paths are sandboxed and cannot escape the module root.
- The module root is the directory holding the nearest `yammm.mod` marker above the schema, unless the caller supplies one explicitly; failing both, it is the schema's own directory.
- The `.yammm` extension is optional and appended if absent.
- Imported types and aliases must be qualified: `alias.TypeName`, `alias.MoneyType`.

---

## Custom Data Type Aliases

```yammm-snippet
type Email = Pattern["^[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\\.[a-zA-Z]{2,}$"]
type Percentage = Float[0.0, 100.0]
type PositiveInt = Integer[1, _]
type Tags = List<String[1, 50]>
```

- Declared with uppercase names using `type Name = BuiltInType`.
- Aliases preserve the declared case (not lowercased internally).
- An alias target must be a built-in, so `type B = A` over an alias `A` draws `E_SYNTAX`. A `List` target can name another alias as its element.
- Cycles through `List` elements are detected and rejected during schema completion.
- Imported aliases require qualification: `common.Money`.

---

## Type Definitions

### Concrete Types

```yammm-snippet
type Product {
    id UUID primary
    name String[1, 200] required
    description String
}
```

Instantiable types. Every concrete type must have at least one `primary` field; multiple `primary` fields form a composite key.

### Abstract Types

```yammm-snippet
abstract type Auditable {
    created_at Timestamp required
    updated_at Timestamp
}
```

Cannot be instantiated. Define shared structure inherited by concrete types via `extends`. An abstract type may declare a `primary` field, which its concrete subtypes inherit; it is not itself required to have one.

### Part Types

```yammm-snippet
part type Address {
    street String[1, 200] required
    city String[1, 100] required
}
```

Owned by a parent via composition (`*->`). Cannot be instantiated directly. Cannot declare `primary` fields. Cannot declare associations (`-->`). Can only be targets of composition relationships.

### Inheritance

```yammm-snippet
type Document extends Auditable, Named {
    id UUID primary
    content String required
}
```

Multiple parents allowed (comma-separated). A supertype is abstract or of the subtype's own kind, so an abstract type extends abstract types alone (`E_INVALID_SUPERTYPE`). Inherits properties, associations, compositions, invariants and type-level `@@` annotations. A property two parents define is the definition that narrows the other, in either order; with none, it is `E_PROPERTY_CONFLICT`, unless a definition of unknown type leaves open whether one of the two narrows the other, or one of the other's kind and primary status lost an argument the parser refused and no argument both kept rules the narrowing out; that definition's own issue is then the report. An invariant's message is its identity: a child's declaration overrides an inherited one of the same name; declaring one message twice on a type is `E_DUPLICATE_INVARIANT`, and inheriting two different expressions under one message from two parents is `E_INVARIANT_CONFLICT` (a literal with no value, which already refuses the source, matches any literal of its kind). A part type may not inherit an association.

---

## Property Definitions

```yammm-snippet
field_name Type primary    // primary key: unique, implicitly required
field_name Type required   // must be non-null
field_name Type            // optional (nullable)
```

- Names must start with a lowercase letter, and may not be `self` (it is bound to the instance in every invariant; refused at load with `E_INVALID_NAME`).
- Using `primary required` together is a **parse error** -- the grammar treats them as mutually exclusive (`(is_primary | is_required)?`). `primary` already implies required.

### Built-in Constraint Types

| Type | Syntax | Description |
| ---- | ------ | ----------- |
| `String` | `String[min, max]` | String with rune-length bounds |
| `Integer` | `Integer[min, max]` | Signed integer with inclusive bounds |
| `Float` | `Float[min, max]` | Floating point with inclusive bounds |
| `Boolean` | `Boolean` | True/false, no parameters |
| `Timestamp` | `Timestamp` | Date-time in RFC 3339 |
| `Date` | `Date` | Date only, no parameters |
| `UUID` | `UUID` | UUID string, no parameters |
| `Enum` | `Enum["a", "b", ...]` | Fixed set, minimum 2 options |
| `Pattern` | `Pattern["regex"]` | Regex-validated string. One pattern; a match is a search, so anchor with `^` and `$`. |
| `Vector` | `Vector[dims]` | Fixed-dimension numeric vector |
| `List` | `List<Type>[min, max]` | Ordered collection, optional length bounds |

### Primary Key Restrictions

Only `String`, `UUID`, `Date`, and `Timestamp` may be primary keys. `Integer`, `Float`, `Boolean`, `Enum`, `Pattern`, `Vector`, and `List` are rejected. Alias resolution applies -- a `DataType` alias resolving to an allowed type is accepted.

### Bound Syntax

- `_` means unbounded: `Integer[0, _]`, `Float[_, 100.0]`
- Both bounds required when brackets present: `String[1, 255]`
- Exact value: `String[2, 2]`
- Negative bounds allowed for Integer/Float: `Integer[-40, 50]`
- Integer literals valid as Float bounds: `Float[0, 1.0]`
- List length bounds after angle brackets: `List<String>[1, 10]`

---

## Relationships

### Associations (`-->`)

References between independently existing types:

```text
--> REL_NAME (multiplicity) TargetType
--> REL_NAME (multiplicity) alias.TargetType        // cross-schema
```

Associations cannot target part types.

Relation names are UPPER_SNAKE (`E_INVALID_NAME` otherwise; a reserved word or a datatype keyword in that place, such as `type` or `String`, is `E_SYNTAX`). The relation's
field name — its key in instance data — is the name in lower case: `WORKS_AT`
arrives as `works_at`, and under no other spelling. An invariant reads the relation by its declared name
alone: `WORKS_AT`, `$self.WORKS_AT`, `$WORKS_AT`.

### Edge Properties

Associations can carry their own properties:

```yammm-snippet
--> WORKS_AT (one) Company {
    start_date Date required
    title String[1, 100]
}
```

Edge properties cannot use `Vector` or `List` types.

### Compositions (`*->`)

Embeds part-type children within their parent:

```yammm-snippet
*-> ITEMS (one:many) LineItem
```

Composition targets must be `part type`.

### Multiplicity

| Syntax | Required | Cardinality |
| ------ | -------- | ----------- |
| (omitted) / `(_)` / `(_:one)` | No | One |
| `(one)` / `(one:one)` | Yes | One |
| `(_:many)` / `(many)` | No | Many (0+) |
| `(one:many)` | Yes | Many (1+) |

---

## Annotations

Validated metadata that downstream tools read: the index annotations become store DDL, and write-once markers split a write. Property-level annotations trail a property with a single `@`; type-level annotations are body members with a doubled `@@`.

```yammm-snippet
state        String      @index
title        String      @fulltext
embedding    Vector[768] @vector(cosine)
first_seen   Timestamp   @writeOnce
@@index(state, published_on)
@@fulltext(title, state)
```

Blessed annotations:

| Annotation | Placement | Arguments | Target |
| - | - | - | - |
| `@index` | property | none | a scalar property; refused only when every concrete type that emits it keys on that property alone (a `part` type never does; an emitter in another schema file is not seen) |
| `@@index(p, …)` | type | one or more property references (ordered) | scalar properties; primary-key members allowed; one argument is refused only where `@index` on it is |
| `@vector(sim)` | property | `cosine` \| `euclidean` | a `Vector[N]` property, N at most 4096 |
| `@fulltext` | property | none | a text property (`String`, `Pattern`, `Enum`); primary keys allowed |
| `@@fulltext(p, …)` | type | one or more property references (ordered) | text properties; primary-key members allowed |
| `@writeOnce` | property | none | any non-primary-key property |

`@fulltext` allows primary keys where `@index` rejects the sole-key case: a
uniqueness constraint's backing index is a range index and cannot serve
fulltext queries, so no fulltext declaration is ever redundant with it. UUID is
range-indexable but not fulltext-eligible — it is an opaque identifier, not
tokenized text.

```yammm
type Document {
    content_hash String      primary
    state        String      @index
    title        String      @fulltext
    published_on Date        @index
    embedding    Vector[768] @vector(cosine)
    first_seen   Timestamp   @writeOnce

    @@index(state, published_on)
    @@fulltext(title, state)
}
```

### Rules

- A property-level annotation follows the datatype and any `primary`/`required` modifier: `foo String @index` is valid, `foo String @index primary` is a syntax error.
- Parentheses, when present, hold at least one argument — `@index`, never `@index()`.
- Annotations do not survive a property re-declaration (identical or narrowing) unless re-stated on the surviving declaration; the load warns of the drop with `W_ANNOTATION_SHADOWED` when the annotation drew no diagnostic of its own, the merge accepted the re-declaration, and no direct supertype already dropped the annotation.

---

## Invariants

Business logic constraints evaluated after type checking:

```yammm-snippet
! "error_id" expression
```

The error ID is a quoted string. Must be unique within a type.

```yammm
type Product {
    product_id String primary
    name String[1, 100] required
    price Float[0.0, _] required
    discount Float[0.0, 100.0]

    ! "name_not_blank" name != ""
    ! "discount_reasonable" discount == nil || discount <= 50.0
}
```

### Collection Invariants

Access composition children by relationship name, then use collection functions:

```yammm-snippet
! "has_items" ITEMS -> Len > 0
! "all_valid" ITEMS -> All |$item| { $item.quantity > 0 }
! "total_check" ITEMS -> Map |$i| { $i.price } -> Sum >= 10.0
```

See `references/expressions.md` for the full expression language, operator precedence, pipeline syntax, lambda syntax, and all built-in functions.
