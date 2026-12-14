package path

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Path is an instance path's text, such as "$.lines[0].qty", kept as written. The zero Path is the empty
// text, not the root.
type Path string

// Root is the path of an instance itself.
const Root Path = "$"

// Index appends an array index segment to the path. It panics on a negative index.
func (p Path) Index(i int) Path {
	if i < 0 {
		panic(fmt.Sprintf("path.Path.Index: negative index %d; the grammar spells none", i))
	}
	return p + Path("["+strconv.Itoa(i)+"]")
}

// Key appends an object key segment to the path: .key for an identifier-safe key, and ["escaped key"] for any
// other.
func (p Path) Key(key string) Path {
	return p + Path(formatKey(key))
}

// String returns the path's text.
func (p Path) String() string {
	return string(p)
}

func formatKey(key string) string {
	if isIdentifierSafe(key) {
		return "." + key
	}
	return `["` + escapeString(key) + `"]`
}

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

func isLetter(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
}

func isDigit(r rune) bool {
	return r >= '0' && r <= '9'
}

// escapeString writes invalid UTF-8 as U+FFFD, the rune a JSON string decoder reads it as.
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
				fmt.Fprintf(&sb, `\u%04x`, r)
			} else {
				sb.WriteRune(r)
			}
		}
	}
	return sb.String()
}
