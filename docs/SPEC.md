# The YAMMM Language Specification

## Introduction

This is a reference manual for the YAMMM data schema language. YAMMM is a domain-specific language for expressing schemas that define types, their properties, relationships, and constraints. The Go library API for loading, validating, and traversing schemas is documented in [API.md](API.md).

YAMMM is designed for structured data modeling with a focus on:

- Type definitions with properties and inheritance
- Relationships between types (associations and compositions)
- Invariants expressed as constraint expressions
- Structured diagnostics with stable error codes

YAMMM's design draws inspiration from [CUE](https://cuelang.org/)'s constraint-based approach to data validation, adapted for a nominal type system with explicit relationships. Where CUE uses structural typing and lattice-based unification, YAMMM uses named types with inheritance and constraint narrowing.

The grammar is compact and regular, which keeps it easy to analyze with automatic tools. The [Grammar Summary](#grammar-summary) at the end of this document is the normative statement of the syntax. The reference implementation parses it in two parts: the declaration grammar comes from annotated Go types, and expressions are parsed by a hand-written Pratt parser.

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

Three naming conventions are used. **UPPER_SNAKE** names a lexical token the lexer produces (`UC_WORD`, `LC_WORD`, `STRING`, `INTEGER`, `FLOAT`, `REGEXP`, `VARIABLE`, `DOC_COMMENT`, `EOF`), with one exception: `BOOLEAN` is a non-terminal over the two word spellings `true` and `false`, spelled in upper snake because it stands in for a literal. **CamelCase** names a syntactic non-terminal; `UUIDT` is one, the acronym `UUID` before the `T` that ends each built-in type's production. A name that starts in **lower case** is a helper non-terminal with a production of its own: a character class (`upper_letter`, `lower_letter`, `decimal_digit`, `newline`, `line_char`, `string_char`, `regexp_char`), a single token (`dimensions`, `minLen`, `maxLen`), or a phrase (`min`, `max`, `exponent`, `escape_sequence`). Two kinds of lower-case name have no production: a `label=` prefix, described below, which is no non-terminal, and the names `production_name`, `label` and `token` of the notation's own productions above, each of which stands for what its name says. Literal tokens are enclosed in double quotes `""` or back quotes `` ` ``.

Some productions carry `label=` prefixes, which name the field the reference implementation binds (`path=` and `alias=` on `ImportDecl`, `qualifier=` and `name=` on `TypeRef`, `message=` and `expr=` on `Invariant`); the Grammar Summary writes the same productions without them. A `/* … */` description is informal prose standing in for a rule not written out, and a `//` comment is commentary, not grammar.

Inside a production, `"a" ... "z"` is a character range — the closed set from `a` to `z`. Outside a production, the horizontal ellipsis `...` informally denotes an enumeration or code snippet that is not further specified.

## Source Code Representation

Source code is Unicode text encoded in UTF-8. A byte sequence that is not valid UTF-8 is a syntax error (`E_SYNTAX`), and so is the NUL character (U+0000), which a string literal writes with the `\0` escape instead. Inside a comment or a string or regex literal, each run of one kind draws one report. Anywhere else, the sequence is an unexpected token, and the parser recovers from it as from any other: the recovery can skip a later sequence, which then draws no report of its own. The text is not canonicalized, so a single accented code point is distinct from the same character constructed from combining an accent and a letter. For simplicity, this document will use the unqualified term _character_ to refer to a Unicode code point in the source text.

A schema file can start with one UTF-8 byte order mark (U+FEFF). The lexer skips it: it is no token, though line 1's columns count it. The language server is the exception: for a file it reads from disk, it counts line 1's characters from the first character after the mark. The formatter removes a leading one: `yammm fmt -l` lists a file that starts with one, and `yammm fmt --write` removes it. A byte order mark anywhere else is a syntax error (`E_SYNTAX`), inside a comment or a literal too; a string literal writes U+FEFF with the `\uFEFF` escape. `yammm fmt` does not refuse a mark inside a comment or a string literal: it writes the mark back where it stands, and `yammm validate` refuses the file. The `yammm.mod` marker file is the exception, below.

Each code point is distinct; upper and lower case letters are different characters.

### Characters

Line comments, string literals and regex literals run to the end of a line, which is either code point; a block comment may span lines:

```text
newline    = /* the Unicode code point U+000A or U+000D */ .
line_char  = /* a Unicode code point except newline, U+0000 and U+FEFF */ .
```

### Letters and Digits

**Identifier characters are ASCII only.** An identifier starts with an ASCII letter and continues with ASCII letters, ASCII digits and underscores; the underscore is permitted only after the first character. A non-ASCII letter is not an identifier character at all — `Pérson` is not one identifier.

```text
upper_letter  = "A" ... "Z" .
lower_letter  = "a" ... "z" .
decimal_digit = "0" ... "9" .
```

## Lexical Elements

### Comments

Comments serve as program documentation. YAMMM supports two forms of comments:

**Line comments** start with the character sequence `//` and stop at the end of the line:

```yammm
// This is a line comment
type Person {
    name String required  // inline comment
}
```

**Block comments** start with `/*` and end with `*/`. Block comments can span multiple lines:

```yammm
/* This is a block comment
   that spans multiple lines */
type Person {
    name String required
}
```

Every block comment is a documentation comment, legal only directly before a declaration that takes one: a schema, type, property, edge property, association, composition, data type, invariant, or type-level annotation declaration. It becomes that element's documentation and is preserved in the parsed model. A block comment anywhere else is `E_SYNTAX`: before an import, after the last declaration, before a closing brace, alone in a body, between a declaration's tokens, before a property annotation, inside an argument or `extends` list, or a second one before one declaration. Each such comment is one `E_SYNTAX` at the comment, and parsing carries on through it: the construct around it is read as if the comment were not there. A comment in text that recovery skips after another syntax error draws nothing of its own, and neither does one directly before a construct that fails. A line comment is legal at each of those positions but one: a line comment ends its line, so a property annotation after one begins a line and is refused as [Placement on the line](#annotations) states. The documentation is the lines of the text between `/*` and `*/`, joined by U+000A. A line ends at a newline, U+000A or U+000D, a CR LF pair counting as one, and a line's text leaves out the spaces (U+0020) and tabs (U+0009) that end it, so a line holding only spaces and tabs is empty. The documentation therefore does not depend on which newline a file is written with or on the white space that ends a line. The empty lines before the first text and after the last are removed, and so are the spaces and tabs between `/*` and text on its line. Every line that begins after a newline is a continuation line, and when a newline comes before the first text, that text's line is one too. Each continuation line loses the leading spaces and tabs that every continuation line holding text shares. The shared indentation is compared byte by byte: a line indented by a tab and one indented by spaces share none. A backslash that ends a line is text, so where the documentation is read as Markdown it is a hard line break before another line of its paragraph; two spaces that end a line are not text and make none. In the example above, the documentation's second line is `that spans multiple lines`.

A comment cannot start inside a string literal or inside another comment.

### Tokens

Tokens form the vocabulary of the YAMMM language. There are four classes: identifiers, keywords, operators and punctuation, and literals. White space, formed from spaces (U+0020), horizontal tabs (U+0009), carriage returns (U+000D), and newlines (U+000A), is ignored except as it separates tokens that would otherwise combine into a single token.

### Identifiers

Identifiers name entities such as types, properties, and relationships. There are two classes of identifiers:

**Upper-case identifiers** start with an ASCII upper-case letter (A-Z). Type names and data type aliases must take this form. An import alias may, reserved keywords excepted. A relationship name takes the narrower `RelationName` form under [Associations](#associations), which admits no lower-case letter:

```text
UC_WORD = upper_letter { upper_letter | lower_letter | decimal_digit | "_" } .
```

**Lower-case identifiers** start with an ASCII lower-case letter (a-z). Property names and annotation names must take this form. An import alias may, reserved keywords excepted. A relationship name never does:

```text
LC_WORD = lower_letter { upper_letter | lower_letter | decimal_digit | "_" } .
```

Note: Identifiers must start with ASCII letters (A-Z or a-z). Subsequent characters may include ASCII letters, digits, and underscores.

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

YAMMM has a limited set of keywords. These keywords are reserved and have special meaning in the grammar:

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

**Reserved identifiers** (`datatype`, `includes`) are not used as structural grammar tokens but are reserved for forward compatibility.

Every keyword and reserved identifier except six may be used as a property name — the property-name production admits any `LC_WORD`, and only the six spellings named below are refused. So properties named `schema`, `type`, etc. carry no ambiguity:

```text
schema    type    datatype    required    primary    extends
includes    abstract    one    many    import
```

Six spellings cannot be used as property names. The keywords `as`, `part`, and `in` would create parsing ambiguity in import declarations (`as`), type modifiers (`part`), and membership expressions (`in`) respectively. The literals `true`, `false`, and `nil` are also barred. The rule table is keywordless, so all six lex as ordinary words; what rejects them is a negative lookahead on the property-name production. All six are rejected where the property is declared, not where it is used.

A seventh spelling, `self`, is grammatical, and on a type's property is refused at schema load rather than by the grammar (`E_INVALID_NAME`, at the declaration): `self` is bound to the instance in every invariant, at load and at evaluation alike, so the bare name and `$self` reach the instance first, and a property so named has no read under its own name. The rule is the schema layer's. A relation is read by its UPPER_SNAKE name, so a relation named `SELF` is read as `SELF` and loads.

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

A numeric literal token holds no sign. In an `Integer` or a `Float` bound, and in an expression wherever an operand can stand, a `-` directly before the token is the literal's sign: `-5` is one literal, and so is `-9223372036854775808`, the least `Integer`. After a left operand in an expression the `-` is subtraction.

An `INTEGER` literal outside the range of `int64` is refused, save in a `Float` bound, which reads it as its nearest `float64`. A `FLOAT` literal is read as its nearest `float64`, in an expression and in a `Float` bound, as a data value is. A literal too near zero for a `float64` to hold, such as `1.0e-400`, is read as `0.0`. A literal no finite `float64` holds, such as `1.0e999`, is refused.

### String Literals

A string literal represents a string constant obtained from a sequence of characters. Strings may be enclosed in single or double quotes:

```text
STRING          = `"` { string_char | escape_sequence } `"` |
                  `'` { string_char | escape_sequence } `'` .
string_char     = /* line_char except the enclosing quote and `\` */ .
escape_sequence = `\` ( "b" | "t" | "n" | "f" | "r" | "u" | "x" | "0" | `"` | "'" | `\` ) .
```

Several escape sequences allow arbitrary values to be encoded as ASCII text:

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

This is the complete escape vocabulary — a backslash before any other character does not lex. **A string's value is valid UTF-8.** `\xXX` writes one byte, so the bytes a literal's characters and escapes write must together be UTF-8: `"\xc3\xa9"` is `é`, and `"\xff"` is refused, as is a `\uXXXX` escape naming a surrogate (U+D800 to U+DFFF). The refusal is `E_SYNTAX`, or `E_INVALID_INVARIANT` for a literal inside an invariant expression; an annotation argument that will not unquote keeps its written spelling as a bare literal instead, so it never holds a value the escapes wrote. `\0` always means U+0000 and is not an octal prefix: `'\012'` is the null character followed by the two characters `12`. The quote character not delimiting the literal may appear unescaped: `'say "hi"'` and `"don't"` are both valid, so single-quoted literals can carry double quotes directly and vice versa.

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

Regular expression literals are enclosed in forward slashes:

```text
REGEXP      = "/" { regexp_char | `\` line_char } "/" .
regexp_char = /* line_char except "/" and `\` */ .
```

The content follows Go's `regexp` package syntax. Backslashes within the pattern escape the following character.

Examples:

```text
/.+@.+/              // simple email pattern
/^[A-Z][a-z]+$/      // capitalized word
/\d{3}-\d{4}/        // phone number pattern
```

> **A `/` that does not open a comment starts a regex literal when another `/` follows on the same line.** A `/` immediately followed by `/` opens a line comment and is never a regex, because the comment rules precede the regex rule; a `/` followed by `*` opens a block comment only when a closing `*/` exists, and an unterminated `/*` followed by another `/` on its line lexes as a regex literal instead. Any other `/` begins a pattern that runs to the next `/`, so `(0.0 / 0.0) == (0.0 / 0.0)` fails to parse. This is reachable from ordinary arithmetic. The workaround is one such `/` per source line: `(x / 2.0) > 0.0 // halve it` fails, because the division's `/` opens a regex that swallows the `//`. Put the comment on its own line, where it lexes as a comment.

### Boolean Literals

```text
BOOLEAN = "true" | "false" .
```

### Variables

Variables are used within expression contexts, particularly in lambda parameters:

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

A YAMMM file defines a single schema. The schema is the top-level container for all type and data type definitions.

### Schema Declaration

Every YAMMM file must begin with a schema declaration:

```text
Schema     = SchemaName { ImportDecl } { TypeDecl | DataTypeDecl } EOF .
SchemaName = [ DOC_COMMENT ] "schema" STRING .
```

The schema name is a string literal that identifies the model:

```yammm
schema "Vehicles"
```

The literal's text must be an identifier: an ASCII letter, then ASCII letters, digits and underscores — the rule an import alias follows, save that a reserved word is no exception, since the name is never read as a token. Any other text, the empty string included, is refused at load with `E_INVALID_NAME`, and the file is then read as having no usable schema name: `schema "Vehicle Management"` and `schema "my-schema"` do not load. An escape is read before the rule applies, so `schema "my\x5fschema"` names `my_schema` and loads.

An optional documentation comment may precede the schema declaration:

```yammm
/* Vehicle management schema
   Defines cars, dealers, and their relationships */
schema "Vehicles"
```

### Imports

Imports allow types to be shared across schema files. Import declarations appear after the schema name and before any type or data type declarations:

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

- Relative paths (`./parts`, `../common`) are resolved against the importing file's directory, as text against its place under the root
- Module-style paths (`internal/common`) are resolved against the module root (see `WithModuleRoot` option)
- The `.yammm` extension is optional and will be appended if not present
- Imports must resolve to `.yammm` files, not directories: an empty path, a path that ends in `/`, and a path whose last segment is `.` or `..`, names no file and draws `E_IMPORT_RESOLVE`
- An import path spells each element as the disk spells it, whether or not the load has a module root. A filesystem that ignores case or Unicode normalization finds a file under more than one spelling, and an import whose text spells an element otherwise, such as `./Common` for `common.yammm`, draws `E_IMPORT_RESOLVE` naming the disk's spelling: the entry that matches the element under Unicode's canonical caseless match, so `./SS` for `ß.yammm` names `ß.yammm`. The message quotes both names escaped to ASCII, since two names that match caselessly can print alike. Only the elements the path spells are judged, not the importing file's own directory. A directory holding such an element that the load cannot list, one the process may search and not read included, fails the import as a read does: a Fatal `E_LOAD_IO_FAILURE` at the declaration. It names the directory, or the file when the read of the file fails first, as it does under a module root, where the load opens each directory it reads through
- A path that climbs above the root leaves it, even when it comes back in by the root's name: `../z/dep` from the top of the root directory `z` leaves the root, as `os.Root` judges the text. The extension is part of the path that is resolved, so a relative path spelling the module root or an ancestor of it, such as `../z` from the root directory `z`, names a file above the root too. The import draws `E_PATH_ESCAPE`, whether or not the load holds a source at that path, with or without `WithSourcesOnly`, and under a synthetic root as under a module root, unless the import-path rule refuses its text first (`E_IMPORT_RESOLVE`), as it refuses `../nul`

**The module root:** A directory is a module root when it holds a `yammm.mod` marker file. The loader resolves a schema's root in this order: the root the caller supplied (`WithModuleRoot`, or the `--module-root` flag), then the directory of the nearest ancestor holding a `yammm.mod`, then the schema file's own directory. The language server resolves the same root by the same rule; an editor's workspace folder is no module root.

In this version the marker file must hold only blank lines and comment lines. A line ends at a newline, U+000A or U+000D, a CR LF pair counting as one. A blank line holds only spaces (U+0020) and tabs (U+0009), and a comment line's first byte after its spaces and tabs is `#`. Any other content — including a UTF-8 byte order mark, or a line that begins with any other white space — is an error (`E_LOAD_MODULE_ROOT_MALFORMED`), and the load fails rather than ignoring the marker. Refusing content now reserves the whole format space, so no file written today can be reinterpreted by a later release.

The nearest marker wins, so a nested marker deliberately narrows a sub-module's root. The walk runs on the canonical (symlink-resolved) ancestor chain: a marker reachable only through a symlinked spelling of the path is not consulted. Under an explicit root no marker is read at all.

**Size:** A schema file a load reads — the entry file or an import — holds at most 16 MiB (16777216 bytes). A file of exactly that size loads. A larger one is refused before it is parsed, with `E_LOAD_SOURCE_TOO_LARGE` at Error severity: with no position for the entry, and at the import declaration for an import. Text a caller hands to `LoadString` or `LoadSourcesWithEntry` is not held to the bound.

**Security:** A load that reads imports from disk sandboxes their paths using `os.Root` to prevent path traversal attacks: `os.Root` resolves every component, a symlink's target included, against an open handle on the module root and rejects a path that would leave it. It follows a symbolic link whose relative target, read from the directory the walk has reached, with each `..` taking that directory's parent, does not climb above the root, and refuses one whose target is absolute, wherever that target points: a target that climbs out and back in by the root's own name is refused as an outward link. The loader hands `os.Root` the path cleaned, so `l/../x` is walked as `x`, and `os.Root` follows at most 8 links in one path. An import whose text stays under the root and whose walk meets such a link among its first 8 links, beyond the root too, draws `E_PATH_ESCAPE` whose message says a link on the path is absolute and offers no wider root, which would refuse the link too. One that a link leads out of and whose walk then meets a ninth link draws `E_PATH_ESCAPE` whose message says it meets more than 8 and offers no wider root; a walk of more than 8 links that stays under the root draws the Fatal `E_LOAD_IO_FAILURE` the file system gives it. One that a relative link leads out of, with no absolute link and no more than 8 links on its walk, draws `E_PATH_ESCAPE` whose message says a link on the path leads outside the module root, and a root holding the link's target takes it, so a defaulted root's message offers a wider root, as a climb's does; a path whose text climbs above the root draws the root's escape. After the import-path rule, which refuses a path on its text first, the sandbox judges an import path before anything else answers for it, so a path that leaves the root is `E_PATH_ESCAPE` whether the file it reaches is on disk or is an in-memory source of the load. The module root is that sandbox's boundary, so committing a `yammm.mod` grants the loader read access to that directory's whole subtree for imports — which is what makes a repository-relative import resolve. A load under `schema.WithSyntheticRoot` reads no disk: an import is looked up only among the sources the caller passed, with or without `WithSourcesOnly`, and a relative import resolves against the importing source's key as text. The synthetic root bounds imports, judged on the key's text before any lookup: an import whose key is absolute once cleaned and in NFC, such as `/dep`, or climbs above the root is `E_PATH_ESCAPE`; a drive spelling such as `C:/dep` holds a colon, which the import-path rule refuses first. A source key may climb above it.

**Default alias derivation:** When no explicit `as` clause is provided, the alias is derived from the last path segment. A path refused on its text (see [File Extension and Conventions](#file-extension-and-conventions)), one that names no file among them, derives no alias: its import draws its own `E_IMPORT_RESOLVE`, and no duplicate-alias or alias-collision report. A reference through the alias a refused path that names a file would derive is skipped silently, as one through a failed import's alias is, unless another declaration holds that alias, which keeps its binding; one through the alias a path that names no file would derive is `E_UNKNOWN_TYPE`.

- Strip the `.yammm` extension
- Replace non-alphanumeric/underscore characters with underscore (e.g., `address-types` becomes `address_types`)
- If the first character is not a letter, `n` is prepended to produce a valid identifier (e.g., `3rdparty` becomes `n3rdparty`, `_internal` becomes `n_internal`)

**Alias identifier requirements:** Aliases must be valid identifiers per the grammar—they must start with a letter (A-Z or a-z) and contain only letters, digits, and underscores. When automatic derivation would produce an invalid identifier (starting with a digit or underscore), `n` is prepended automatically. An explicit `as` clause can always be used to override the derived alias:

```yammm
// "./3rdparty" derives alias "n3rdparty" (digit-first, so "n" is prepended)
import "./3rdparty"
```

```yammm
// An explicit alias overrides the derived one
import "./3rdparty" as thirdparty
```

The two forms are alternatives, not a pair: importing one file twice draws `E_DUPLICATE_IMPORT` however the aliases differ.

**Reserved keyword restriction:** Aliases cannot be reserved keywords. The rule table holds no keywords — every keyword lexes as an ordinary word — so this is a parser rule. A written `as` clause that holds one is `E_SYNTAX`, and a path that derives one draws `E_INVALID_ALIAS`. Either import declares no alias, written or derived. A reference through the alias its path derives is `E_UNKNOWN_TYPE`, or `E_SYNTAX` when that alias is itself reserved, since a reserved word is no qualifier. Its file is still loaded and judged, so it can draw `E_IMPORT_RESOLVE` or `E_DUPLICATE_IMPORT`, and a context that takes no import counts it. Reserved keywords include:

- DSL keywords: `schema`, `import`, `as`, `type`, `datatype`, `required`, `primary`, `extends`, `includes`, `abstract`, `part`, `one`, `many`, `in`
- Built-in type keywords: `Integer`, `Float`, `Boolean`, `String`, `Enum`, `Pattern`, `Timestamp`, `Date`, `UUID`, `Vector`, `List`
- Boolean literals: `true`, `false`
- Nil literal: `nil`

**Qualified type references:** Imported types must be referenced with their alias qualifier:

```yammm-snippet
type Car {
    color common.Color required      // qualified datatype reference
    --> WHEELS (one:many) parts.Wheel // qualified type reference
}
```

**Qualified datatype references:** Custom datatypes from imported schemas must also be qualified with their alias:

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
    count Money required            // uses local Money (Integer)
    price common.Money required     // uses imported Money (Float)
}
```

**Import cycles:** Circular imports are detected and reported as errors during loading.

## Types

Types are the fundamental building blocks of a YAMMM schema. A type defines a named structure with properties, relationships, and constraints.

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

A schema's types and data types share one namespace: a schema declares a name once, as a type or as a [data type alias](#data-type-aliases). A second declaration of a name, of either kind, is `E_DUPLICATE_TYPE` at that declaration. Type and data type names are matched exactly, as every reader of the model matches them, so two names that differ only in case, such as `Person` and `PERSON`, are two names. A type or data type declaration that does not parse still declares the name its head writes after `type`, such as `Money` in `type Money = Integer[0 5]` or `B` in `abstract part type B { ... }`: a reference to it draws no `E_UNKNOWN_TYPE`, since the `E_SYNTAX` is the report, and another declaration of the name is `E_DUPLICATE_TYPE` at the later of the two, whichever of them parsed. A declaration inside the text an earlier syntax error's recovery skipped declares nothing. So does a later declaration of a name whose first declaration is of the other kind, which `E_DUPLICATE_TYPE` reports. A name an import brings is another schema's: a reference reaches it through the import's alias, so it never meets a local name.

### Type Identity

A type's identity is the pair (schema source, type name). Types with the same name from different schemas are distinct — an imported `Person` and a local `Person` are not the same type. This enables:

- Cross-schema type comparison without name collisions
- Proper diamond inheritance deduplication (same ancestor via different paths is recognized as one type)
- Safe use as map keys in type-indexed data structures (graph, snapshot)

### Type Modifiers

**Abstract types** cannot be instantiated directly but can be extended by other types:

```yammm
abstract type Vehicle {
    vin String primary
}

type Car extends Vehicle {
    model String required
}
```

**Part types** are used as composition targets. They represent entities that are owned by and embedded within their parent:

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

After compilation, all schema objects — types, relations, data types, and the schema itself — are sealed and become immutable. An accessor that returns a slice returns a fresh copy. This guarantees thread-safe concurrent read access without synchronization.

### Inheritance

Types may extend one or more parent types using the `extends` clause:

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

- `extends` includes members: properties, associations, compositions, invariants and annotations are inherited from parent types. It gives no substitution: a relation that targets a supertype holds no instance of a subtype, and an instance validates against the type it names alone
- A supertype is abstract, or of the subtype's own kind: a concrete type extends abstract and concrete types, a part type extends abstract and part types, and an abstract type extends abstract types alone. Any other supertype is `E_INVALID_SUPERTYPE`, at its name in the `extends` clause
- Child types may override inherited properties with compatible narrower constraints
- A part type carries no association, declared or inherited (`E_INVALID_ASSOCIATION_TARGET`)
- Relationship definitions must be unique after inheritance. Two relations of one kind reaching a type under one field name are an error when their definitions **differ** — a different declared spelling, target, multiplicity, or edge-property set; structurally identical ones, at least one of them inherited, are deduplicated keep-first with no diagnostic. A type declares one relation per field, of either kind: a later relation of the field is `E_DUPLICATE_RELATION`, reported where it is declared, and is not a member. A name that differs from an earlier one's only by case names the same field. A relation name is UPPER_SNAKE, so each spelling that is not also draws `E_INVALID_NAME`. The type keeps the first declaration, so the merge judges the first against what the type inherits. An association and a composition that reach one type under one name, at least one of them inherited, are caught separately, after both merges, as `E_RELATION_COLLISION` naming both declarations. Between two definitions of one kind, `E_RELATION_COLLISION` is reported at the type where the collision forms. Ancestors that merely carry a relation forward do not repeat it, and two ancestors declaring structurally identical rivals are one collision, since a single edit to the surviving declaration resolves both. A type that does not declare the field draws a collision only when it reaches two definitions that could not be equal and that no direct supertype already judged apart, there or above it, a definition equal to one a supertype judged counting as that one, and a pair an inheritance cycle above it holds counting as judged (**Inheritance cycles**); the type then judges the whole field again, so the count does not depend on the order of the `extends` clause. Between an association and a composition it is reported on a type that carries both: at its own declaration when the type declares one of the two, and otherwise unless a direct supertype of that type already carries an association and a composition of that field, whatever its `extends` order. Within one kind the diagnostic's related locations name the surviving declaration and one group of identical rivals, save beside an undecided definition (below); across the two kinds they name the association and the composition. A definition is undecided when a part a collision could turn on is not known: its target did not resolve, an edge property's type is unknown (as for a property below), or the parser refused an edge argument. The cause of each is already reported. Two definitions draw a collision only when every resolution of those parts leaves them apart: they differ in spelling, in multiplicity, in two targets that resolved, or in the edge-property set, or two edge properties of one name differ in a part both hold known, such as optionality or kind. Two that differ only in edge properties whose argument the parser refused, each pair of one kind, optionality and key status with no argument both kept differing, could be equal, as for a property below. Where a definition of the field is undecided, its definitions are judged pair by pair: a collision is reported against the first definition, in linearization order, that is decided, or, when none is, against the first declared, or the first declared of two that could not be equal when every definition could equal it; the related locations name that definition first, as the surviving one only when the merge kept it. Decided rivals are grouped as identical, and an undecided one joins each group it could equal once its parts are known, or else groups with the others like it in declaration order, so the number of collisions does not depend on the order of the `extends` clause.

**One edge per supertype:** An `extends` clause that names one supertype twice declares one edge.

**Inheritance cycles:** A type that reaches itself through `extends` clauses, as `type A extends A` or two types that extend each other, has no linearization, and the load refuses it with `E_INHERIT_CYCLE`. Every finding the cycle does not decide is still reported. A type in a cycle is linearized without the `extends` references inside its group, as if they did not resolve, so it holds its own members and those of its supertypes outside the group; a type below it holds what that type holds. A type in or below a group of two or more types, like one below a supertype that did not resolve, is judged on what it holds: its own declarations are checked, and a verdict a missing member would decide — an absent primary key, an unknown member, a key's shape — is withheld. A type that extends only itself loses nothing by it and is judged as any type is. A type below a group does not report a pair of definitions when the group's members declare both, or definitions equal to them, themselves or through their supertypes: an edit of the cycle can make a member meet both, which the type below then carries, or can drop the supertype that brings one of them to it. The pair is the group's, and its `E_INHERIT_CYCLE` is the report. For properties and relations this withholds exactly the pairs some edit removes. For invariants, whose own declaration replaces an inherited one, it can also withhold a pair that every edit leaves; that conflict is reported once the cycle is fixed. Types that extend one another are one group and draw one issue, in any declaration order, at the group's first-declared type. Its message names the shortest cycle through that type, and each `extends` reference inside the group is related information.

**Linearization order:** Ancestors are flattened **ancestors-first**: each supertype's own ancestors are appended before the supertype itself, left to right across the `extends` clause, with keep-first deduplication. For `D extends C`, `C extends B`, `B extends A` the order is `[A, B, C]`; for `D extends B, C` with both extending `A` it is `[A, B, C]`.

1. Own declarations (from the type body) come first
2. Inherited **properties, relations and type-level annotations** follow in that ancestors-first order, so the most distant ancestor is read before the nearest. **Invariants and property-level annotations do not** — see Invariant merging and Annotation Inheritance below, where a subtype reads each direct supertype's already-merged set so a nearer declaration wins
3. When the same ancestor is reachable via multiple paths (diamond inheritance), the first occurrence is kept and duplicates are skipped

**Property conflict resolution:** A type's own declaration must narrow every inherited one; with none, the inherited declaration that narrows every other is the property, and with none of those the load fails. A declaration narrows another when the two are equal or it is a valid narrowing of the other (see Constraint Narrowing). The rule reads every declaration of the name that reaches the type through its ancestors, so its answer does not depend on the order of the `extends` clause. Equal declarations can still differ in their documentation and in the data type they name. Among them, the merged view holds the one the first direct supertype holds, in the order of the `extends` clause, skipping a supertype another one extends: a supertype's re-declaration stands in place of the declaration it re-declares.

| Situation | Result |
| --------- | ------ |
| Child re-declares with a constraint that narrows every inherited one | Child's version is used |
| Child does not re-declare, and one inherited declaration narrows every other | That declaration is used |
| Child re-declares with a constraint that does not narrow an inherited one | `E_PROPERTY_CONFLICT`, unless a type that is not known, or an argument the parser refused, could make it agree with every inherited one at once; such a declaration conflicts only over two inherited ones no direct supertype already judged (below) |
| Child does not re-declare, and no inherited declaration narrows every other | `E_PROPERTY_CONFLICT`, unless each pair that does not agree holds a definition of unknown type, or an argument the parser refused, that could make it agree, or a direct supertype already judged the pair (below) |

`E_PROPERTY_CONFLICT` is reported once per type and property, at the type where the conflict forms. When the type declares the property, the related locations name its declaration and each inherited one it cannot narrow whatever the parts not known resolve to, and the message names the first of those. When it fails against none, but two inherited ones that meet there first have shapes no type narrows both (below), the related locations name its declaration and those two, and the message names both. Otherwise they name every inherited declaration, and the message names two of them, neither of which narrows the other. A conflict forms where two declarations apart first meet, save a pair an inheritance cycle above holds (**Inheritance cycles**): a subtype that does not re-declare the property draws a conflict only when it reaches two declarations, neither of which can narrow the other, that no direct supertype already judged, there or above it: it reported them, carried them from a supertype that did, or declared the property with a type that could narrow both. A declaration equal to one a supertype judged counts as that one, and one of unknown type that could narrow either forms no new pair. A pair an inheritance cycle above it holds is the cycle's (**Inheritance cycles**). The message then names such a pair.

A definition of unknown type withholds only the verdicts it decides. A type is unknown when it reads a name that did not resolve to a constraint, itself or as a `List` element. Whatever the cause, it is already reported, once. A pair that holds such a definition is judged when its verdict holds whatever the unknown part resolves to: another primary status, a required definition made optional, another kind (a `List` whose element names an unresolved name is still a List), or `List` length bounds outside the other's, at any `List` depth. So `x List<Nope>` against `x Integer` is `E_PROPERTY_CONFLICT`, and `x Nope` against `x Integer[0, 5]` is not judged, since a known type there could make them agree. With no declaration of its own, a type draws `E_PROPERTY_CONFLICT` when two of its definitions that meet there first (above) are apart: neither can narrow the other whatever the unknown parts resolve to. Two known definitions beside an undecided one are judged as for any property, and so are two undecided ones, in any order of the `extends` clause. When no two are apart, some definition could narrow every other, and the report is withheld. A type that declares the property with an unknown type, or with an argument the parser refused, draws `E_PROPERTY_CONFLICT` when two inherited definitions that meet there first have shapes no type narrows both: another kind, ranges that share no value (an `Integer`'s or a `Float`'s values, a `String`'s or a `List`'s lengths, at any `List` depth), two `Enum` value sets that share no value, or two `Vector` dimensions. An inverted range is reported already and decides nothing. A pair that holds a definition whose argument the parser refused is judged by the arguments both kept, as below: a lost `Enum` value can join two sets, and a refused `Vector` dimension can equal any other. So `p Nope` over an inherited `p Integer` and `p String` is one conflict, at the type that declares it. Only the report is withheld. A type's own declaration is the property whatever it inherits. With none, the merged view holds the definition the rule gives, or, with none, the first definition of unknown type in linearization order, or else the first definition, so a rule that reads the property's kind defers to the reported cause when that definition's kind is unknown. A `List` whose element names an unresolved name is still a List, so a rule that refuses a List, such as an `@@index` member's, still judges it. The property's annotations are judged as for any property. A type the parser reports and still builds, such as `String[5, 1]`, is known and is judged. A type whose argument the parser refused, such as an `Integer` bound past the 64-bit range, a `Pattern` that does not compile or a `Vector` dimension out of range, keeps its kind but not that argument, and is judged by the arguments it kept. A bound the source left unbounded (`_`), or wrote at its domain's edge, is kept: it admits every value at that end. A definition of it draws no `E_PROPERTY_CONFLICT` against a definition of the same kind (for a `List`, an element of the same kind) and the same primary status, since the argument its author wrote could make them agree, unless the type's own declaration makes an inherited required property optional, or an argument both definitions kept rules the narrowing out whatever the refused one resolves to: a bound beyond the other's at an end neither refused, ranges that share no value, more `Enum` values outside the other's set than the other lost, or two `Vector` dimensions. So `x Integer[0, 5]` re-declared as `x Integer[9223372036854775808, 10]` or as `x Integer[9223372036854775808, _]` is `E_PROPERTY_CONFLICT`, since no minimum makes either maximum narrow one of 5. Two relation definitions that differ only in such an edge property draw no `E_RELATION_COLLISION` unless an argument both kept differs: a bound at an end neither refused, or `Enum` values no lost value restores. Against a definition of another kind the conflict is reported, and every rule that reads the kind, such as the edge-property and primary-key rules, judges it. Only a pair that holds such a definition is withheld: two other definitions of the property, or of the relation, are judged against one another as for any property or relation, in any order of the `extends` clause.

**Invariant merging:** Own invariants come first, then those inherited from each direct supertype in declaration order, each supertype contributing the set it has already merged; a supertype that another listed supertype already extends contributes through that one, not in its own place. An invariant's message is its identity, and must not be empty (`E_INVALID_INVARIANT`). A subtype's declaration overrides an inherited one of the same name at any depth — a grandparent's rule cannot reappear past a parent that replaced it. One type may not declare a message twice (`E_DUPLICATE_INVARIANT`), and two inherited definitions of one message must carry the same expression; a disagreement is `E_INVARIANT_CONFLICT`. It is reported at the type where the conflict forms: the type where two definitions that cannot be made one first meet, save a pair an inheritance cycle above holds (**Inheritance cycles**). The message names two such expressions, and the related locations name the kept definition and every rival. A type that meets only pairs a supertype already judged draws no conflict: the supertype reported them or carried them from a supertype that did, and a definition equal to one it judged counts as that one. A pair an inheritance cycle above it holds is the cycle's (**Inheritance cycles**). Expressions are compared structurally, as the structural hash compares them: `n > 1` and `n > 1.0` are different expressions, because an integer and a float literal are different literals. `n > -1` and `n > -(1)` are different expressions too: the first holds the literal `-1`, and the second negates the literal `1`. A literal with no value, whose own diagnostic already refuses the source, matches any literal of the kind the source wrote there (a string, an integer, a float or a regular expression), so the definitions of one message conflict only when no value for each such literal makes them all one, whatever order the supertypes are named in. One definition reached through two ancestors merges silently.

### Constraint Narrowing

When a child type re-declares an inherited property, the child's constraint must be a valid _narrowing_ of the parent's constraint. The principle: every value accepted by the child constraint must also be accepted by the parent (the child's valid set is a subset of the parent's).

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

Data type aliases are resolved to their underlying constraint before narrowing is checked.

A bound at its domain's edge is no bound, and the load drops it: a `String` or `List` length minimum of `0` or maximum of `9223372036854775807`, an `Integer` minimum of `-9223372036854775808` or maximum of `9223372036854775807`, and a `Float` minimum of `-1.7976931348623157e308` or maximum of `1.7976931348623157e308` (a `Float` value is finite) admit every value of the domain. A bound at the other end, such as `Integer[_, -9223372036854775808]`, constrains and is kept. So `String[0, 10]` is `String[_, 10]`: the two are one constraint, which narrows the other, hashes alike and prints as `String[_, 10]`. A `Float` bound of `-0` is the bound `0` for the same reason: `Float[-0.0, 5.0]` prints as `Float[0, 5]`.

**Property narrowing rules:**

- **Optionality** can narrow (optional to required) but not widen (required to optional)
- **Primary key status** cannot change (structural identity)
- **Names** must match exactly (case-sensitive)

### Type References

Type references may be local or qualified with an import alias:

```yammm-snippet
type Car {
    --> OWNER Person                    // local type reference
    --> DEALER (one) dealers.Dealer     // qualified reference
}
```

## Properties

Properties define the data fields of a type.

### Property Declaration

```text
Property     = [ DOC_COMMENT ] PropertyName DataTypeRef [ "primary" | "required" ] { Annotation } .
PropertyName = LC_WORD .   // except as, part, in, nil, true, false
```

Property names must start with a lower-case letter. A property may not be named `self`; see Lexical Structure.

**Names match exactly, at every door.** Every door compares a name exactly, so a name in a case the door does not take names nothing there. In instance data a property arrives under its name, a relation under its [field name](#associations), an edge property under its name and a foreign-key field under its `_target_` name. A key in another case is an unknown field (`E_UNKNOWN_FIELD`, or `E_UNKNOWN_EDGE_FIELD` in an edge object), and the member it was meant for stays absent. In an invariant a bare name, a `$` variable and a member after `.` read a property by its name and a relation by its declared name, and a read in another case is refused at load where the checker knows the type read from. With `name` declared, `Name` is unknown in the data and in an invariant.

### Property Modifiers

**Primary properties** form part of the type's identity. They are implicitly required:

```yammm
type Car {
    vin String primary      // primary key
    regNbr String required
}
```

Every concrete (instantiable) type must declare or inherit at least one primary property. A type with no primary key has no identity — it cannot be added to a graph or referenced by an association — so it is rejected at load with `E_NO_PRIMARY_KEY`. Abstract types (never instantiated) and part types (identified through their parent composition) are exempt. A type may declare more than one primary property; together they form a composite key. A key's properties are in key order: the type's own primary properties in declaration order, then inherited ones in linearization order (see [Inheritance](#inheritance)). An instance's key, a stored key and a key read as a list follow that order, and the structural hash reads it. A type whose body, or a supertype's body, may have lost a member to a syntax error draws no `E_NO_PRIMARY_KEY`: the lost member may be its key, and the `E_SYNTAX` is the report. Nor does a type whose declared primary property the load refuses as a key (`E_INVALID_PRIMARY_KEY_TYPE` is the report), or a type with a supertype that did not resolve or in or below an inheritance cycle of two or more types, whose unseen ancestors may hold the key. A body may have lost a member when it ends without its closing brace, at end of input or at the next declaration, or when the text the parser skipped holds, outside parentheses that close, a token a member can begin with or an upper-case word; an annotation's name, next to its `@` or after spaces and comments, and an argument list whose parentheses close lose none. For the same reason, an invariant that reads a name no member of such a type declares draws no issue for it: a bare name or a `$` variable on the type itself, which would otherwise be `E_UNKNOWN_PROPERTY` or `E_INVALID_INVARIANT`, and a member of an instance of the type, however the instance was reached. A relation's name in another casing is `E_INVALID_NAME` all the same. Another type the instance may be is judged as for any type.

**Required properties** must be present in all instances:

```yammm
type Person {
    name String required    // must be present
    age Integer             // optional
}
```

Properties without modifiers are **optional** and may be omitted from instance data.

**An explicit `null` is the absent case.** For a property — on a type or on an
association's edge — and for a relation, a `null` value is treated exactly as
the value left out. A required property draws
`E_MISSING_REQUIRED`, a required composition draws
`E_UNRESOLVED_REQUIRED_COMPOSITION`, a required association draws
`graph.Check`'s `E_UNRESOLVED_REQUIRED` with the reason `absent`, and an
optional property or relation is dropped rather than stored. A `null` in a
slot that holds part of a value keeps that slot's own rule: a foreign-key
component is a structural key position and reports `E_TYPE_MISMATCH`, a `null`
element of a `(many)` association array or a `null` composition child reports
`E_EDGE_SHAPE_MISMATCH`, and a `null` inside a List or a Vector is refused as
the next paragraph states. The key that holds a `null` is still a key: it is
matched to its member as a key holding a value is, so it is an unknown field
where it names none.

**A `null` inside a collection is not the absent case.** No element position is
optional, so the element constraint applies to it and `["a", null]` is rejected
for a `List<String>`. This is what distinguishes a whole-value `null` — which
drops an optional property — from a `null` element inside one.

**The empty string is a value.** `""` satisfies `required` and is accepted as a
primary key, yielding the key `[""]`. A bare `String` declares no lower bound;
`String[1, _]` is what excludes the empty string.

#### Primary Key Types

Only the following types may be used as primary keys:

| Allowed | Why |
| ------- | --- |
| `String` | Natural identifiers (names, codes, external IDs) |
| `UUID` | Purpose-built for identity |
| `Date` | Natural key for temporal data (daily reports, events) |
| `Timestamp` | Natural key for time-series data (event logs) |

All other types are rejected:

| Banned | Why |
| ------ | --- |
| `Integer`, `Float` | Numeric values are typically mutable; no auto-increment |
| `Boolean` | Cardinality of 2, useless as identity |
| `Enum` | Small finite set, poor identity |
| `Pattern` | A validation constraint over a string, not an identity |
| `Vector` | Collection, not comparable for identity |
| `List` | Collection, not comparable for identity |

DataType aliases are resolved before checking: `type VIN = String[17, 17]` followed by `vin VIN primary` is valid because `VIN` resolves to `String`.

### Relationship Properties

Associations may have their own properties, declared within the relationship body:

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

Relationship properties are narrower than type properties: they cannot use `Vector` or `List` data types (`E_INVALID_EDGE_PROPERTY_TYPE`), cannot take the `primary` modifier, cannot carry annotations, and default to optional unless `required` is specified.

## Data Types

YAMMM provides a set of built-in data types and supports user-defined type aliases.

### Built-in Data Types

```text
DataTypeRef = BuiltIn | QualifiedAlias .
BuiltIn     = IntegerT | FloatT | BoolT | StringT | EnumT | PatternT |
              TimestampT | DateT | UUIDT | VectorT | ListT .
```

#### Integer

Represents signed integer values with optional bounds:

```text
IntegerT = "Integer" [ "[" min "," max "]" ] .
min      = [ "-" ] ( "_" | INTEGER ) .
max      = [ "-" ] ( "_" | INTEGER ) .
```

A minus sign before `_` is accepted and has no effect; the loader reports it at Warning severity under `E_INVALID_CONSTRAINT`, and the schema still loads.

The underscore `_` represents an unbounded limit. An optional leading `-` allows negative bounds.

Examples:

```yammm-snippet
age Integer                  // unbounded integer
age Integer[0, 150]          // 0 to 150 inclusive
count Integer[1, _]          // minimum 1, no maximum
index Integer[_, 99]         // no minimum, maximum 99
temperature Integer[-40, 50] // negative lower bound
```

Validation accepts signed and unsigned integers, a named type over one included, and refuses every float, whole or not. A pointer to an integer is no integer. In a data document an `Integer` value is an integer literal — no `.`, `e` or `E` — read exactly, so `5.0` and `1e2` are floats and are refused. Unsigned inputs larger than `int64` are rejected before bound checks, and so is an integer literal outside the `int64` range: validation never reads it as its nearest float, which for a literal just below the minimum is the minimum itself. A `.ys` snapshot stores such a literal as its text and writes it back unchanged, and revalidation refuses it.

#### Float

Represents floating-point values with optional bounds:

```text
FloatT = "Float" [ "[" min "," max "]" ] .
min    = [ "-" ] ( "_" | INTEGER | FLOAT ) .
max    = [ "-" ] ( "_" | INTEGER | FLOAT ) .
```

As for `Integer`, a minus sign before `_` is accepted with a Warning and no effect.

Validation accepts floats and integers; an integer is widened to `float64`. In a JSON data document a `Float` value is any number literal, read as its nearest `float64`, so `-0` keeps its sign; a literal no finite `float64` holds, such as `1e400`, is refused. `NaN` and the infinities are refused. A `.ys` snapshot reads a number literal under a `Float` as its nearest `float64`, with or without revalidation: `5` loads as `5.0`, `-0` keeps its sign, and `9007199254740993` loads as its nearest `float64`, `9007199254740992.0`, which the next write states. A literal no finite `float64` holds stays as written, and revalidation refuses it.

Examples:

```yammm-snippet
temperature Float            // unbounded float
percentage Float[0.0, 100.0] // 0 to 100 inclusive
ratio Float[0, 1.0]          // 0 to 1 inclusive
latitude Float[-90.0, 90.0]  // negative lower bound
```

#### Boolean

Represents true/false values:

```text
BoolT = "Boolean" .
```

Example:

```yammm-snippet
active Boolean
isPublished Boolean required
```

#### String

Represents UTF-8 string values with optional length bounds (counted in runes, not bytes):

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

Represents a value from a fixed set of string options:

```text
EnumT = "Enum" "[" STRING "," STRING { "," STRING } [ "," ] "]" .
```

At least two options must be provided, and they must be distinct and non-empty. The count is of the values written, and an empty or repeated value is refused at the value, so `Enum["a", "a"]` and `Enum["a", ""]` are each refused with one diagnostic, at the second value, and `Enum["a"]` is refused for its count.

Options are compared by their bytes, as a Go map key is, with no case folding and no Unicode normalization. So `Enum["a", "A"]` holds two options, and so does an `Enum` of `"é"` written once precomposed and once decomposed. A value matches an option only when its bytes are the option's.

Examples:

```yammm-snippet
status Enum["pending", "approved", "rejected"]
color Enum["red", "green", "blue"]
priority Enum["low", "medium", "high", "critical"]
```

#### Pattern

Represents a string that must match a regular expression:

```text
PatternT = "Pattern" "[" STRING "]" .
```

Examples:

```yammm-snippet
email Pattern["^[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\\.[a-zA-Z]{2,}$"]
phone Pattern["^\\d{3}-\\d{3}-\\d{4}$"]
```

A `Pattern` takes exactly one pattern; a second is `E_SYNTAX`. To require two patterns of one value, write one of them as an invariant, which names the rule: `! "code ends in a digit" code == nil || code =~ /[0-9]$/`.

A match is a search, as for `=~`: the value matches when any part of it matches the pattern. `Pattern["or"]` takes `"north"`. To match the whole value, anchor the pattern, as the examples above do.

A pattern is what Go's `regexp.Compile` accepts, and one it refuses is `E_INVALID_CONSTRAINT`.

#### Timestamp

Represents a date-time value. It takes no argument:

```text
TimestampT = "Timestamp" .
```

A value is RFC 3339 text as Go's `time.RFC3339` layout reads it, with or without fractional seconds, at a UTC offset under 24 hours, such as `2026-08-19T12:00:00.5+02:00`. That reading is not RFC 3339's grammar at every edge: it takes a comma before the fraction, a one-digit hour and an offset minute of `60`, which it reads as the next hour, and it takes no lower-case `t` or `z` and no leap second (`23:59:60`). Declare a property `String` or `Pattern` to hold date-time text in another form, such as a wall-clock time with no offset.

**Accepted input and stored form.** A `Timestamp` property accepts a Go `time.Time` or a string, and **stores the string**, rendered as RFC 3339 with nanoseconds (`"2006-01-02T15:04:05.999999999Z07:00"`). A string is parsed and re-rendered, so one instant at one offset reaches one spelling however it was written: `"…+00:00"` stores as `"…Z"`, and `".500Z"` stores as `".5Z"`. The UTC offset survives — an offset records where an observation happened and is data, not formatting. A `time.Time` is rendered as RFC 3339 with nanoseconds, and that text is judged and stored as a string is, so a time and the text it renders as reach one spelling: RFC 3339 writes an offset under a minute as `+00:00`, which is stored as `Z`. A time whose text the rule refuses is refused, such as a time outside years 0 to 9999 or at a UTC offset of 24 hours or more. Stored text is text Go's `time.Time` writes for itself (`MarshalText`, `MarshalJSON`), so a `time.Time` decodes and encodes every stored value as written. Go's layout reads an offset hour of `24` and `time.Time` writes none, so text at `+24:00`, or at `+23:60`, which Go reads as 24 hours, is refused.

Examples:

```yammm-snippet
createdAt Timestamp
seenAt Timestamp required
```

#### Date

Represents a date value (without time component):

```text
DateT = "Date" .
```

A `Date` property accepts a Go `time.Time` or a `"YYYY-MM-DD"` string, and **stores the string**. A `time.Time` is truncated to its calendar day **in its own location**: an instant at 00:30 `+02:00` is the 19th, and the same instant written 22:30 `Z` is the 18th. The location the caller built the value in decides. A `time.Time` whose text is no `"YYYY-MM-DD"` date, such as one outside years 0 to 9999, is refused.

Example:

```yammm-snippet
birthDate Date
expiryDate Date required
```

#### UUID

Represents a universally unique identifier:

```text
UUIDT = "UUID" .
```

A `UUID` property accepts a Go `uuid.UUID` or a string, and **stores the canonical lowercase hyphenated text**. Every spelling the parser accepts — uppercase, brace-wrapped, `urn:uuid:`-prefixed, or bare 32 hex digits — stores as the same text, so one identifier is one value and one primary key.

Example:

```yammm-snippet
externalId UUID
correlationId UUID required
```

#### Vector

Represents a fixed-dimension numeric vector (for embeddings, coordinates, etc.):

```text
VectorT = "Vector" "[" dimensions "]" .
dimensions = INTEGER . /* 1 to 65536 inclusive */
```

Examples:

```yammm-snippet
embedding Vector[768]       // 768-dimensional vector
coordinates Vector[3]       // 3D coordinates
```

Validation accepts any Go slice whose elements are numbers, floats or integers, such as `[]float64`, `[]float32`, `[]int`, `[]json.Number` or `[]any`, a named slice type and a slice of a named number type included, or an `immutable.Slice` of numbers. Each element is stored as a `float64`. A Go array and a pointer to a slice are refused; a nil slice holds no value. `NaN`, `Inf`, and non-numeric elements are rejected.

#### List

Represents an ordered collection of typed values:

```text
ListT       = "List" "<" ElementType ">" [ "[" minLen "," maxLen "]" ] .
ElementType = DataTypeRef .
minLen      = "_" | INTEGER .
maxLen      = "_" | INTEGER .
```

The element type can be any built-in type (including `List` for nesting), a `DataType` alias, or `Vector`. The underscore `_` represents an unbounded limit.

Examples:

```yammm-snippet
tags List<String>                          // unbounded list of strings
tags List<String[_, 6]>                    // each string max 6 runes
tags List<String>[1, 5]                    // 1 to 5 elements
tags List<String[_, 6]>[1, 5]             // element + length constrained
matrix List<List<Integer>>                 // nested list
embeddings List<Vector[768]>               // list of vectors
```

Validation accepts JSON arrays where each element passes the element type's constraint. Length bounds (when present) are checked against the array length. A list reports its first bad element alone: validation stops at the first element that fails, and the elements after it are not checked.

A `List` nests at most 1,000 levels. A deeper one written in one type is a syntax error (`E_SYNTAX`), reported at the first `List` past the limit. The count runs through each datatype a `List` names: a datatype or a property whose `List` passes the limit that way is refused at load (`E_INVALID_CONSTRAINT`), at its declaration. A declaration that names a datatype refused this way does not load and draws no second issue for the limit, so one chain of datatypes past the limit is one issue for it.

**Restrictions:**

- List types cannot be used as primary keys (see [Primary Key Types](#primary-key-types)).
- List types cannot be used in relationship (edge) properties.

**Neo4j portability.** A list whose *element* is itself a collection — `List<List<T>>`, `List<Vector[N]>`, or a list of a list-typed alias — is valid yammm and validates normally, but has no equivalent in Neo4j, which has no nested collection property type. `yammm gen --to cypher` rejects such a property with `E_NEO4J_UNSUPPORTED_TYPE` under every flag whose labels keep the label rule, `--type-constraints none` included, and because generation is all-or-nothing it emits **nothing for the whole schema**, constraints and indexes alike, not just for that property. The `neo4j` write path refuses a value of such a property, an empty list included, and not an absent one. `yammm gen --to cypher` judges a property on each concrete type and part type that declares or inherits it. Two exceptions follow from that: it does not report a property of a schema whose labels break the label rule, which it reports with `E_NEO4J_INVALID_IDENTIFIER` instead, or a property declared on an abstract type that no such type extends. Model the inner collection as a `part type` reached by a composition if the model must be written to Neo4j.

**Narrowing:**

When a child type re-declares a parent's List property, both the element constraint and the length bounds must narrow (element values form a subset, length range is a subrange):

```yammm-snippet
abstract type Base {
    tags List<String>                      // unbounded
}
type Child extends Base {
    tags List<String[1, 50]>[1, 10]       // element + bounds narrowed
}
```

**Data Type Aliases:**

List types can be used as DataType alias targets:

```yammm-snippet
type Tags = List<String[1, 50]>[1, 10]
type Article {
    tags Tags required
}
```

### Data Type Aliases

Custom data types are defined as aliases over built-in types:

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

Aliases are:

- Declared with an upper-case identifier, in the one namespace a schema's types and data types share: `type Color = String` beside `type Color { ... }` is `E_DUPLICATE_TYPE`
- Case-preserved: the declared name is canonical (not lowercased internally)
- Referenced by name in property declarations
- Not chainable: an alias target must be a built-in, so `type Money = PositiveInt` is a syntax error
- Resolved by reference, not by declaration order: a `List` target may name another alias as its element, declared before or after it (`type Codes = List<Code>`). An alias that reaches itself through `List` elements — `type Tree = List<Tree>`, or two aliases that list each other — has no constraint to resolve to, and every alias on the cycle fails. The cycle is one `E_INVALID_CONSTRAINT`, at its first-declared alias, whose message names the cycle

Using aliases:

```yammm
type Color = Enum["red", "green", "blue"]

type Car {
    paintColor Color required
    accentColor Color
}
```

## Relationships

YAMMM supports two types of relationships between types: associations and compositions.

### Associations

Associations represent references between independent entities:

```text
Association  = [ DOC_COMMENT ] "-->" RelationName [ Multiplicity ] TypeRef
               [ "{" { RelProperty } "}" ] .
RelationName = upper_letter { upper_letter | decimal_digit | "_" } .   // except UUID, a data type keyword
```

A relation name is UPPER_SNAKE. Its **field name** — the key instance data
carries the relation under — is the name in lower case: `WORKS_AT` arrives in
instance data as `works_at`, and under no other spelling. An invariant reads
the relation by its declared name alone, as a bare name, as a member or as a
variable (`WORKS_AT`, `$self.WORKS_AT`, `$WORKS_AT`). A read in any other
casing, the field name among them (`works_at`, `$self.works_at`, `$works_at`),
is rejected at load with `E_INVALID_NAME` wherever the checker knows the value
read from is an instance of a type holding the relation. A read from a value
whose type it cannot tell, such as an element of a list literal that mixes an
instance with another kind, reads nothing in another casing at evaluation, as a member the instance
lacks reads nothing.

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

The target must be a concrete type (not abstract or a `part` type), and a `part` type cannot declare or inherit an association at all — both draw `E_INVALID_ASSOCIATION_TARGET`, an inherited one once, on the first part type in the chain that inherits an association of its field, whatever the `extends` order. An association
edge is resolved by the target's identity, and neither an abstract type (never
instantiated) nor a part type (reachable only through composition) can be the
referenced node.

**Neo4j portability.** The Neo4j write path writes a relation's edges under its name as written, so in a database every association and composition of one name is one relationship type, whatever type declares it. `yammm gen --to cypher` derives that type's constraints from every relation of the import closure's non-abstract types that declares the name: an existence constraint on an edge property only when every one of them declares it `required`, and a type constraint on it as on a node property. An edge property that one relation holds optional, or that one omits (a composition holds none), keeps its existence constraint off the type; when another relation requires it, `W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED` says so. When the declarations of one edge property map to two or more Neo4j types, its type constraint admits their union, as `STRING | INTEGER`; an Enum and a String are both a Neo4j STRING.

### Compositions

Compositions represent ownership where child entities are embedded within their parent:

```text
Composition = [ DOC_COMMENT ] "*->" RelationName [ Multiplicity ] TypeRef .
```

The target must be a concrete `part` type (not abstract).

A cycle of compositions whose every link is required — `(one)`, `(one:one)` or `(one:many)`, declared or inherited — is refused at load with `E_COMPOSITION_CYCLE`: every instance on the cycle must hold a child of the next kind, so none is finite. Types that require one another through such cycles are one group and draw one issue, in any declaration order, at the group's first-declared type. Its message names the shortest cycle through that type, and each required link inside the group is related information. One optional link ends the chain, and a cycle that holds one loads. A composition whose target is not a part type is `E_INVALID_COMPOSITION_TARGET` and is no link of a cycle.

Examples:

```yammm
part type Wheel {
    position String required
}

type Car {
    *-> WHEELS (one:many) Wheel       // embedded wheel instances
}
```

Composition data is embedded inline in instance documents rather than using reference objects, and is **always an array**, `(one)` included. A `null` is the composition left out; any other value that is not an array draws `E_EDGE_SHAPE_MISMATCH`. This differs from associations, where `(one)` takes a single object.

A part instance is identified through its parent composition, not by a global key. The library mints no address for one. An exporter that must give each part node an identity of its own — the `neo4j` package's `_composed_key` property is the only one that does — derives it from the **owning root**, not from the immediate parent: the root's identity in that store, the root's key, then one segment per composition hop — for a `(one)` composition the relation name alone, since the slot holds exactly one child; for a `many` composition the relation name and either the child's key or, for a **keyless** part, its array position. Rooting the address at the owning root is what keeps it correct below depth one, and carrying the root's identity is what stops two root types that share a key value and a relation name from naming one part node. A positional segment is **not stable across writes**; it is safe only under replace semantics, where a parent write deletes and recreates its composed subtree.

### Multiplicity

Multiplicity specifies the cardinality of a relationship:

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

Association edges in instance data are represented as objects containing:

- Target primary key(s) using reserved `_target_` prefixed fields
- Any association properties defined in the relationship

For **single primary key** targets, use `_target_<pk_name>` — the target's primary-key property name, not a literal `id`:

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

For **composite primary key** targets, use `_target_<fieldName>` for each key component:

```json
{
  "id": "order-001",
  "customer": {
    "_target_firstName": "John",
    "_target_lastName": "Doe"
  }
}
```

For **to-many associations**, use an array of edge objects:

```json
{
  "id": "alice",
  "knows": [
    { "_target_id": "bob", "weight": 0.9 },
    { "_target_id": "carol", "weight": 0.5 }
  ]
}
```

**Reserved prefix:** The `_target_` prefix is reserved for foreign key fields. An identifier cannot start with an underscore, so no user-defined relation name starts with it.

## Annotations

Annotations attach validated, store-agnostic metadata to properties and types. The core validates their structure and eligibility at load; downstream generators and writers interpret them (for example, turning them into index DDL or a write shape). Annotations do not change what instance data is valid, and they are excluded from the structural hash.

### Syntax

A **property-level** annotation trails a property, after its datatype and any `primary`/`required` modifier. A property may carry zero or more:

```yammm-schema
state        String      @index
title        String      @fulltext
first_seen   Timestamp   @writeOnce
embedding    Vector[768] @vector(cosine)
```

A **type-level** annotation is a type-body member written with the doubled sigil `@@`, optionally preceded by a doc comment. It may appear anywhere in the body:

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

The single/double sigil split is required, not stylistic. Because whitespace — including newlines — is not significant to the parser, a standalone type-level annotation written with a single `@` after a property would be parsed as another annotation on that property; the `@@` sigil disambiguates.

**Placement on the line.** A property-level annotation may not begin a line: the token before it, the property's last or an earlier annotation's, stands on the annotation's line, so an annotation whose arguments span lines may have another after its `)`. A block comment between them is read as if it were not there, with the line breaks it holds ([Comments](#comments)). Because whitespace is not significant, an annotation that begins a line still binds to the property **above** it — never the one below — so writing it prefix-style, as decorators are written in Python, TypeScript, or Java, would silently mark the wrong property and emit the wrong store DDL. That shape is rejected with `E_INVALID_ANNOTATION` naming the property it would have attached to, and so is every later annotation of that property; a name yammm does not define at the property placement draws the code it draws after the property, such as `E_UNKNOWN_ANNOTATION`. A property may carry several annotations (`first_seen Timestamp @writeOnce @index`), and a property that spans lines carries them after its closing `]` (`] required @index`); a marker meant for the type as a whole is written `@@name` on its own line.

**Ordering.** A property-level annotation must follow the datatype and any modifier: `state String @index` is valid, but `state String @index primary` is a syntax error — the modifier must precede the annotation. Recovery does not target the misplaced modifier, because `primary` is also a legal property name and the parser cannot tell the two readings apart. The reported `E_SYNTAX` is anchored at the first token that cannot continue the type body — often its closing brace, a line below the mistake. The property itself is still recorded, so the rest of the type is checked normally, except its primary key: the skipped `primary` may be a member, so the type draws no `E_NO_PRIMARY_KEY` and no index-redundancy refusal (see Property Modifiers).

**Arguments** are positional. When parentheses are present they must hold at least one argument — `@index()` is a syntax error; a no-argument annotation is written without parentheses (`@index`). A trailing comma is allowed.

### Blessed annotations (v1)

| Annotation | Placement | Arguments | Eligible target | Meaning |
|---|---|---|---|---|
| `@index` | property | none | a scalar property (String, UUID, Enum, Pattern, Integer, Float, Boolean, Date, Timestamp); rejected only when it is the sole primary key of every type that emits a constraint for it and that type is not a `part` (see below) | single-property range index |
| `@@index(p1, p2, …)` | type | one or more property references, ordered, no duplicates | each reference a scalar property of the type (own or inherited); primary-key members allowed, except a sole primary key as the only reference where `@index` on it is rejected (see below) | composite range index (order significant) |
| `@vector(similarity)` | property | exactly one keyword: `cosine` or `euclidean` | a `Vector[N]` property of at most 4,096 dimensions | vector (approximate-nearest-neighbour) index |
| `@fulltext` | property | none | a text property (String, Pattern, Enum); primary keys allowed, sole or composite (see below) | single-property fulltext index |
| `@@fulltext(p1, p2, …)` | type | one or more property references, ordered, no duplicates | each reference a text property of the type (own or inherited); primary-key members allowed | fulltext index over the referenced properties (order significant) |
| `@writeOnce` | property | none | any non-primary-key property of a non-`part` type | marks the property immutable after node creation |

A member of a **composite** primary key may carry `@index`: the composite backing index does not serve single-property lookups on it. A **sole** primary key may not, because its uniqueness constraint already backs an index. A `part` type's key is the exception: a part is keyed on the path it is composed under, so no constraint over its declared key backs an index, and `@index` on that key is accepted. An `@@index` whose only reference is a primary key is the index `@index` on that key declares, so it is rejected exactly where `@index` there is; an `@@index` of two or more references is never rejected for redundancy.

Which of the two applies is decided over the types that actually **emit** the constraint — the annotated type when it is concrete, plus its concrete descendants — not over the type carrying the annotation. An emitter that may have lost a member to a syntax error (see Property Modifiers), or that is below a supertype that did not resolve or in or below an inheritance cycle of two or more types, is not judged: the member it may lack may be a second key. An abstract type emits nothing, and its key is only settled once a concrete type assembles it, so a key split across two abstract mixins is composite where it lands even though each mixin declares one member.

`@index` (and the one-reference `@@index`) is rejected only when **every** emitter keys on the property alone. When emitters disagree — one keys on it alone while another keys on it compositely and genuinely needs the index — no edit satisfies both, so the annotation is accepted and the redundant index ships on the sole-keyed emitter. No tool reports it: `Diff` counts an online constraint-backed index that serves the declared index as its match while the plan keeps that constraint, deliberately, so that a fully-applied schema does not diff dirty forever. Descendants declared in **other schema files** are not visible to this check, so the same model can be accepted when split across files and rejected when written in one; that is a known limit, not a contract.

`@writeOnce` is rejected on every primary-key member, sole or composite.

`@fulltext` and `@@fulltext` are narrower than the index pair: fulltext applies to **text**, so the eligible kinds are `String`, `Pattern`, and `Enum`. `UUID` is deliberately excluded — it is stored as a string but is an opaque identifier, not tokenized text. **Primary keys are allowed for both fulltext placements, with no redundancy rule**: a uniqueness constraint's backing index is a range index and cannot serve fulltext queries, so a fulltext index over a sole primary key is a distinct, legitimate object — the `@index` sole-key rule deliberately does not transfer.

Annotation eligibility is **not** independent of type category. `@writeOnce` is rejected on every property of a `part` type, and the `@index` sole-primary-key rule skips abstract types, so an abstract mixin may carry `@index` on a sole declared primary key where a concrete type may not.

### Validation

Annotations are validated at load, after inheritance linearization. Violations produce these diagnostics:

- `E_UNKNOWN_ANNOTATION` — the name is not a blessed annotation at either placement. A name blessed at the *other* placement draws `E_INVALID_ANNOTATION` instead.
- `E_INVALID_ANNOTATION` — a structural violation: wrong placement (e.g. `@@writeOnce`), a property-level annotation that begins a line, wrong arity, a literal where a reference or keyword is required, an unknown similarity keyword, a duplicate, or an annotation two supertypes pass down in conflict.
- `E_UNKNOWN_ANNOTATION_TARGET` — a `@@index` or `@@fulltext` reference names no property of the type (the same failure class as `E_UNKNOWN_PROPERTY`, on a different construct). As there, a type that may have lost a member to a syntax error, has a supertype the load could not resolve, or is in or below an inheritance cycle of two or more types is not judged for a member it may lack.
- `E_INVALID_ANNOTATION_TARGET` — the annotation is attached to an ineligible property (a non-scalar `@index`, a non-`Vector` `@vector` or one over 4,096 dimensions, a non-text `@fulltext`, `@writeOnce` on a primary key, and so on).
- `W_ANNOTATION_SHADOWED` — a warning (not an error): a subtype re-declaration drops an inherited property's annotations without re-stating them (see [Annotation Inheritance](#annotation-inheritance)). The load still succeeds.

### Annotation Inheritance

Property-level annotations travel with the property they decorate: a subtype that inherits a property unchanged inherits its annotations. Type-level annotations linearize like properties and relations, not like invariants — the subtype's own annotations first, then inherited ones in ancestors-first order, with exact duplicates (same name and argument list) deduplicated keep-first and no override by name. Two `@@index` members differing only in argument list are distinct indexes and both survive.

Annotations **do not survive a property re-declaration.** When a subtype re-declares an inherited property — identically or by narrowing — without re-stating the inherited annotations, those annotations drop from the subtype. The load warns of the drop with `W_ANNOTATION_SHADOWED`, which does not fail it, for an annotation no direct supertype dropped, unless that annotation drew its own diagnostic or the merge refused the re-declaration: it drew `E_PROPERTY_CONFLICT`, or a definition of unknown type withheld that report. Re-state the annotations on the re-declaration to keep them.

When a subtype does not re-declare an inherited property, its annotations are the **union across its direct supertypes' own resolved views**, independent of `extends` order. Because each supertype's view already reflects that supertype's decisions, this is transitive in the ordinary sense:

- **Mixins** both contribute, so a `@writeOnce` on either ancestor's copy survives.
- **A chain** contributes only its most-derived member. A type's decision binds its own subtypes: if `Mid extends Base` re-declares `Base`'s annotated property without the annotation, then `Leaf extends Mid` sees `Mid`'s version — the annotation does not reappear further down.

**Never declaring an annotation is not the same as dropping one.** An ancestor that simply never mentioned `@writeOnce` has no opinion about it, which is why the mixin union above is silent. An ancestor that *inherited* it and re-declared the property without it has made a decision, and that decision is carried forward to every subtype.

When those two meet — one direct supertype carries an annotation while another **dropped** it — the supertypes **disagree**, and there is no merge that honours both. This is reported as `E_INVALID_ANNOTATION`:

```yammm
abstract type Base    { first_seen Timestamp @writeOnce }
abstract type Mutable extends Base { first_seen Timestamp }   // drops it — a decision
abstract type Other   extends Base { tag String }             // carries it
type Doc extends Mutable, Other { id String primary }         // E_INVALID_ANNOTATION
```

Resolve it on the subtype, which is authoritative: re-declare the property **with** the annotation to keep it, or **without** it to drop it. Two arms that both drop it agree: the subtype draws neither `E_INVALID_ANNOTATION` nor a warning, and each arm draws its own `W_ANNOTATION_SHADOWED` at its re-declaration. `Leaf` draws no `W_ANNOTATION_SHADOWED` of its own if it re-declares the property, because by then there is nothing left to drop.

Two nearest ancestors annotating the same property with the same annotation name but conflicting arguments — in practice only differing `@vector` similarities, since a `Vector[N]` property is equal regardless of its similarity keyword — is an unsatisfiable conflict, reported as `E_INVALID_ANNOTATION`. One shadowed annotation, and one such conflict, draws exactly one diagnostic however many ancestors carry the property forward. An inherited `@writeOnce` on a `part` type is `E_INVALID_ANNOTATION_TARGET` once at each part type it enters through a direct supertype that is not a part, in any order of the `extends` clause. A supertype that another supertype in the same `extends` clause already extends does not count: the type reaches it through that one. A part type that inherits it from part supertypes alone draws nothing, because the fix on those supertypes clears it.

## Expressions and Invariants

Invariants are constraints attached to types that are evaluated during instance validation.

### Invariant Declaration

```text
Invariant = [ DOC_COMMENT ] "!" message=STRING expr=Expr .
```

The message is displayed when the invariant evaluates to false:

```yammm
type Person {
    name String required
    age Integer[0, 150]

    ! "name must not be empty" name -> Len > 0
    ! "age must be positive" age == nil || age >= 0
}
```

An invariant whose expression evaluates to `nil` **fails** the invariant (`E_INVARIANT_FAIL` — nil is falsey). An invariant whose expression evaluates to any non-boolean, non-nil value is an **evaluation error** (`E_EVAL_ERROR`). Where the static check knows the kind of the whole expression and that kind is no boolean — a string, a number, a list or an instance — the schema does not load (`E_INVALID_INVARIANT`): `! "m" name` and `! "m" age + 1` are refused. An expression whose kind the check does not know loads, and so does the `nil` literal.

Both diagnostics name the invariant in the `invariant` detail, beside the `type` detail. The message of `E_INVARIANT_FAIL` is the invariant's message string, and the detail holds the same string. The message of `E_EVAL_ERROR` is `invariant "<message>": <cause>`, with the message string quoted as Go's `strconv.Quote` quotes it. It escapes a `"`, a `\`, a control character and a character Go does not print, so the quoted text can hold an escape that a yammm literal does not accept, such as `\a`.

An instance that draws any other error runs no invariant. The validator evaluates invariants last, and only when the instance's properties and relations drew no error.

A validator judges one record. `graph.Graph.AddOrMerge` can give a held root association records from several records, so `graph.Graph.Check` runs each root a merge grew through a validator again when its type declares an invariant. Each issue that run draws also carries the root's `pk` detail.

### Expression Grammar

Expressions support a rich set of operators and built-in functions.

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

The `Name` after `->` is a built-in function's name, matched exactly: `Len` is
a function and `len` is not. The position admits any word, and a word that
names no function is refused at load (`E_INVALID_INVARIANT`). The `Name` after
`.` is a member — a property, or a relation by its name — and admits any word,
keywords included: a property may be named `type` and a relation `IN`, so
`$self.type` and `$self.IN` are member accesses. Whether the member exists is
the type's question, answered by the static check below, not the grammar's.

A `-` directly before an `INTEGER` or a `FLOAT` token is the literal's sign,
wherever an operand can stand: `-5 -> Abs` pipes the literal `-5`. After a left
operand the `-` is subtraction, so `n -5` is `n - 5`. Before any other operand
it is unary minus.

A datatype keyword — `String`, `Integer`, `Float`, `Boolean`, `Timestamp`,
`Date`, `UUID`, `Enum`, `Pattern`, `Vector` or `List` — is no operand, and one
where an operand stands is a syntax error (`E_SYNTAX`). To test a value's kind, compare
its `TypeOf`.

A regex literal is no value. It stands only on the right of `=~` or `!~` and as
the argument of `Match`, and anywhere else it is refused at load
(`E_INVALID_INVARIANT`). The reference parser reads any expression in those two
positions, so the static check reports one that is no regex literal, once,
however many regex literals it holds. A literal with no value draws its own
issue alone wherever it stands, those two positions included.

An expression's tree is at most 1,000 levels deep, and a deeper one is a syntax
error (`E_SYNTAX`). A literal or a name is one level. Each operator, call, index,
member read, list literal and pair of parentheses is one level above its
deepest operand. So a
name under 999 pipeline stages is within the limit, as a chain of 999 `+` is,
and one more stage or one more `+` is a syntax error.

> **`_` and `nil` in expressions.** Within invariant expressions, `_` and `nil` are interchangeable — both produce a nil literal. Use whichever reads more naturally: `end_date == nil` for null-guard idioms, `end_date == _` for consistency with other DSL contexts. Note that `_` retains distinct, non-nil roles in constraint bounds (`Integer[0, _]`) and multiplicity (`(_:many)`), where `nil` cannot be used.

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

The three postfix operators share one level and apply left to right: `$self.tags[0]` indexes the property, `$i.name -> Len` pipes it, and `LINES -> First.qty` reads a member of the pipeline's result. The name after `.` is a property or relation name, never an expression.

Parentheses group as usual.

### Operators

#### Operand Kinds

The static check judges each operand by one table, as it judges a builtin's receiver and its arguments:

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

An operand of a known kind that its operator does not take is refused at load (`E_INVALID_INVARIANT`): the evaluator refuses every non-nil value of that kind where it reads the operand, save at an ordered comparison, where the check is the narrower of the two ([Comparison Operators](#comparison-operators)), and at an index, which the evaluator does not read when the receiver is nil ([Indexing](#indexing)). The check refuses the right operand of `&&` and `||` by the same rule, though the evaluator does not read it when the left operand decides: `flag || name` does not load. The message names the operator and what it takes, as in `% takes an integer as its right operand`. An operand whose kind the check does not know loads, save on the right of `=~` and `!~`, which takes a regex literal alone; a literal with no value there draws its own issue alone.

The `nil` literal is refused at each of these positions but three: an ordered comparison ranks it below every value, `in` reads it as an empty list, and equality takes any value. An optional property that is absent at evaluation is not the literal. It loads, and the operator's own section states what the evaluator does with it.

The check knows when a number is a float. A `Float` property, a float literal, an element of a `Vector` or of a `List<Float>`, and arithmetic with a float operand are floats, and so is `Abs`, `Floor`, `Ceil` or `Round` of a float. A float where an integer is taken is refused, whole or not: `tags[1.0]` and `count % 2.0` do not load. Every other number passes the kind check there; a modulo by the constant `0` is refused by its own rule ([Arithmetic Operators](#arithmetic-operators)). `Sum` is one over any list, since an empty list sums to the integer `0`.

#### Arithmetic Operators

```text
+    addition (numbers) or concatenation (strings and lists)
-    subtraction or unary negation
*    multiplication
/    division
%    modulo (integers only)
```

`+` is polymorphic three ways: numbers add (mixed integer/float promotes to float), strings concatenate, and lists concatenate (`[1] + [2]` is `[1, 2]`). The static check refuses any other pairing at load — a list beside a scalar, a string beside a number, a boolean on either side, the `nil` literal on either side, an instance on either side. An association to a String-keyed type is a string here, as it is everywhere: `PLACED_BY + "!"` concatenates the key.

Integer arithmetic is exact within `int64`. A result outside it — `+`, `-`, `*`, `/` (the minimum divided by `-1`), unary `-` of the minimum, `Sum`, `Abs` — is an evaluation error, as division and modulo by zero are; it never wraps and never promotes to a float. The static check folds each of these operators over integer constants ([Static Facts](#static-facts)), by the arithmetic the evaluator uses.

A fold that leaves `int64` or divides by zero is refused at load (`E_INVALID_INVARIANT`): `1 / 0`, `9223372036854775807 + 1` and `n % -(-9223372036854775808)` do not load. A modulo by the constant `0` is refused whatever its left operand: `n % 0`, `n % -(0)` and `n % (1 - 1)` do not load. Both are refused wherever they are written, as an operand of the wrong kind is, under a guard that keeps them from being evaluated too. A modulo whose left operand is a literal the check refuses on its own, a regex or one with no value, draws that issue alone.

A float is never folded. A float division by zero follows IEEE 754: ±Inf, or NaN when the dividend is zero or NaN, so `1.0 / 0` loads. A division whose left operand is no constant loads too, since the check does not know that a number is an integer.

An arithmetic operator applied to `nil` is an evaluation error too, `+` included: guard an absent value with `IsNil`, `Then`, `Lest`, `Default` or `Coalesce` — an absent list under `+` is written `(xs -> Default([])) + [1]`.

#### Comparison Operators

```text
==   equal
!=   not equal
<    less than
<=   less than or equal
>    greater than
>=   greater than or equal
```

`==` and `!=` do not raise evaluation errors across mismatched operand types: `==` evaluates to not-equal (false) and `!=` to true, and `in` evaluates to false when element types do not match. Equality is **structural** and never errors: two instances are equal when they hold the same members and each member is equal by this rule, recursively; two lists when their elements are pairwise equal; `1 == 1.0` and `NaN == NaN` hold. `in`, `Contains` and `Unique` use the same equality, so `LINES -> Contains(LINES[0])` is true and two identical composed children are one under `Unique`. The ordered comparisons below still refuse an instance.

Ordered comparisons (`<`, `<=`, `>`, `>=`) follow a **total order across type strata** — `nil` < booleans < numbers < strings < lists — so a mixed-type ordered comparison is defined, not false: `1 < "a"` is true, `nil < 0` is true, and `false < true` is true. Within the numeric stratum, integers and floats compare exactly. Floats order `-Inf` < finite < `+Inf` < `NaN`, and `NaN` equals `NaN`, so `Sort`, `Unique`, and `Contains` treat non-finite values consistently. An ordered comparison on an unsupported shape (a map) is an evaluation error.

The total order ranks no instance. The static check refuses an instance, and a list that holds one, as an operand of an ordered comparison and as a value `Sort`, `Min`, `Max` or `Compare` ranks. The refusal is by the operand's type: at evaluation a list ranks above every scalar whatever it holds, so `LINES < 1` would answer, and it does not load.

Timestamp comparison is string comparison: RFC 3339 values with mixed UTC offsets do not order by instant. `Date` values (`YYYY-MM-DD`) order correctly by construction. `UUID` values order over their canonical lowercase text.

#### Logical Operators

```text
!    logical not
&&   logical and (short-circuit)
||   logical or (short-circuit)
```

Each operand is a boolean. An operand that is `nil` at evaluation is an evaluation error, not false: guard an optional flag with `flag == nil || ...`. The language has no exclusive-or operator. For two booleans, `a != b` is exclusive or.

#### Membership Operator

```text
in   membership test (value in collection)
```

Example:

```yammm-snippet
! "status must be valid" status in ["active", "inactive", "pending"]
```

The right operand is a list. A right operand that is `nil` at evaluation is an empty list, so the test is false. Any other right operand that is no list is an evaluation error.

#### Pattern Match Operators

```text
=~   matches pattern
!~   does not match pattern
```

The left operand is a string and the right operand is a regex literal:

```yammm-snippet
! "email must be valid" email =~ /.+@.+\..+/
```

A match is a search. The pattern matches when any part of the string matches it, as Go's `regexp.MatchString` reads one: `name =~ /or/` holds for `"north"`. To match the whole string, anchor the pattern: `name =~ /^north$/`.

A left operand that is no string is an evaluation error, `nil` among them: guard an optional property, as in `email == nil || email =~ /.+@.+/`. The static check refuses a left operand of another known kind, and a right operand that is no regex literal (`E_INVALID_INVARIANT`), save a literal with no value, whose own issue is the one break.

The operators test no datatype. To test a value's kind, compare its `TypeOf`: `value -> TypeOf == "integer"`.

#### Ternary Operator

```text
condition ? { trueExpr : falseExpr }
```

Example:

```yammm-snippet
! "adult status" age >= 18 ? { "adult" : "minor" } == category
```

The condition is a boolean. A condition that is `nil` at evaluation is an evaluation error, as any other non-boolean is.

The else branch is required. Omitting the `:` branch is a load-time syntax error:

```yammm-invalid
schema "bad"

type T {
    id String primary
    // E_SYNTAX: a conditional requires an else branch
    ! "no else" id != nil ? { true }
}
```

### Indexing

The bracket operator takes exactly one index expression:

```text
expr[index]        // single element access
```

Works on:

- Strings (rune indexing)
- Lists

The index is an integer. An index of another known kind, a float among them, is refused at load (`E_INVALID_INVARIANT`). Indexing a value that is `nil` at evaluation evaluates to `nil`, whatever the index, and the `nil` literal as the receiver is refused at load, as a number, a boolean and an instance are. On any other value, an index that is no integer at evaluation, `nil` among them, is an evaluation error. An out-of-range index evaluates to `nil`, not an error.

There is no range slice. An empty bracket (`expr[]`), a second index (`expr[a, b]`) and a trailing comma (`expr[a,]`) are each a syntax error (`E_SYNTAX`).

### Property Access

Properties are accessed using dot notation:

```yammm-snippet
! "named" $self.name != ""                            // explicit self reference
! "has a name" name != ""                             // implicit property reference
! "priced" ITEMS -> All |$item| { $item.price > 0 }   // lambda parameter property
```

Invariant expressions are checked **statically** at schema load. The checker types every sub-expression it reads — as an instance, an association key, a list, a scalar, a value that is always `nil`, or a value of no known kind — and follows the type through member access, indexing and every pipeline stage whose builtin declares its result (`Reduce` declares its result only over a receiver the check knows is empty, where the result is the initial value), so a lambda parameter is the element its collection holds and `ITEMS -> Map |$i| { $i.PART } -> All |$p| { $p.sku != "" }` binds `$p` to a `Part`. It reads the body of a lambda whose shape its builtin refuses as it reads an unknown function's, each parameter of no known kind, beside the issue that refuses the lambda, and it reads only what the load keeps: a break the load reports first, such as a redeclared type or a repeated invariant message, keeps the invariants it touches from being read. A builtin's result is typed by its subkind — `Len`, `Count`, `Compare` and `Sum` yield a number, and `Abs`, `Floor`, `Ceil` and `Round` a number that is a float when the receiver is one ([Operand Kinds](#operand-kinds)); `Upper`, `Lower`, `Trim`, `TrimPrefix`, `TrimSuffix`, `Join`, `Replace`, `Substring` and `TypeOf` a string; `Split` and `Match` a list of strings; `All`, `Any`, `AllOrNone`, `Contains`, `StartsWith`, `EndsWith` and `IsNil` a boolean; `Min` with an argument nil when either side is always nil and otherwise the lower-ranked of the two where both are scalars the total order separates (a boolean, a number, a string) and a value of either's kind for any other pair, and `Max` with an argument a value of either's kind, since it yields the lower one when the higher is absent — so the stage after it is judged: `name -> Len -> Upper` is refused, as `age -> Upper` is. Among what it rejects: a reference to a property not declared on the type (`E_UNKNOWN_PROPERTY`), however the instance was reached, unless the type may have lost a member to a syntax error ([Property Modifiers](#property-modifiers)), has a supertype the load could not resolve, or is in or below an inheritance cycle of two or more types, any of which may hold the member; a member read through an association key, a scalar or a list (`E_INVALID_INVARIANT`); an undefined named variable, with the same exception (**Named variables** below); a function name the language does not define; and a call shape its builtin refuses — a missing or unexpected lambda, too many parameters, a `Reduce` lambda that binds one name twice, too few or too many arguments; and a receiver, an argument or a predicate body of a kind its builtin refuses on every input (`E_INVALID_INVARIANT`) — `age -> Upper` on a number, `name -> Match("nor")` with a string where a pattern is required, `name -> Substring("a")` with a string where an integer is, `tags -> All { 1 }` with a predicate body that is no boolean, `name -> Max(tags)` with a list where a scalar is — because a call that errors on every value of that kind is a defect in the schema, not in the data.

**The `nil` literal is refused where a position takes no `nil`.** It is refused as an operand at every position the [Operand Kinds](#operand-kinds) table lists but the three it names, as an argument that takes a string, an integer or a pattern, as the receiver of an index or of a member read, and as the receiver of a builtin that errors on nil: each function that takes a string receiver (the string functions but `Join`, and `Match`), `Abs`, `Floor`, `Ceil` and `Round`, `Min` and `Max` with no argument, and `Reduce` with no initial value. The literal is a mistake the schema's author can see. An expression the check knows is always nil is judged as the literal is: `x -> Then { nil }`, `[nil][0]`, `nil -> Then { x }`, `x -> Min(nil)`, a numeric variable that no lambda binds, and `First`, `Last` or an index read from a list the check knows is empty are among them. `Min` and `Max` with no argument and `Reduce` with no initial value refuse a receiver the check knows is empty ([Static Facts](#static-facts)) as they refuse `nil`: `[] -> Min`, `nil -> Sort -> Min` and `tags -> Filter { false } -> Min` do not load. A lambda that takes an element of `[]` binds a value of no known kind. `Then` runs no body on nil, so the check knows no kind for the parameter of `nil -> Then { ... }`. A property that is absent at evaluation is data, and the guards below are for it.

**A lambda binds each name once.** `Reduce` binds its accumulator and its element, as its two parameters or as `$0` and `$1`. A lambda that gives both one name is refused at load (`E_INVALID_INVARIANT`): `|$x, $x|`, and also `|$1|`, whose one parameter names the accumulator and leaves the element as `$1`.

**The nil guards are typed by one rule.** `Default`, `Coalesce` and `Lest` evaluate to one of their alternatives — the receiver, or the fallback that stands in for it when the receiver is nil — and `Then` to its body, or nil for an absent receiver. The checker types each as what every alternative it can yield agrees on, so the stage after the guard is typed by a value it predicted. Alternatives of different kinds — a string beside a number, a list beside a scalar, an instance beside either, two lists whose elements are of different kinds — are refused at load (`E_INVALID_INVARIANT`), one the guard never reads among them, as in `1 -> Default("a")`: `(name -> Coalesce(1)) -> Upper` and `(note -> Lest { 1 }) -> Upper` are refused as `(name -> Default(1)) -> Upper` is, and `note -> Lest { true }` is refused because with `note` present the invariant evaluates to a string. The nil literal stands in for any receiver and the empty list literal for any list. Two instance types agree on the members both declare, whatever their ancestry: after `(A_SLOT -> Default(B_SLOT))` a member declared on `A` and on `B` with one kind reads, a member the two declare with different kinds is refused (`E_INVALID_INVARIANT`), and a member declared on one of them alone is `E_UNKNOWN_PROPERTY`, since the evaluator would read nil there on the input that selects the other, unless the type that lacks it may have lost a member to a syntax error, has a supertype the load could not resolve, or is in or below an inheritance cycle of two or more types. A conditional and a list literal join their branches the same way, and admit alternatives of different kinds: two scalars of different kinds are a scalar of unknown kind, which still has no members and is no list, two lists whose elements differ are a list whose element joins the same way, a scalar beside a list is a value of unknown kind that has no members, and an instance beside a scalar or a list is a value of unknown kind. At evaluation time, a declared-but-absent optional property evaluates to `nil` — this is what makes the `IsNil` / `Then` / `Lest` / `Default` guard idioms work. Member access on a non-map value is an evaluation error; member access on `nil` evaluates to `nil`.

**Relations are in scope**, under the relation's declared UPPER_SNAKE name, so
`WORKS_AT` reads the relation as a bare name, as a member and as `$WORKS_AT`.
Any other casing as a bare name or a member, such as `works_at` or `Works_At`,
is rejected at load (`E_INVALID_NAME`) wherever the checker knows the value
read from, and reads nothing at evaluation where it does not. What a
relation evaluates to depends on where its data lives:

- A **composition**'s children are part of the instance, so the relation
  evaluates to those children — a list for a `many` composition, the single
  child otherwise — and each child's own properties are readable. `ITEMS -> Len`,
  `ITEMS -> All |$i| { $i.qty > 0 }` and `ITEMS[0].qty` all read real values.
- An **association**'s target is a reference. The instance holds the foreign
  key, not the target's row, so the relation evaluates to the target key — a
  list for a `many` association, ordered as `Sort` orders them, the single key otherwise. A key reads as the
  target's primary-key property, which is a string for every key kind, and a
  composite key as a list of those strings: `PLACED_BY -> Upper`,
  `PLACED_BY + "!"` and `REGION -> Len == 2` are typed as the values they
  are. Presence, cardinality and key comparison are answerable; the target
  type's properties are not in this instance to answer with, and reaching for
  one is rejected at load (`E_INVALID_INVARIANT`) wherever the checker knows the
  value read from is the key.

A `many` relation evaluates to a list, empty when it holds nothing, whether the
data wrote an empty list or left the field out: `LINES -> Len > 0` is its
presence test, and `LINES != nil` is always true. A single-valued relation with
no value evaluates to `nil`, so the null-guard idioms apply to it exactly as
they do to a property. A relation reads only what a graph holds of it, an
association's targets as a set, so an invariant judges a root a merge grew, or
one the snapshot reader rebuilt, as it would judge one record that holds all of
it.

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

Beside the kind of a value, the static check knows three facts of it. A fact is true on every instance. The check judges an operand, a receiver and an argument by its kind and these facts, and this section states each fact it knows. So `n % (n - n)` loads, though it errs on every instance.

| Fact | The check knows it of |
| ---- | --------------------- |
| The value is a **constant** | an integer or boolean literal; unary `-` over an integer constant; `+`, `-`, `*`, `/`, `%`, `==`, `!=`, `<`, `<=`, `>` or `>=` over two integer constants |
| The value is **never nil** | a literal other than `nil`; a list literal; the result of an arithmetic, comparison, logical, membership or pattern match operator; `$self`; a required property; each element of a property's list or vector |
| The value is **empty** | `nil`; the list literal `[]`; a property whose `List` type has a maximum length of `0`, and a list that a list property nests, at any depth, whose type has one |

A constant is an `int64` or a boolean. A float, a string and the result of `!`, `&&` or `||` is none, so `tags -> Filter { !true } -> Min` loads. An empty value is the empty list or `nil`. A list property known empty still has the element kind it declares, and `Sort`, `Reverse`, `Unique`, `Filter` and `Compact` keep it: `none -> Compact -> Sum` over a `List<String>[_, 0]` is refused. `Flatten` removes one level of nesting from it. `Map` over it is the list literal `[]`, which names no element kind, so `none -> Map { $0 } -> Sum` loads.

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

An element of a list and a lambda parameter carry the facts of the value they hold, save that neither is a constant and that the accumulator of `Reduce` carries none: `[0] -> All { n % $0 == 0 }` loads. The result of `Min` and `Max` is no constant either. The parameter of a `Then` body is never nil. The accumulator has no known kind either.

### Variables and Scope

**Numeric variables** (`$0`, `$1`, ...) are evaluator-local and default to `nil` when unset. The static check knows that one no lambda binds is `nil`, so `$0 + 1` outside a lambda does not load.

**Named variables** resolve in the invariant's scope — lambda parameters first, then the instance's own members, so `$age` reads the property `age` when no parameter shadows it. A name bound by neither, save `$self` below, is rejected at schema load (`E_INVALID_INVARIANT`), unless it spells a relation's name in another casing, which is `E_INVALID_NAME` (see [Associations](#associations)), or the type may have lost a member to a syntax error ([Property Modifiers](#property-modifiers)), has a supertype the load could not resolve, or is in or below an inheritance cycle of two or more types, so that its merged view may lack the member the name spells. Variable names are matched exactly, as member names are: `$myVar` and `$myvar` are two names. A lambda parameter may be named `$self`, and then shadows the instance for the body. A property may not be named `self`: the binding reaches the instance first, so it is refused at load (`E_INVALID_NAME`).

**`$self`** is bound when evaluating invariants against property maps. A lambda body's scope keeps the binding unless a parameter named `$self` overrides it.

Lambda parameters shadow outer variables.

### Built-in Functions

Built-in functions are invoked via the pipeline `->` syntax; the left-hand side is implicitly the first argument:

```text
expr -> function(args)|$params|{ body }
```

A function's name is matched exactly, as the tables below write it: `Len` is a function, and `len` is refused at load as an unknown function.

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

Notes:

- `nil` inputs are treated as empty collections
- A scalar receiver is never a collection: piping a number or string into a collection function is an evaluation error

Results on an empty collection are a mixed family:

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
| `Round` | Round to the nearest whole number (banker's rounding); the result keeps the operand's kind, as `Floor` and `Ceil` do — a Float yields a Float |
| `Min` | The lesser of two values, `a -> Min(b)`, or the least element of a list, `items -> Min`. With an argument both sides are scalars: a list receiver or a list argument is refused at load, and is an evaluation error at evaluation. `nil` ranks below every value, so `a -> Min(nil)` is `nil` |
| `Max` | The greater of two values, `a -> Max(b)`, or the greatest element of a list, `items -> Max`. With an argument both sides are scalars: a list receiver or a list argument is refused at load, and is an evaluation error at evaluation. `nil` ranks below every value, so `a -> Max(nil)` is `a` |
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
| `TypeOf` | DSL type name as string: `value -> TypeOf` yields `"nil"`, `"boolean"`, `"integer"`, `"float"`, `"string"`, `"list"`, or `"map"`; any value outside that vocabulary yields `"unknown"`. The name comes from the value, not from the declared property type, so a `Timestamp`, `Date` or `UUID` property yields `"string"` — validation stores all three as text, whichever Go representation the caller submitted |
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

- The evaluator only works against the in-memory instance graph
- There is no implicit database lookup. An association reads as its target key, so no navigation passes through one; a composition reads as its children, whose members an expression reads in turn, at any depth
- Evaluation errors surface as error-severity diagnostics, among them a type error, an integer division or modulo by zero, and an integer overflow; validation continues collecting further issues. A named variable that nothing binds is a load-time error, not an evaluation error, and so is a reference to an undeclared property wherever the checker knows the type it reads from. A declared property or single-valued relation the instance leaves unset evaluates to `nil`, and a `many` relation to the empty list, read by its bare name or as a `$` variable alike
- A genuine panic is recovered as a Fatal `E_INTERNAL` carrying a Go stack trace, which stops that instance's validation. Division by zero is not a panic — see Division semantics

### Evaluation Model

Invariant expressions are always evaluated against concrete instance data. There is no concept of deferred or incomplete evaluation — all property values must be resolved before invariant checking begins.

**Scope chain:** Invariant expressions are evaluated in a scope containing the instance's property values, overlaid with variables. When a variable and a property share a name, the variable takes precedence.

**`$self` binding:** `$self` is bound to the instance's property map during invariant evaluation. It is inherited by child scopes (e.g., inside lambda bodies) unless explicitly overridden by a lambda parameter named `$self`.

**Evaluation order:** Expressions are evaluated eagerly, left-to-right, with the following exceptions:

- `&&` and `||` short-circuit: the right operand is skipped when the left operand determines the result
- The ternary operator (`?`) evaluates only the selected branch
- Collection functions (`Map`, `Filter`, `All`, etc.) evaluate their body expression once per element

**Variable resolution:**

- Numeric variables (`$0`, `$1`, ...) evaluate to `nil` when not bound
- Named variables (`$item`, `$acc`, ...) are rejected at schema load if not bound by a lambda parameter or an instance member
- Lambda parameters shadow outer variables for the duration of the body

**Division semantics:** Integer division by zero produces an evaluation error. Float division by zero follows IEEE 754: +/-Inf, or NaN when the dividend is zero or NaN. Integer modulo by zero produces an evaluation error. A modulo by the constant `0`, and a division of an integer constant by it, are refused at load ([Arithmetic Operators](#arithmetic-operators)).

**Panic recovery:** Panics during constraint checking or invariant evaluation are recovered at the validator boundary. Recovered panics become `E_INTERNAL` fatal diagnostics with a captured stack trace.

## Diagnostics

YAMMM uses structured diagnostics with stable error codes. The Go programmatic interface (`diag.ResultError`, `diag.Result` methods, `diag.Renderer`) is documented in [API.md](API.md#diagnostics): a call returns its Fatal and Error issues as one `*diag.ResultError`, and hands each Warning, Info and Hint to its `WithWarnings` callback.

### Severity Levels

| Severity | Description |
| -------- | ----------- |
| `Fatal` | Unrecoverable condition |
| `Error` | Validation failure but processing continues |
| `Warning` | Non-blocking advisory |
| `Info` | Informational message |
| `Hint` | Suggestion for improvement |

### Diagnostic Codes

Codes are stable identifiers for programmatic matching. `diag/code.go` holds the built-in codes. The Neo4j codes, which `schema/cypher` and `neo4j` declare, register when their package is linked. `E_COMMAND_FAILED`, `E_INVALID_TYPE_TAG`, `E_DATA_PARSE` and `W_SNAPSHOT_PATH_EXTENSION` are the `yammm` command's own: no library call reports them, and no public package declares or registers them. The codes, grouped by what they report:

**Sentinel** — internal conditions:

- `E_INTERNAL` — unexpected invariant failure (internal bug indicator)
- `E_CONTEXT_CANCELLED` — operation cancelled via context

**Command line** — the CLI's own failures:

- `E_COMMAND_FAILED` — a command-line failure that is not itself a diagnostic, or an exit code the document's issues do not earn (such as `neo4j diff` drift), carried into a `--json` document with the process exit code as its `exit_code` detail

**Schema** — schema compilation errors:

- `E_DUPLICATE_TYPE` — a schema declares one name more than once: two types, two data types, or a type and a data type, which share one namespace. The issue stands at each later declaration and names the first
- `E_DUPLICATE_SCHEMA` — two schemas in one load declare one name. The second is judged once its imports are loaded and before it is completed, so it draws the report whatever else it draws. A schema whose load reported an error takes no name
- `E_INHERIT_CYCLE` — circular inheritance chain, one issue for each group of types that extend one another
- `E_INVALID_SUPERTYPE` — an `extends` clause names a type of a kind the subtype may not extend: a supertype is abstract or of the subtype's own kind
- `E_UNKNOWN_TYPE` — unresolvable type reference, reported at the name the reference writes: an `extends` entry, a relation target, or a property's or datatype's type
- `E_DUPLICATE_PROPERTY`, `E_UNKNOWN_PROPERTY` — a property declared twice on one type or an edge property twice on one association, or an invariant reading a member the type it reads neither declares nor inherits
- `E_DUPLICATE_RELATION`, `E_RELATION_COLLISION` — relation conflicts
- `E_DUPLICATE_INVARIANT`, `E_INVARIANT_CONFLICT` — an invariant message declared twice on one type, or inherited with two different expressions (a literal with no value matches any literal of its kind)
- `E_CASE_COLLISION` — two property names of a type, or two edge property names of an association, differ only by case. `encoding/json`, which reads the Go code `gogen` writes, matches a key in a third casing to both members and silently fills one
- `E_PROPERTY_RELATION_COLLISION` — a property's lower-cased name equals a relation's field name, the relation name in lower case. Where the property's name is all lower case, the Go code `gogen` writes tags both members with that name, and `encoding/json` drops two fields of one tag, so it reads and writes neither; otherwise `encoding/json` matches a key in a third casing to both and silently fills one
- `E_INVALID_ASSOCIATION_TARGET`, `E_INVALID_COMPOSITION_TARGET` — relation definition errors
- `E_COMPOSITION_CYCLE` — a cycle of compositions whose every link is required, which no finite instance satisfies
- `E_INVALID_CONSTRAINT` — constraint definition error
- `E_INVALID_INVARIANT` — an invariant's expression or message is invalid
- `E_INVALID_NAME` — a name the schema refuses: a relation name that is not UPPER_SNAKE, a schema name that is not an identifier, a property named `self`, or an invariant that reads a relation in a casing other than its declared name
- `E_INVALID_PRIMARY_KEY_TYPE` — disallowed type for primary key
- `E_NO_PRIMARY_KEY` — concrete type declares or inherits no primary key
- `E_INVALID_EDGE_PROPERTY_TYPE` — a relationship property of a type an edge does not hold: a `List` or a `Vector`, written or through a datatype
- `E_PROPERTY_CONFLICT` — a type's own declaration of a property does not narrow an inherited one or cannot narrow two at once, or, with none, no inherited declaration narrows every other; reported at the type where the conflict forms
- `E_UPSTREAM_FAIL` — imported schema failed to compile
- `E_LOAD_IO_FAILURE` — I/O error during schema loading, or a load whose arguments or option values the loader refuses (an option a load does not take is refused with an error that carries no code)
- `E_LOAD_SOURCE_TOO_LARGE` — a schema file a load reads from disk, the entry or an import, is larger than 16 MiB (16777216 bytes); an error with no position for the entry and at the declaration for an import
- `E_LOAD_MODULE_ROOT_MALFORMED` — a `yammm.mod` module-root marker holds content other than blank lines and comment lines, is not a regular file, is larger than the size limit, or is a link that resolves to no file
- `E_UNKNOWN_ANNOTATION`, `E_INVALID_ANNOTATION` — annotation name, placement, a property-level annotation that begins a line, arity, argument kind or value, duplicate, or inherited-disagreement errors
- `E_UNKNOWN_ANNOTATION_TARGET`, `E_INVALID_ANNOTATION_TARGET` — annotation target-property errors (unknown reference / ineligible property)
- `W_ANNOTATION_SHADOWED` — a re-declaration silently drops an inherited property's annotations (warning)

**Syntax** — parse errors:

- `E_SYNTAX` — syntax error in schema source

**Import** — import resolution errors:

- `E_IMPORT_RESOLVE` — import path could not be resolved
- `E_IMPORT_CYCLE` — circular import dependency
- `E_INVALID_ALIAS` — an import with no `as` clause derives a reserved word as its alias from its path, such as `import "./schema"`. A written `as` clause that holds a reserved word is `E_SYNTAX`
- `E_PATH_ESCAPE` — an import path leaves the module root, by its text or through a symbolic link, or meets a symbolic link whose target is absolute, or, after a link that leads out, more than 8 symbolic links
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
- `E_EVAL_ERROR` — expression evaluation error. A call to an unknown built-in function is refused at load with `E_INVALID_INVARIANT`, so no loaded schema reaches the evaluator's own refusal of one
- `E_MISSING_FK_TARGET` — an edge object holds none of its target's `_target_` foreign-key fields
- `E_PARTIAL_COMPOSITE_FK` — partial composite foreign key
- `E_UNKNOWN_EDGE_FIELD` — unknown field in edge data
- `E_EDGE_SHAPE_MISMATCH` — an edge or a composition value has a JSON shape its relation does not take, such as an object where an array belongs or the reverse, a scalar, or a composed child or a `(many)` edge element that is not an object
- `E_UNRESOLVED_REQUIRED_COMPOSITION` — required composition unresolved
- `E_COMPOSITION_DEPTH_EXCEEDED` — composed nesting exceeds the depth limit (32), the bound the `.ys` reader holds a document to with `E_SNAPSHOT_DEPTH_EXCEEDED`, so a snapshot can carry every nesting a validator accepts
- `E_DUPLICATE_COMPOSED_PK` — a composition slot cannot hold this child: two children of one `(many)` slot share a primary key, or a `(one)` slot is given several. Listed here as well as under Graph: the validator raises it over the children it validates together, and `snapshot.Unmarshal` and `snapshot.Verify` raise it for two children of a keyed `(many)` slot at one key, compared as written (a child whose key component its kind stores as other text is malformed), and for a `(one)` slot a document holds several children in; `snapshot.Stat` reads without a schema and makes no such claim
- `E_DUPLICATE_EDGE` — a `(many)` association names one target twice for one source: a graph holds one edge per source, association and target. The validator raises it at each listing of a target key that an earlier listing names, where no other check refused either listing, since two listings can carry different edge properties; a refused listing's own issue stands for the repeat. `snapshot.Unmarshal` and `snapshot.Verify` refuse such a document with `E_SNAPSHOT_MALFORMED` where no other check refused the repeating listing, one sound root (of a type that can hold a root, its stored key admitted by the key rule) holds the source's address alone, and an edge's target's, and no root stands at a record's target and no refused unit states it; elsewhere the issue at the listing, the source or the target stands for the repeat; `snapshot.Stat` reads no schema, so it knows no multiplicity and does not judge it. A `(one)` association never draws this code: its count, `E_GRAPH_CARDINALITY`, judges a second record there
- `E_INVALID_TYPE_TAG` — a type tag that is not a type name by the grammar: a JSON document's top-level key
- `E_DATA_PARSE` — an instance document `yammm check` or `yammm snapshot save` reads is not well formed, is not one object, holds a type name whose value is not an array of objects, states one member name twice in one object, holds a string that is not valid UTF-8 or holds a `\u` escape that is half of no surrogate pair, or nests deeper than the decoder's 10,000-level limit

**Graph** — graph construction errors:

- `E_DUPLICATE_PK` — duplicate primary key
- `E_DUPLICATE_COMPOSED_PK` — a composition slot cannot hold this child (raised by the validator and the snapshot reader; see Instance)
- `E_DUPLICATE_EDGE` — a `(many)` association names one target twice for one source (raised by the validator; see Instance)
- `E_UNRESOLVED_REQUIRED` — required association unresolved
- `E_GRAPH_INVALID_COMPOSITION` — invalid composition
- `E_GRAPH_MISSING_PK` — an instance added at a root whose type declares no primary key
- `E_GRAPH_CARDINALITY` — a (one) association holds more than one record: a merge at `Graph.AddOrMerge` that would add a second target, or several edges and unresolved records no check refused in a `.ys` document
- `E_GRAPH_UNKNOWN_RELATION` — an association record or an empty edge list under a relation name the type does not declare as an association

**Snapshot** — persistence errors:

- `E_SNAPSHOT_MALFORMED` — invalid JSON, a header past `MaxHeaderSize` where `snapshot.ReadHeader` reads, missing required fields, a wrong outer shape (the four top-level keys, in order, each once and none null, with nothing after them, and no object repeating a member name or spelling a declared one in another case), or content a structural rule refuses, such as an undeclared name, a stored key its key properties contradict, a key or target key component `graph.ParseKey` cannot read back, a `Timestamp`, `Date` or `UUID` component of a stored key, a target key, a record's source key, or a duplicate's key or conflict key that its kind stores as other text (`Stat` reads no kind and compares keys as written, so it reports such a component only where it parts two keys that name one address: a reference and the root it names as `E_SNAPSHOT_DANGLING_REFERENCE`, a duplicate's key and the key its instance carries as malformed, a duplicate's conflict and the key the duplicate carries as malformed), a root's stored key holding a component that is not a JSON string, a target key of the wrong arity, an undocumented reason, a record contradicting itself, records `graph.Add` would not derive, a duplicate with no conflict or another one, a duplicate stating a parent or a relation (a `null` `parent_type`, and a `null` or empty `parent_key` or `relation`, state none, and the next `Marshal` drops the member), or a string holding invalid UTF-8 or a surrogate escape that is half of no pair, which `encoding/json` would silently read as U+FFFD. Every reader raises it for a `created_at` that is not an RFC 3339 time, the empty string included. `snapshot.Marshal` raises it for input it refuses to write: an indent that is not JSON whitespace, a metadata key or value, or a provenance source name or path, that is not valid UTF-8, or a `WithCreatedAt` time with no RFC 3339 form; `snapshot.UpdateMetadata` raises it for such metadata too
- `E_SNAPSHOT_UNSUPPORTED_VERSION` — unrecognized format version. A surface that holds the whole document raises it only for a document whose outer shape, member names and text pass, which it judges first
- `E_SNAPSHOT_UNSUPPORTED_FEATURE` — unrecognized feature flag
- `E_SNAPSHOT_INCOMPATIBLE_SCHEMA` — schema structural hash mismatch
- `E_SNAPSHOT_UNKNOWN_TYPE` — type name not found in schema
- `E_SNAPSHOT_TYPE_MISMATCH` — an instance or duplicate record states a type row other than the one it is filed under, or a composed child's or an association record's target row is not the relation's declared target
- `E_SNAPSHOT_DANGLING_REFERENCE` — an edge target, a duplicate's conflict, or an unresolved record's source names no root instance; a reference to an address a refused unit states draws none, the unit's refusal being its one issue
- `E_SNAPSHOT_INVALID_COMPOSED` — composed child carries edges, or composed children stand under a name the parent's type does not declare as a composition
- `E_SNAPSHOT_INVALID_ROOT` — an instances group, empty or not, or a duplicate record that states no parent names a type that cannot hold a root instance: abstract, a part type, or declaring no primary key. Refused whatever the load options say — none of the three describes a graph any caller could have built. One types-table row draws one issue, however many positions name it, and a root of it holds no address: it owes no required association, it is in no `(one)` count, and a second root at its key is no duplicate. A break its records or its slots show by themselves stays its own
- `E_DUPLICATE_PK` — two root instances in one group, both of whose stored keys the key rule accepts, state one primary key. Under a schema, only roots of a type that can hold a root count. Listed here as well as under Graph: `snapshot.Unmarshal`, `snapshot.Verify` and `snapshot.Stat` emit it, because the wire has a diagnostics section for a rejected duplicate and two live instances at one address is not a shape it can carry. `Stat` resolves no schema, so it judges no type and compares keys as the reader's number rule renders them; `Unmarshal` and `Verify` compare them as written too, since they refuse a `Timestamp`, `Date` or `UUID` key component its kind stores as other text
- `E_SNAPSHOT_COMPOSED_ON_DUPLICATE`, `E_SNAPSHOT_EDGES_ON_DUPLICATE` — illegal data on duplicate records
- `E_SNAPSHOT_DEPTH_EXCEEDED` — composed nesting exceeds depth limit (32)
- `E_SNAPSHOT_INTEGRITY_MISMATCH` — integrity hash does not match the document, or the header holds none (an empty, null or absent `integrity_hash`); `WithIntegrityCheck(false)` skips the check, at `UpdateMetadata` too, which then seals under a new hash any body whose shape and text it accepts, and refuses any other with `E_SNAPSHOT_MALFORMED`
- `E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM` — the schema hash algorithm in the snapshot header is not recognized. An Error on the body-reading surfaces (`Unmarshal`, `Verify`, `Stat`, `UpdateMetadata`): the document is refused rather than half-trusted. `ReadHeader` and `ScanDir` accept such a header and draw nothing, so a document stays classifiable for dispatch: `Header.SchemaHashAlgorithm` states the algorithm, and the CLI reports it as a Warning; a header that fails another way returns no `Header`, so beside that failure the CLI reports no such Warning
- `E_SNAPSHOT_IO` — a file that fails to open during `ScanDir`, a failing reader under `ReadHeader`, or a directory `yammm snapshot info --dir` fails to read
- `W_SNAPSHOT_UNRESOLVED_REQUIRED` — under `WithRevalidation`, a loaded document carries an unresolved record, one no structural check refused, for a required association
- `W_SNAPSHOT_PATH_EXTENSION` (Warning) — a snapshot was written where a scan for `.ys` files does not find it: neither the path nor a link it follows has a name that ends in `.ys` and names a regular file in a directory the process can list, or the write ended at one of the writing process's own descriptor paths, such as `/dev/stdout`, whose stream no scan in another process reaches. The write succeeded; a reader that discovers snapshots by extension will not find it

**Neo4j** — Neo4j mapping, diff and write errors. `schema/cypher` registers each code below but `E_NEO4J_INVALID_REMOTE_OBJECT` when it is linked, and `neo4j`, which imports it, registers that one too:

- `E_NEO4J_INVALID_IDENTIFIER` — a label setting or a schema name breaks the label rule
- `E_NEO4J_UNSUPPORTED_TYPE` — a property kind Neo4j cannot store
- `E_NEO4J_UNKNOWN_PROPERTY` — an annotation names a property the type does not declare
- `E_NEO4J_INVALID_INDEX_TARGET` — an index annotation targets an ineligible property
- `W_NEO4J_NODE_KEY_UNSUPPORTED` (Warning) — NODE KEY is unavailable on this edition
- `W_NEO4J_EDITION_CONSTRAINT_OMITTED` (Warning) — a constraint was omitted because the edition does not support it
- `W_NEO4J_EDGE_PROPERTY_NOT_NULL_OMITTED` (Warning) — an edge property one relation requires is optional or absent on another that writes its relationship type, so its existence constraint is omitted
- `E_NEO4J_INVALID_REMOTE_OBJECT` — `neo4j.Diff` was given a remote row it cannot plan from: a constraint or an index with no name, two rows of one kind under one name, a row whose entity type is not NODE or RELATIONSHIP, or a property type constraint that reports no property type

## File Extension and Conventions

- Schema files use the `.yammm` extension
- Snapshot files use the `.ys` extension
- A schema file is UTF-8. It can start with one byte order mark, which the formatter removes; a snapshot file that starts with one is refused (`E_SNAPSHOT_MALFORMED`)
- One schema per file
- An import path spells each element as the disk spells it, case included, on every filesystem
- `/` separates an import path's segments on every host, and only a `./` or `../` prefix makes an import relative. A path that some host would read as another file or as none is refused on its text with `E_IMPORT_RESOLVE`, whatever host loads it, when its text is one of these: a path holding a backslash, which Windows reads as a separator and every other host as part of a file name; a control character (U+0000 to U+001F, U+007F, U+0080 to U+009F), which no terminal prints and Windows refuses below U+0020; or one of `:` `*` `?` `"` `<` `>` `|`, which Windows refuses in a file name; and an element of the file the path names, other than `.` and `..`, that ends in a dot or a space, which Windows drops, or whose text before its first dot, less its trailing spaces, is a Windows device name — `CON`, `PRN`, `AUX`, `NUL`, `COM1` to `COM9`, `LPT1` to `LPT9`, `COM` or `LPT` with a superscript one, two or three, `CONIN$` or `CONOUT$`, in any ASCII case — so `./nul`, `./con.types` and `./con .types` are refused, `./console` loads, and so does `./a.`, which names `a..yammm`. This follows the Windows half of the file-path element rule of Go's `golang.org/x/mod/module` and is wider: that rule refuses no element that ends in a space, does not trim spaces before its device test, and names only `CON`, `PRN`, `AUX`, `NUL`, `COM1` to `COM9` and `LPT1` to `LPT9`. Like that rule, this one does not refuse an element shaped as a Windows short name, such as `LONGDI~1`, which names a directory only on a volume that keeps short names. A name longer than the host allows is judged when the import is looked up, where it names no file
- Canonical formatting is what `yammm fmt` writes (see [API.md](API.md#formatting))

## Schema Identity

Each compiled schema has a deterministic structural hash (SHA-256) computed over its whole import closure. For every member schema — the entry schema and each schema it imports, directly or transitively — the input covers:

- The member's schema name
- Type names, properties (with constraints and modifiers), the primary key with its properties in key order, relations (with targets and cardinalities), compositions, association edge properties, and each supertype by its type name
- Each type's `abstract` and `part` markers
- Invariant expressions (the invariant's *name* is excluded — it is the failure message)
- Data type names and constraints

Two schemas that hash the same agree on every one of those rules everywhere in their closures. The converse does not hold: a hash can also move on a change to an imported schema this schema never references, because closure membership is part of the identity. Members are framed under their schema names, the entry schema first and the rest ordered by name, so the order imports are declared in does not enter the digest.

**Excluded, deliberately:** annotations — they drive downstream store DDL and write shape and never reject data, so a schema that gains its first annotation hashes identically and every persisted `.ys` snapshot header hash stays valid; source paths — a member is framed by its declared name, never its source, and a relation target is the pair (owning schema name, type name), so `embedded://` and disk loads of one schema text agree; and documentation and source positions. Adding an invariant, an edge property, or flipping a type between concrete and `part` changes the hash in any member.

Two more facts are outside the hash, and two schemas that hash the same can differ in them:

- **The import graph and the entry schema's name surface**: no member's imports are hashed, so one member set under two import graphs or two aliases hashes the same. The entry schema's direct import set and its import aliases decide which type names the schema resolves, such as `lb.T`, so a type name a caller validates data under can resolve under one and miss under the other; they change no rule a type applies. A `.ys` snapshot names a type by its declaring schema's name and its own, so a snapshot read resolves it through the member set alone.
- **Which member owns a supertype, and which data type a property names.** A supertype hashes by its type name, and the subtype hashes the members it inherits. A property hashes its resolved constraint and never a data type's name. So `K extends a.Base` and `K extends b.Base` hash the same when `a` and `b` declare `Base` alike, and a property typed `a.Code`, one typed `b.Code` and one typed `String[3, 3]` hash the same when each `Code` is `String[3, 3]`. Instance validity agrees in each case.

So a test that compares generated code's `SchemaHash` constant with the hash cannot see stale generated code after any change the hash leaves out: the generated code embeds the schema sources and their documentation comments. After a change to the name surface, a supertype's owner or a property's data type, a field's Go type or a graph field can differ too.

The hash is deterministic. Most inputs are sorted by name; invariant blobs are sorted by their serialized bytes. Two inputs keep their order, because it is semantic: a primary key's properties, in key order, and the operands of one expression, in declared order.

The hash format is `sha256:<hex>`. A structural hash version (currently `4`) names the algorithm, and a snapshot that records another version is not hash-compared, and draws `E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM` on a body read (a header-only read draws nothing); version 2 arrived in v0.15.0 with invariants and the `abstract` / `part` markers, version 3 in v0.17.0 when the input widened to the whole import closure, and version 4 in v0.21.0 when a relation target became the pair (owning schema name, type name) so two closure members declaring one type name no longer collide. A hash can also move within a version: under version 4 a composite key is now hashed in key order, a negative number in an invariant as a signed literal, and a bound at its domain's edge (Constraint Narrowing), such as the `0` of `String[0, 10]`, as no bound, so a hash v0.21 stored for a schema with a composite key declared out of name order, with such a number or with such a bound no longer matches. The hash enables schema compatibility checking for `.ys` snapshots: `E_SNAPSHOT_INCOMPATIBLE_SCHEMA` is emitted when a snapshot's persisted hash does not match the current schema.

## Grammar Summary

This section is the normative statement of the language YAMMM **accepts** — a
production describes what loads, not what the reference parser's own grammar
admits. The two differ where the parser accepts a shape that a later check
refuses. An `Enum` of fewer than two values, such as `Enum["a"]`, parses and is
then refused with `E_INVALID_CONSTRAINT`; every other wrong argument count to a
type, such as `Integer[1]` or `Pattern["a", "b"]`, is `E_SYNTAX`, and so is a
comma before any value, as in `Enum[,]`. The parser
also accepts every argument its tokens spell, and a later check refuses with
`E_INVALID_CONSTRAINT` each one its type's rule refuses, such as the inverted
bound `Integer[5, 1]`. A relation name that is no reserved word and is not upper
snake case, such as `worksAt`, draws `E_INVALID_NAME`, and so do a schema name
whose text is no identifier, such as `"Vehicle Management"`, and a type's own
property named `self`. A property-level annotation that begins a line, and every
later annotation of that property, draws `E_INVALID_ANNOTATION`; a name yammm
defines at neither placement draws `E_UNKNOWN_ANNOTATION` there as anywhere. An annotation's argument list also parses an upper-case
name, a string, a number, a boolean and a regular expression, and no annotation
loads one: a later check refuses each, save an upper-case name in `@@index` or
`@@fulltext` on a type that may lack the member it names — one below a
supertype that did not resolve, in or below an inheritance cycle of two or more
types, or that may have lost a member to a syntax error — which defers to that
issue. An argument spelled as a built-in type
name, such as `@@index(Integer)`, is `E_SYNTAX`. A relationship property parses
with any data type, and one that is a `List` or a `Vector`, written or through a
datatype, draws `E_INVALID_EDGE_PROPERTY_TYPE`.

It is maintained by hand. Nothing checks it automatically, and no second grammar
exists to check it against. Two non-terminals it names are defined elsewhere in
this document rather than repeated here: `Expr`, under Expressions and
Invariants, and the six spellings `PropertyName` refuses, under Keywords.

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
