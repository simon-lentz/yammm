# Type System Reference

Detailed reference for the yammm type system: built-in constraint types, custom aliases, abstract and part types, and inheritance mechanics.

---

## Built-in Constraint Types

### Integer

Signed integer values with optional bounds.

**Syntax:** `Integer` or `Integer[min, max]`

- Bounds are inclusive
- `_` means unbounded on that side
- Negative bounds allowed: `Integer[-40, 50]`
- Validation accepts signed and unsigned integers. Unsigned values exceeding `int64` max are rejected, and so is every float, whole or not: in a data file an Integer value is written without `.`, `e` or `E` (`5`, never `5.0` or `1e2`).

```yammm-snippet
age Integer                     // unbounded
count Integer[0, _]             // non-negative
priority Integer[1, 10]         // 1 through 10
temperature Integer[-40, 50]    // negative lower bound
```

### Float

Floating-point values with optional bounds.

**Syntax:** `Float` or `Float[min, max]`

- Bounds are inclusive
- Integer literals valid as bounds: `Float[0, 1.0]`
- Negative bounds allowed: `Float[-90.0, 90.0]`

```yammm-snippet
percentage Float[0.0, 100.0]
ratio Float[0, 1.0]
latitude Float[-90.0, 90.0]
```

### Boolean

True/false values. No parameters.

**Syntax:** `Boolean`

### String

UTF-8 string values with optional length bounds counted in runes (not bytes).

**Syntax:** `String` or `String[minLen, maxLen]`

```yammm-snippet
name String[1, 100]        // 1 to 100 runes
code String[3, 3]           // exactly 3 runes
notes String[_, 1000]       // max 1000 runes
```

### Enum

Value from a fixed set of string options.

**Syntax:** `Enum["option1", "option2", ...]`

- At least two options required
- Trailing comma allowed
- Enum narrowing in inheritance: child values must be a subset of parent values

```yammm-snippet
status Enum["pending", "approved", "rejected"]
priority Enum["low", "medium", "high", "critical"]
```

### Pattern

String validated against one regular expression.

**Syntax:** `Pattern["regex"]`

- Exactly one pattern; a second is `E_SYNTAX`. Write a second rule as an invariant.
- A pattern is what Go's `regexp.Compile` accepts
- A match is a search: `Pattern["or"]` takes `"north"`. Anchor with `^` and `$` to match the whole value.

```yammm-snippet
email Pattern["^[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\\.[a-zA-Z]{2,}$"]
code Pattern["^[A-Z][0-9A-Z]*[0-9]$"]    // an upper-case letter, then upper-case letters and digits, ending in a digit
```

### Timestamp

Date-time value in RFC 3339. No parameters.

**Syntax:** `Timestamp`

- A string is read as `"2006-01-02T15:04:05Z07:00"`, fractional seconds included, and stored as `"2006-01-02T15:04:05.999999999Z07:00"`
- Accepts a string or a `time.Time`; **stores the string**, rendered through RFC 3339 with nanoseconds; a value at a UTC offset of 24 hours or more is refused, and so is a `time.Time` outside years 0 to 9999
- A bracket after `Timestamp` is a syntax error. Declare a `String` or a `Pattern` to hold date-time text in another form

```yammm-snippet
created_at Timestamp
```

### Date

Date value without a time component. No parameters.

**Syntax:** `Date`

- Accepts a `"YYYY-MM-DD"` string or a `time.Time`; **stores the string**. A `time.Time` truncates to its calendar day **in its own location**, so 00:30 `+02:00` is the 19th and the same instant at 22:30 `Z` is the 18th; one whose text is no `YYYY-MM-DD` date, such as one outside years 0 to 9999, is refused

### UUID

Universally unique identifier. No parameters.

**Syntax:** `UUID`

- Accepts a string or a `uuid.UUID`; **stores the canonical lowercase hyphenated text**, so uppercase, brace-wrapped, `urn:uuid:` and bare-hex spellings all reach one value and one primary key

### Vector

Fixed-dimension numeric vector for embeddings, coordinates, etc.

**Syntax:** `Vector[dimensions]`

- Dimensions must be a positive integer
- Accepts any Go slice whose elements are numbers, such as `[]float64`, `[]float32`, `[]int`, `[]json.Number` or `[]any` (what a JSON decoder produces), a named slice type and a slice of a named number type included, or an `immutable.Slice` of numbers. Each element is stored as a `float64`. A Go array and a pointer to a slice are refused; a nil slice holds no value
- NaN, Inf, and non-numeric elements rejected
- Cannot be a primary key
- Cannot be used in relationship properties

