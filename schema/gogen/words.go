package gogen

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// upperCamel writes the words of name in UpperCamelCase, with "_" between adjacent numbers. A word whose
// lower-case form is in inits is written in upper case: "user_id" gives "UserID".
func upperCamel(name string, inits map[string]bool) string {
	var b strings.Builder
	afterNumber := false
	for _, w := range words(name) {
		first, size := utf8.DecodeRuneInString(w)
		number := unicode.IsDigit(first)
		if number && afterNumber {
			b.WriteByte('_')
		}
		if inits[strings.ToLower(w)] {
			b.WriteString(strings.ToUpper(w))
		} else {
			b.WriteRune(unicode.ToUpper(first))
			b.WriteString(w[size:])
		}
		afterNumber = number
	}
	return b.String()
}

type runeClass int

const (
	classOther runeClass = iota
	classLower           // a letter that is not upper case, one with no case included
	classUpper
	classDigit
)

func classOf(r rune) runeClass {
	switch {
	case unicode.IsDigit(r):
		return classDigit
	case unicode.IsUpper(r):
		return classUpper
	case unicode.IsLetter(r):
		return classLower
	default:
		return classOther
	}
}

// words splits name into runs of letters and runs of digits, and drops every other rune. A run of letters also
// breaks before an upper-case letter that has a lower-case one on either side, so "aHTTPServer" is three words.
func words(name string) []string {
	var out []string
	runes := []rune(name)
	start, prev := 0, classOther
	cut := func(end int) {
		if end > start {
			out = append(out, string(runes[start:end]))
		}
		start = end
	}
	for i, r := range runes {
		class, next := classOf(r), classOther
		if i+1 < len(runes) {
			next = classOf(runes[i+1])
		}
		switch {
		case class == classOther:
			cut(i)
			start = i + 1
		case (class == classDigit) != (prev == classDigit),
			class == classUpper && (prev == classLower || next == classLower):
			cut(i)
		}
		prev = class
	}
	cut(len(runes))
	return out
}
