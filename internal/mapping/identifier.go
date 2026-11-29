package mapping

import "strings"

// QuoteIdentifier backtick-quotes name, doubles each backtick in it and writes
// each backslash as the escape that spells one, so Neo4j reads the result as
// the name itself whatever it holds. Neo4j decodes a backslash-u escape
// anywhere in a statement and reads no other backslash escape, so a raw
// backslash could start an escape that spells another name or a backtick. A
// name is UTF-8 text: Neo4j stores a byte that is not UTF-8 as U+FFFD, so a
// name holding one names another, and no quoting can spell it.
func QuoteIdentifier(name string) string {
	return "`" + identifierEscaper.Replace(name) + "`"
}

var identifierEscaper = strings.NewReplacer("`", "``", "\\", "\\u005C")

// reasonCharacters completes "the prefix …" for a label prefix that does not
// start a Neo4j identifier.
const reasonCharacters = "is not an ASCII letter or underscore followed by ASCII letters, digits and underscores"

// hasIdentifierCharacters reports whether name is non-empty, starts with an
// ASCII letter or underscore, and holds only ASCII letters, digits and
// underscores.
func hasIdentifierCharacters(name string) bool {
	if name == "" || isASCIIDigit(name[0]) {
		return false
	}
	return hasIdentifierTail(name)
}

// hasIdentifierTail reports whether every byte of s is an ASCII letter, digit
// or underscore. A multi-byte rune fails on its first byte.
func hasIdentifierTail(s string) bool {
	for i := range len(s) {
		if b := s[i]; !isASCIILetter(b) && !isASCIIDigit(b) && b != '_' {
			return false
		}
	}
	return true
}

func isASCIILetter(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}
