# Type System Reference

What each type accepts and stores, and how inheritance merges members. `quick-reference.md` lists the syntax of each type, `dsl-syntax.md` the kinds of type and the key rules.

## Values

| Type | Accepts | Stores |
| ---- | ------- | ------ |
| `Integer` | Any Go integer within `int64`. In JSON, a number without `.`, `e` or `E`: `5`, never `5.0` | `int64` |
| `Float` | Any finite number | `float64` |
| `String`, `Enum`, `Pattern` | A string | The string |
| `Timestamp` | An RFC 3339 string or a `time.Time`, offset under 24 hours | RFC 3339 text |
| `Date` | A `YYYY-MM-DD` string, or a `time.Time` cut to the day in its own location | `YYYY-MM-DD` text |
| `UUID` | A string in any usual spelling, or a `uuid.UUID` | Lower-case hyphenated text |
| `Vector[N]` | A slice of N finite numbers. A Go array is refused | `float64` elements |
| `List<T>` | A slice, each element judged by `T` | The stored elements |

For date-time text in another form, declare a `Pattern`.

```yammm-snippet
log_time Pattern["^[0-9]{4}-[0-9]{2}-[0-9]{2} [0-9]{2}:[0-9]{2}:[0-9]{2}$"]
```

A `List` of `List` or `Vector` is valid, but Neo4j cannot store one. `adapters.md` gives the replacement.

## Inheritance

```yammm-snippet
import "./base" as base

type Report extends base.Document, Named {
    title String[1, 100] required
}
```

- A concrete type extends abstract and concrete types, a part type abstract and part types, an abstract type abstract types alone (`E_INVALID_SUPERTYPE`).
- A subtype inherits properties, relations, invariants and `@@` annotations.
- A part type may not inherit an association (`E_INVALID_ASSOCIATION_TARGET`).

### Narrowing a Property

A subtype may re-declare an inherited property to narrow it. Widening is `E_PROPERTY_CONFLICT`.

| Change | Narrows |
| ------ | ------- |
| Raise a minimum, lower a maximum, add bounds | Yes |
| Keep a subset of an `Enum`'s values | Yes |
| Narrow a `List`'s bounds or its element type | Yes |
| Make an optional property `required` | Yes |
| The reverse of any of these, or another type | No |

When two supertypes declare one property, one declaration must narrow the other. Otherwise the subtype declares the property itself, narrower than both.

### Merging Other Members

| Two inherited definitions | Result |
| ------------------------- | ------ |
| Identical relations of one name | Merge |
| Relations of one name that differ, or an association and a composition of one name | `E_RELATION_COLLISION` |
| One invariant message, different expressions | `E_INVARIANT_CONFLICT`, unless the subtype declares that message itself |
| One annotation of a property with different arguments, or dropped on one side | `E_INVALID_ANNOTATION`, unless the subtype re-declares the property |
