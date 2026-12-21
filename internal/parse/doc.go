// Package parse turns YAMMM schema source into a syntax-level node tree and the diagnostics found along the
// way.
//
// It knows nothing about type resolution, inheritance, imports or any other semantic phase: everything it
// reports is a fact about the text of one file. A parse that reports nothing means a well-formed schema, not
// a valid one. The package's functions are safe for concurrent use.
//
// # Codes
//
// Parse emits four codes:
//
//   - E_SYNTAX: text the grammar does not match, an escape the language does not have, and text the source
//     rules refuse, which is a byte that is not valid UTF-8, a byte order mark past the start and a NUL.
//     Inside a comment, or a string or regex literal, each run of refused text of one kind is one diagnostic
//     at the run; anywhere else it is an unexpected token. A string literal whose escapes write bytes that
//     are not UTF-8 is refused at the literal.
//   - E_INVALID_CONSTRAINT: a constraint whose written arguments Parse refuses, such as inverted bounds, a
//     duplicate enum value or a regex that does not compile.
//   - E_INVALID_INVARIANT: a literal inside an invariant expression that will not convert, such as a number
//     out of range or an unquotable string.
//   - E_INVALID_NAME: a schema name that is not an identifier and a relation name that is not UPPER_SNAKE.
//
// One break draws one diagnostic. A refused literal has no value, and no later check judges a value it does
// not have. An invariant message with no value is kept ([Invariant.MessageRefused]). When an escape caused
// it, the expression's literals draw nothing. An annotation argument that will not unquote keeps its written
// spelling and draws no diagnostic. A caller that needs only the token stream and the tree's shape reads
// [File.Unparsed].
//
// # Recovery
//
// Declarations and type-body members are parsed one at a time. A construct that fails reports one E_SYNTAX at
// the deepest position any alternative reached, and parsing resumes where a construct alone can begin:
//
//   - a member: "-->", "*->", "@@", "!" before a string, or a name before an upper-case word or before a word
//     and ".";
//   - a declaration: any run of "abstract" and "part", then "type", then an upper-case name that is no
//     built-in type, then "{", "=" or "extends". It begins at the run's first modifier. A modifier on the
//     line of an "@", "@@" or "as" just before it names that clause and begins no run. In a type body, where
//     "type" and "extends" are property names too, "extends" counts only when a parent list and "{" follow
//     it;
//   - while the imports are read, "import".
//
// Recovery never stops before the position the failed parse reached, and consumes at least one token of the
// failed construct, save at the schema header, whose failing token can be the next declaration. It steps over
// each "(" or "[" that closes and over each brace-delimited body. Inside a "(" or "[" that never closes, a
// member counts only where it begins a line. In a type body, a "}" at the body's level ends the body and a
// declaration closes it. A body that ends without its "}" draws one E_SYNTAX, unless the failure directly
// before it stands for it.
//
// No construct is built without a part its author wrote. An invariant or a datatype followed by text that
// begins no construct fails as a whole, and any other member fails when it began an optional part, such as a
// bound list or an edge body, and dropped it. There are two exceptions: an annotation that did not parse is
// left out alone, and an import whose "as" clause did not parse is kept for its path ([Import.AliasRefused]).
//
// A block comment is no token the grammar sees. The builder attaches it to the declaration it stands directly
// before, past white space and line comments. One that documents no declaration draws one E_SYNTAX at the
// comment, unless it stands in text recovery skipped or directly before a construct that failed.
//
// A malformed numeric literal anywhere inside a failed construct owns its diagnostic, and after it a List
// nested past the bound does: Integer[0x10, 5] fails at the "[", which describes only the symptom. The schema
// header's extent ends where the failed parse reached, so a literal in a declaration its recovery skipped
// does not count.
//
// Diagnostic text names the region the parser was in and the unexpected token, never the grammar: participle
// writes its expected set as the EBNF of this package's node structs.
//
// # Spans
//
// A span is built from byte offsets, its end exclusive, and its line and column are derived from the source
// text, counting columns in runes. A declaration's span starts at its first token, never at its doc comment.
// No span ends before it starts. With the zero location.SourceID a span still carries its offsets, lines and
// columns.
//
// # Lexical discipline
//
// The rule table is matched first-listed-first-matched, so its order is part of the specification:
//
//   - Comment forms and REGEXP come before SLASH. A '/' with no closing partner on the same line is division.
//   - FLOAT comes before INVALID_NUMBER, which comes before INTEGER. FLOAT's trailing \b makes it decline a
//     float with junk after it, so "1.5x" is one INVALID_NUMBER.
//   - Every multi-character operator comes before its single-character prefix.
//   - VARIABLE comes before DOLLAR, so "$name" is one token.
//   - ANY_OTHER is last and takes any rune, so no input fails to lex and every rejection has a position.
//
// The table contains no keywords. Reserved-word behavior is a parser decision, expressed as negative
// lookahead groups in the grammar's struct tags and as the reservedLC, datatypeKeywords and
// propertyNameExclusions maps.
//
// A backslash before a character outside the STRING rule's escapes makes the whole literal fail to lex. A \x
// or \u escape lexes whatever follows it, and unquoting refuses malformed digits, a surrogate code point and
// a value that is not valid UTF-8.
//
// # Expression precedence
//
// Invariant expressions are parsed by a Pratt parser. Two of its binding powers contradict a C-family
// reading:
//
//   - Indexing, pipeline calls and property access are one postfix level and chain left to right, so
//     "$self.tags[0]" indexes the property and "$i.name -> Len" pipes it. Unary minus binds tighter than all
//     three; '!' binds looser.
//   - 'in' binds tighter than the regex-match operators, which bind tighter than equality.
//
// Where an operand can stand, a minus directly before a number token is the literal's sign, so
// "-9223372036854775808" is one integer literal. After a left operand the minus is subtraction.
//
// # Nesting
//
// An expression's tree and a List's element nesting each hold at most [MaxNesting] levels, so every later
// walk of a tree recurses a bounded number of times. A List is refused at the first List keyword past the
// bound. An expression is refused at the operator, bracket or call that adds the level past it, or at the
// first token nested that deep when no operand was read before. Its error owns every token the expression
// parser would read, and parsing goes on from there.
package parse
