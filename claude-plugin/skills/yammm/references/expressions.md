# Expression Language Reference

The expression language is used within invariant declarations (`! "message" expression`) to define business logic constraints. Expressions evaluate against instance data at validation time.

---

## Operators

| Operator | Description |
| -------- | ----------- |
| `+` | Addition (numbers), concatenation (strings), or concatenation (slices/arrays) |
| `-` | Subtraction or unary negation |
| `*` | Multiplication |
| `/` | Division |
| `%` | Modulo (integers only) |
| `==` | Equal (mismatched types return false, not errors) |
| `!=` | Not equal (mismatched types return true, not errors) |
| `<` | Less than |
| `<=` | Less than or equal |
| `>` | Greater than |
| `>=` | Greater than or equal |
| `&&` | Logical AND (short-circuit) |
| `\|\|` | Logical OR (short-circuit) |
| `!` | Logical NOT (unary) |
| `in` | Collection membership (mismatched types skip, not errors) |
| `=~` | Pattern match: a string on the left, a regex literal on the right |
| `!~` | Negated pattern match |
| `->` | Pipeline operator |
| `.` | Property access |
| `?` | Ternary conditional (`cond ? { then : else }`) |

The static check judges each operand at load, save where a break the load reports first keeps the invariant from being read, such as a redeclared type or a repeated invariant message. `-`, `*`, `/` and negation take numbers, `+` two numbers, two strings or two lists, `%` and an index take integers, `!`, `&&`, `||` and a condition take booleans, an ordered comparison takes values the total order ranks, `=~` and `!~` take a string on the left, and `in` takes a list or `nil` on the right. An operand of another known kind draws `E_INVALID_INVARIANT`, and so does the `nil` literal where a kind is stated. A float is never an integer, whole or not: `tags[1.0]` and `n % 2.0` are refused. The body of `Filter`, `Count`, `All`, `Any` and `AllOrNone` takes a boolean: `tags -> All { 1 }` is refused. Arithmetic over integer constants is folded, and a fold that leaves `int64` or divides by zero is refused wherever it is written, a guarded operand included: `1 / 0` and `9223372036854775807 + 1` do not load. So is a modulo by a constant that folds to `0`: `n % 0` and `n % (1 - 1)`. A float is never folded. A float division by zero follows IEEE 754: ±Inf, or NaN when the dividend is zero or NaN.

The language has no exclusive-or operator. For two booleans, write `a != b`.

### Logical AND

`&&` evaluates left-to-right with short-circuit semantics. If the left operand is false, the right operand is not evaluated.

```yammm-snippet
! "both_required" start_date != nil && end_date != nil
! "range_valid" start_date != nil && end_date != nil && end_date > start_date
```

### Equality and Type Comparison

`==` and `!=` on mismatched types return not-equal (false / true respectively) rather than raising errors. This allows safe heterogeneous comparisons.

### Pattern Match

`=~` and `!~` take a string on the left and a regex literal on the right:

```yammm-snippet
! "valid_email" email =~ /.+@.+\..+/
```

A match is a search: `name =~ /or/` holds for `"north"`. To match the whole string, anchor the pattern: `name =~ /^north$/`.

A regex literal is no value. It stands only on the right of `=~` or `!~` and as the argument of `Match`. Anywhere else it draws `E_INVALID_INVARIANT`. A literal with no value, such as a regex Go cannot compile, draws its own issue alone wherever it stands.

A datatype keyword is no operand: `value =~ Integer` is a syntax error. To test a value's kind, compare its `TypeOf`:

```yammm-snippet
! "must_be_integer" value -> TypeOf == "integer"
! "not_a_string" data -> TypeOf != "string"
```

### Addition / Concatenation

The `+` operator is polymorphic:

- **Numbers**: arithmetic addition
- **Strings**: string concatenation
- **Slices/arrays**: concatenation (produces a new slice containing elements from both operands)

---

## Operator Precedence

From highest to lowest:

| Precedence | Operators | Associativity |
| ---------- | --------- | ------------- |
| 1 | Literals, list literals `[...]` | -- |
| 2 | Unary minus `-x` | Right |
| 3 | Postfix: indexing `expr[i]`, pipeline `lhs -> name(args)\|params\|{body}`, property access `lhs.name` | Left |
| 4 | Logical NOT `!expr` | Right |
| 5 | Multiplicative `*`, `/`, `%` | Left |
| 6 | Additive `+`, `-` | Left |
| 7 | Comparison `<`, `<=`, `>`, `>=` | Left |
| 8 | Membership `in` | Left |
| 9 | Regex match `=~`, `!~` | Left |
| 10 | Equality `==`, `!=` | Left |
| 11 | Logical AND `&&` | Left |
| 12 | Logical OR `\|\|` | Left |
| 13 | Ternary `? { then : else }` | Left |

