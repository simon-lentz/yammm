package path

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// parse reads a path by the grammar the package doc states and returns the path
// the package's own methods write for it.
func parse(s string) (Path, error) {
	if s == "" {
		return "", errors.New("empty path")
	}
	if s[0] != '$' {
		return "", errors.New("path must start with '$'")
	}

	// Root path
	if s == "$" {
		return Root, nil
	}

	b := Root
	pos := 1 // Skip the '$'

	for pos < len(s) {
		switch s[pos] {
		case '.':
			// Dot notation: .key
			pos++
			if pos >= len(s) {
				return "", errors.New("unexpected end after '.'")
			}
			key, newPos, err := parseIdentifier(s, pos)
			if err != nil {
				return "", err
			}
			b = b.Key(key)
			pos = newPos

		case '[':
			// Bracket notation: ["key"] or [0]
			pos++
			if pos >= len(s) {
				return "", errors.New("unexpected end after '['")
			}

			// Check what kind of bracket content
			switch {
			case s[pos] == '"':
				// String key: ["key"]
				str, newPos, err := parseQuotedString(s, pos)
				if err != nil {
					return "", err
				}
				pos = newPos
				if pos >= len(s) || s[pos] != ']' {
					return "", errors.New("expected ']' after string key")
				}
				pos++
				b = b.Key(str)
			case isDigit(rune(s[pos])) || s[pos] == '-':
				idx, newPos, err := parseInteger(s, pos)
				if err != nil {
					return "", err
				}
				if idx < 0 {
					return "", fmt.Errorf("negative array index %d not allowed", idx)
				}
				pos = newPos
				if pos >= len(s) || s[pos] != ']' {
					return "", errors.New("expected ']' after array index")
				}
				pos++
				b = b.Index(idx)
			default:
				return "", fmt.Errorf("unexpected character %s in bracket", charAt(s, pos))
			}

		default:
			return "", fmt.Errorf("unexpected character %s at position %d", charAt(s, pos), pos)
		}
	}

	return b, nil
}

// charAt quotes the character that starts at byte offset pos of s for an error
// message: a rune as Go quotes it, and a byte that starts no valid UTF-8 as a
// one-byte string, so an invalid byte and a real U+FFFD read apart.
func charAt(s string, pos int) string {
	r, size := utf8.DecodeRuneInString(s[pos:])
	if r == utf8.RuneError && size == 1 {
		return strconv.Quote(s[pos : pos+1])
	}
	return strconv.QuoteRune(r)
}

// parseIdentifier parses an identifier starting at pos.
// Returns the identifier, the new position, and any error.
func parseIdentifier(s string, pos int) (string, int, error) {
	start := pos
	for pos < len(s) {
		r, size := utf8.DecodeRuneInString(s[pos:])
		if pos == start {
			if !isLetter(r) && r != '_' {
				return "", pos, fmt.Errorf("identifier must start with letter or underscore, got %s", charAt(s, pos))
			}
		} else {
			if !isLetter(r) && !isDigit(r) && r != '_' {
				break
			}
		}
		pos += size
	}
	if pos == start {
		return "", pos, errors.New("empty identifier")
	}
	return s[start:pos], pos, nil
}

// parseQuotedString parses a quoted string starting at pos (which should be at
// the opening quote), decoding it as RFC 8259 section 7 decodes a JSON string.
// Returns the unescaped string, the position after the closing quote, and any error.
func parseQuotedString(s string, pos int) (string, int, error) {
	if pos >= len(s) || s[pos] != '"' {
		return "", pos, errors.New("expected '\"'")
	}
	pos++ // Skip opening quote

	var sb strings.Builder
	for pos < len(s) {
		if s[pos] == '"' {
			pos++ // Skip closing quote
			return sb.String(), pos, nil
		}
		if s[pos] == '\\' {
			if pos+1 >= len(s) {
				return "", pos, errors.New("unexpected end in escape sequence")
			}
			pos++
			switch s[pos] {
			case '"':
				sb.WriteByte('"')
			case '\\':
				sb.WriteByte('\\')
			case '/':
				sb.WriteByte('/')
			case 'n':
				sb.WriteByte('\n')
			case 'r':
				sb.WriteByte('\r')
			case 't':
				sb.WriteByte('\t')
			case 'b':
				sb.WriteByte('\b') // U+0008 backspace
			case 'f':
				sb.WriteByte('\f') // U+000C form feed
			case 'u':
				r, last, err := parseUnicodeEscape(s, pos)
				if err != nil {
					return "", pos, err
				}
				sb.WriteRune(r)
				pos = last
			default:
				return "", pos, fmt.Errorf("unknown escape sequence: a backslash then %s", charAt(s, pos))
			}
			pos++
		} else {
			if s[pos] < 0x20 {
				return "", pos, fmt.Errorf("unescaped control character %q in string", rune(s[pos]))
			}
			r, size := utf8.DecodeRuneInString(s[pos:])
			sb.WriteRune(r)
			pos += size
		}
	}
	return "", pos, errors.New("unterminated string")
}

// parseUnicodeEscape decodes the \uXXXX escape whose 'u' is at s[pos], with the
// low surrogate a high one must be followed by. It returns the rune and the
// offset of the last hex digit it read.
func parseUnicodeEscape(s string, pos int) (rune, int, error) {
	cp, err := hex4(s, pos)
	if err != nil {
		return 0, pos, err
	}
	last := pos + 4
	if !utf16.IsSurrogate(cp) {
		return cp, last, nil
	}
	if last+2 >= len(s) || s[last+1] != '\\' || s[last+2] != 'u' {
		return 0, pos, fmt.Errorf("unpaired surrogate \\u%04x", cp)
	}
	lo, err := hex4(s, last+2)
	if err != nil {
		return 0, pos, err
	}
	r := utf16.DecodeRune(cp, lo)
	if r == utf8.RuneError {
		return 0, pos, fmt.Errorf("unpaired surrogate \\u%04x", cp)
	}
	return r, last + 6, nil
}

// hex4 reads the four hex digits after the 'u' at s[pos].
func hex4(s string, pos int) (rune, error) {
	if pos+4 >= len(s) {
		return 0, errors.New("incomplete unicode escape")
	}
	digits := s[pos+1 : pos+5]
	cp, err := strconv.ParseUint(digits, 16, 16)
	if err != nil {
		return 0, fmt.Errorf("invalid unicode escape: %s", digits)
	}
	return rune(cp), nil
}

// parseInteger parses an integer starting at pos.
func parseInteger(s string, pos int) (int, int, error) {
	start := pos
	if pos < len(s) && s[pos] == '-' {
		pos++
	}
	for pos < len(s) && isDigit(rune(s[pos])) {
		pos++
	}
	if pos == start || (pos == start+1 && s[start] == '-') {
		return 0, pos, errors.New("expected integer")
	}
	val, err := strconv.Atoi(s[start:pos])
	if err != nil {
		return 0, pos, fmt.Errorf("invalid integer: %w", err)
	}
	return val, pos, nil
}
