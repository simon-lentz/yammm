// Package expr holds the expression tree of a YAMMM invariant: [SExpr], [Literal] and [Op].
//
// The parser builds the tree, the schema package stores and checks it, and the instance layer's evaluator
// runs it. Nothing outside this module reads the tree.
//
// A schema.Invariant keeps its tree in an unexported field, which the validator reads through
// [InvariantExpression].
//
// [LookupBuiltin] exposes the catalogue of pipeline builtins. The evaluator enforces the arity fields and
// AcceptBody from it, and panics at start on a builtin it lacks. The schema layer's static checker follows
// types through pipelines with the other fields. Each builtin's implementation checks its own kinds and
// computes its own result, so nothing ties those fields to the evaluator.
//
// An expression tree is safe for concurrent reads while no caller writes to it. A [Literal]'s Val and an
// [SExpr]'s elements are writable, so a holder must not write through them.
package expr
