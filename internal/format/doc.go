// Package format provides canonical formatting for .yammm schema files.
//
// The formatter applies parse-tree-assisted token-stream formatting: it lexes
// and parses the input, then rewrites the token stream with canonical spacing,
// indentation, column alignment, and line wrapping. The output is deterministic
// and idempotent (formatting an already-formatted file produces the same
// output).
//
// It needs two views of one source, and parse.LexAndParse returns both from a
// single lex: the token stream holds the whitespace and comments to preserve,
// and the node tree holds the syntax verdict, the invariant expression
// extents, and which declaration begins where.
//
// # Entry Point
//
// [Source] is the entry point, in go/format's shape. It accepts the bytes of a
// schema file and returns the formatted bytes:
//
//	formatted, err := format.Source(src)
//	if err != nil {
//	    // the input does not parse, or the output would not preserve it
//	}
//
// A source that does not parse returns a [*SyntaxError] carrying the parser's
// positioned diagnostic. A source parses when the grammar matches its tokens
// and every escape in a string outside an invariant expression and an
// annotation argument is one the language has, with well-formed digits and no
// surrogate code point. So a source a load refuses for any other reason still
// formats, such as one with inverted bounds or an unknown annotation.
//
// # Preservation
//
// Whitespace, a trailing comma before "]" or "{", and a leading byte order mark
// are the only things the formatter may change, and inside a block comment only
// the white space that is not the comment's documentation. After phase 5, when
// the output differs from the input with its line ends made LF, [Source]
// compares the two token sequences with those set aside. A line comment is
// compared with the blanks that end it set aside. A block comment is compared
// twice: by the documentation the parser reads from it, and line by line with
// the blanks around each line set aside. On a mismatch it returns an error
// wrapping [ErrNotPreserved] and no output: the defect is the formatter's,
// never the input's, so a caller writes nothing. An input already formatted is
// returned unchanged and costs no comparison.
//
// # Block Comments
//
// A block comment is its declaration's documentation. The Comments section of
// docs/SPEC.md states which of its bytes are that text, and the formatter takes
// the division from the parser ([parse.LayoutDoc]), so the two cannot
// disagree. It rewrites the white space the documentation leaves out and
// nothing else:
//
//   - The indentation that every continuation line holding text shares is
//     written as tabs and then spaces, four columns to a tab, the same on each
//     line. A comment whose continuation lines share none keeps each line's
//     own indentation.
//   - The spaces and tabs that end a line go, so a line that holds only those
//     is empty.
//   - A closer on a line of its own is indented by tabs and then spaces.
//
// The indentation a line has past the others is text and stays as written. So
// the documentation a load of the output holds is the documentation a load of
// the source holds.
//
// # Formatting Pipeline
//
// The formatter applies five phases in order:
//
//  1. Token-stream rewriting: canonical spacing between tokens, indentation
//     normalization, each file-scope declaration (its doc comment first) and
//     each type-body member on a line of its own, a type's head through
//     "extends" on one line and the "[" of the Enum type of a property, an
//     edge property or a datatype alias on the line of its "Enum", unless a
//     comment stands between, that Enum type's value lines and an extends
//     clause's parent lines one level deeper, as phase 3 writes them wrapped,
//     expression region preservation.
//  2. Blank line collapsing: removes excess blank lines while preserving
//     intentional section breaks.
//  3. Line wrapping: lays out the Enum type of each property, edge property
//     and datatype alias, and each extends clause, by its joined form, the
//     values or parents without a trailing comma: on one line when that line
//     fits 100 display cells, one a line otherwise. A list written on one
//     line that fits is left as written, a trailing comma included. A list
//     that holds a blank line or a comment on any of its lines but the last
//     keeps its lines as written; a comment that ends its last line ends the
//     joined line. It
//     wraps a long invariant written on one line at its top-level logical
//     operators.
//  4. Column alignment: pads the name column of each run of properties, of
//     relationships and of datatype declarations, and lines up their trailing
//     comments.
//  5. Text finalization: trims trailing whitespace from each line, removes
//     trailing blank lines, and ensures the file ends with a newline.
//
// Phase 1 records what it knows of each line as it emits that line: the
// line's class — blank, comment, or content — the offset where a trailing
// comment starts, the extent of every string and regex literal, whether the
// line holds a token of an invariant's expression, and which declaration
// begins on it — a property or an edge property, a relation, a datatype, an
// invariant or a type head — with the offset of an invariant's message end,
// and the offset of an Enum type's "Enum" and of an extends clause's
// "extends", on whichever line each stands. The parse tree gives the last
// three. A blank line inside a block comment is comment text. Phases 2 and 3
// read this record. Phase 4 reads records of the text it is given: phase 3 builds
// lines from pieces of others, so when it changed the text, phase 4 reads
// records built by parsing that text, the same facts by a second route; when
// it did not, phase 4 reads phase 2's lines. Phases 2 to 4 derive none of these
// facts from the text: they read the text to lay it out, and phase 2 finds the
// schema header and each import by the keyword and the string after it.
//
// A comma inside a string literal is therefore not a value separator, a bracket
// inside a comment does not open a construct, and a comment line is never
// wrapped, aligned, or read as a value or type name. A line of an invariant's
// expression is never aligned or wrapped as a declaration, whatever words it
// spells.
//
// # Annotation Spacing
//
// The formatter removes a space between the @ or @@ sigil and its name. A newline
// there stays. It also removes the whitespace between the name and a "(" that
// directly follows it, and a comment between them keeps its line. The
// second rule is decided from token-stream state rather than from the token
// pair alone, because a name followed by "(" is also a relation multiplicity
// (`worksAt (one)`), which keeps its space.
//
// A line beginning with a sigil is a declaration in its own right, so line
// wrapping never folds it into the line above as a continuation, and a
// type-level @@ member keeps its own indented line inside the type body.
//
// Annotations are not aligned into a column of their own: one written on its
// property's line trails the property by a single space, whatever the width of
// the surrounding declarations. A wrapped Enum keeps its modifiers and
// annotations after the closing "]", on the line where the property ends.
//
// # Callers
//
// The package is internal to the module. [Source] is what the language server
// calls for textDocument/formatting, and what the CLI calls for the "yammm fmt"
// command.
//
// # Thread Safety
//
// All functions are stateless and safe for concurrent use.
//
// # Dependencies
//
//	internal/format  ──imports──▶  (stdlib + diag + location + internal/parse),
//	                               golang.org/x/text/width
package format
