# Common Mistakes and Fixes

The wrong form, its diagnostic code, and the right form. `../examples/schema-improvements.md` covers schemas that load but are weak.

## 1. `primary required`

`primary` implies `required`.

```yammm-invalid
id UUID primary required  // WRONG: E_SYNTAX
```

```yammm-snippet
id UUID primary
```

## 2. Colons in Fields

```yammm-invalid
name: String required  // WRONG: E_SYNTAX
```

```yammm-snippet
name String required
```

## 3. One Bound in Brackets

```yammm-invalid
name String[255]  // WRONG: E_SYNTAX
```

```yammm-snippet
name String[1, 255]
count Integer[0, _]
```

## 4. Brackets for Multiplicity

```yammm-invalid
--> MANAGES [many] Department  // WRONG: E_SYNTAX
```

```yammm-snippet
--> MANAGES (many) Department
```

## 5. One-Value Enum

```yammm-invalid
status Enum["active"]  // WRONG: E_INVALID_CONSTRAINT
```

```yammm-snippet
status Enum["active", "inactive"]
```

## 6. Missing Schema Declaration

A file that does not start with `schema "name"` is `E_SYNTAX`.

## 7. No Primary Key

Every concrete type declares or inherits a `primary` field.

```yammm-invalid
// WRONG: E_NO_PRIMARY_KEY
type Document {
    content String required
}
```

```yammm-snippet
type Document {
    id UUID primary
    content String required
}
```

## 8. Wrong Primary Key Type

Only `String`, `UUID`, `Date` and `Timestamp` can be keys. Store a numeric identifier as a `String`.

```yammm-invalid
// WRONG: E_INVALID_PRIMARY_KEY_TYPE
type Record {
    id Integer primary
}
```

```yammm-snippet
type Record {
    id String primary
}
```

## 9. Composition of a Plain Type

```yammm-invalid
// WRONG: E_INVALID_COMPOSITION_TARGET
type Address {
    id UUID primary
}

type Person {
    id UUID primary
    *-> HOME (one) Address
}
```

```yammm-snippet
part type Address {
    street String[1, 200] required
}

type Person {
    id UUID primary
    *-> HOME (one) Address
}
```

## 10. Association to a Part Type

```yammm-invalid
// WRONG: E_INVALID_ASSOCIATION_TARGET
part type LineItem {
    sku String primary
}

type Order {
    id UUID primary
    --> HAS_ITEM (many) LineItem
}
```

```yammm-snippet
part type LineItem {
    sku String primary
}

type Order {
    id UUID primary
    *-> ITEMS (many) LineItem
}
```

## 11. Association from a Part Type

Put the association on the parent, or make the part a concrete type.

```yammm-invalid
// WRONG: E_INVALID_ASSOCIATION_TARGET
type Product {
    id UUID primary
}

part type LineItem {
    --> PRODUCT (one) Product
}
```

```yammm-snippet
type Product {
    id UUID primary
}

type LineItem {
    id UUID primary
    --> ORDER (one) Order
    --> PRODUCT (one) Product
}

type Order {
    id UUID primary
}
```

## 12. List or Vector on an Edge

```yammm-invalid
// WRONG: E_INVALID_EDGE_PROPERTY_TYPE
type User {
    id UUID primary
    --> KNOWS (many) User {
        tags List<String>
    }
}
```

```yammm-snippet
type User {
    id UUID primary
    --> KNOWS (many) User {
        tag String[1, 50]
    }
}
```

## 13. Unqualified Imported Type

```yammm-invalid
// WRONG: E_UNKNOWN_TYPE
import "./users" as users
--> CREATED_BY (one) User
```

```yammm-snippet
import "./users" as users
--> CREATED_BY (one) users.User
```

## 14. Widening an Inherited Property

```yammm-invalid
// WRONG: E_PROPERTY_CONFLICT
abstract type Base {
    age Integer[18, 65]
}

type Person extends Base {
    id UUID primary
    age Integer[0, 150]
}
```

```yammm-snippet
abstract type Base {
    age Integer[0, 150]
}

type Person extends Base {
    id UUID primary
    age Integer[18, 65]
}
```

## 15. Single `@` for a Composite Index

```yammm-invalid
// WRONG: E_INVALID_ANNOTATION
type Document {
    id UUID primary
    state String @index(state, published_on)
}
```

```yammm-snippet
type Document {
    id UUID primary
    state String
    published_on Date

    @@index(state, published_on)
}
```

## 16. Unguarded Optional Field

This schema loads. At validation, an absent `end_date` draws `E_INVARIANT_FAIL`, and an absent `reference` draws `E_EVAL_ERROR`.

```yammm-snippet
// WRONG
! "date_order" end_date > start_date
! "ref_format" reference =~ /^REF-/
```

```yammm-snippet
// RIGHT
! "date_order" end_date == nil || end_date > start_date
! "ref_format" reference == nil || reference =~ /^REF-/
```

## 17. Unknown Function, or the Wrong Receiver

Function names match exactly, and `Contains` takes a list.

```yammm-invalid
// WRONG: E_INVALID_INVARIANT
name String required
! "not_empty" name -> Length > 0
! "mentions_test" name -> Contains("test")
```

```yammm-snippet
name String required
! "not_empty" name -> Len > 0
! "mentions_test" name =~ /test/
```

## 18. One Message Twice

```yammm-invalid
// WRONG: E_DUPLICATE_INVARIANT
name String required
email String required
! "check" name -> Len > 0
! "check" email -> Len > 0
```

```yammm-snippet
name String required
email String required
! "name_not_empty" name -> Len > 0
! "email_not_empty" email -> Len > 0
```

## 19. A Member Name in Another Case

```yammm-invalid
name String
! "has_name" Name != nil  // WRONG: E_UNKNOWN_PROPERTY
```

```yammm-snippet
name String
! "has_name" name != nil
```

In data, the key `"Name"` is `E_UNKNOWN_FIELD`. The relation `WORKS_AT` takes the key `works_at` alone.
