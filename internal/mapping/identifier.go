package mapping

import "strings"

// QuoteIdentifier quotes name in backticks so that Neo4j reads the result as the name itself. It doubles each
// backtick, and escapes each backslash because Neo4j decodes a backslash-u escape anywhere in a statement.
// The name must be UTF-8: Neo4j stores any other byte as U+FFFD, and no quoting can spell it.
func QuoteIdentifier(name string) string {
	return "`" + identifierEscaper.Replace(name) + "`"
}

var identifierEscaper = strings.NewReplacer("`", "``", "\\", "\\u005C")

// reasonCharacters completes "the prefix …" for a label prefix that does not start a Neo4j identifier.
const reasonCharacters = "is not an ASCII letter or underscore followed by ASCII letters, digits and underscores"

func hasIdentifierCharacters(name string) bool {
	if name == "" || isASCIIDigit(name[0]) {
		return false
	}
	return hasIdentifierTail(name)
}

// hasIdentifierTail reports whether every byte of s is an ASCII letter, digit or underscore.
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
