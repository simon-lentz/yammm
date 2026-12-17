# Quick DSL Reference

The syntax on one page. Rules are in `dsl-syntax.md`, value and inheritance semantics in `type-system.md`, functions in `expressions.md`.

```yammm-schema
schema "shop"

// import "./geo" as geo            then: geo.Region

type Sku = String[3, 50]            // alias of a built-in type

abstract type Auditable {           // not instantiable
    created_at Timestamp required @writeOnce
    updated_at Timestamp
}

part type LineItem {                // exists only inside a parent
    sku Sku primary
    quantity Integer[1, _] required
}

type Customer extends Auditable {   // extends A, B
    id UUID primary                 // unique, implies required
    email String[3, 320] required   // never null
    nickname String[1, 50]          // optional
}

type Order extends Auditable {
    id UUID primary
    status Enum["open", "paid", "shipped"] required @index
    tags List<String[1, 50]>[_, 20]
    notes String[_, 2000] @fulltext
    embedding Vector[768] @vector(cosine)
    paid_at Timestamp

    --> PLACED_BY (one) Customer {  // association, with edge properties
        channel Enum["web", "store"] required
    }
    *-> ITEMS (one:many) LineItem   // composition of a part type

    @@index(status, created_at)     // composite index, ordered

    ! "paid_has_date" status == "open" || paid_at != nil
    ! "max_units" ITEMS -> Map |$i| { $i.quantity } -> Sum <= 500
}
```

## Built-in Types

| Syntax | Notes |
| ------ | ----- |
| `String[min, max]` | Length in runes |
| `Integer[min, max]` | Inclusive |
| `Float[min, max]` | Inclusive. `Float[0, 1.0]` is legal |
| `Boolean` | |
| `Timestamp` | RFC 3339 |
| `Date` | `YYYY-MM-DD` |
| `UUID` | |
| `Enum["a", "b"]` | At least two options |
| `Pattern["regex"]` | One Go regexp, matched as a search: anchor with `^` and `$` |
| `Vector[dims]` | Numbers, fixed length |
| `List<Type>[min, max]` | Any element type, nested lists included |

Brackets are optional on `String`, `Integer`, `Float` and `List`. When present they take both bounds. `_` is unbounded.

## Multiplicity

| Syntax | Required | Cardinality |
| ------ | -------- | ----------- |
| omitted, `(_)`, `(_:one)` | No | One |
| `(one)`, `(one:one)` | Yes | One |
| `(many)`, `(_:many)` | No | 0 or more |
| `(one:many)` | Yes | 1 or more |
