# The YAMMM Language Specification

## Introduction

This is the reference manual for YAMMM, a language for schemas: types, their properties, their relationships and their constraints. [API.md](API.md) documents the Go library.

The [Grammar Summary](#grammar-summary) is the normative statement of the syntax.

## Notation

The syntax is specified using [Extended Backus-Naur Form (EBNF)](https://en.wikipedia.org/wiki/Extended_Backus%E2%80%93Naur_form):

```text
Production  = production_name "=" [ Expression ] "." .
Expression  = Alternative { "|" Alternative } .
Alternative = Term { Term } .
Term        = [ label "=" ] ( production_name | token [ "..." token ] | Group | Option | Repetition | Description ) .
Description = "/*" /* informal prose */ "*/" .
Group       = "(" Expression ")" .
Option      = "[" Expression "]" .
Repetition  = "{" Expression "}" .
```

Productions are expressions constructed from terms and the following operators, in increasing precedence:

```text
|   alternation
()  grouping
[]  option (0 or 1 times)
{}  repetition (0 to n times)
```

Names follow three conventions:

- **UPPER_SNAKE** names a lexical token, such as `UC_WORD`. `BOOLEAN` is the exception: a non-terminal for the words `true` and `false`.
- **CamelCase** names a syntactic non-terminal.
- A **lower-case** name is a helper non-terminal with a production of its own, such as `upper_letter`. In the notation above, `production_name`, `label` and `token` stand for what they say.

Literal tokens are enclosed in double quotes `""` or back quotes `` ` ``. A `label=` prefix names the field the parser binds, and the Grammar Summary omits it. A `/* … */` description is informal prose for a rule that is not written out. A `//` comment is commentary, not grammar.

Inside a production, `"a" ... "z"` is the closed set of characters from `a` to `z`. Elsewhere, `...` marks an omission.

## Source Code Representation

Source code is Unicode text encoded in UTF-8. The text is not canonicalized: an accented code point differs from a letter followed by a combining accent. Upper and lower case letters are different characters. In this document, a _character_ is a Unicode code point.

A byte sequence that is not valid UTF-8 is `E_SYNTAX`, and so is the NUL character (U+0000), which a string literal writes as `\0`. Inside a comment, a string literal or a regex literal, each run of one kind draws one report. Anywhere else the sequence is an unexpected token. Recovery from it can skip a later sequence, which then draws no report.

A schema file can start with one UTF-8 byte order mark (U+FEFF). It is no token, but line 1's columns count it. For a file it reads from disk, the language server does not count it. `yammm fmt -l` lists a file that starts with a mark, and `yammm fmt --write` removes it.

A byte order mark anywhere else is `E_SYNTAX`, inside a comment or a literal too. A string literal writes the character as `\uFEFF`. `yammm fmt` keeps a mark inside a comment or a string literal and does not refuse it.

### Characters

A line comment, a string literal and a regex literal cannot cross a newline. A block comment can:

```text
newline    = /* the Unicode code point U+000A or U+000D */ .
line_char  = /* a Unicode code point except newline, U+0000 and U+FEFF */ .
```

### Letters and Digits

**Identifier characters are ASCII only**: `Pérson` is not one identifier.

```text
upper_letter  = "A" ... "Z" .
lower_letter  = "a" ... "z" .
decimal_digit = "0" ... "9" .
```

## Lexical Elements

### Comments

A **line comment** starts with `//` and stops at the end of the line:

```yammm
// This is a line comment
type Person {
    name String required  // inline comment
}
```

A **block comment** starts with `/*` and ends with `*/`, and can span lines:

```yammm
/* This is a block comment
   that spans multiple lines */
type Person {
    name String required
}
```

A block comment is the documentation of the declaration it directly precedes: a schema, type, property, edge property, association, composition, data type, invariant or type-level annotation. Anywhere else it is `E_SYNTAX`:

- before an import, after the last declaration, before a closing brace, or alone in a body
- between a declaration's tokens, or before a property annotation
- inside an argument list or an `extends` list
- before another block comment

Each misplaced comment draws one `E_SYNTAX`, and the construct around it is read as if the comment were absent. A comment draws nothing when recovery skips it, or when it directly precedes a construct that fails.

A line comment is legal at each of those positions. It ends its line, so a property annotation after it is refused by [Placement on the line](#annotations).

The documentation is the comment's lines, joined by U+000A:

- A newline is U+000A, U+000D or a CR LF pair.
- The spaces and tabs that end a line are removed. A line that holds nothing else is empty.
- The empty lines before the first text and after the last are removed, and so are the spaces and tabs between `/*` and text on its line.
- Each line that begins after a newline loses the leading spaces and tabs that all such lines with text share. They are compared byte by byte, so a tab and spaces share none.
- When text follows `/*` on its line, a line loses them only up to the column where that text starts. Columns count from 0 at the line's start: a tab moves to the next multiple of four, and any other character moves one column.

In the example above, the second line of the documentation is `that spans multiple lines`.

The documentation is a Go doc comment ([go.dev/doc/comment](https://go.dev/doc/comment)): its paragraphs, headings, lists, code blocks and links read as Go reads them, and any other text reads literally. `[Name]` links the type `Name` that the declaring schema declares, and `[alias.Name]` one it imports under `alias`. The Markdown reference, the generated Go and the language server's hover each write it in their own form.

A comment cannot start inside a string literal or inside another comment.

### Tokens

There are four classes of token: identifiers, keywords, operators and punctuation, and literals. White space is spaces (U+0020), horizontal tabs (U+0009), carriage returns (U+000D) and newlines (U+000A).

### Identifiers

There are two classes of identifiers.

An **upper-case identifier** names a type, a data type or an import alias. A relationship name takes the narrower `RelationName` form under [Associations](#associations):

```text
UC_WORD = upper_letter { upper_letter | lower_letter | decimal_digit | "_" } .
```

A **lower-case identifier** names a property, an annotation or an import alias:

```text
LC_WORD = lower_letter { upper_letter | lower_letter | decimal_digit | "_" } .
```

Examples:

```text
Person          // type name (UC_WORD)
Car             // type name (UC_WORD)
OWNER           // relationship name (UC_WORD)
name            // property name (LC_WORD)
firstName       // property name (LC_WORD)
regNbr          // property name (LC_WORD)
```

### Keywords

These words are reserved:

**Schema keywords:**

```text
schema    import    as
```

**Type keywords:**

```text
type      abstract    part    extends
```

**Property keywords:**

```text
required    primary
```

**Multiplicity keywords:**

```text
one    many
```

**Expression keywords:**

```text
in
```

**Data type keywords:**

```text
Integer    Float    Boolean    String    Enum    Pattern
Timestamp    Date    UUID    Vector    List
```

**Boolean literals:**

```text
true    false
```

**Nil literal:**

```text
nil
```

**Reserved identifiers**: `datatype` and `includes`, which the grammar does not use.

These reserved words can name a property:

```text
schema    type    datatype    required    primary    extends
includes    abstract    one    many    import
```

Six spellings cannot name a property: `as`, `part`, `in`, `true`, `false` and `nil`. Each is refused where the property is declared.

A type's property named `self` is `E_INVALID_NAME` at its declaration, because `self` is the instance in every invariant. A relation named `SELF` is legal.

### Operators and Punctuation

The following character sequences represent operators and punctuation:

```text
+     -     *     /     %           // arithmetic
==    !=    <     <=    >     >=    // comparison
&&    ||    !                       // logical
=~    !~                            // regex match
in                                  // membership
->                                  // pipeline/function call
-->                                 // association
*->                                 // composition
@     @@                            // annotation (property / type level)
.                                   // property access
?                                   // ternary conditional
{     }                             // braces
[     ]                             // brackets
(     )                             // parentheses
,     :     =     /     |     _     // punctuation
```

### Numeric Literals

There are two kinds of numeric literals:

```text
INTEGER = decimal_digit { decimal_digit } .
FLOAT   = decimal_digit { decimal_digit } "." decimal_digit { decimal_digit } [ exponent ] .
exponent = ( "e" | "E" ) [ "+" | "-" ] decimal_digit { decimal_digit } .
```

Examples:

```text
42
0
1000
3.14
2.5e10
1.0e-5
```

A numeric literal holds no sign. A `-` directly before it is its sign in an `Integer` or a `Float` bound, and in an expression where an operand can stand. So `-9223372036854775808`, the least `Integer`, is one literal. After a left operand, the `-` is subtraction.

A `FLOAT` literal is read as its nearest `float64`, so `1.0e-400` is `0.0`. An `INTEGER` literal outside the range of `int64` is refused, except in a `Float` bound, which reads it as its nearest `float64`. A literal that no finite `float64` holds, such as `1.0e999`, is refused.

### String Literals

A string literal is enclosed in single or double quotes:

```text
STRING          = `"` { string_char | escape_sequence } `"` |
                  `'` { string_char | escape_sequence } `'` .
string_char     = /* line_char except the enclosing quote and `\` */ .
escape_sequence = `\` ( "b" | "t" | "n" | "f" | "r" | "u" | "x" | "0" | `"` | "'" | `\` ) .
```

The escape sequences are:

```text
\b   U+0008 backspace
\t   U+0009 horizontal tab
\n   U+000A line feed or newline
\f   U+000C form feed
\r   U+000D carriage return
\\   U+005C backslash
\'   U+0027 single quote
\"   U+0022 double quote
\uXXXX       Unicode code point (4 hex digits)
\xXX         byte value (2 hex digits)
\0           U+0000 null character
```

A backslash before any other character does not lex. `\0` is not an octal prefix: `'\012'` is the null character followed by `12`.

**A string's value is valid UTF-8.** `\xXX` writes one byte, so `"\xc3\xa9"` is `é`, and `"\xff"` is refused. A `\uXXXX` escape that names a surrogate (U+D800 to U+DFFF) is refused too. The refusal is `E_SYNTAX`, or `E_INVALID_INVARIANT` inside an invariant expression. An annotation argument with such an escape keeps its written spelling as a bare literal instead.

The quote character that does not delimit the literal can appear unescaped.

Examples:

```text
"hello"
'world'
'say "hi"'
"line1\nline2"
"path\\to\\file"
"unicode: \u00e9"
```

### Regular Expression Literals

A regular expression literal is enclosed in forward slashes:

```text
REGEXP      = "/" { regexp_char | `\` line_char } "/" .
regexp_char = /* line_char except "/" and `\` */ .
```

The content follows Go's `regexp` package syntax.

Examples:

```text
/.+@.+/              // simple email pattern
/^[A-Z][a-z]+$/      // capitalized word
/\d{3}-\d{4}/        // phone number pattern
```

> **A `/` starts a regex literal when another `/` follows on the same line.** So `(0.0 / 0.0) == (0.0 / 0.0)` does not parse, and neither does `(x / 2.0) > 0.0 // halve it`. Write one division per line, and put the comment on its own line.
>
> A `//` always starts a line comment. A `/*` starts a block comment only when a `*/` follows it. Without one, it starts a regex literal when another `/` follows on its line.

### Boolean Literals

```text
BOOLEAN = "true" | "false" .
```

### Variables

Variables are used in expressions:

```text
VARIABLE = "$" ( decimal_digit { decimal_digit } | LC_WORD | UC_WORD ) .
```

Examples:

```text
$0          // positional variable
$1          // positional variable
$self       // self reference in invariants
$item       // named parameter in lambda
$acc        // accumulator in reduce
$WORKS_AT   // a relation, by its declared name
```

## Schemas

A YAMMM file defines a single schema.

### Schema Declaration

Every YAMMM file begins with a schema declaration:

```text
Schema     = SchemaName { ImportDecl } { TypeDecl | DataTypeDecl } EOF .
SchemaName = [ DOC_COMMENT ] "schema" STRING .
```

```yammm
schema "Vehicles"
```

The literal's text must be an ASCII letter followed by ASCII letters, digits and underscores. A reserved word is legal. Any other text, such as `"Vehicle Management"`, `"my-schema"` or the empty string, is `E_INVALID_NAME`, and the file then has no schema name. Escapes are read first, so `schema "my\x5fschema"` names `my_schema`.

A documentation comment can precede the declaration:

```yammm
/* Vehicle management schema
   Defines cars, dealers, and their relationships */
schema "Vehicles"
```

### Imports

Imports share types across schema files. They follow the schema name and precede every type and data type declaration:

```text
ImportDecl = "import" path=STRING [ "as" alias=AliasName ] .   // labels: see Notation
AliasName  = UC_WORD | LC_WORD .
```

Examples:

```yammm
schema "Vehicles"

import "./parts"                    // alias: parts (derived from path)
import "./common/types" as common   // explicit alias
```

**Path resolution:**

- A relative path (`./parts`, `../common`) is resolved as text against the importing file's directory.
- A module-style path (`internal/common`) is resolved against the module root.
- `.yammm` is appended to a path that does not end in it.
- The path names a file. An empty path, a path that ends in `/`, and a path whose last segment is `.` or `..` draw `E_IMPORT_RESOLVE`.
- Each element of the path is spelled as the disk spells it, even where the filesystem ignores case or Unicode normalization. `./Common` for `common.yammm` draws `E_IMPORT_RESOLVE`. The importing file's own directory is not judged.
- Two files whose paths differ in Unicode normalization alone are one source, so a load takes one of them. An import that reaches the other draws `E_IMPORT_RESOLVE`.
- A directory that holds such an element and that the load cannot list draws the Fatal `E_LOAD_IO_FAILURE` at the declaration. The report names the directory, or the file when the read of the file fails first.

**The module root** of a schema file on disk is the first of these:

1. the root the caller supplied (`WithModuleRoot`, or the `--module-root` flag)
2. the nearest ancestor directory that holds a `yammm.mod` marker file
3. the schema file's own directory

The language server follows the same rule, and an editor's workspace folder is no module root. The ancestors are those of the symlink-resolved path, so a marker that only a symlinked spelling reaches is not consulted. Under a supplied root no marker is read.

A marker file holds at most 64 KiB, and only blank lines and comment lines. A blank line holds only spaces (U+0020) and tabs (U+0009). A comment line's first byte after its spaces and tabs is `#`. A line ends at U+000A, U+000D or a CR LF pair. Any other content, a byte order mark included, fails the load with `E_LOAD_MODULE_ROOT_MALFORMED`.

**Size:** A schema file that a load reads holds at most 16 MiB (16777216 bytes). A larger one is refused before it is parsed, with `E_LOAD_SOURCE_TOO_LARGE` at Error severity. The report stands at the import declaration, and has no position for the entry file. Text passed to `LoadString`, `LoadSourcesWithEntry` or `WithOverlay` has no limit.

**Security:** An import cannot leave the module root. The check follows the rule for the path's text ([File Extension and Conventions](#file-extension-and-conventions)) and precedes every lookup, so it holds for an in-memory source too. The path is cleaned first: `l/../x` is walked as `x`. A `yammm.mod` gives imports read access to its directory's whole subtree.

| Import path | Report |
| ----------- | ------ |
| Its text, extension included, climbs above the root, even when it comes back in by the root's name: `../z/dep` or `../z` from the root directory `z` | `E_PATH_ESCAPE` |
| An absolute symlink is among its first 8 links, wherever the link points | `E_PATH_ESCAPE` |
| A symlink among the walk's first 255 links leads outside the root, and the walk meets a ninth link | `E_PATH_ESCAPE` |
| Any other relative symlink leads outside the root, even when its target comes back in by the root's name | `E_PATH_ESCAPE` |
| The walk meets more than 8 links and stays under the root for its first 255 links | Fatal `E_LOAD_IO_FAILURE` |

When the root defaulted to the schema file's own directory, the message of an import that fails offers a wider root where one can help. A relative path names the same file under every root. So its message offers one only where the path's text climbs above the root, or a relative symlink leads outside it. Any other path names another file under a wider root. So its message offers one, unless the path's own text is what is refused.

A load under `schema.WithSyntheticRoot` reads no disk. An import is looked up only among the sources the caller passed, and a relative import resolves as text against the importing source's key. An import whose key is absolute, such as `/dep`, or climbs above the root is `E_PATH_ESCAPE`. A source key can climb above it.

**Default alias derivation:** Without an `as` clause, the alias is the last path segment, changed in this order:

- The `.yammm` extension is removed.
- Each character other than an ASCII letter, a digit or an underscore becomes an underscore: `address-types` becomes `address_types`.
- `n` is prepended when the first character is not a letter: `3rdparty` becomes `n3rdparty`, and `_internal` becomes `n_internal`.

```yammm
// "./3rdparty" derives alias "n3rdparty" (digit-first, so "n" is prepended)
import "./3rdparty"
```

```yammm
// An explicit alias overrides the derived one
import "./3rdparty" as thirdparty
```

Importing one file twice draws `E_DUPLICATE_IMPORT`, however the aliases differ.

**Reserved keyword restriction:** An alias cannot be a reserved word ([Keywords](#keywords)). A written one is `E_SYNTAX`, and a derived one is `E_INVALID_ALIAS`. Such an import declares no alias, but its file is still loaded and judged, and it still counts as an import. A reference through the alias its path derives is `E_UNKNOWN_TYPE`, or `E_SYNTAX` when that alias is itself reserved.

**Refused paths:** An import whose path is refused on its text draws only its `E_IMPORT_RESOLVE`, and derives no alias. A reference through the alias the path would derive draws nothing, as for any failed import, unless another declaration holds that alias. When the path names no file, the reference is `E_UNKNOWN_TYPE`.

**Qualified references:** An imported type or data type is referenced with its alias:

```yammm-snippet
type Car {
    color common.Color required      // qualified datatype reference
    --> WHEELS (one:many) parts.Wheel // qualified type reference
}
```

A local data type and an imported one can share a name:

```yammm-snippet
// common.yammm
schema "Common"
type Money = Float[0, _]
```

```yammm-snippet
// main.yammm
schema "Main"
import "./common" as common

type Money = Integer[0, _]  // local datatype (different constraint!)

type Product {
    id String primary
    count Money required            // uses local Money (Integer)
    price common.Money required     // uses imported Money (Float)
}
```

**Import cycles:** An import cycle is refused with `E_IMPORT_CYCLE`.

## Types

A type is a named structure with properties, relationships and constraints.

### Type Declaration

```text
TypeDecl = [ DOC_COMMENT ] [ "abstract" | "part" ] "type" TypeName [ ExtendsClause ] "{" TypeBody "}" .
TypeName = UC_WORD .
TypeBody = { Property | Association | Composition | Invariant | TypeAnnotation } .
```

A basic type declaration:

```yammm
type Person {
    name String required
    age Integer[0, 150]
}
```

A schema declares a name once, as a type or as a [data type alias](#data-type-aliases). A second declaration of the name, of either kind, is `E_DUPLICATE_TYPE` at that declaration. When its kind differs from the first one's, it declares nothing. Names are compared exactly, so `Person` and `PERSON` are two names. An imported name is reached through its alias and never meets a local one.

A declaration that does not parse still declares the name its head writes after `type`, such as `Money` in `type Money = Integer[0 5]`. A reference to the name draws no `E_UNKNOWN_TYPE`, and another declaration of it is `E_DUPLICATE_TYPE`. A declaration in text that recovery skipped declares nothing.

### Type Identity

A type's identity is the pair (schema source, type name). An imported `Person` and a local `Person` are two types.

### Type Modifiers

An **abstract type** has no instances. Other types extend it:

```yammm
abstract type Vehicle {
    vin String primary
}

type Car extends Vehicle {
    model String required
}
```

A **part type** is the target of compositions. A part is owned by its parent and embedded in it:

```yammm
part type Wheel {
    position Enum["FL", "FR", "RL", "RR"] required
    size Integer[14, 22] required
}

type Car {
    *-> WHEELS (one:many) Wheel
}
```

### Immutability

A loaded schema is immutable and safe for concurrent reads.

### Inheritance

A type extends one or more supertypes:

```text
ExtendsClause = "extends" TypeRef { "," TypeRef } [ "," ] .
TypeRef       = [ qualifier=AliasName "." ] name=TypeName .
```

Multiple inheritance is supported:

```yammm
abstract type Named {
    name String required
}

abstract type Timestamped {
    createdAt Timestamp required
}

type Document extends Named, Timestamped {
    content String required
}
```

Inheritance rules:

- A type inherits the properties, associations, compositions, invariants and annotations of its supertypes.
- `extends` gives no substitution. A relation that targets a supertype holds no instance of a subtype, and an instance validates against the type it names alone.
- A supertype is abstract, or of the subtype's own kind. Any other supertype is `E_INVALID_SUPERTYPE`, at its name in the `extends` clause.
- A part type carries no association, declared or inherited (`E_INVALID_ASSOCIATION_TARGET`).
- A supertype that one `extends` clause names twice counts once.

**Linearization order:** Ancestors are flattened **ancestors-first**. Each supertype's ancestors precede it, left to right across the `extends` clause, and only the first occurrence of a type is kept. For `D extends C`, `C extends B`, `B extends A` the order is `[A, B, C]`. For `D extends B, C`, with both extending `A`, it is `[A, B, C]`.

1. A type's own declarations come first.
2. Inherited **properties, relations and type-level annotations** follow in linearization order.
3. Inherited **invariants and property-level annotations** come from each direct supertype's merged set. See **Invariants** below and [Annotation Inheritance](#annotation-inheritance).

**Inheritance cycles:** A type that reaches itself through `extends` is refused with `E_INHERIT_CYCLE`. Types that extend one another are one group and draw one issue, at the group's first-declared type. The message names the shortest cycle through that type, and the related locations are the `extends` references inside the group. Those references are not followed: a type in the group holds its own members and those of its supertypes outside the group. A finding that the cycle does not decide is still reported.

**Incomplete types:** A type is _incomplete_ when one of these may hide a member from it:

- Its body, or an ancestor's body, may have lost a member to a syntax error.
- A supertype, or an ancestor's supertype, did not resolve.
- It is in or below an inheritance cycle of two or more types.

An incomplete type is judged on the members it holds. A finding that a hidden member could decide is withheld: an absent primary key, an unknown member, or a key's shape. So an invariant can read a name that the type does not declare, bare, as a `$` variable or on an instance. A relation's name in another case is still `E_INVALID_NAME`.

A body may have lost a member when it ends without its closing brace. It may also have lost one when the skipped text holds, outside parentheses that close, an upper-case word or a token that can begin a member. An annotation's name and an argument list whose parentheses close lose none.

**Conflicts:** Two definitions of one member that cannot be merged are a conflict. It is reported once, at the type where the two first meet:

- A type does not repeat a conflict between two inherited definitions that a direct supertype already judged, or carried from a supertype that did. A definition equal to a judged one counts as that one.
- A type below an inheritance cycle does not report two definitions when the cycle's members declare both, or declare equal ones, themselves or through their supertypes. A conflict that remains once the cycle is fixed is reported then.
- The number of conflicts does not depend on the order of the `extends` clause.

**Undecided definitions:** A property or a relation is _undecided_ when a name in it did not resolve, or when the parser refused an argument in it. That cause is already reported. An undecided definition is in conflict only when no value of the unknown part could merge the two. A definition with a refused argument keeps its kind and its other arguments. An unbounded limit (`_`) and a bound at its domain's edge are known. So is a type that is reported and still built, such as `String[5, 1]`. The other definitions of the member are judged as usual.

**Property conflict resolution:** A declaration narrows another when the two are equal, or when it is a valid narrowing (see [Constraint Narrowing](#constraint-narrowing)).

| Situation | Result |
| --------- | ------ |
| Child re-declares with a constraint that narrows every inherited one | Child's version is used |
| Child does not re-declare, and one inherited declaration narrows every other | That declaration is used |
| Child re-declares with a constraint that does not narrow an inherited one | `E_PROPERTY_CONFLICT` |
| Child does not re-declare, and no inherited declaration narrows every other | `E_PROPERTY_CONFLICT` |

Equal declarations can differ in their documentation and in the data type they name. Among them, the type holds the one its first direct supertype holds, skipping a supertype that another one extends.

`E_PROPERTY_CONFLICT` is reported once per type and property. When the type declares the property, the related locations name that declaration and each inherited one it cannot narrow, and the message names the first of those. Otherwise they name every inherited declaration, and the message names two that conflict.

A child's declaration conflicts with each inherited one it cannot narrow. Two inherited declarations conflict when neither can narrow the other. An undecided declaration can narrow, or be narrowed, unless the known parts rule it out:

- The primary status differs, or the narrower one makes a required property optional.
- The kinds differ. A `List` of an unresolved name is still a `List`.
- A bound of the narrower one lies beyond the other's, at an end that neither lost. This includes `List` length bounds at any depth.
- The two ranges share no value.
- More `Enum` values of the narrower one lie outside the other's set than the other lost.
- Both keep a `Vector` dimension, and the two differ.

So `x List<Nope>` against `x Integer` is a conflict, and `x Nope` against `x Integer[0, 5]` is not. `x Integer[0, 5]` re-declared as `x Integer[9223372036854775808, 10]` is a conflict, because no minimum makes a maximum of 10 narrow one of 5.

A child's undecided declaration is also a conflict when two inherited ones that first meet there have no common narrowing: different kinds, ranges that share no value, complete `Enum` sets that share no value, or different known `Vector` dimensions. So `p Nope` over an inherited `p Integer` and `p String` is one conflict. Its related locations name the three declarations, and its message names the inherited two. An inverted range decides nothing here.

When the child does not re-declare and no inherited declaration narrows every other, the type holds the first definition of unknown type in linearization order, or else the first definition. A rule that reads the property's kind reports nothing when that kind is unknown.

**Relations:** A type declares one relation per field, and names that differ only in case name one field. A later relation of the field, of either kind, is `E_DUPLICATE_RELATION` at its declaration and is not a member.

Two relations of one kind and field are equal when their spelling, target, multiplicity and edge-property set are equal. Equal ones merge. Others draw `E_RELATION_COLLISION`, and identical rivals are one collision. The related locations name the kept definition and one group of identical rivals. A type where a new pair meets judges every definition of the field again.

An association and a composition of one field draw `E_RELATION_COLLISION` too. It stands at the type's own declaration when the type declares one of the two. Otherwise it stands on the type, unless a direct supertype already carries both. The related locations name both.

Two relations with an undecided part collide when they differ in a part that both know: the spelling, the multiplicity, the resolved target, the edge-property set, or an edge property's optionality, kind or kept arguments. Two `Enum` sets differ when no lost value can make them equal. The collision is reported against the first decided definition in linearization order. When none is decided, it is reported against the first declared one that collides. An undecided rival joins each group of identical rivals that it could equal, or else groups with the undecided ones like it.

**Invariants:** An invariant's message is its identity. It must not be empty (`E_INVALID_INVARIANT`), and one type cannot declare it twice (`E_DUPLICATE_INVARIANT`). A type holds its own invariants first, then each direct supertype's merged set in the order of the `extends` clause. A supertype that another listed one extends contributes through that one. A type's own invariant replaces every inherited one with its message, at any depth.

Two inherited definitions of one message must hold the same expression, or they draw `E_INVARIANT_CONFLICT`. The message names two that differ, and the related locations name the kept definition and every rival. Expressions are compared by structure: `n > 1` and `n > 1.0` hold different literals, and `n > -(1)` negates a literal where `n > -1` holds one. A literal that its own diagnostic refuses matches any literal of its kind.

### Constraint Narrowing

A re-declared property must _narrow_ the inherited one: it keeps the kind, and the inherited constraint accepts every value that the new one accepts.

| Constraint | Narrowing Rule |
| ---------- | -------------- |
| `String` | Child min length >= parent min AND child max length <= parent max |
| `Integer` | Child min >= parent min AND child max <= parent max |
| `Float` | Child min >= parent min AND child max <= parent max |
| `Enum` | Child values must be a subset of parent values |
| `List` | Element constraint narrows AND length bounds narrow |
| `Boolean`, `Timestamp`, `Date`, `UUID` | Equal only (no parameterized narrowing) |
| `Pattern` | Equal only (pattern strings must match) |
| `Vector` | Equal only (dimension must match) |

Data type aliases are resolved first. An optional property can become required, and a required one cannot become optional. Primary key status cannot change.

A bound at its domain's edge admits every value there, so the load drops it:

- a `String` or `List` length minimum of `0` or maximum of `9223372036854775807`
- an `Integer` minimum of `-9223372036854775808` or maximum of `9223372036854775807`
- a `Float` minimum of `-1.7976931348623157e308` or maximum of `1.7976931348623157e308`

So `String[0, 10]` is `String[_, 10]`: the two are equal, hash alike and print as `String[_, 10]`. A bound at the other end, such as `Integer[_, -9223372036854775808]`, is kept. A `Float` bound of `-0` is the bound `0`, so `Float[-0.0, 5.0]` prints as `Float[0, 5]`.

### Type References

A type reference is local, or qualified with an import alias:

```yammm-snippet
type Car {
    --> OWNER Person                    // local type reference
    --> DEALER (one) dealers.Dealer     // qualified reference
}
```

## Properties

Properties are the data fields of a type.

### Property Declaration

```text
Property     = [ DOC_COMMENT ] PropertyName DataTypeRef [ "primary" | "required" ] { Annotation } .
PropertyName = LC_WORD .   // except as, part, in, nil, true, false
```

A type's property cannot be named `self` ([Keywords](#keywords)).

**Names match exactly.** Instance data holds a property under its name, a relation under its [field name](#associations), an edge property under its name and a foreign-key field under its `_target_` name. A key in another case is an unknown field (`E_UNKNOWN_FIELD`, or `E_UNKNOWN_EDGE_FIELD` in an edge object). An invariant reads a property by its name and a relation by its declared name, as a bare name, a `$` variable or a member after `.`. A read in another case is refused at load where the checker knows the type read from.

### Property Modifiers

**Primary properties** are the type's identity. They are implicitly required:

```yammm
type Car {
    vin String primary      // primary key
    regNbr String required
}
```

Every concrete type must declare or inherit a primary property. One that has none is refused with `E_NO_PRIMARY_KEY`. Abstract types and part types are exempt. So is an [incomplete type](#inheritance), and a type whose declared primary property is refused as a key (`E_INVALID_PRIMARY_KEY_TYPE`).

Several primary properties form a composite key. The key order is the type's own primary properties in declaration order, then inherited ones in [linearization order](#inheritance). An instance's key, a stored key, a key read as a list and the structural hash follow it.

**Required properties** must be present in every instance:

```yammm
type Person {
    name String required    // must be present
    age Integer             // optional
}
```

A property with neither modifier is **optional**.

**A `null` value is an absent value**, for a property, an edge property and a relation:

- A required property draws `E_MISSING_REQUIRED`.
- A required composition draws `E_UNRESOLVED_REQUIRED_COMPOSITION`.
- A required association draws `Graph.Check`'s `E_UNRESOLVED_REQUIRED` with the reason `absent`.
- An optional property or relation is dropped.

The key of a `null` is still matched to a member, and is an unknown field when it names none.

**A `null` inside a value is refused:**

- A foreign-key component draws `E_TYPE_MISMATCH`.
- An element of a `(many)` association array, or a composition child, draws `E_EDGE_SHAPE_MISMATCH`.
- An element of a `List` or a `Vector` fails the element constraint, so `["a", null]` is refused for a `List<String>`.

**The empty string is a value.** `""` satisfies `required` and is accepted as a primary key. `String[1, _]` excludes it.

#### Primary Key Types

A primary key is a `String`, a `UUID`, a `Date` or a `Timestamp`. Any other type is `E_INVALID_PRIMARY_KEY_TYPE`. Data type aliases are resolved first: `type VIN = String[17, 17]` makes `vin VIN primary` valid.

### Relationship Properties

An association can have properties of its own, declared in its body:

```text
RelProperty = [ DOC_COMMENT ] PropertyName DataTypeRef [ "required" ] .
```

```yammm-snippet
type Person {
    --> WORKS_AT Company {
        startDate Date required
        title String
    }
}
```

An edge property cannot be a `Vector` or a `List` (`E_INVALID_EDGE_PROPERTY_TYPE`). It takes neither `primary` nor an annotation, and is optional unless it is `required`.

## Data Types

YAMMM has built-in data types and user-defined aliases.

### Built-in Data Types

```text
DataTypeRef = BuiltIn | QualifiedAlias .
BuiltIn     = IntegerT | FloatT | BoolT | StringT | EnumT | PatternT |
              TimestampT | DateT | UUIDT | VectorT | ListT .
```

#### Integer

A signed integer with optional bounds:

```text
IntegerT = "Integer" [ "[" min "," max "]" ] .
min      = [ "-" ] ( "_" | INTEGER ) .
max      = [ "-" ] ( "_" | INTEGER ) .
```

The underscore `_` is an unbounded limit. A minus sign before `_` has no effect, and draws `E_INVALID_CONSTRAINT` at Warning severity.

Examples:

```yammm-snippet
age Integer                  // unbounded integer
age Integer[0, 150]          // 0 to 150 inclusive
count Integer[1, _]          // minimum 1, no maximum
index Integer[_, 99]         // no minimum, maximum 99
temperature Integer[-40, 50] // negative lower bound
```

Validation accepts a signed or an unsigned integer in the `int64` range, and a named type over one. It refuses a pointer, and every float, whole or not. In a data document the value is an integer literal with no `.`, `e` or `E`: `5.0` and `1e2` are refused. An integer literal outside the `int64` range is refused, and is never read as its nearest float. A `.ys` snapshot stores such a literal as its text, and revalidation refuses it.

#### Float

A floating-point number with optional bounds:

```text
FloatT = "Float" [ "[" min "," max "]" ] .
min    = [ "-" ] ( "_" | INTEGER | FLOAT ) .
max    = [ "-" ] ( "_" | INTEGER | FLOAT ) .
```

`_` and a minus sign before it mean what they mean for `Integer`.

Validation accepts a float, or an integer, which is widened to `float64`. It refuses `NaN` and the infinities. In a JSON data document the value is any number literal, read as its nearest `float64`, so `-0` keeps its sign. A literal that no finite `float64` holds, such as `1e400`, is refused.

A `.ys` snapshot reads a number literal under a `Float` in the same way, with or without revalidation. `5` loads as `5.0`, and `9007199254740993` as `9007199254740992.0`, which the next write states. A literal that no finite `float64` holds stays as written, and revalidation refuses it.

Examples:

```yammm-snippet
temperature Float            // unbounded float
percentage Float[0.0, 100.0] // 0 to 100 inclusive
ratio Float[0, 1.0]          // 0 to 1 inclusive
latitude Float[-90.0, 90.0]  // negative lower bound
```

#### Boolean

`true` or `false`:

```text
BoolT = "Boolean" .
```

Example:

```yammm-snippet
active Boolean
isPublished Boolean required
```

#### String

UTF-8 text with optional length bounds, counted in runes:

```text
StringT = "String" [ "[" minLen "," maxLen "]" ] .
minLen  = "_" | INTEGER .
maxLen  = "_" | INTEGER .
```

Examples:

```yammm-snippet
name String                  // unbounded string
name String[1, 100]          // 1 to 100 runes
code String[3, 3]            // exactly 3 runes
notes String[_, 1000]        // maximum 1000 runes
```

#### Enum

One of a fixed set of strings:

```text
EnumT = "Enum" "[" STRING "," STRING { "," STRING } [ "," ] "]" .
```

An `Enum` has at least two options, distinct and non-empty. The count is of the values written: `Enum["a"]` is refused for its count, while `Enum["a", "a"]` and `Enum["a", ""]` each draw one report, at the second value.

Options are compared by their bytes, with no case folding and no Unicode normalization. `Enum["a", "A"]` holds two options, and so does an `Enum` of `"é"` written once precomposed and once decomposed. A value matches only the option that has its bytes.

Examples:

```yammm-snippet
status Enum["pending", "approved", "rejected"]
color Enum["red", "green", "blue"]
priority Enum["low", "medium", "high", "critical"]
```

#### Pattern

A string that matches a regular expression:

```text
PatternT = "Pattern" "[" STRING "]" .
```

Examples:

```yammm-snippet
email Pattern["^[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\\.[a-zA-Z]{2,}$"]
phone Pattern["^\\d{3}-\\d{3}-\\d{4}$"]
```

A `Pattern` takes one pattern, and a second is `E_SYNTAX`. Write another pattern for the value as an invariant: `! "code ends in a digit" code == nil || code =~ /[0-9]$/`.

The pattern matches any part of the value, so `Pattern["or"]` takes `"north"`. Anchor it to match the whole value. A pattern that Go's `regexp.Compile` refuses is `E_INVALID_CONSTRAINT`.

#### Timestamp

A date and a time. It takes no argument:

```text
TimestampT = "Timestamp" .
```

A value is RFC 3339 text at a UTC offset under 24 hours, such as `2026-08-19T12:00:00.5+02:00`, as Go's `time.RFC3339` layout reads it. Fractional seconds are optional. The layout differs from RFC 3339's grammar:

- It takes a comma before the fraction, a one-digit hour, and an offset minute of `60`, which it reads as the next hour.
- It takes no lower-case `t` or `z`, and no leap second (`23:59:60`).

Declare a `String` or a `Pattern` to hold another form, such as a time with no offset.

**Accepted input and stored form.** A `Timestamp` accepts a string or a Go `time.Time`, and **stores a string**: RFC 3339 with nanoseconds (`"2006-01-02T15:04:05.999999999Z07:00"`). A string is parsed and rendered again, so `"…+00:00"` is stored as `"…Z"`, and `".500Z"` as `".5Z"`. The UTC offset is kept. A `time.Time` is rendered first, and that text is judged and stored as a string is. RFC 3339 writes an offset under a minute as `+00:00`, so it is stored as `Z`.

An offset of 24 hours or more is refused, `+24:00` and `+23:60` included. A `time.Time` outside years 0 to 9999 is refused. A `time.Time` decodes and encodes every stored value as written.

Examples:

```yammm-snippet
createdAt Timestamp
seenAt Timestamp required
```

#### Date

A calendar date:

```text
DateT = "Date" .
```

A `Date` accepts a `"YYYY-MM-DD"` string or a Go `time.Time`, and **stores the string**. A `time.Time` is truncated to its calendar day **in its own location**: 00:30 `+02:00` on the 19th is the 19th, and the same instant written 22:30 `Z` is the 18th. A `time.Time` whose text is no `"YYYY-MM-DD"` date, such as one outside years 0 to 9999, is refused.

Example:

```yammm-snippet
birthDate Date
expiryDate Date required
```

#### UUID

A universally unique identifier:

```text
UUIDT = "UUID" .
```

A `UUID` accepts a string or a Go `uuid.UUID`, and **stores the canonical lowercase hyphenated text**. An uppercase, brace-wrapped, `urn:uuid:`-prefixed or unhyphenated spelling is stored as that text.

Example:

```yammm-snippet
externalId UUID
correlationId UUID required
```

#### Vector

A numeric vector of fixed dimension:

```text
VectorT = "Vector" "[" dimensions "]" .
dimensions = INTEGER . /* 1 to 65536 inclusive */
```

Examples:

```yammm-snippet
embedding Vector[768]       // 768-dimensional vector
coordinates Vector[3]       // 3D coordinates
```

Validation accepts a Go slice of numbers, a named type included, or an `immutable.Slice` of numbers. Each element is stored as a `float64`. It refuses a Go array, a pointer to a slice, and a `NaN`, infinite or non-numeric element. A nil slice holds no value.

**Neo4j portability.** Neo4j stores at most 4,096 numbers in a vector. A longer `Vector` is valid yammm. For one, `yammm gen --to cypher` reports `E_NEO4J_UNSUPPORTED_TYPE` and emits nothing for the whole schema, and the `neo4j` write path refuses each value.

#### List

An ordered collection of values of one type:

```text
ListT       = "List" "<" ElementType ">" [ "[" minLen "," maxLen "]" ] .
ElementType = DataTypeRef .
minLen      = "_" | INTEGER .
maxLen      = "_" | INTEGER .
```

The element is any built-in type, `List` and `Vector` included, or a data type alias. The underscore `_` is an unbounded limit.

Examples:

```yammm-snippet
tags List<String>                          // unbounded list of strings
tags List<String[_, 6]>                    // each string max 6 runes
tags List<String>[1, 5]                    // 1 to 5 elements
tags List<String[_, 6]>[1, 5]             // element + length constrained
matrix List<List<Integer>>                 // nested list
embeddings List<Vector[768]>               // list of vectors
```

Each element must pass the element type's constraint, and the length must lie within the bounds. Validation reports the first element that fails and does not check the ones after it.

A `List` nests at most 1,000 levels. A deeper one written in one type is `E_SYNTAX`, at the first `List` past the limit. One that passes the limit through the data types it names is `E_INVALID_CONSTRAINT`, at the declaration of the data type or the property. A declaration that names a data type refused this way does not load, and draws no second report.

**Neo4j portability.** Neo4j has no nested collection type. A list whose *element* is itself a collection (`List<List<T>>`, `List<Vector[N]>`, or a list of a list-typed alias) is valid yammm, with these limits:

- `yammm gen --to cypher` refuses the property with `E_NEO4J_UNSUPPORTED_TYPE` on either edition, and emits **nothing for the whole schema**.
- It judges the property on each concrete type and part type that declares or inherits it. One declared on an abstract type that no such type extends draws nothing.
- When a name breaks the identifier rule of `cypher.Config.CheckIdentifiers`, it reports `E_NEO4J_INVALID_IDENTIFIER` instead.
- The `neo4j` write path refuses a value of such a property, an empty list included.

To write the model to Neo4j, make the inner collection a part type reached by a composition.

**Narrowing:**

Both the element constraint and the length bounds must narrow:

```yammm-snippet
abstract type Base {
    tags List<String>                      // unbounded
}
type Child extends Base {
    tags List<String[1, 50]>[1, 10]       // element + bounds narrowed
}
```

**Data Type Aliases:**

A `List` can be the target of an alias:

```yammm-snippet
type Tags = List<String[1, 50]>[1, 10]
type Article {
    tags Tags required
}
```

### Data Type Aliases

A data type alias names a built-in type:

```text
DataTypeDecl = [ DOC_COMMENT ] "type" TypeName "=" BuiltIn .
```

Examples:

```yammm
type Color = Enum["red", "green", "blue"]
type PositiveInt = Integer[1, _]
type Email = Pattern["^[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\\.[a-zA-Z]{2,}$"]
type Money = Float[0, _]
```

- An alias shares one namespace with the schema's types, so `type Color = String` beside `type Color { ... }` is `E_DUPLICATE_TYPE`.
- The target is a built-in type, so `type Money = PositiveInt` is a syntax error.
- A `List` target can name another alias as its element, declared before or after it (`type Codes = List<Code>`).
- An alias that reaches itself through `List` elements, such as `type Tree = List<Tree>`, does not resolve, and neither does any other alias on the cycle. The cycle is one `E_INVALID_CONSTRAINT`, at its first-declared alias. The message names the cycle.

Using aliases:

```yammm
type Color = Enum["red", "green", "blue"]

type Car {
    paintColor Color required
    accentColor Color
}
```

## Relationships

A relationship between types is an association or a composition.

### Associations

An association is a reference between independent entities:

```text
Association  = [ DOC_COMMENT ] "-->" RelationName [ Multiplicity ] TypeRef
               [ "{" { RelProperty } "}" ] .
RelationName = upper_letter { upper_letter | decimal_digit | "_" } .   // except UUID, a data type keyword
```

A relation name is UPPER_SNAKE. Any other spelling is `E_INVALID_NAME`, or `E_SYNTAX` for a [keyword](#keywords). Its **field name**, the key that holds it in instance data, is the name in lower case: `WORKS_AT` arrives as `works_at`, and under no other spelling.

An invariant reads the relation by its declared name alone (`WORKS_AT`, `$self.WORKS_AT`, `$WORKS_AT`). Any other casing, the field name included, is `E_INVALID_NAME` at load where the checker knows that the value read from is an instance of a type holding the relation. Elsewhere, where the check cannot tell the kind of the value read from, as in `([$self] -> Reduce(nil) |$a, $x| { $x }).works_at`, it reads `nil`.

Examples:

```yammm-snippet
type Person {
    --> WORKS_AT Company              // optional, one
    --> MANAGES (many) Person         // optional, many
    --> REPORTS_TO (one) Person       // required, one
}

type Car {
    --> OWNER (one:many) Person       // required, many owners
}
```

The target must be a concrete type, not an abstract type or a `part` type. A `part` type cannot declare or inherit an association. Both draw `E_INVALID_ASSOCIATION_TARGET`. An inherited association draws it once, on the first part type in the chain that inherits an association of its field.

**Neo4j portability.** In a Neo4j database, every association and composition of one name is one relationship type, whatever type declares it. `yammm gen --to cypher` derives that type's rules from every relation of the name on the non-abstract types of the import closure:

- Each edge must leave a node of the source type, and reach one of the target type. When those relations have several types at an end, the database accepts any node there.
- An edge property is required only when every one of those relations declares it `required`. A composition holds no edge property. When one relation requires the property and another does not, `W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED` says so.
- An edge property has the union of the Neo4j types that the declarations map to, as `STRING | INTEGER`. An `Enum` and a `String` are both `STRING`.

### Compositions

A composition embeds child entities in the parent that owns them:

```text
Composition = [ DOC_COMMENT ] "*->" RelationName [ Multiplicity ] TypeRef .
```

The target must be a `part` type. Any other target is `E_INVALID_COMPOSITION_TARGET`.

A cycle of compositions whose every link is required (`(one)`, `(one:one)` or `(one:many)`) is refused with `E_COMPOSITION_CYCLE`, because no instance on it is finite. An inherited link counts, and a link to a target that is no part type does not. A cycle that holds one optional link loads. Types that require one another through such cycles are one group and draw one issue, at the group's first-declared type. The message names the shortest cycle through that type, and the related locations are the required links inside the group.

Examples:

```yammm
part type Wheel {
    position String required
}

type Car {
    *-> WHEELS (one:many) Wheel       // embedded wheel instances
}
```

Instance data embeds the children inline, and is **always an array**, `(one)` included. A value other than `null` that is not an array draws `E_EDGE_SHAPE_MISMATCH`. An association differs: `(one)` takes a single object.

A part instance has no global key: it is identified through its parent. The `neo4j` package writes a `_composed_key` property on each part node, derived from the **owning root**. It holds the root's identity in that store, the root's key, then one segment per composition hop. A segment is the relation name, and for a `many` composition also the child's key, or the array position of a **keyless** part. A position is **not stable across writes**: it is safe only where a parent write replaces its composed subtree.

### Multiplicity

A multiplicity is the cardinality of a relationship:

```text
Multiplicity     = "(" MultiplicitySpec ")" .
MultiplicitySpec = "_" [ ":" ( "one" | "many" ) ]
                 | "one" [ ":" ( "one" | "many" ) ]
                 | "many" .
```

| Syntax | Required | Cardinality |
| ------ | -------- | ----------- |
| (omitted) | no | one |
| `(_)` | no | one |
| `(_:one)` | no | one |
| `(_:many)` | no | many |
| `(one)` | yes | one |
| `(one:one)` | yes | one |
| `(one:many)` | yes | many |
| `(many)` | no | many |

Examples:

```yammm-snippet
--> OWNER Person              // optional, single owner
--> OWNER (one) Person        // required, single owner
--> OWNERS (many) Person      // optional, multiple owners
--> OWNERS (one:many) Person  // required, at least one owner
```

### Association Data in Instances

An association edge in instance data is an object. It holds the target's primary key in `_target_` fields, and the association's own properties.

A **single primary key** is the field `_target_<pk_name>`, where `<pk_name>` is the target's primary-key property:

```json
{
  "id": "550e8400-e29b-41d4-a716-446655440000",
  "name": "Alice",
  "works_at": {
    "_target_id": "660e8400-e29b-41d4-a716-446655440001",
    "startDate": "2020-01-15",
    "title": "Engineer"
  }
}
```

A **composite primary key** has one such field for each key property:

```json
{
  "id": "order-001",
  "customer": {
    "_target_firstName": "John",
    "_target_lastName": "Doe"
  }
}
```

A **to-many association** is an array of edge objects:

```json
{
  "id": "alice",
  "knows": [
    { "_target_id": "bob", "weight": 0.9 },
    { "_target_id": "carol", "weight": 0.5 }
  ]
}
```

**Reserved prefix:** `_target_` is reserved for foreign-key fields. No identifier starts with an underscore, so no declared name can take it.

## Annotations

Annotations attach metadata to properties and types, for generators and writers to read. They are validated at load. They do not change which instance data is valid, and the structural hash excludes them.

### Syntax

A **property-level** annotation follows a property's datatype and its modifier:

```yammm-schema
state        String      @index
title        String      @fulltext
first_seen   Timestamp   @writeOnce
embedding    Vector[768] @vector(cosine)
```

A **type-level** annotation is a member of the type body, written `@@`. It can stand anywhere in the body, after an optional doc comment:

```yammm-schema
type Document {
  content_hash String primary
  state        String
  title        String
  published_on Date

  @@index(state, published_on)
  @@fulltext(title, state)
}
```

**Placement on the line.** A property-level annotation cannot begin a line. The token before it, the property's last or an earlier annotation's, stands on its line. A property can carry several (`first_seen Timestamp @writeOnce @index`), and an annotation can follow the closing `]` or `)` of text that spans lines (`] required @index`).

An annotation that begins a line belongs to the property **above** it, because white space is not significant. It is refused with `E_INVALID_ANNOTATION`, which names that property, and so is every later annotation of the property. A name that is not defined at the property placement draws its usual code instead, such as `E_UNKNOWN_ANNOTATION`. A block comment before an annotation is read as absent, with its line breaks ([Comments](#comments)).

**Ordering.** A property-level annotation follows the modifier: `state String @index primary` is `E_SYNTAX`. The report stands at the first token that cannot continue the type body, often its closing brace. The property is still recorded, and the type is [incomplete](#inheritance), because the skipped `primary` can be a member.

**Arguments** are positional. Parentheses hold at least one argument, so `@index()` is a syntax error. A trailing comma is allowed.

### Blessed annotations (v1)

| Annotation | Placement | Arguments | Eligible target | Meaning |
|---|---|---|---|---|
| `@index` | property | none | a scalar property (String, UUID, Enum, Pattern, Integer, Float, Boolean, Date, Timestamp), unless the index is redundant (see below) | single-property range index |
| `@@index(p1, p2, …)` | type | one or more property references, ordered, no duplicates | each reference a scalar property of the type (own or inherited), primary-key members included, unless the index is redundant (see below) | composite range index (order significant) |
| `@vector(similarity)` | property | exactly one keyword: `cosine` or `euclidean` | a `Vector[N]` property of at most 4,096 dimensions | vector (approximate-nearest-neighbour) index |
| `@fulltext` | property | none | a text property (String, Pattern, Enum), primary keys included | single-property fulltext index |
| `@@fulltext(p1, p2, …)` | type | one or more property references, ordered, no duplicates | each reference a text property of the type (own or inherited); primary-key members allowed | fulltext index over the referenced properties (order significant) |
| `@writeOnce` | property | none | any non-primary-key property of a non-`part` type | yammm's Neo4j writes set the property only when they create the node |

**Redundant indexes.** The uniqueness constraint on a primary key already backs an index over the key's properties in key order. So `@index` on a key of one property, and an `@@index` whose references are the key's properties in key order, are refused as redundant (`E_INVALID_ANNOTATION_TARGET`). An index on some of a composite key's properties, or on all of them in another order, is not redundant.

The check reads the types of the schema that emit the constraint: the annotated type when it is concrete, and its concrete descendants. The index is refused only when **every** one of them keys on those properties in that order:

- A `part` type emits no such constraint, so `@index` on its key is accepted.
- An abstract type emits nothing, so its descendants decide.
- When one of them is [incomplete](#inheritance), or its declared primary property is refused as a key, the index is accepted.
- When the types disagree, the index is accepted. The redundant index then ships on the type that keys on those properties, and `yammm neo4j diff` lists it as served by that type's constraint.
- Descendants declared in **other schema files** are not seen.

A fulltext index is never redundant, on a sole primary key too. A `UUID` is not text, so it takes no fulltext index.

### Validation

Annotations are validated at load, after inheritance:

- `E_UNKNOWN_ANNOTATION` — the name is not a blessed annotation at either placement.
- `E_INVALID_ANNOTATION` — a structural violation: the wrong placement (`@@writeOnce`), a property-level annotation that begins a line, the wrong arity, a literal where a reference or a keyword is required, an unknown similarity keyword, a duplicate, or an annotation that two supertypes pass down in conflict.
- `E_UNKNOWN_ANNOTATION_TARGET` — a `@@index` or `@@fulltext` reference names no property of the type. An [incomplete](#inheritance) type draws none.
- `E_INVALID_ANNOTATION_TARGET` — the property is not an eligible target.
- `W_ANNOTATION_SHADOWED` — a warning: a re-declaration drops an inherited property's annotations (see [Annotation Inheritance](#annotation-inheritance)). The load still succeeds.

### Annotation Inheritance

A subtype that inherits a property unchanged inherits its annotations. Type-level annotations come own first, then inherited ones in ancestors-first order. Two with the same name and argument list merge. Two that differ in arguments both stay.

**A property re-declaration drops the inherited annotations** that it does not state again, even when it changes nothing else. A `W_ANNOTATION_SHADOWED` names each dropped annotation, except:

- one that a direct supertype already dropped
- one that drew its own diagnostic
- one on a re-declaration that drew `E_PROPERTY_CONFLICT`, or whose conflict report was withheld for an unknown type

When a subtype does not re-declare the property, it carries the **union** of the annotations its direct supertypes carry, in any order of the `extends` clause:

- **Mixins** both contribute. An ancestor that never declared `@writeOnce` does not drop it.
- **A chain** contributes only its most-derived member. If `Mid extends Base` re-declares the property without the annotation, `Leaf extends Mid` does not carry it.

When one direct supertype carries an annotation that another one **dropped**, the two disagree. This is `E_INVALID_ANNOTATION`:

```yammm
abstract type Base    { first_seen Timestamp @writeOnce }
abstract type Mutable extends Base { first_seen Timestamp }   // drops it — a decision
abstract type Other   extends Base { tag String }             // carries it
type Doc extends Mutable, Other { id String primary }         // E_INVALID_ANNOTATION
```

To resolve it, re-declare the property on the subtype, with the annotation or without it. Two supertypes that both dropped it agree, and the subtype draws nothing.

Two supertypes that carry one annotation with different arguments, such as two `@vector` similarities, are also `E_INVALID_ANNOTATION`. One conflict draws one diagnostic, at however many types the property passes through.

An inherited `@writeOnce` on a `part` type is `E_INVALID_ANNOTATION_TARGET`, once at each part type that inherits it through a direct supertype that is not a part. A supertype that another one in the `extends` clause extends does not count. A part type that inherits it from part supertypes alone draws nothing.

## Expressions and Invariants

An invariant is a boolean expression on a type. Validation evaluates it on each instance.

### Invariant Declaration

```text
Invariant = [ DOC_COMMENT ] "!" message=STRING expr=Expr .
```

Validation reports the message when the invariant fails:

```yammm
type Person {
    name String required
    age Integer[0, 150]

    ! "name must not be empty" name -> Len > 0
    ! "age must be positive" age == nil || age >= 0
}
```

An invariant that evaluates to `false` or `nil` fails with `E_INVARIANT_FAIL`. Any other value that is not a boolean is `E_EVAL_ERROR`. When the static check knows that the whole expression is a string, a number, a list or an instance, the schema does not load (`E_INVALID_INVARIANT`): `! "m" name` and `! "m" age + 1` are refused. The `nil` literal loads.

Both diagnostics hold the message string in the `invariant` detail, beside the `type` detail. The text of `E_EVAL_ERROR` is `invariant "<message>": <cause>`, with the message string quoted by Go's `strconv.Quote`. That quoting can write an escape that a yammm literal does not accept, such as `\a`.

Validation evaluates invariants last, and only when the instance's properties and relations drew no error.

A merge can give a held root association records from several inputs. `graph.Graph.Check` therefore validates each such root again when its type declares or inherits an invariant. The message of each issue then leads with the root (`merged root Vendor[["v1"]]: …`). An issue about the root's own property or invariant carries the root's `pk` detail beside its `type`.

### Expression Grammar

```text
Expr = Literal
     | "[" [ Expr { "," Expr } [ "," ] ] "]"           // list
     | "-" Expr                                         // unary minus
     | Expr "[" Expr "]"                                // indexing
     | Expr "->" Name [ Arguments ] [ Parameters ] [ "{" Expr "}" ]  // pipeline
     | Expr "." Name                                    // property access
     | "!" Expr                                         // logical not
     | Expr ( "*" | "/" | "%" ) Expr                   // multiplicative
     | Expr ( "+" | "-" ) Expr                         // additive
     | Expr ( "<" | "<=" | ">" | ">=" ) Expr           // comparison
     | Expr "in" Expr                                   // membership
     | Expr ( "=~" | "!~" ) REGEXP                     // regex match
     | Expr ( "==" | "!=" ) Expr                       // equality
     | Expr "&&" Expr                                   // logical and
     | Expr "||" Expr                                   // logical or
     | Expr "?" "{" Expr ":" Expr "}"                  // ternary
     | "(" Expr ")"                                     // grouping
     | VARIABLE                                         // variable reference
     | PropertyName                                     // property reference
     | UC_WORD                                          // relation name
     .

Literal    = STRING | [ "-" ] ( INTEGER | FLOAT ) | BOOLEAN | "_" | "nil" .
Arguments  = "(" [ Argument { "," Argument } ] [ "," ] ")" .
Argument   = Expr | REGEXP .                            // REGEXP: Match alone
Parameters = "|" VARIABLE { "," VARIABLE } [ "," ] "|" .
Name       = LC_WORD | UC_WORD .
```

The `Name` after `->` is a built-in function, matched exactly: `Len` is one, and `len` is refused at load (`E_INVALID_INVARIANT`). The `Name` after `.` is a property or a relation, and can be a keyword: `$self.type` and `$self.IN` are member accesses.

A `-` before a number where an operand can stand is the literal's sign ([Numeric Literals](#numeric-literals)). So `-5 -> Abs` pipes the literal `-5`, and `n -5` is `n - 5`. Before any other operand it is unary minus.

A data type keyword is no operand, and is `E_SYNTAX` where an operand stands. To test a value's kind, compare its `TypeOf`: `value -> TypeOf == "integer"`.

A regex literal is no value. It stands only on the right of `=~` or `!~` and as the argument of `Match`. The load refuses it anywhere else, and refuses any other expression in those positions, once each (`E_INVALID_INVARIANT`). A literal with no value, such as a pattern that does not compile, draws its own issue alone wherever it stands.

An expression's tree is at most 1,000 levels deep, and a deeper one is `E_SYNTAX`. A literal or a name is one level. Each operator, call, index, member read, list literal and pair of parentheses is one level above its deepest operand.

> **`_` and `nil` in expressions.** In an expression, `_` and `nil` are the same literal. In a constraint bound (`Integer[0, _]`) and a multiplicity (`(_:many)`), `_` has another meaning, and `nil` cannot stand there.

### Operator Precedence

Operators are listed from highest to lowest precedence:

| Precedence | Operators | Associativity |
| ---------- | --------- | ------------- |
| 1 | Literals, list literals `[...]` | - |
| 2 | Unary minus `-x` | Right |
| 3 | Postfix: indexing `expr[i]`, pipeline `lhs -> name(args)\|$params\|{body}`, property access `lhs.name` | Left |
| 4 | Logical not `!expr` | Right |
| 5 | Multiplicative `*`, `/`, `%` | Left |
| 6 | Additive `+`, `-` | Left |
| 7 | Comparisons `<`, `<=`, `>`, `>=` | Left |
| 8 | Membership `in` | Left |
| 9 | Regex match `=~`, `!~` | Left |
| 10 | Equality `==`, `!=` | Left |
| 11 | Logical and `&&` | Left |
| 12 | Logical or `\|\|` | Left |
| 13 | Ternary `? { then : else }` | Left |

The three postfix operators apply left to right: `$self.tags[0]` indexes the property, and `LINES -> First.qty` reads a member of the pipeline's result.

### Operators

#### Operand Kinds

Each operator takes operands of one kind:

| Operator | Operand | Takes |
| -------- | ------- | ----- |
| `-`, `*`, `/`, unary `-` | each | a number |
| `%` | each | an integer |
| `expr[i]` | the index | an integer |
| `!`, `&&`, `\|\|` | each | a boolean |
| `? { : }` | the condition | a boolean |
| `<`, `<=`, `>`, `>=` | each | a value the total order ranks |
| `=~`, `!~` | the left | a string |
| `=~`, `!~` | the right | a regex literal |
| `+` | both | two numbers, two strings or two lists |
| `in` | the right | a list |
| `Filter`, `Count`, `All`, `Any`, `AllOrNone` | the body | a boolean |
| `==`, `!=` | each | any value |

The load refuses an operand of a known kind that its operator does not take (`E_INVALID_INVARIANT`). The message names the operator and what it takes. The check judges the right operand of `&&` and `||` even when the left one decides, so `flag || name` does not load. An operand of unknown kind loads, except on the right of `=~` and `!~`.

The `nil` literal is refused at each of these positions except three: an ordered comparison, the right of `in`, and equality. An optional property that is absent at evaluation is not the literal. It loads, and the section of each operator states the result.

Where an integer is taken, a number that the check knows is a float is refused, whole or not: `tags[1.0]` and `count % 2.0` do not load. These are floats:

- a `Float` property and a float literal
- an element of a `Vector` or of a `List<Float>`
- arithmetic with a float operand
- `Abs`, `Floor`, `Ceil` and `Round` of a float

`Sum` is never known to be a float, because an empty list sums to the integer `0`.

#### Arithmetic Operators

```text
+    addition (numbers) or concatenation (strings and lists)
-    subtraction or unary negation
*    multiplication
/    division
%    modulo (integers only)
```

`+` adds two numbers, and concatenates two strings or two lists: `[1] + [2]` is `[1, 2]`. An integer and a float give a float.

Integer arithmetic is exact within `int64`. A result outside it is an evaluation error, and so is an integer division or modulo by zero. `Sum` and `Abs` follow the same rule.

The static check folds integer constants ([Static Facts](#static-facts)). It refuses these at load (`E_INVALID_INVARIANT`), even under a guard that keeps them from being evaluated:

- a fold that leaves `int64` or divides by zero: `1 / 0`, `9223372036854775807 + 1`
- a modulo by the constant `0`, whatever its left operand: `n % 0`, `n % (1 - 1)`

A float division by zero follows IEEE 754: ±Inf, or NaN when the dividend is zero or NaN. A float is never folded, so `1.0 / 0` loads. `n / 0` loads too, because the check does not know that `n` is an integer.

An arithmetic operator applied to `nil` is an evaluation error. Guard an absent value with `IsNil`, `Then`, `Lest`, `Default` or `Coalesce`, as in `(xs -> Default([])) + [1]`.

#### Comparison Operators

```text
==   equal
!=   not equal
<    less than
<=   less than or equal
>    greater than
>=   greater than or equal
```

`==` and `!=` never raise an error, and values of different kinds are unequal. Equality is **structural**, and `in`, `Contains` and `Unique` use it too:

- Two instances are equal when they hold the same members with equal values.
- Two lists are equal when their elements are pairwise equal.
- `1 == 1.0` and `NaN == NaN` hold.

An ordered comparison (`<`, `<=`, `>`, `>=`) follows a **total order**: `nil` < booleans < numbers < strings < lists. So `1 < "a"`, `nil < 0` and `false < true` are true. Integers and floats compare exactly. Floats order `-Inf` < finite < `+Inf` < `NaN`, and `NaN` equals `NaN`.

The total order ranks no instance. The load refuses an instance, and a list that holds one, as an operand of an ordered comparison and as a value that `Sort`, `Min`, `Max` or `Compare` ranks. So `LINES < 1` does not load, though at evaluation a list ranks above every scalar. To rank an instance at evaluation is an error.

A `Timestamp`, a `Date` and a `UUID` compare as their stored text. `Timestamp` values at different UTC offsets, or with different numbers of fractional digits, therefore do not order by instant.

#### Logical Operators

```text
!    logical not
&&   logical and (short-circuit)
||   logical or (short-circuit)
```

An operand that is `nil` at evaluation is an evaluation error, not false. Guard an optional flag: `flag == nil || ...`. There is no exclusive-or operator: for two booleans, use `a != b`.

#### Membership Operator

```text
in   membership test (value in collection)
```

Example:

```yammm-snippet
! "status must be valid" status in ["active", "inactive", "pending"]
```

A right operand that is `nil` at evaluation is an empty list, so the test is false. Any other right operand that is no list is an evaluation error.

#### Pattern Match Operators

```text
=~   matches pattern
!~   does not match pattern
```

The left operand is a string and the right operand is a regex literal:

```yammm-snippet
! "email must be valid" email =~ /.+@.+\..+/
```

The pattern matches any part of the string: `name =~ /or/` holds for `"north"`. To match the whole string, anchor it: `name =~ /^north$/`.

A left operand that is no string at evaluation, `nil` included, is an evaluation error. Guard an optional property: `email == nil || email =~ /.+@.+/`.

#### Ternary Operator

```text
condition ? { trueExpr : falseExpr }
```

Example:

```yammm-snippet
! "adult status" age >= 18 ? { "adult" : "minor" } == category
```

A condition that is no boolean at evaluation, `nil` included, is an evaluation error. The else branch is required:

```yammm-invalid
schema "bad"

type T {
    id String primary
    // E_SYNTAX: a conditional requires an else branch
    ! "no else" id != nil ? { true }
}
```

### Indexing

The bracket operator reads one element of a list, or one rune of a string:

```text
expr[index]        // single element access
```

An index out of range evaluates to `nil`, a negative one included. A receiver that is `nil` at evaluation gives `nil`, whatever the index. On any other value, an index that is no integer at evaluation is an evaluation error. A number, a boolean, an instance and the `nil` literal are refused at load as the receiver (`E_INVALID_INVARIANT`).

There is no range slice: `expr[]`, `expr[a, b]` and `expr[a,]` are each `E_SYNTAX`.

### Property Access

A bare name reads a member of the instance, and dot notation reads a member of a value:

```yammm-snippet
! "named" $self.name != ""                            // explicit self reference
! "has a name" name != ""                             // implicit property reference
! "priced" ITEMS -> All |$item| { $item.price > 0 }   // lambda parameter property
```

A member of `nil` is `nil`, and so is a declared member that the instance does not hold. To read a member of a value that has none is an evaluation error.

Invariants are checked **statically** at load. The check types each sub-expression as an instance, an association key, a list, a scalar, a value that is always `nil`, or a value of unknown kind. It follows the type through member access, indexing and function calls. So in `ITEMS -> Map |$i| { $i.PART } -> All |$p| { $p.sku != "" }`, `$p` is a `Part`. An invariant that a break reported first touches, such as a redeclared type or a repeated message, is not checked.

| Functions | Result |
| --------- | ------ |
| `Len`, `Count`, `Compare`, `Sum` | a number |
| `Abs`, `Floor`, `Ceil`, `Round` | a number, and a float when the receiver is one |
| `Upper`, `Lower`, `Trim`, `TrimPrefix`, `TrimSuffix`, `Join`, `Replace`, `Substring`, `TypeOf` | a string |
| `Split`, `Match` | a list of strings |
| `All`, `Any`, `AllOrNone`, `Contains`, `StartsWith`, `EndsWith`, `IsNil` | a boolean |
| `Min(b)` | the lower-ranked side when both are scalars of different kinds; otherwise a value of either's kind |
| `Max(b)` | a value of either's kind |
| `Reduce` | the initial value when the receiver is known to be empty; otherwise unknown |

The load refuses these, among others:

- a member that the type does not declare, however the instance was reached (`E_UNKNOWN_PROPERTY`)
- a relation's name in another casing (`E_INVALID_NAME`)
- a member read from a value that may be an association key, a scalar or a list (`E_INVALID_INVARIANT`)
- a named variable that nothing binds, or a function the language does not define (`E_INVALID_INVARIANT`)
- a call with a missing or an unexpected lambda, too many parameters, or too few or too many arguments (`E_INVALID_INVARIANT`)
- a receiver, an argument or a body of a kind that the function never takes (`E_INVALID_INVARIANT`): `age -> Upper`, `name -> Match("nor")`, `name -> Substring("a")`, `tags -> All { 1 }`, `name -> Max(tags)`

The body of a refused lambda, or of an unknown function's, is still checked. Its parameters have unknown kind.

**The `nil` literal is refused where a position takes no `nil`:**

- an operand in the [Operand Kinds](#operand-kinds) table, except the three positions named there
- an argument that takes a string, an integer or a pattern
- the receiver of an index or of a member read
- the receiver of `Match`, of a string function other than `Join`, and of `Abs`, `Floor`, `Ceil` and `Round`
- the receiver of `Min` and `Max` with no argument, and of `Reduce` with no initial value

An expression that the check knows is always nil is judged as the literal is, such as `[nil][0]`, `x -> Then { nil }`, `x -> Min(nil)` or a numeric variable that no lambda binds. `Min` and `Max` with no argument and `Reduce` with no initial value also refuse a receiver that the check knows is empty ([Static Facts](#static-facts)): `[] -> Min` and `tags -> Filter { false } -> Min` do not load. The element of `[]` has unknown kind in a lambda, and so has the parameter of `nil -> Then { ... }`.

**A lambda binds each name once.** `Reduce` binds its accumulator and its element, as its two parameters or as `$0` and `$1`. One name for both is refused at load (`E_INVALID_INVARIANT`): `|$x, $x|`, and also `|$1|`, whose element is `$1` too.

**Nil guards.** `Default`, `Coalesce` and `Lest` yield the receiver, or a fallback when the receiver is nil. `Then` yields its body, or nil for a nil receiver. The result has the kind that its alternatives agree on. Alternatives of different kinds are refused at load (`E_INVALID_INVARIANT`), even one that is never read: `name -> Coalesce(1)` and `1 -> Default("a")` do not load. The `nil` literal agrees with any receiver, and `[]` with any list. Two lists agree when their elements do.

Two instance types agree on the members that both declare. After `A_SLOT -> Default(B_SLOT)`:

- A member that both declare with one kind is read.
- A member that the two declare with different kinds is `E_INVALID_INVARIANT`.
- A member that only one declares is `E_UNKNOWN_PROPERTY`, unless the other type is [incomplete](#inheritance).

A conditional and a list literal join their alternatives in the same way, but take different kinds:

- Two scalars of different kinds are a scalar of unknown kind, which has no members and is no list.
- Two lists whose elements differ are a list whose element joins in the same way.
- A scalar and a list are a value of unknown kind that has no members.
- An instance and a scalar or a list are a value of unknown kind.

A member read is refused at load (`E_INVALID_INVARIANT`) when any alternative of the value read from has no members: a scalar, a list or an association's key. An alternative whose kind the check cannot tell, such as `tags -> Reduce(nil) |$a, $t| { $a }`, is not judged.

**Relations are in scope** under their declared names ([Associations](#associations)):

- A **composition** reads as its children: a list for a `many` composition, and the single child otherwise. Each child's properties are readable, as in `ITEMS[0].qty`.
- An **association** reads as the target's key, not the target's row: a list for a `many` association, ordered as `Sort` orders it, and the single key otherwise. A key is a string, and a composite key is a list of strings: `PLACED_BY -> Upper` and `REGION -> Len == 2` load.

A `many` relation that holds nothing is an empty list, whether or not the data writes it. So `LINES -> Len > 0` is its presence test, and `LINES != nil` is always true. A single-valued relation with no value is `nil`. An association's targets read as a set, so an invariant judges a merged root, or one rebuilt from a snapshot, as it judges one record that holds all of it.

```yammm-schema
schema "orders"

type Customer { id String primary }

part type Line {
    sku String primary
    qty Integer required
}

type Order {
    id String primary
    --> PLACED_BY (one) Customer
    *-> LINES (one:many) Line

    ! "has_a_customer" PLACED_BY != nil
    ! "has_lines" LINES -> Len > 0
    ! "positive_quantities" LINES -> All |$l| { $l.qty > 0 }
}
```

### Static Facts

The static check also knows three facts of a value. A fact is true on every instance. This section states each fact the check knows, so `n % (n - n)` loads, though it fails on every instance.

| Fact | The check knows it of |
| ---- | --------------------- |
| The value is a **constant** | an integer or boolean literal; unary `-` over an integer constant; `+`, `-`, `*`, `/`, `%`, `==`, `!=`, `<`, `<=`, `>` or `>=` over two integer constants |
| The value is **never nil** | a literal other than `nil`; a list literal; the result of an arithmetic, comparison, logical, membership or pattern match operator; `$self`; a required property; each element of a property's list or vector |
| The value is **empty** | `nil`; the list literal `[]`; a property whose `List` type has a maximum length of `0`, and a list that a list property nests, at any depth, whose type has one |

A constant is an `int64` or a boolean. A float, a string and the result of `!`, `&&` or `||` is none, so `tags -> Filter { !true } -> Min` loads. An empty value is the empty list or `nil`.

A list property known empty keeps the element kind it declares, and so does `Sort`, `Reverse`, `Unique`, `Filter` or `Compact` of it: `none -> Compact -> Sum` over a `List<String>[_, 0]` is refused. `Flatten` removes one level of nesting from it. `Map` over it is `[]`, which has no element kind, so `none -> Map { $0 } -> Sum` loads.

| Expression | What the check knows of it |
| ---------- | -------------------------- |
| `c ? { a : b }` | each fact that `a` and `b` share |
| `a + b` over two lists | never nil, and empty when `a` and `b` are |
| `a.b` | each fact of the member, which can be nil when `a` can be |
| `a[i]`, `First`, `Last` | nil when the receiver is empty; otherwise an element, which can be nil |
| `Default`, `Coalesce`, `Lest` | each fact that the alternatives it can yield share. It passes over one that is always nil, and yields none after the first that is never nil. The result is never nil when an alternative is never nil |
| `Then` | nil when the receiver is always nil; otherwise each fact of the body, which can be nil when the receiver can be |
| `With` | each fact of the body |
| `Sort`, `Reverse`, `Unique` | never nil, and empty when the receiver is |
| `Map` | never nil, and the empty list when the receiver is empty |
| `Filter` | never nil, and empty when the receiver is, or when the body is the constant `false` |
| `Compact` | never nil, and empty when the receiver is, or when each element is always nil. No element of it is nil |
| `Flatten` | never nil, and empty when the receiver is, or when each element is a list that is empty and never nil. An element of it is never nil where the receiver's element is never nil and is a scalar, an instance, or a list whose elements are never nil, or is one of a scalar and such a list, the check knows not which. Where the result is not known empty, an element of it is always nil when each of the receiver's elements is `nil`, the list literal `[]`, or a list whose elements are always nil |
| `Split`, `Match` | never nil, and so is each element |
| `Reduce` | each fact of the initial value when the receiver is empty; otherwise no fact and no kind |
| `Min`, `Max` with no argument | each fact of an element |
| `Min(b)` | nil when either side is always nil, and never nil when both sides are never nil |
| `Max(b)` | nil when both sides are always nil, and never nil when either side is never nil |
| Every other function | never nil |

An element of a list and a lambda parameter carry the facts of the value they hold, but neither is a constant: `[0] -> All { n % $0 == 0 }` loads. The result of `Min` or `Max` is no constant either. The parameter of a `Then` body is never nil. The accumulator of `Reduce` has no known kind and no fact.

### Variables and Scope

**Numeric variables** (`$0`, `$1`, ...) stand for the lambda parameters that have no name. Elsewhere they are `nil`, so `$0 + 1` outside a lambda does not load.

**Named variables** read a lambda parameter, or else a member of the instance: `$age` reads the property `age` when no parameter shadows it. Names are matched exactly. A name that neither binds is refused at load (`E_INVALID_INVARIANT`, or `E_INVALID_NAME` when it is a relation's name in another casing).

**`$self`** is the instance, in a lambda body too.

A lambda parameter shadows an outer variable and a member for its body. It can be named `$self`.

### Built-in Functions

A function is called through the pipeline `->`, and the left side is its receiver:

```text
expr -> function(args)|$params|{ body }
```

#### Collection Functions

| Function | Description |
| -------- | ----------- |
| `Map` | Transform each element: `items -> Map \|$x\| { $x.value * 2 }` |
| `Filter` | Keep matching elements: `items -> Filter \|$x\| { $x.active }` |
| `Count` | Count matching elements: `items -> Count \|$x\| { $x.valid }` |
| `All` | True if all match (true on empty): `items -> All \|$x\| { $x.valid }` |
| `Any` | True if any match (false on empty): `items -> Any \|$x\| { $x.enabled }` |
| `AllOrNone` | True if all match or none (true on empty) |
| `Reduce` | Aggregate with accumulator: `items -> Reduce(0) \|$acc, $item\| { $acc + $item }` |
| `Compact` | Remove nil entries from slices |
| `Unique` | Remove repeated elements by `==`, keeping each first occurrence in order: `[1, 1.0, 2] -> Unique` is `[1, 2]` |
| `Sum` | Sum numeric elements: `items -> Sum` |
| `First` | First element (nil if empty): `items -> First` |
| `Last` | Last element (nil if empty): `items -> Last` |
| `Sort` | Sort elements by the total order: `items -> Sort`. The elements are values the total order ranks: nil, scalars, or lists that hold no instance. A list of instances is refused |
| `Reverse` | Reverse element order: `items -> Reverse` |
| `Flatten` | Flatten one level of nesting: `items -> Flatten` |
| `Contains` | Check if element exists: `items -> Contains(value)` |

A `nil` receiver is an empty collection. A scalar receiver is an evaluation error.

On an empty collection:

| Functions | Result on empty |
| --------- | --------------- |
| `All`, `AllOrNone` | `true` (vacuous truth) |
| `Any`, `Contains` | `false` |
| `First`, `Last` | `nil` |
| `Sum`, `Count` | `0` |
| `Sort`, `Reverse`, `Flatten`, `Unique`, `Compact`, `Map`, `Filter` | empty list |
| `Min`, `Max` | evaluation error, refused at load where the check knows the list is empty |
| `Reduce` without an initial value | evaluation error, refused at load where the check knows the list is empty |

#### Numeric Functions

| Function | Description |
| -------- | ----------- |
| `Len` | Length of string (runes), list, or map (nil yields 0) |
| `Abs` | Absolute value |
| `Floor` | Round down to a whole number; an Integer is unchanged and a Float yields a Float (`2.5 -> Floor` is `2.0`) |
| `Ceil` | Round up to a whole number; an Integer is unchanged and a Float yields a Float (`2.5 -> Ceil` is `3.0`) |
| `Round` | Round to the nearest whole number (banker's rounding); an Integer is unchanged and a Float yields a Float |
| `Min` | The lesser of two values, `a -> Min(b)`, or the least element of a list, `items -> Min`. With an argument, a list on either side is refused at load, and is an error at evaluation. `nil` ranks below every value, so `a -> Min(nil)` is `nil` |
| `Max` | The greater of two values, `a -> Max(b)`, or the greatest element of a list, `items -> Max`. With an argument, a list on either side is refused at load, and is an error at evaluation. `nil` ranks below every value, so `a -> Max(nil)` is `a` |
| `Compare` | Three-way comparison: `a -> Compare(b)` returns -1, 0, or 1, for any two values the total order ranks; an instance is refused, and a list that holds one |

#### String Functions

| Function | Description |
| -------- | ----------- |
| `Upper` | Convert to uppercase: `s -> Upper` |
| `Lower` | Convert to lowercase: `s -> Lower` |
| `Trim` | Remove leading/trailing whitespace: `s -> Trim` |
| `TrimPrefix` | Remove prefix: `s -> TrimPrefix("pre")` |
| `TrimSuffix` | Remove suffix: `s -> TrimSuffix("suf")` |
| `Split` | Split by separator: `s -> Split(",")` |
| `Join` | Join elements: `items -> Join(",")` |
| `StartsWith` | Check prefix: `s -> StartsWith("pre")` |
| `EndsWith` | Check suffix: `s -> EndsWith("suf")` |
| `Replace` | Replace all occurrences: `s -> Replace("old", "new")` |
| `Substring` | Extract substring: `s -> Substring(start)` or `s -> Substring(start, end)`; each index is an integer; negative indices count from the end; out-of-range indices clamp |

#### Control Flow Functions

| Function | Description |
| -------- | ----------- |
| `Then` | Execute body when non-nil: `value -> Then \|$v\| { $v.prop }`; typed as the body, and as `nil` over a receiver that is always nil |
| `Lest` | Execute body when nil: `value -> Lest { default }`; typed as the join of receiver and body, or as the receiver when that is never nil |
| `With` | Bind params and execute: `value -> With \|$v\| { $v.prop }` |

#### Pattern Matching

| Function | Description |
| -------- | ----------- |
| `Match` | Regex match with captures: `s -> Match(/pattern/)` is the list of the matched text and then each capture group, `""` for a group that took no part. It is the empty list when nothing matches, never `nil` |

#### Utility Functions

| Function | Description |
| -------- | ----------- |
| `TypeOf` | The name of the value's type: `"nil"`, `"boolean"`, `"integer"`, `"float"`, `"string"`, `"list"`, `"map"`, or `"unknown"` for any other value. A `Timestamp`, `Date` or `UUID` property yields `"string"` |
| `IsNil` | Check if nil: `value -> IsNil` |
| `Default` | Return default if nil: `value -> Default(fallback)`; typed as the join of receiver and fallback, or as the receiver when that is never nil |
| `Coalesce` | Return first non-nil: `a -> Coalesce(b, c)`; typed as the join of receiver and every argument, down to the first that is never nil |

### Example Invariants

```yammm
part type Part {
    name String required
    price Float[0, _] required
}

type Person {
    name String[1, 100] required
    age Integer[0, 150]
    email String
    description String
    start_date Date required
    end_date Date
    hasA Boolean
    hasB Boolean

    // Composition to Part (many cardinality)
    *-> PARTS (many) Part

    // Required string length
    ! "name is required" name -> Len > 0 && name -> Len <= 100

    // Age range check — guarded, because age is optional
    ! "age must be valid" age == nil || (age >= 0 && age <= 130)


    // Email format validation — guarded, because email is optional
    ! "email must be valid" email == nil || email =~ /.+@.+/

    // Mutually exclusive fields — guarded, because both flags are optional and
    // && over an absent operand is an evaluation error, not false
    ! "cannot have both" hasA == nil || hasB == nil || !(hasA && hasB)

    // Nil-guard: skip validation when optional field is absent (using _)
    ! "desc not empty if present" description == _ || description != ""

    // Nil-guard: same check using nil (equivalent to _ in expressions)
    ! "email not empty if present" email == nil || email != ""

    // Cross-field date validation with nil guard
    ! "dates valid" end_date == nil || end_date > start_date
}
```

### Evaluation Notes

- An expression reads the instance alone. There is no database lookup.
- An evaluation error is an `E_EVAL_ERROR` at Error severity. Validation continues and collects further issues.
- A panic is recovered as a Fatal `E_INTERNAL` with a Go stack trace, which stops that instance's validation.

### Evaluation Model

An expression is evaluated eagerly, left to right, with these exceptions:

- `&&` and `||` skip the right operand when the left one decides.
- The ternary operator evaluates only the selected branch.
- `Then` and `Lest` evaluate their body only when they yield it.
- A collection function evaluates its body once per element, but `Reduce` with no initial value starts at the second. `All` and `Any` stop at the first element that decides.

## Diagnostics

Each diagnostic has a stable code and a severity. [API.md](API.md#diagnostics) documents the Go interface.

### Severity Levels

| Severity | Description |
| -------- | ----------- |
| `Fatal` | Unrecoverable condition |
| `Error` | Validation failure but processing continues |
| `Warning` | Non-blocking advisory |
| `Info` | Informational message |
| `Hint` | Suggestion for improvement |

### Diagnostic Codes

Codes are stable identifiers for programmatic matching. [API.md](API.md#diagnostics) names the Go package that declares each. `E_COMMAND_FAILED`, `E_INVALID_TYPE_TAG`, `E_DATA_PARSE` and `W_SNAPSHOT_PATH_EXTENSION` are the `yammm` command's own, and no library call reports them.

**Sentinel** — internal conditions:

- `E_INTERNAL` — unexpected invariant failure (internal bug indicator)
- `E_CONTEXT_CANCELLED` — operation cancelled via context

**Command line** — the CLI's own failures:

- `E_COMMAND_FAILED` — in a `--json` document, a command-line failure that is not itself a diagnostic, or an exit code that the document's issues do not earn (such as `neo4j diff` drift). Its `exit_code` detail is the process exit code

**Schema** — schema compilation errors:

- `E_DUPLICATE_TYPE` — a schema declares one type or data type name more than once. The issue stands at each later declaration and names the first
- `E_DUPLICATE_SCHEMA` — two schemas in one load declare one name. The second draws it whatever else it draws. A schema whose load reported an error takes no name
- `E_INHERIT_CYCLE` — a type reaches itself through `extends`
- `E_INVALID_SUPERTYPE` — an `extends` clause names a type of a kind the subtype cannot extend
- `E_UNKNOWN_TYPE` — unresolvable type reference, reported at the name the reference writes: an `extends` entry, a relation target, or a property's or datatype's type
- `E_DUPLICATE_PROPERTY`, `E_UNKNOWN_PROPERTY` — a property declared twice on one type or an edge property twice on one association, or an invariant reading a member the type neither declares nor inherits
- `E_DUPLICATE_RELATION`, `E_RELATION_COLLISION` — relation conflicts
- `E_DUPLICATE_INVARIANT`, `E_INVARIANT_CONFLICT` — an invariant message declared twice on one type, or inherited with two different expressions
- `E_CASE_COLLISION` — two property names of a type, or two edge property names of an association, differ only by case
- `E_PROPERTY_RELATION_COLLISION` — a property's lower-cased name equals a relation's field name
- `E_INVALID_ASSOCIATION_TARGET`, `E_INVALID_COMPOSITION_TARGET` — relation definition errors
- `E_COMPOSITION_CYCLE` — a cycle of compositions whose every link is required
- `E_INVALID_CONSTRAINT` — a constraint definition that the load refuses. A minus sign before `_` draws it as a warning
- `E_INVALID_INVARIANT` — an invariant's expression or message is invalid
- `E_INVALID_NAME` — a name the schema refuses: a relation name that is not UPPER_SNAKE, a schema name that is not an identifier, a property named `self`, or an invariant that reads a relation in a casing other than its declared name
- `E_INVALID_PRIMARY_KEY_TYPE` — disallowed type for primary key
- `E_NO_PRIMARY_KEY` — concrete type declares or inherits no primary key
- `E_INVALID_EDGE_PROPERTY_TYPE` — an edge property that is a `List` or a `Vector`, written or through a data type
- `E_PROPERTY_CONFLICT` — a type's own declaration does not narrow an inherited one, or, with none, no inherited declaration narrows every other
- `E_UPSTREAM_FAIL` — imported schema failed to compile
- `E_LOAD_IO_FAILURE` — I/O error during schema loading, or a load whose arguments or module root the loader refuses. An option that a load does not take, and a malformed `WithSyntheticRoot` root, are refused with an error that carries no code
- `E_LOAD_SOURCE_TOO_LARGE` — a schema file that a load reads is larger than 16 MiB
- `E_LOAD_MODULE_ROOT_MALFORMED` — a `yammm.mod` marker holds content other than blank lines and comment lines, is larger than 64 KiB, is not a regular file, or is a link that resolves to no file
- `E_UNKNOWN_ANNOTATION`, `E_INVALID_ANNOTATION` — annotation name, placement, a property-level annotation that begins a line, arity, argument kind or value, duplicate, or inherited-disagreement errors
- `E_UNKNOWN_ANNOTATION_TARGET`, `E_INVALID_ANNOTATION_TARGET` — annotation target-property errors (unknown reference / ineligible property)
- `W_ANNOTATION_SHADOWED` — a re-declaration drops an inherited property's annotations (warning)

**Syntax** — parse errors:

- `E_SYNTAX` — syntax error in schema source

**Import** — import resolution errors:

- `E_IMPORT_RESOLVE` — import path could not be resolved
- `E_IMPORT_CYCLE` — circular import dependency
- `E_INVALID_ALIAS` — an import with no `as` clause derives a reserved word as its alias, such as `import "./schema"`
- `E_PATH_ESCAPE` — an import path leaves the module root, by its text or through a symbolic link, or meets an absolute link ([Imports](#imports))
- `E_IMPORT_NOT_ALLOWED` — imports refused by `LoadString`, which takes none, and by the language server in a Markdown block it analyzes alone
- `E_DUPLICATE_IMPORT` — the same schema imported multiple times, or two different schemas sharing one alias
- `E_IMPORT_ALIAS_COLLISION` — an import alias is the name of a type or a data type the schema declares

**Instance** — data parse and validation errors:

- `E_INSTANCE_TYPE_NOT_FOUND` — type not found in schema
- `E_ABSTRACT_TYPE` — attempt to instantiate abstract type, an empty batch under its name included
- `E_PART_TYPE_DIRECT` — attempt to directly instantiate part type, an empty batch under its name included
- `E_TYPE_MISMATCH` — value has wrong type
- `E_MISSING_REQUIRED` — required property missing
- `E_UNKNOWN_FIELD` — unexpected field in instance data
- `E_CONSTRAINT_FAIL` — constraint check failed
- `E_INVARIANT_FAIL` — invariant check failed
- `E_EVAL_ERROR` — expression evaluation error
- `E_MISSING_FK_TARGET` — an edge object holds none of its target's `_target_` foreign-key fields
- `E_PARTIAL_COMPOSITE_FK` — partial composite foreign key
- `E_UNKNOWN_EDGE_FIELD` — unknown field in edge data
- `E_EDGE_SHAPE_MISMATCH` — an edge or a composition value has a JSON shape its relation does not take, such as an object where an array belongs or the reverse, a scalar, or a composed child or a `(many)` edge element that is not an object
- `E_UNRESOLVED_REQUIRED_COMPOSITION` — required composition unresolved
- `E_COMPOSITION_DEPTH_EXCEEDED` — composed nesting exceeds the depth limit (32)
- `E_DUPLICATE_COMPOSED_PK` — two children of one `(many)` composition share a primary key, or a `(one)` composition holds several children. The validator, `snapshot.Unmarshal` and `snapshot.Verify` draw it, and the two snapshot readers compare keys as written. `snapshot.Stat` reads no schema and does not draw it
- `E_DUPLICATE_EDGE` — a `(many)` association names one target twice for one source. The validator draws it at each listing of a target that an earlier listing names, where no other check refused either listing. `snapshot.Unmarshal` and `snapshot.Verify` draw `E_SNAPSHOT_MALFORMED` for it, unless the listing, its source or its target already drew an issue. `snapshot.Stat` does not judge it. A `(one)` association draws `E_GRAPH_CARDINALITY` instead
- `E_INVALID_TYPE_TAG` — a type tag that is not a type name by the grammar: a JSON document's top-level key
- `E_DATA_PARSE` — `yammm check` or `yammm snapshot save` cannot read an instance document, for one of these reasons:
  - It is not well formed, is not one object, or nests deeper than 10,000 levels.
  - A type name's value is not an array of objects.
  - One object states a member name twice.
  - A string is not valid UTF-8, or holds a `\u` escape that is half of no surrogate pair.

**Graph** — graph construction errors:

- `E_DUPLICATE_PK` — duplicate primary key
- `E_DUPLICATE_COMPOSED_PK`, `E_DUPLICATE_EDGE` — see Instance
- `E_UNRESOLVED_REQUIRED` — required association unresolved
- `E_GRAPH_INVALID_COMPOSITION` — a part type with a primary key added to a graph directly
- `E_GRAPH_MISSING_PK` — an instance added at a root whose type has no primary key
- `E_GRAPH_CARDINALITY` — a (one) association holds more than one record: a merge at `Graph.AddOrMerge` that would add a second target, or several edges and unresolved records no check refused in a `.ys` document
- `E_GRAPH_UNKNOWN_RELATION` — an association record or an empty edge list under a relation name the type does not declare as an association

**Snapshot** — persistence errors:

- `E_SNAPSHOT_MALFORMED` — the document is not a well-formed snapshot, for one of these reasons:
  - It is not valid JSON, or a required field is missing.
  - Its outer shape is wrong. The four top-level keys stand in order, each once and none null, with nothing after them. No object repeats a member name, or spells a declared one in another case.
  - A string holds invalid UTF-8, or a surrogate escape that is half of no pair.
  - `created_at` is not an RFC 3339 time, or states a leap second or the zero time. Every reader judges this.
  - A property name is not declared.
  - A stored key contradicts its key properties, or a key holds a component that is not a JSON string.
  - `graph.ParseKey` cannot read back a component of a key or a target key, or a target key has the wrong arity.
  - A `Timestamp`, `Date` or `UUID` component is not the text its kind stores, in a stored key, a target key, a record's source key, or a duplicate's key or conflict key.
  - A reason is undocumented, a record contradicts itself, or a record is one that `Graph.Add` would not derive.
  - A duplicate states no conflict, the wrong conflict, a parent or a relation. A `null` `parent_type`, and a `null` or empty `parent_key` or `relation`, state none, and the next `Marshal` drops the member.

  `snapshot.Stat` reads no kind and compares a key's text as written. Where a component's text parts two keys that name one address, it draws `E_SNAPSHOT_DANGLING_REFERENCE` for a reference and its root. It draws `E_SNAPSHOT_MALFORMED` for a duplicate's key and its instance's key, or its conflict and its own key.

  `snapshot.Marshal` draws the code for a provenance source name or path that is not valid UTF-8, and `snapshot.UpdateMetadata` for such a metadata key or value
- `E_SNAPSHOT_UNSUPPORTED_VERSION` — unrecognized format version. A reader of the whole document judges its outer shape, member names and text first
- `E_SNAPSHOT_UNSUPPORTED_FEATURE` — unrecognized feature flag
- `E_SNAPSHOT_INCOMPATIBLE_SCHEMA` — schema structural hash mismatch
- `E_SNAPSHOT_UNKNOWN_TYPE` — type name not found in schema
- `E_SNAPSHOT_TYPE_MISMATCH` — an instance or duplicate record states a type row other than the one it is filed under, or a composed child's or an association record's target row is not the relation's declared target
- `E_SNAPSHOT_DANGLING_REFERENCE` — an edge target, a duplicate's conflict, or an unresolved record's source names no root instance. A reference to an address that a refused unit states draws none
- `E_SNAPSHOT_INVALID_COMPOSED` — composed child carries edges, or composed children stand under a name the parent's type does not declare as a composition
- `E_SNAPSHOT_INVALID_ROOT` — an instances group, an empty one included, or a duplicate record with no parent names a type that cannot hold a root: an abstract type, a part type, or one with no primary key. No load option permits it. One types-table row draws one issue. A root of such a type holds no address: it owes no required association, is in no `(one)` count, and duplicates no other root. Any other break in its records or slots draws its own issue
- `E_DUPLICATE_PK` — two root instances in one group state one primary key, and the key rule accepts both stored keys. Under a schema, only roots of a type that can hold a root count. `snapshot.Unmarshal` and `snapshot.Verify` compare the keys as written, and `snapshot.Stat` as the reader's number rule renders them
- `E_SNAPSHOT_COMPOSED_ON_DUPLICATE`, `E_SNAPSHOT_EDGES_ON_DUPLICATE` — illegal data on duplicate records
- `E_SNAPSHOT_DEPTH_EXCEEDED` — composed nesting exceeds depth limit (32)
- `E_SNAPSHOT_INTEGRITY_MISMATCH` — the integrity hash does not match the document, or the header holds none (an empty, null or absent `integrity_hash`). `WithIntegrityCheck(false)` skips the check. `UpdateMetadata` then seals under a new hash any body whose shape and text it accepts, and refuses any other with `E_SNAPSHOT_MALFORMED`
- `E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM` — the snapshot header names an unrecognized schema hash algorithm. `Unmarshal`, `Verify`, `Stat` and `UpdateMetadata` refuse the document with an Error. `ReadHeader` and `ScanDir` accept the header and draw nothing. For them the CLI reports a Warning, unless the header fails another way
- `E_SNAPSHOT_IO` — a file that fails to open during `ScanDir`, a failing reader under `ReadHeader`, or a directory `yammm snapshot info --dir` fails to read
- `W_SNAPSHOT_UNRESOLVED_REQUIRED` — under `WithRevalidation`, a loaded document carries an unresolved record, one no structural check refused, for a required association
- `W_SNAPSHOT_PATH_EXTENSION` (Warning) — a snapshot was written where a scan for `.ys` files does not find it. Neither the path nor a link it follows has a name that ends in `.ys` and names a regular file in a directory the process can list, or the write went through one of the process's own descriptors, such as `/dev/stdout`, and the host reports no name that reaches its file, or a name that does not end in `.ys`. The write succeeded

**Neo4j** — Neo4j mapping, diff and write errors:

- `E_NEO4J_INVALID_IDENTIFIER` — a label setting or a schema name composes no label, or a label, relationship type or property key holds more than 16,383 characters
- `E_NEO4J_UNSUPPORTED_TYPE` — a list whose element is a list or a vector, or a vector past 4,096 numbers
- `W_NEO4J_EDITION_CONSTRAINT_OMITTED` (Warning) — the graph type was omitted, since the edition has none
- `W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED` (Warning) — an edge property one relation requires is optional or absent on another that writes its relationship type, so the relationship type does not require it
- `E_NEO4J_INVALID_REMOTE_OBJECT` — `neo4j.Diff` was given a remote row it cannot plan from: a constraint or an index with no name or no type, two rows of one kind under one name, a row whose entity type is not NODE or RELATIONSHIP, or a constraint that lacks a value the server reports for each of its kind, such as its label or its classification

## File Extension and Conventions

- Schema files use the `.yammm` extension
- Snapshot files use the `.ys` extension
- A snapshot file that starts with a byte order mark is refused (`E_SNAPSHOT_MALFORMED`)
- `/` separates an import path's segments on every host, and only a `./` or `../` prefix makes a path relative
- An import path is refused on its text with `E_IMPORT_RESOLVE`, on every host, when it holds one of these:
  - a backslash
  - a control character (U+0000 to U+001F, U+007F, U+0080 to U+009F)
  - one of `:` `*` `?` `"` `<` `>` `|`
  - an element, other than `.` and `..`, that ends in a dot or a space
  - an element whose text before its first dot, less its trailing spaces, is a Windows device name in any ASCII case: `CON`, `PRN`, `AUX`, `NUL`, `COM1` to `COM9`, `LPT1` to `LPT9`, `COM` or `LPT` with a superscript one, two or three, `CONIN$` or `CONOUT$`
- The last element is judged with its `.yammm` extension: `./nul`, `./con.types` and `./con .types` are refused, while `./console` loads, and so does `./a.`, which names `a..yammm`
- A Windows short name, such as `LONGDI~1`, is not refused. A name longer than the host allows names no file
- Canonical formatting is what `yammm fmt` writes (see [API.md](API.md#formatting))

## Schema Identity

Each compiled schema has a deterministic structural hash (SHA-256) over its import closure: the entry schema and each schema it imports, directly or transitively. For each member schema the hash covers:

- The member's schema name
- Type names, properties (with constraints and modifiers), the primary key with its properties in key order, relations (with targets and cardinalities), compositions, association edge properties, and each supertype by its type name
- Each type's `abstract` and `part` markers
- Invariant expressions (the invariant's *name* is excluded — it is the failure message)
- Data type names and constraints

Two schemas with one hash agree on each of these in every member. A change to an imported schema moves the hash, even when no type refers to what changed. Declaration order does not move it, except the key order of a composite key and the order of an expression's operands.

The hash excludes these, so two schemas with one hash can differ in them:

- **Annotations, documentation and source positions.**
- **Source paths.** A member is identified by its declared name, so an `embedded://` load and a disk load of one text agree.
- **The import graph and the import aliases.** They decide which type names the entry schema resolves, such as `lb.T`, so a name can resolve under one schema and miss under the other. A `.ys` snapshot names a type by its declaring schema's name and its own, so it does not depend on them.
- **Which member owns a supertype, and which data type a property names.** A supertype hashes by its type name, and a property by its resolved constraint. So `K extends a.Base` and `K extends b.Base` hash the same when `a` and `b` declare `Base` alike, and so do a property typed `a.Code` and one typed `String[3, 3]` when `Code` is `String[3, 3]`.

Generated code can therefore be stale although its `SchemaHash` constant equals the schema's hash.

The hash format is `sha256:<hex>`, and its version is `4`. A snapshot that records another version is not compared: a body read draws `E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM`, and a header-only read draws nothing. A snapshot whose hash is not the current schema's draws `E_SNAPSHOT_INCOMPATIBLE_SCHEMA`.

## Grammar Summary

This section is the normative statement of the syntax that loads. `Expr` is defined under [Expression Grammar](#expression-grammar). The parser also reads these shapes, which a later check refuses:

| Shape | Report |
| ----- | ------ |
| an `Enum` of fewer than two values, such as `Enum["a"]` | `E_INVALID_CONSTRAINT` |
| a type argument that the type's rule refuses, such as the inverted bound `Integer[5, 1]` | `E_INVALID_CONSTRAINT` |
| a relation name that is not UPPER_SNAKE, such as `worksAt` | `E_INVALID_NAME` |
| a schema name that is no identifier, such as `"Vehicle Management"` | `E_INVALID_NAME` |
| a type's property named `self` | `E_INVALID_NAME` |
| a property-level annotation that begins a line, and each later one of that property | `E_INVALID_ANNOTATION`, or `E_UNKNOWN_ANNOTATION` for a name defined at neither placement |
| an annotation argument that is an upper-case name, a string, a number, a boolean or a regular expression | `E_INVALID_ANNOTATION`, or `E_UNKNOWN_ANNOTATION_TARGET` for an upper-case name in `@@index` or `@@fulltext`, which an [incomplete](#inheritance) type does not draw |
| an edge property that is a `List` or a `Vector`, written or through a data type | `E_INVALID_EDGE_PROPERTY_TYPE` |

These are `E_SYNTAX`:

- any other wrong argument count to a type, such as `Integer[1]` or `Pattern["a", "b"]`
- a comma before any value, as in `Enum[,]`
- an annotation argument spelled as a built-in type name, as in `@@index(Integer)`

```text
Schema     = SchemaName { ImportDecl } { TypeDecl | DataTypeDecl } EOF .
SchemaName = [ DOC_COMMENT ] "schema" STRING .   // the text an identifier: an ASCII letter, then ASCII letters, digits, "_"
ImportDecl = "import" STRING [ "as" AliasName ] .

TypeDecl   = [ DOC_COMMENT ] [ "abstract" | "part" ] "type" TypeName
             [ ExtendsClause ] "{" TypeBody "}" .
DataTypeDecl = [ DOC_COMMENT ] "type" TypeName "=" BuiltIn .

TypeName   = UC_WORD .   // except a data type keyword
AliasName  = UC_WORD | LC_WORD .   // except a keyword or reserved identifier (see Keywords)
TypeRef    = [ AliasName "." ] TypeName .
ExtendsClause = "extends" TypeRef { "," TypeRef } [ "," ] .
TypeBody   = { Property | Association | Composition | Invariant | TypeAnnotation } .

Property   = [ DOC_COMMENT ] PropertyName DataTypeRef [ "primary" | "required" ] { Annotation } .
             // the name not self; an Annotation that begins a line: see Placement on the line
PropertyName = LC_WORD .   // except as, part, in, nil, true, false
DataTypeRef = BuiltIn | QualifiedAlias .
QualifiedAlias = [ AliasName "." ] TypeName .

Annotation     = "@" PropertyName [ AnnotationArgs ] .
TypeAnnotation = [ DOC_COMMENT ] "@@" PropertyName [ AnnotationArgs ] .
AnnotationArgs = "(" AnnotationArg { "," AnnotationArg } [ "," ] ")" .
AnnotationArg  = PropertyName .

Association  = [ DOC_COMMENT ] "-->" RelationName [ Multiplicity ] TypeRef
               [ "{" { RelProperty } "}" ] .
Composition  = [ DOC_COMMENT ] "*->" RelationName [ Multiplicity ] TypeRef .
RelationName = upper_letter { upper_letter | decimal_digit | "_" } .   // except UUID, a data type keyword
Multiplicity     = "(" MultiplicitySpec ")" .
MultiplicitySpec = "_" [ ":" ( "one" | "many" ) ]
                 | "one" [ ":" ( "one" | "many" ) ]
                 | "many" .

Invariant  = [ DOC_COMMENT ] "!" STRING Expr .
RelProperty = [ DOC_COMMENT ] PropertyName DataTypeRef [ "required" ] .
              // the type not a List or a Vector, written or through a datatype

BuiltIn    = "Integer" [ "[" IntBound "," IntBound "]" ]
           | "Float" [ "[" FloatBound "," FloatBound "]" ]
           | "Boolean"
           | "String" [ "[" ListBound "," ListBound "]" ]
           | "Enum" "[" STRING "," STRING { "," STRING } [ "," ] "]"
           | "Pattern" "[" STRING "]"
           | "Timestamp"
           | "Date"
           | "UUID"
           | "Vector" "[" INTEGER "]"
           | "List" "<" DataTypeRef ">" [ "[" ListBound "," ListBound "]" ] .
IntBound   = [ "-" ] ( "_" | INTEGER ) .
FloatBound = [ "-" ] ( "_" | INTEGER | FLOAT ) .
ListBound  = "_" | INTEGER .
```