The three postfix operators share one level and apply left to right: `$self.tags[0]` indexes the property and `$i.name -> Len` pipes it. The name after `.` is a property or relation name, never an expression, and any word may stand there — `$self.type` reads a property named `type`, `$self.IN` a relation named `IN`.

Parentheses override precedence as usual.

Where an operand can stand, a `-` directly before a number is the literal's sign: `-5` is one literal, and `-5 -> Abs` pipes it. After a left operand the `-` is subtraction, so `n -5` is `n - 5`. Before any other operand, `-` is unary minus and binds tighter than the postfix operators, so write `-(x.y)` to negate a member.

An expression nests at most 1,000 levels. A deeper one is a syntax error.

---

## Pipeline Operator

The `->` operator chains function calls. The left-hand side becomes the implicit first argument to the function on the right.

```text
name -> Upper -> Trim
name -> Replace("old", "new") -> Lower
items -> Filter |$x| { $x.active } -> Map |$x| { $x.name }
prices -> Reduce(0.0) |$acc, $p| { $acc + $p }
```

Full syntax:

```text
expr -> FunctionName [ (args) ] [ |$params| ] [ { body } ]
```

---

## Lambda Syntax

Lambdas define inline functions with `|...|` parameters and `{...}` body.

**Single parameter:**

```text
items -> Filter |$x| { $x.active }
items -> Map |$item| { $item.price * $item.quantity }
```

**Multiple parameters** (used with `Reduce`):

```text
values -> Reduce(0) |$acc, $val| { $acc + $val }
```

Lambda parameters shadow outer variables within their body.

`Reduce` binds its accumulator and its element under two names. A lambda that gives both one name, such as `|$x, $x|`, draws `E_INVALID_INVARIANT`.

---

## Property Access

Properties are accessed with dot notation or bare names:

```text
name                // implicit property reference
$self.name          // explicit self reference
$item.price         // lambda parameter property
address.city        // nested property access
```

Property access on existing instances returns **nil** for properties not present on the object (enabling `Then`/`Lest` nil-guarded patterns). This allows safe navigation without raising evaluation errors.

A relation reads under its UPPER_SNAKE name. A `many` relation is always a list, empty when it holds nothing, so test its presence with `ITEMS -> Len > 0`, never `ITEMS != nil`; a `many` association's target keys read as `Sort` orders them. A single-valued relation with no value is **nil**.

Every reference whose receiver the checker can type is checked statically at schema load, save where a break the load reports first keeps the invariant from being read, such as a redeclared type or a repeated invariant message, which wait for that issue's repair: the checker types each sub-expression it reads and follows the type through member access, indexing and pipeline stages. A member or an index read from a value of unknown kind, such as `Reduce`'s result over a list that may hold an element, is not judged until evaluation, save the index itself, which is an integer, and a member of a value the checker knows is no instance, which is `E_INVALID_INVARIANT`: a scalar or a list, such as `(c ? { 1 : tags }).b`, and an association's key whose target's key is unsettled. A property the type does not declare draws `E_UNKNOWN_PROPERTY`, unless a syntax error may have cost the type a member, the type has a supertype that did not resolve, or it is in or below an inheritance cycle of two or more types, and so does a property's name in another case (`Name` for `name`): a member is read by its declared name alone. A relation read in a casing other than its declared name, its lower-case field name included, draws `E_INVALID_NAME`. Every other reference, index or call the checker refuses draws `E_INVALID_INVARIANT`, such as `$c.name` over `--> CUSTOMERS`, `age[0]`, an undefined named variable, an unknown function, `age -> Upper` and `name -> Match("nor")`. A builtin's result is typed by its subkind — `Len` a number, `Upper` a string, `StartsWith` a boolean — so `name -> Len -> Upper` is refused too. An invariant whose whole expression is of a known kind that is no boolean — a string, a number, a list or an instance — is refused the same way: `! "m" name -> Len` does not load. An expression of unknown kind loads, and so does the `nil` literal.

---

## Indexing

```text
items[0]            // first element
items[2]            // third element
```

Works on strings (rune-indexed) and lists. Out-of-bounds indexing returns **nil** rather than raising an error, as does indexing a value that is nil, whatever the index. The index is an integer: an index of another known kind is refused at load, and on a value that is not nil an index that is no integer at evaluation, nil among them, is an evaluation error.

The bracket takes exactly one index. There is no range slice: `expr[a, b]`, the empty `expr[]` and a trailing comma (`expr[a,]`) are each a syntax error.

These spellings are checked against the loader when this document is tested:

```yammm-snippet
! "first tag is alpha" tags[0] == "alpha"
! "every instance has properties" $self -> Len > 0
! "a uuid reports as a string" id -> TypeOf == "string"
```

