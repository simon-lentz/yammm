package path

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Path is an instance path's text, such as "$.lines[0].qty", kept as written.
// The zero Path is the empty text, not the root; start from [Root].
type Path string

// Root is the path of an instance itself.
const Root Path = "$"

// Index appends an array index segment to the path. It panics on a negative
// index, which the grammar does not spell.
//
//	path.Root.Index(0).String() // returns "$[0]"
func (p Path) Index(i int) Path {
	if i < 0 {
		panic(fmt.Sprintf("path.Path.Index: negative index %d; the grammar spells none", i))
	}
	return p + Path("["+strconv.Itoa(i)+"]")
}

// Key appends an object key segment to the path.
//
// For identifier-safe keys (e.g., "name", "firstName"), dot notation is used: .key
// For other keys, bracket notation with escaping is used: ["key with spaces"]
//
// Example:
//
//	path.Root.Key("person").String()       // returns "$.person"
//	path.Root.Key("with spaces").String()  // returns `$["with spaces"]`
func (p Path) Key(key string) Path {
	return p + Path(formatKey(key))
}

// String returns the path's text as it is held.
func (p Path) String() string {
	return string(p)
}

// formatKey returns the appropriate segment format for a key.
// Identifier-safe keys use ".key", others use `["escaped"]`.
func formatKey(key string) string {
	if isIdentifierSafe(key) {
		return "." + key
	}
	return `["` + escapeString(key) + `"]`
}

// isIdentifierSafe reports whether key can be used with dot notation.
//
// A key is identifier-safe if it:
//   - Is non-empty
//   - Starts with a letter (a-z, A-Z) or underscore
//   - Contains only letters, digits (0-9), and underscores
func isIdentifierSafe(key string) bool {
	if len(key) == 0 {
		return false
	}

	for i, r := range key {
		if i == 0 {
			if !isLetter(r) && r != '_' {
				return false
			}
		} else {
			if !isLetter(r) && !isDigit(r) && r != '_' {
				return false
			}
		}
	}
	return true
}

// isLetter reports whether r is an ASCII letter (a-z, A-Z).
func isLetter(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
}

// isDigit reports whether r is an ASCII digit (0-9).
func isDigit(r rune) bool {
	return r >= '0' && r <= '9'
}

// escapeString returns s with JSON escape sequences applied per RFC 8259.
// Escapes: \\ \" \n \r \t \b \f and control characters. Invalid UTF-8 is
// written as U+FFFD, the rune a JSON string decoder reads it as.
func escapeString(s string) string {
	if utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool {
		return r == '\\' || r == '"' || r < 0x20
	}) {
		return s
	}

	var sb strings.Builder
	sb.Grow(len(s) + 8)
	for _, r := range s {
		switch r {
		case '\\':
			sb.WriteString(`\\`)
		case '"':
			sb.WriteString(`\"`)
		case '\n':
			sb.WriteString(`\n`)
		case '\r':
			sb.WriteString(`\r`)
		case '\t':
			sb.WriteString(`\t`)
		case '\b':
			sb.WriteString(`\b`)
		case '\f':
			sb.WriteString(`\f`)
		default:
			if r < 0x20 {
				// Control character: use \uXXXX
				fmt.Fprintf(&sb, `\u%04x`, r)
			} else {
				sb.WriteRune(r)
			}
		}
	}
	return sb.String()
}
