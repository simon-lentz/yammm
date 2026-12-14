// Package mdsnippet extracts fenced yammm code blocks from Markdown prose and gates them by fence tag. Each
// gate returns how many blocks it checked, so a caller can require that its corpus exercises the gate.
//
// # Fence vocabulary
//
// The fence tag declares a block's genre, and the genre decides which gate applies:
//
//   - [TagYammm] and [TagSnippet] mark illustrative but real code, most of it fragments. It must parse as
//     [ParseErrors] judges it.
//   - [TagSchema] marks a complete model. It must also load without an issue at any severity.
//   - [TagInvalid] marks a deliberately wrong example. It names in its own comment the code that refuses it,
//     and must fail to load with that code and no other error. A block names a code and not a cause, so one
//     that names E_SYNTAX cannot say which syntax error it teaches.
//   - Any other tag, such as text, go or bash, is not extracted. Grammar metasyntax belongs under text.
//
// A block of any tag but [TagInvalid] that names a diagnostic code in a comment must draw that code from the
// loader. A code that only instance validation reports, such as E_INVARIANT_FAIL, belongs in the prose around
// the block.
//
// # Wrapping
//
// A fragment is not a schema, so [Block.WrapForParsing] and [Block.WrapForLoading] supply the context it
// leaves implicit: a schema declaration, a type shell, a primary key. Leading import declarations are hoisted
// to schema level.
//
// # Loading
//
// A block loads as the entry of an in-memory module under a synthetic root. A file the block imports is given
// as an empty schema, so the block draws the errors of its own lines alone, and a reference through the
// import's alias is E_UNKNOWN_TYPE. An import whose path the loader refuses gets no stand-in and draws the
// loader's refusal.
package mdsnippet