The else-less ternary is rejected at load time, not at evaluation:

```yammm-invalid
! "no else branch" tags -> Len > 0 ? { true }  // E_SYNTAX
```

So is a bracket that does not hold one index:

```yammm-invalid
! "two indexes" tags[0, 1] == "alpha"  // E_SYNTAX
```

The `TypeOf` vocabulary is an evaluation-time outcome, which the fence
vocabulary cannot decide; it is pinned by the tracked contract corpus at
`instance/testdata/contract/`.

---

## Variables

- `$self` -- bound to the current instance during invariant evaluation
- `$0`, `$1`, ... -- positional variables (evaluator-local; one that no lambda binds is nil, and the static check judges it as the `nil` literal)
- `$item`, `$acc`, etc. -- named lambda parameters
- A named variable reads a lambda parameter first, then the instance's own member of that exact spelling (`$age` reads the property `age`). A name bound by neither, save `$self`, is rejected at schema load: `E_INVALID_NAME` when it spells a relation's name in another casing (`$works_at` for `WORKS_AT`), else `E_INVALID_INVARIANT`, unless a syntax error may have cost the type a member, the type has a supertype that did not resolve, or it is in or below an inheritance cycle of two or more types

---

## Nil Handling

In expressions, `_` and `nil` are interchangeable nil literals:

```yammm-snippet
! "guard" end_date == nil || end_date > start_date
! "guard" end_date == _ || end_date > start_date
```

Note: `_` has distinct non-nil meanings in bounds (`Integer[0, _]`) and multiplicity (`(_:many)`). Within expressions only, it means nil.

---

## Built-in Functions

All built-in functions are invoked via the pipeline operator. The left-hand side is the implicit first argument. A function's name is matched exactly, as the tables below write it: `name -> len` draws `E_INVALID_INVARIANT`.

### String Functions

| Function | Signature | Description |
| -------- | --------- | ----------- |
| `Len` | `s -> Len` | Length in runes (nil yields 0) |
| `Upper` | `s -> Upper` | Convert to uppercase |
| `Lower` | `s -> Lower` | Convert to lowercase |
| `Trim` | `s -> Trim` | Remove leading/trailing whitespace |
| `TrimPrefix` | `s -> TrimPrefix(prefix)` | Remove prefix if present |
| `TrimSuffix` | `s -> TrimSuffix(suffix)` | Remove suffix if present |
| `Split` | `s -> Split(sep)` | Split string by separator, returns list |
| `Join` | `list -> Join(sep)` | Join list elements with separator |
| `StartsWith` | `s -> StartsWith(prefix)` | True if string starts with prefix |
| `EndsWith` | `s -> EndsWith(suffix)` | True if string ends with suffix |
| `Replace` | `s -> Replace(old, new)` | Replace all occurrences |
| `Substring` | `s -> Substring(start)` or `s -> Substring(start, end)` | Extract substring by rune indices, each an integer. The `end` argument is optional and defaults to string length. |
| `Match` | `s -> Match(/pattern/)` | Regex match with captures; the empty list when nothing matches |

### Collection Functions

| Function | Signature | Description |
| -------- | --------- | ----------- |
| `Len` | `list -> Len` | Number of elements; also counts a map's entries, so `$self -> Len` is the instance's property count (nil yields 0) |
| `All` | `list -> All \|$x\| { pred }` | True if all match (true on empty) |
| `Any` | `list -> Any \|$x\| { pred }` | True if any match (false on empty) |
| `AllOrNone` | `list -> AllOrNone \|$x\| { pred }` | True if all match or none match (true on empty) |
| `Count` | `list -> Count \|$x\| { pred }` | Count elements matching predicate |
| `Filter` | `list -> Filter \|$x\| { pred }` | Keep elements matching predicate |
| `Map` | `list -> Map \|$x\| { expr }` | Transform each element |
| `Reduce` | `list -> Reduce(init) \|$acc, $x\| { expr }` | Fold to single value. The `init` argument is optional -- when omitted, the first element is used as seed. |
| `First` | `list -> First` | First element (nil if empty) |
| `Last` | `list -> Last` | Last element (nil if empty) |
| `Sum` | `list -> Sum` | Sum numeric elements |
| `Sort` | `list -> Sort` | Sort by the total order. The elements are values the total order ranks: nil, scalars, or lists that hold no instance. A list of instances is refused |
| `Reverse` | `list -> Reverse` | Reverse element order |
| `Flatten` | `list -> Flatten` | Flatten one level of nesting |
| `Compact` | `list -> Compact` | Remove nil entries |
| `Unique` | `list -> Unique` | Remove repeated elements by `==`, keeping each first occurrence in order: `[1, 1.0, 2] -> Unique` is `[1, 2]` |
| `Contains` | `list -> Contains(value)` | True if element exists in list. Works on slices/arrays only (not strings). |

