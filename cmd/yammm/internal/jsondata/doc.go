// Package jsondata reads the JSON instance documents the yammm CLI checks. A document is a JSON object keyed
// by type name, each key holding an array of instances:
//
//	{
//	  "Person": [{"id": "p1", "name": "Alice"}, ...],
//	  "Company": [{"id": "c1", "name": "Acme"}, ...]
//	}
//
// An unqualified name is a local type, and an imported type takes its alias-qualified form (alias.Type).
//
// # Parsing
//
// Input is preprocessed with [tidwall/jsonc], so comments and trailing commas are tolerated. One leading
// UTF-8 byte order mark is skipped, and a second is a parse error.
//
// Each shape below, which a decoder resolves silently, is an Error diagnostic where it stands:
//
//   - A type name repeated as a key of the root object. The entry holds both arrays' instances, each indexing
//     its own array.
//   - A member name repeated inside one object, at any depth of an instance. Names compare with their escapes
//     resolved, and the instance holds the last value the object states.
//   - A string the decoder reads as other text, as the Text section states.
//   - A null at a type name, or a null element of an instance array.
//   - Anything but white space and closed comments after the root object.
//
// A fault the decoder cannot read past stops the parse. Every instance read before it is returned.
//
// # Where a fault is placed
//
// A fault the decoder cannot read past is placed at the first byte of the document from which no continuation
// gives a document the parser reads without such a fault. A document that ends before any such byte is placed
// at its end. The diagnostic's detail keeps the decoder's own message, which can name another byte.
//
// The bytes are read as encoding/json reads JSON, with jsonc's comments wherever white space may stand: a
// line comment runs to a carriage return or a line feed, and a block comment to its "*/". jsonc blanks a
// comma that a closing delimiter follows, so "[," can still close and "[1,,]" is refused at its second comma.
// At a blank position, a "/" that no "/" or "*" follows is refused at the byte after it. Inside a literal or
// a number, or after the root, it is refused at the "/" itself.
//
// The nesting limit is 10,000 levels, counted as the running implementation of encoding/json counts it.
// Version 1 counts within each value it decodes whole: an element of a type's array, or the value of a
// refused type name. Version 2, the default from Go 1.27, counts from the root.
//
// # Provenance
//
// Every instance carries a [instance.Provenance]: the caller's source, the instance's path in the document
// ($.Person[0]), and a point span at its opening brace. The path indexes the document's own array, refused
// elements included.
//
// Positions are measured in the bytes passed in, with a byte order mark counted as column 1 of line 1.
// Columns count runes, and a malformed UTF-8 sequence counts byte by byte.
//
// # Numeric precision
//
// A literal with '.', 'e' or 'E' is a float64, and an integer literal is an int64. A literal its type cannot
// hold, such as 1e400 or an integer outside the int64 range, stays a json.Number with its exact text for
// validation to judge. The literal -0 stays a json.Number too, so a Float reads it as the float64 -0.
//
// # Text
//
// encoding/json reads each byte of an invalid UTF-8 sequence, and each \u escape that is half of no surrogate
// pair, as U+FFFD, so two strings that differ only there read as one. Parse refuses such a string, a name and
// a value alike, with E_DATA_PARSE at its opening quote. A type name that is one has its value skipped.
//
// An element that holds one is produced refused ([Element]), so a referrer to its key and a second instance
// with its key still find it. A member whose name is one is removed, and a member whose value holds one at
// any depth has a nil value. So every string Parse returns is the text the document states.
//
// [tidwall/jsonc]: https://github.com/tidwall/jsonc
package jsondata