```yammm-snippet
embedding Vector[768]
coordinates Vector[3]
```

### List

Ordered collection with specified element type and optional length bounds.

**Syntax:** `List<ElementType>` or `List<ElementType>[min, max]`

- Element type: any built-in type, `DataType` alias, `List` (nesting), or `Vector`
- Length bounds in square brackets after angle brackets
- `_` means unbounded: `List<String>[1, _]`
- Cannot be a primary key
- Cannot be used in relationship (edge) properties

```yammm-snippet
tags List<String>
scores List<Integer[0, 100]>
top_five List<Float>[5, 5]
matrix List<List<Float>>
embeddings List<Vector[768]>[_, 10]
```

**Neo4j export caveat.** The last two — a list whose *element* is itself a collection — are valid yammm but have no Neo4j equivalent, and constraint generation is all-or-nothing. One such property on a type that gets a label makes `yammm gen --to cypher` exit 1 with `E_NEO4J_UNSUPPORTED_TYPE` and emit **nothing for the entire schema**, constraints and indexes alike. A concrete type and a part type get a label; an abstract type gets none. A property an abstract type declares is judged on each labeled type that inherits it, and is not judged where no labeled type does. No flag lets such a schema through: `--type-constraints none` drops every `IS :: <TYPE>` constraint from the output and still refuses it, and a `--prefix` or `--separator` that breaks the label rule refuses it with `E_NEO4J_INVALID_IDENTIFIER` in place of this check. If the model must export to Neo4j, represent the inner collection as a `part type` reached by a composition. A bare `Vector[N]` is fine; only a `Vector` nested inside a `List` is not.

---

## Primary Key Types

| Allowed | Types |
| ------- | ----- |
| Yes | `String`, `UUID`, `Date`, `Timestamp` |
| No | `Integer`, `Float`, `Boolean`, `Enum`, `Pattern`, `Vector`, `List` |

Alias resolution applies: `type VIN = String[17, 17]` is allowed as a primary key because it resolves to `String`.

---

## Bound Syntax Rules

1. **Both bounds required** when brackets present: `Integer[5, _]`, not `Integer[5]`.
2. **`_` means unbounded**: `Integer[0, _]`, `Float[_, 100.0]`.
3. **Exact value**: `String[5, 5]`.
4. **Integer bounds for Float**: `Float[0, 1.0]`.
5. **Negative bounds**: `Integer[-100, 100]`, `Float[-1.0, 1.0]`.
6. **List length bounds**: `List<String>[1, 10]` (counts elements).

---

## Custom Data Type Aliases

Named references to built-in constraint types for consistency and reuse.

**Syntax:** `type AliasName = BuiltInType`

```yammm-snippet
type Email = Pattern["^[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\\.[a-zA-Z]{2,}$"]
type Percentage = Float[0.0, 100.0]
type PositiveInt = Integer[1, _]
type Tags = List<String[1, 50]>
```

### Rules

- Must be declared with an uppercase identifier
- Aliases preserve the declared case (not lowercased internally)
- An alias target must be a built-in, so `type B = A` over an alias `A` draws `E_SYNTAX`. A `List` target can name another alias as its element
- Alias cycles through `List` elements are detected and rejected during schema completion (not during parsing)
- Imported aliases require qualification: `common.Money`

---

## Abstract Types

Define shared structure that cannot be instantiated directly.

```yammm-snippet
abstract type Auditable {
    created_at Timestamp required
    updated_at Timestamp
}
```

### Rules

- Cannot create instances of abstract types
- Can define properties, associations, compositions, and invariants
- Can extend other abstract types
- Multiple types can extend the same abstract type
- An abstract type may declare a `primary` field (inherited by its concrete subtypes), but is not required to
- Cannot be the target of an association (`-->`) -- associations must reference a concrete type

---

## Part Types

Entities owned by and embedded within a parent via composition (`*->`).

```yammm-snippet
part type Address {
    street String[1, 200] required
    city String[1, 100] required
}
```

### Rules