**Empty collection behavior:**

- `All` returns `true` on empty (vacuous truth)
- `Any` returns `false` on empty
- `AllOrNone` returns `true` on empty (vacuous truth)
- Nil inputs are treated as empty collections
- `Min` and `Max` with no argument, and `Reduce` with no initial value, are an evaluation error on empty, and are refused at load where the check knows the list is empty: `[] -> Min`, `nil -> Sort -> Min` and `tags -> Filter { false } -> Min` do not load
- `First`, `Last` and an index read from a list the check knows is empty are always `nil`, and the next stage judges them as it judges the `nil` literal: `([] -> First) -> Upper` is refused

### Math Functions

| Function | Signature | Description |
| -------- | --------- | ----------- |
| `Abs` | `n -> Abs` | Absolute value |
| `Min` | `a -> Min(b)` or `list -> Min` | The lesser of two values, or the least element of a list. With an argument both sides are scalars: a list receiver or a list argument is refused. `nil` ranks below every value, so `a -> Min(nil)` is `nil` |
| `Max` | `a -> Max(b)` or `list -> Max` | The greater of two values, or the greatest element of a list. With an argument both sides are scalars: a list receiver or a list argument is refused. `a -> Max(nil)` is `a` |
| `Floor` | `n -> Floor` | Round down to a whole number; an Integer is unchanged and a Float yields a Float (2.5 -> Floor is 2.0) |
| `Ceil` | `n -> Ceil` | Round up to a whole number; an Integer is unchanged and a Float yields a Float (2.5 -> Ceil is 3.0) |
| `Round` | `n -> Round` | Round to the nearest whole number, half to even; an Integer is unchanged and a Float yields a Float (2.5 -> Round is 2.0) |
| `Compare` | `a -> Compare(b)` | Three-way comparison: -1, 0, or 1 |

### Control Flow Functions

| Function | Signature | Description |
| -------- | --------- | ----------- |
| `Then` | `val -> Then \|$v\| { expr }` | Execute body when val is non-nil; returns nil otherwise. Typed as the body, and as nil over a receiver that is always nil |
| `Lest` | `val -> Lest { expr }` | Execute body when val is nil; returns val otherwise. A lambda parameter is refused at load. Typed as the join of receiver and body, or as the receiver when that is never nil |
| `With` | `val -> With \|$v\| { expr }` | Bind value to parameter and execute body |
| `Default` | `val -> Default(fallback)` | Return fallback if val is nil. Typed as the join of receiver and fallback, or as the receiver when that is never nil |
| `Coalesce` | `a -> Coalesce(b, c, ...)` | Return first non-nil value. Typed as the join of receiver and every argument, down to the first that is never nil |

The nil guards are typed by one rule: each yields one of its alternatives, and the checker types the result as what every alternative it can yield agrees on. Alternatives of different kinds are refused at load (`E_INVALID_INVARIANT`) — `(name -> Coalesce(1)) -> Upper`, `(note -> Lest { 1 }) -> Upper`, and `note -> Lest { true }`, which evaluates to a string when `note` is present. The nil literal stands in for any receiver and `[]` for any list. Two instance types agree on the members both declare, so after `(A_SLOT -> Default(B_SLOT))` a member the two declare with different kinds is `E_INVALID_INVARIANT`, and a member declared on one type alone is `E_UNKNOWN_PROPERTY`, unless a syntax error may have cost the other type a member, the other type has a supertype that did not resolve, or it is in or below an inheritance cycle of two or more types.

### Type Functions

| Function | Signature | Description |
| -------- | --------- | ----------- |
| `TypeOf` | `val -> TypeOf` | DSL type name as string: `"nil"`, `"boolean"`, `"integer"`, `"float"`, `"string"`, `"list"`, or `"map"` (`"unknown"` for anything else). The name comes from the value, not the declared property type; validation stores `Timestamp`, `Date` and `UUID` as text, so all three yield `"string"` |
| `IsNil` | `val -> IsNil` | True if value is nil |

---

## Composed Expression Examples

### Validate all active items have names

```yammm-snippet
! "active_items_named" ITEMS -> Filter |$i| { $i.active } -> All |$i| { $i.name -> Len > 0 }
```

### Compute total and validate minimum

```yammm-snippet
! "minimum_order_value" ITEMS -> Map |$i| { $i.price * $i.quantity } -> Sum >= 10.0
```

### Conditional validation with nil guard and pipeline

```yammm-snippet
! "normalized_name" name -> Lower -> Trim -> Then |$n| { $n -> Len > 0 } -> Default(true)
```

### Reduce without init (first element as seed)

```yammm-snippet
! "max_score" scores -> Reduce |$max, $s| { $max -> Max($s) } >= 50
```
