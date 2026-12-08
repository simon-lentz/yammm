// Package mdsnippet extracts fenced yammm code blocks from Markdown prose and
// gates them by fence tag.
//
// Prose rots differently from code: a sentence describing the loader stays
// readable and convincing long after the loader stopped behaving that way, and
// nothing compiles it. This package turns a document's own examples into the
// test of the claims around them.
//
// # Fence vocabulary
//
// The fence tag declares what genre a block belongs to, and the genre decides
// which gate applies. One vocabulary covers every Markdown corpus in the repo,
// so a tag cannot come to mean one thing in the specification and another in
// the plugin references.
//
//   - [TagYammm] and [TagSnippet] mark illustrative but real code. It must
//     PARSE under the language's grammar, SPEC's Grammar Summary, as far as
//     the parser decides it: a lower-case relation name or an Enum of one
//     value parses and is refused here. A refusal a later check of a load
//     makes, such as a property named self, needs a load ([TagSchema]). Most such blocks are fragments — a property line whose type is
//     declared three sections earlier, a type body with no primary key because
//     keys are not the subject — so parsing is the strongest blanket claim
//     available; see [Block.WrapForParsing].
//
//   - [TagSchema] marks a complete, loadable model. It must parse AND load
//     clean, drawing no issue at any severity: a warning in a complete model
//     is a defect of the example. Use it where an example's SEMANTICS are the point and a
//     plausible-looking mistake would survive parsing: an unknown @vector
//     keyword, a @@index naming a property that is not there.
//
//   - [TagInvalid] marks a deliberately wrong example — the WRONG half of a
//     WRONG/RIGHT pair. It names in its own comment the code that refuses
//     it, and it must FAIL to load with that code and no other error. This
//     is the gate with no counterpart in a conventional test suite, and the
//     one that catches the worst failure mode in a documentation corpus: an
//     example labelled WRONG that a loosened loader has quietly made valid,
//     leaving the document teaching a false lesson with authority. The code
//     is exact because an example that also fails for a reason of its own,
//     such as a type it never declares, would still fail if its lesson
//     stopped being true. One limit stands: a block names a code, not a
//     cause, so one that names E_SYNTAX cannot say which syntax error it
//     teaches, nor one that names E_INVALID_CONSTRAINT which constraint.
//
//   - Any other tag (text, go, bash) is not extracted. Grammar metasyntax —
//     "--> REL_NAME (multiplicity) TargetType" — belongs under text, because
//     placeholder words are not yammm code and gating them is a category
//     error.
//
// A block of any other extracted tag that names a diagnostic code in a
// comment is asserted to PRODUCE that code (see [Block.DiagnosticCode]). That
// converts a claim the surrounding prose makes about the loader into a test of
// the loader.
//
// The code must be one the LOADER can report. An instance-validation code —
// E_INVARIANT_FAIL, E_EVAL_ERROR, E_CONSTRAINT_FAIL — describes what
// happens to data long after the schema compiled, so asserting it against a
// load produces a failure that is about the harness rather than the example.
// Name a runtime code in the prose around the block, not in a comment inside
// it. The distinction is worth keeping: a mistake the loader cannot catch is
// exactly the kind worth documenting, and saying so is more useful to a reader
// than implying the compiler has their back.
//
// # Wrapping
//
// A fragment is not a schema, so gating one means supplying the context the
// document left implicit: a schema declaration, a type shell, a primary key.
// [Block.WrapForParsing] and [Block.WrapForLoading] do that, hoisting the
// leading import declarations to schema level so an "import plus relation line" fragment —
// legal prose, two different scopes — still parses. Its import resolves to an
// empty schema (see Loading), so a reference through the import's alias is
// still E_UNKNOWN_TYPE.
//
// # Loading
//
// Every gate that loads a block loads it the same way: as the entry of an
// in-memory module under a synthetic root, with each warning collected
// beside the errors. A file the block imports is given as an empty schema,
// keyed as the loader keys the import and named for the file unless another
// schema of the load holds that name, so the import resolves and the block
// draws the errors of its own lines alone. A reference through the import's
// alias is still E_UNKNOWN_TYPE, since the empty schema declares nothing. An
// import whose path the loader refuses, such as one that climbs out of the
// root, gets no stand-in and draws the loader's refusal.
package mdsnippet
