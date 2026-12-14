# Modeling Patterns

## Orders

Aliases, an owned part, an edge property, and an invariant on the part.

```yammm-schema
schema "ecommerce"

type Money = Float[0.0, _]
type SKU = String[3, 50]

type Customer {
    id UUID primary
    email Pattern["^[^@\\s]+@[^@\\s]+\\.[^@\\s]+$"] required
    tier Enum["standard", "premium"] required
}

part type LineItem {
    sku SKU primary
    quantity Integer[1, _] required
    unit_price Money required
    discount Money

    ! "discount_cap" discount == nil || discount <= unit_price * quantity
}

type Order {
    id UUID primary
    status Enum["pending", "shipped", "delivered"] required
    currency String[3, 3] required

    --> PLACED_BY (one) Customer {
        channel Enum["web", "store"] required
    }
    *-> ITEMS (one:many) LineItem

    ! "order_value" ITEMS -> Map |$i| { $i.unit_price * $i.quantity } -> Sum > 0.0
}
```

## Organization

Two supertypes, and associations to the type itself.

```yammm-schema
schema "organization"

abstract type Named {
    name String[1, 200] required
}

abstract type Temporal {
    effective_from Date required
    effective_until Date

    ! "date_range" effective_until == nil || effective_until > effective_from
}

type Department extends Named {
    id UUID primary
    code String[2, 10] required

    --> PARENT (_) Department

    ! "code_uppercase" code == code -> Upper
}

type Employee extends Named, Temporal {
    id UUID primary

    --> WORKS_IN (one) Department {
        start_date Date required
    }
    --> REPORTS_TO (_) Employee
}
```

## Two Files

`schemas/core.yammm`:

```yammm-schema
schema "core"

type Slug = Pattern["^[a-z0-9]+(-[a-z0-9]+)*$"]

abstract type Publishable {
    status Enum["draft", "published", "archived"] required
    published_at Timestamp

    ! "publish_consistency" status != "published" || published_at != nil
}

type Author {
    id UUID primary
    name String[1, 100] required
}
```

`schemas/articles.yammm`:

```yammm
schema "articles"

import "./core" as core

part type Section {
    anchor String[1, 100] primary
    position Integer[0, _] required
    body String[1, _] required
}

type Article extends core.Publishable {
    id UUID primary
    slug core.Slug required
    keywords List<String[1, 50]>[_, 10]

    --> WRITTEN_BY (one) core.Author
    *-> SECTIONS (one:many) Section

    ! "positions_unique" SECTIONS -> Map |$s| { $s.position } -> Unique -> Len == SECTIONS -> Len
    ! "keywords_unique" keywords -> Unique -> Len == keywords -> Len
}
```
