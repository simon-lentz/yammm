// Package value decides what a Go value is: its kind, its order, its equality, and whether and how it is
// stored at a schema constraint. The validator, the expression evaluator, the graph, the snapshot reader and
// the neo4j write path read a value by it. Every function is stateless and safe for concurrent use.
//
// # What a value is
//
// [Scalar] defines the one form each scalar is read in. A named type takes the kind and value of its base,
// since schema/gogen emits a named type for every DataType and inline enum. A pointer is a value of no form,
// a nil one too, and every check refuses it. A non-nil slice or [immutable.Slice] is a list ([ListElems]),
// and [Absent] reports a value that holds none.
//
// # Numbers
//
// A json.Number is a number only when its text is a JSON number literal ([IsNumberLiteral]), and its spelling
// decides its kind ([Classify]): 42 is an integer, and 3.0 and 1e2 are floats, though whole. An Integer
// refuses every float, whole or not. A Float takes an integer at its nearest float64, so one past 2^53 can
// lose precision. The CLI's JSON reader, cmd/yammm/internal/jsondata, keeps -0 a json.Number for the
// validator to read at the property's kind.
//
// # Order and equality
//
// [Order] is a total order over nil < bool < number < string < list, and an error for any other value.
// Numbers compare by exact value whatever carries them, so the order stays transitive past 2^53:
// uint64(2^53+1) is greater than float64(2^53), and a literal no Go number holds keeps its place. [Equal]
// never errors, and compares maps member by member.
//
// # Stored form
//
// [Check] judges a value against a constraint, and [Coerce] gives the form the validator stores. [Canonical]
// is the Timestamp, UUID and Date part of that rule; the graph writer and the snapshot wire call it directly
// for a value that reached them without validation.
//
// schema does not import this package, since this package imports schema.
package value
