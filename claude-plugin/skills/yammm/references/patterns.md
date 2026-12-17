# Common Schema Patterns

`../examples/modeling-patterns.md` holds whole schemas.

## Shared Fields

```yammm
abstract type Auditable {
    created_at Timestamp required @writeOnce
    updated_at Timestamp
}

abstract type SoftDeletable {
    is_active Boolean required
    deactivated_at Timestamp

    ! "deactivation_consistency" is_active || deactivated_at != nil
}

type Account extends Auditable, SoftDeletable {
    id String primary
}
```

## Composite Key

```yammm-snippet
type Enrollment {
    student_id String primary
    course_id String primary
}
```

## Relationship as a Type

Use a type when the link needs its own identity, a list, or more than two ends. Otherwise use edge properties.

```yammm-snippet
type Enrollment {
    id UUID primary
    --> STUDENT (one) Student
    --> COURSE (one) Course
}
```

## Normalized Copy

```yammm-snippet
name_raw String[1, 500] required
name_norm String[1, 500] required
! "norm_is_lowercase" name_norm == name_norm -> Lower
```

## Two Rules on One Text

`Pattern` takes one regex. Write the second rule as an invariant.

```yammm-snippet
code Pattern["^[A-Z]"] required
! "code_ends_in_a_digit" code =~ /[0-9]$/
```

## Cross-Field Rules

The fields named `is_*` and `method` are required, the others optional.

```yammm-snippet
! "end_after_start" end_date == nil || end_date > start_date
! "card_requires_number" method != "card" || card_number != nil
! "not_both" !(is_deprecated && is_experimental)
! "discount_limit" discount == nil || (is_premium ? { discount <= 50.0 : discount <= 20.0 })
! "address_complete" [street, city, postal_code] -> AllOrNone |$f| { $f != nil }
! "has_contact" email -> Coalesce(phone, address) != nil
```

## Collection Rules

```yammm
part type Ingredient {
    name String[1, 100] required
    percentage Float[0.0, 100.0] required
}

type Recipe {
    id UUID primary
    steps List<String[1, 500]>[1, 50] required
    *-> INGREDIENTS (one:many) Ingredient

    ! "pct_total" (INGREDIENTS -> Map |$i| { $i.percentage } -> Sum - 100.0) -> Abs < 0.001
    ! "unique_names" INGREDIENTS -> Map |$i| { $i.name } -> Unique -> Len == INGREDIENTS -> Len
    ! "no_blank_step" steps -> All |$s| { $s -> Trim -> Len > 0 }
}
```
