// Package format provides canonical formatting for .yammm schema files. The output is deterministic and
// idempotent: formatting an already-formatted file produces the same output.
//
// [Source] is the entry point, in go/format's shape. It is safe for concurrent use.
//
// # What is refused
//
// A source that does not parse returns a [*SyntaxError]. A source parses when the grammar matches its tokens
// and every escape in a string outside an invariant expression and an annotation argument is one the language
// has, with well-formed digits and no surrogate code point. A source a load refuses for any other reason
// still formats, such as one with inverted bounds or an unknown annotation.
//
// # Preservation
//
// Whitespace, a trailing comma before "]" or "{", and a leading byte order mark are the only things the
// formatter may change, and inside a block comment only the white space that is not its documentation. When
// the output differs from the input with its line ends made LF, [Source] compares the two token sequences
// with those set aside. A line comment is compared without the blanks that end it. A block comment is
// compared twice: by the documentation the parser reads from it, and line by line without the blanks around
// each line. On a mismatch [Source] returns an error wrapping [ErrNotPreserved] and no output.
//
// # Block comments
//
// A block comment is its declaration's documentation, and [parse.LayoutDoc] decides which of its bytes are
// that text. The formatter rewrites the white space the documentation leaves out:
//
//   - The indentation the documentation leaves out of the continuation lines is written as tabs and then
//     spaces, four columns to a tab. A comment whose continuation lines share none keeps each line's own.
//   - When text follows "/*" on its line, wherever the "/*" moves, that indentation reaches the text's column
//     ([parse.Column]) if the lines keep blanks past it, and never passes that column otherwise.
//   - The spaces and tabs that end a line go.
//   - A closer on a line of its own is indented by tabs and then spaces.
//
// # Phases
//
//  1. Token-stream rewriting: canonical spacing and indentation. Each file-scope declaration, its doc comment
//     first, and each type-body member starts a line. A type's head through "extends" stands on one line, and
//     so do an Enum type's "Enum" and "[", unless a comment stands between. A line inside a "(", "[" or "<" stands
//     one level deeper than the line that opens it, and a closer that begins a line stands level with that
//     line. An extends clause's parent lines stand one level deeper than the type. An invariant's expression
//     keeps its own spacing.
//  2. Blank line collapsing.
//  3. Line wrapping: an Enum type or an extends clause too wide for one line is written one item a line with a
//     trailing comma, and one written over several lines is joined, without the comma, when it fits. A list
//     with a blank line or a comment on any line but its last keeps its lines. A long invariant written on
//     one line is wrapped at its top-level logical operators.
//  4. Column alignment: the names and trailing comments of each run of properties, of relationships and of
//     datatype declarations, and the first annotations of each run of properties.
//  5. Text finalization: no white space ends a line, no blank line ends the file, and a newline does.
//
// Phase 1 records what the lexer and the parse tree say of each line as it emits it, and phases 2 to 4 read
// that record. Phase 3 builds lines from pieces of others, so when it changed the text, phase 1 runs
// again over that text for phase 4.
//
// # Annotations
//
// The formatter removes a space between the @ or @@ sigil and its name, and the whitespace between the name
// and a "(" that follows it. A newline after the sigil and a comment before the "(" stay.
package format
