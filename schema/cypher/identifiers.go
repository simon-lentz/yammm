package cypher

import "strings"

// QuoteIdentifier quotes name for Cypher, so Neo4j reads the result as name itself, whatever it holds, as a
// label, relationship type, property key or constraint or index name. A name is UTF-8 text: Neo4j stores a
// byte that is not UTF-8 as U+FFFD.
func QuoteIdentifier(name string) string {
	return "`" + identifierEscaper.Replace(name) + "`"
}

// identifierEscaper escapes a backslash because Neo4j decodes a backslash-u escape anywhere in a statement.
var identifierEscaper = strings.NewReplacer("`", "``", "\\", "\\u005C")

// reasonCharacters completes "the prefix …" for a label prefix [Config.CheckIdentifiers] refuses.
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
