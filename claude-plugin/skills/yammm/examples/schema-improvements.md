# Schema Improvements

Every schema here loads. In each section the second improves the first.

## Bound the Strings and Lists

```yammm-schema
schema "contacts"

type Contact {
    id UUID primary
    name String required
    email String required
    tags List<String>
}
```

```yammm-schema
schema "contacts"

type Email = Pattern["^[^@\\s]+@[^@\\s]+\\.[^@\\s]+$"]

type Contact {
    id UUID primary
    name String[1, 100] required
    email Email required
    tags List<String[1, 50]>[0, 20]
}
```

## State the Cross-Field Rules

```yammm-schema
schema "events"

type Event {
    id UUID primary
    start_date Date required
    end_date Date
    status Enum["draft", "published", "cancelled"] required
    cancelled_at Timestamp
}
```

```yammm-schema
schema "events"

type Event {
    id UUID primary
    start_date Date required
    end_date Date
    status Enum["draft", "published", "cancelled"] required
    cancelled_at Timestamp

    ! "end_after_start" end_date == nil || end_date >= start_date
    ! "cancelled_has_date" status != "cancelled" || cancelled_at != nil
}
```

## Extract Repeated Fields

```yammm-schema
schema "cms"

type Article {
    id UUID primary
    body String required
    created_at Timestamp required
    updated_at Timestamp
}

type Page {
    id UUID primary
    slug String[1, 200] required
    created_at Timestamp required
    updated_at Timestamp
}
```

```yammm-schema
schema "cms"

abstract type Auditable {
    created_at Timestamp required
    updated_at Timestamp
}

type Article extends Auditable {
    id UUID primary
    body String required
}

type Page extends Auditable {
    id UUID primary
    slug String[1, 200] required
}
```

## Compose What the Parent Owns

A line item has no life outside its order. Key the part, so that each child keeps its identity when the order of the array changes.

```yammm-schema
schema "orders"

type LineItem {
    id UUID primary
    sku String[1, 50] required
    quantity Integer[1, _] required
}

type Order {
    id UUID primary
    --> HAS_ITEM (many) LineItem
}
```

```yammm-schema
schema "orders"

part type LineItem {
    sku String[1, 50] primary
    quantity Integer[1, _] required
}

type Order {
    id UUID primary
    *-> ITEMS (one:many) LineItem
}
```
