// Package path holds an instance path: the JSONPath-like text that says where in instance data a value sits.
//
// # Path Syntax
//
// A path this package builds starts at [Root] and appends segments:
//
//	$              — root document
//	$.name         — property access (dot notation for identifier-safe keys)
//	$["a.b"]       — property access (bracket notation for other keys)
//	$[0]           — array index, from 0
//
// An identifier-safe key is ASCII letters, digits and underscores, with no leading digit. A bracketed key
// uses RFC 8259 JSON escape sequences, and invalid UTF-8 in it is written as U+FFFD.
//
// A path read from a document is kept as the document wrote it, and need not start at Root.
package path
