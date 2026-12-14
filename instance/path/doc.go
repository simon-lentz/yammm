// Package path holds an instance path: the JSONPath-like text that says where
// in instance data, validated or not, a value sits.
//
// The validator writes one for each diagnostic it raises about a value, and a
// [github.com/simon-lentz/yammm/instance.Provenance] carries the path of the
// instance it describes. A path read from a document is kept as the document
// wrote it, so a writer that writes it again writes the same bytes.
//
// # Path Syntax
//
// A path this package builds starts at [Root], "$", and appends segments. A
// path read from a document need not; the validator reports an empty one from
// "$".
//
//	$              — root document
//	$.name         — property access (dot notation for identifier-safe keys)
//	$["a.b"]       — property access (bracket notation for other keys)
//	$[0]           — array index, from 0
//
// # Escaping
//
// A bracketed key uses RFC 8259 JSON escape sequences:
//
//	\\ for literal backslash
//	\" for literal double quote
//	\n \r \t \b \f for those control characters
//	\uXXXX for any other control character
//
// Invalid UTF-8 in a key is written as U+FFFD.
//
// # Building a path
//
// [Path.Key] and [Path.Index] return the path with the segment appended:
//
//	p := path.Root.Key("lines").Index(0).Key("qty")
//	fmt.Println(p.String()) // $.lines[0].qty
//
// Index panics on a negative index, which the grammar does not spell.
package path
