# Expression Language Reference

The language of invariants: `! "message" expression`. The expression must be a boolean.

## What a Name Reads

| Expression | Value |
| ---------- | ----- |
| `name`, `$self.name` | The property, nil when absent |
| `ITEMS` over a `(many)` composition | The list of children, empty when there are none |
| `ADDRESS` over a `(one)` or `(_)` composition | The child, or nil: `ADDRESS.city` |
| `OWNER` over an association | The target's key, or nil. A `(many)` association is a list of keys |
| `tags[0]`, `name[0]` | An element or a rune, nil when out of range |
| `$x` | A lambda parameter, else the instance's member of that name |
| `$0`, `$1` | The parameters of a lambda that names none |

- Names match exactly. Read a relation as `WORKS_AT`, never `works_at` (`E_INVALID_NAME`).
- An association's target properties and edge properties cannot be read: `OWNER.name` is `E_INVALID_INVARIANT`.
- `Date` values order correctly. `Timestamp` values compare as text, so they order by instant only when all share one UTC offset and hold whole seconds.

## Nil

`nil` and `_` are the nil literal. Guard each optional property.

| Operation on nil | Result |
| ---------------- | ------ |
| `==`, `!=` | Compares |
| `<`, `<=`, `>`, `>=` | nil ranks below every value: `x <= 50` holds, `x > 0` fails |
| `nil in list` | False, unless the list holds nil |
| `nil.member`, `nil[0]` | nil |
| `Len`, and every collection function | Treats nil as empty |
| `+ - * / %`, `=~`, `!~`, `!`, `&&`, `\|\|`, `?`, every other string function, `Abs`, `Floor`, `Ceil`, `Round` | `E_EVAL_ERROR` |

```yammm-snippet
! "cap" discount == nil || discount <= 50.0
! "trimmed" name -> Then |$n| { $n -> Trim == $n } -> Default(true)
```

## Operators

From highest to lowest precedence:

| Operators | Notes |
| --------- | ----- |
| Unary `-` | `-(x.y)` needs the parentheses |
| `expr[i]`, `->`, `.` | Postfix, left to right: `a -> Len + 1` is `(a -> Len) + 1` |
| `!` | |
| `*`, `/`, `%` | `/` over two integers truncates, `%` takes integers |
| `+`, `-` | `+` also joins two strings or two lists |
| `<`, `<=`, `>`, `>=` | |
| `in` | A list on the right: `state in ["CA", "NY"]` |
| `=~`, `!~` | A string, then a regex literal: `code =~ /^[A-Z]+$/`. A match is a search |
| `==`, `!=` | Values of different types are unequal, but `1 == 1.0` |
| `&&` | |
| `\|\|` | |
| `cond ? { a : b }` | The else branch is required |

- There is no exclusive or. Write `a != b` for two booleans.
- There is no slice syntax, and `tags[0, 1]` is `E_SYNTAX`.
- A regex literal stands only after `=~` or `!~`, or as the argument of `Match`.

## Pipelines and Lambdas

```text
expr -> Function(args) |$param| { body }
```

```yammm-snippet
! "all_positive" ITEMS -> All |$i| { $i.quantity > 0 }
! "weight" ITEMS -> Map |$i| { $i.weight } -> Reduce(0.0) |$acc, $w| { $acc + $w } <= 100.0
```

Omit the parentheses when there are no arguments.

## Functions

Names match exactly, capital first. An unknown name is `E_INVALID_INVARIANT`.

| String | Result |
| ------ | ------ |
| `s -> Len` | Length in runes |
| `s -> Upper`, `Lower`, `Trim` | |
| `s -> TrimPrefix("x")`, `TrimSuffix("x")` | |
| `s -> StartsWith("x")`, `EndsWith("x")` | Boolean. For a substring, use `s =~ /x/` |
| `s -> Replace("old", "new")` | Replaces every occurrence |
| `s -> Substring(start, end)` | `end` is optional, and a negative index counts from the end |
| `s -> Split(",")` | |
| `s -> Match(/(a)(b)/)` | The matched text, then each group. Empty when nothing matches |

| Collection | Result |
| ---------- | ------ |
| `list -> Len` | Element count |
| `list -> All \|$x\| { pred }` | True on empty |
| `list -> Any \|$x\| { pred }` | False on empty |
| `list -> AllOrNone \|$x\| { pred }` | True when all match or none does |
| `list -> Count \|$x\| { pred }`, `Filter` | |
| `list -> Map \|$x\| { expr }` | |
| `list -> Reduce(init) \|$acc, $x\| { expr }` | Without `init`, the first element seeds it, and an empty list is `E_EVAL_ERROR` |
| `list -> Join(",")` | One string, empty on empty |
| `list -> Contains(value)` | Lists only, never a string |
| `list -> Sum` | 0 on empty |
| `list -> First`, `Last` | nil on empty |
| `list -> Sort`, `Reverse`, `Unique`, `Compact`, `Flatten` | `Compact` removes nil, `Flatten` one level |

| Number | Result |
| ------ | ------ |
| `n -> Abs`, `Floor`, `Ceil`, `Round` | `Round` sends a half to the even number |
| `a -> Min(b)`, `a -> Max(b)` | |
| `list -> Min`, `list -> Max` | `E_EVAL_ERROR` on empty |
| `a -> Compare(b)` | -1, 0 or 1 |

| Control and type | Result |
| ---------------- | ------ |
| `v -> Then \|$x\| { expr }` | The body when `v` is not nil, else nil |
| `v -> Lest { expr }` | The body when `v` is nil, else `v`. Takes no parameter |
| `v -> With \|$x\| { expr }` | Binds `v` to a name |
| `v -> Default(x)`, `v -> Coalesce(a, b)` | The first value that is not nil |
| `v -> IsNil` | |
| `v -> TypeOf` | `"nil"`, `"boolean"`, `"integer"`, `"float"`, `"string"`, `"list"` or `"map"`. `Date`, `Timestamp` and `UUID` values are `"string"` |

## Checked at Load

The load refuses these with `E_INVALID_INVARIANT`:

- an operand or receiver of the wrong type, as `age -> Upper` or `flag + 1`
- an expression that is no boolean, as `name -> Len`
- a fallback of another type than its receiver, as `name -> Default(1)`
- `n % 0`, and integer constants that divide by zero or overflow, as `1 / 0`
- an undefined variable

A property the type does not declare is `E_UNKNOWN_PROPERTY`.