- Only referenced as targets of composition relationships (`*->`)
- Cannot be instantiated directly at the top level
- Exempt from the primary-key requirement, but permitted to declare one. A composed child's identity is `[ParentKey, "COMPOSITION", ChildKeyOrIndex]`; without a key the slot is the child's 0-based array position, so prefer a `primary` in a `(many)` composition to keep identity stable across reordering
- Cannot declare associations (`-->`) -- part types cannot have independent references
- Associations (`-->`) from other types cannot target part types
- Composition data is embedded inline in instance documents

---

## Type Modifiers Summary

| Modifier | Keyword | Instantiable | Association Target | Composition Target |
| -------- | ------- | ------------ | ----------------- | ----------------- |
| Concrete | `type` | Yes | Yes | No |
| Abstract | `abstract type` | No | No | No |
| Part | `part type` | No (standalone) | No | Yes |

---

## Inheritance Mechanics

### The `extends` Keyword

```yammm-snippet
type Document extends Auditable, Named {
    id UUID primary
    content String required
}
```

Multiple inheritance is supported (comma-separated parents). A supertype is an `abstract type` or of the subtype's own kind: a concrete type extends abstract and concrete types, a `part type` extends abstract and part types, and an abstract type extends abstract types alone (`E_INVALID_SUPERTYPE`). `extends` includes members and gives no substitution: a relation to a supertype holds no instance of a subtype.

### What Is Inherited

- All properties from parent types
- All association relationships
- All composition relationships
- Invariants (deduplicated by name -- child version takes precedence)

### Constraint Narrowing Rules

A child type may override an inherited property by re-declaring it with a **narrower** (more restrictive) constraint. Widening is rejected at load time.

**Valid narrowing:**

```yammm-snippet
abstract type Base {
    age Integer[0, 150]
    name String[1, 100]
}

type Restricted extends Base {
    age Integer[18, 65]         // min raised, max lowered
    name String[1, 50]          // max lowered
}
```

| Change | Direction | Allowed |
| ------ | --------- | ------- |
| Raise minimum bound | Narrowing | Yes |
| Lower maximum bound | Narrowing | Yes |
| Lower minimum bound | Widening | No |
| Raise maximum bound | Widening | No |
| Add bounds to unbounded parent | Narrowing | Yes |
| Remove bounds from bounded parent | Widening | No |

### Enum Narrowing

Child Enum values must be a subset of parent Enum values:

```yammm-snippet
abstract type Base {
    priority Enum["low", "medium", "high", "critical"]
}

type Restricted extends Base {
    priority Enum["medium", "high"]    // valid: subset of parent
}
```

### List Narrowing

- Raise minimum length or lower maximum length
- Narrow the element type constraint (e.g., `List<Integer[0, 100]>` narrows `List<Integer>`)

### Property Modifier Override

A child can promote an optional property to required:

```yammm-snippet
abstract type Base {
    description String          // optional
}

type Strict extends Base {
    description String required // now required (narrowing)
}
```

Making a required field optional is widening and not allowed.

### Relationship Uniqueness

After inheritance, one relation name carries one definition. A type declares one relation per field: a later own relation of the field draws `E_DUPLICATE_RELATION` and is not a member, whether it repeats the name or respells it in another case; a spelling that is not UPPER_SNAKE also draws `E_INVALID_NAME`, wherever it stands. Inherited definitions of one kind that differ draw `E_RELATION_COLLISION`, as do an association and a composition sharing a name. A collision within one kind is reported at the type where it forms: a type that does not declare the field draws one only when it reaches two definitions that could not be equal and that no direct supertype already judged apart, there or above it, and then judges the whole field again. One across the two kinds is reported on a type that carries both: at its own declaration when the type declares one of the two, and otherwise unless a direct supertype of it already carries an association and a composition of that field, whatever its `extends` order. A report within one kind names the surviving definition and one group of identical rivals, save beside an undecided definition, where the Inheritance section of `docs/SPEC.md` gives the definition it names and how it groups the rivals; one across the two kinds names the association and the composition. Identical definitions reached through two ancestors merge silently. A definition is undecided when its target did not resolve, an edge property's type is unknown, or the parser refused an edge argument; that cause is already reported. Two definitions draw a collision only when every resolution of those parts leaves them apart, as another multiplicity or two targets that resolved apart do.

### Extending Imported Types

```yammm-snippet
import "./base_types" as base

type SpecialDocument extends base.Document {
    classification Enum["public", "internal", "confidential"] required
}
```
