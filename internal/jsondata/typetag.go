package jsondata

import (
	"strings"
	"unicode/utf8"

	"github.com/simon-lentz/yammm/internal/parse"
)

// The reasons [typeTagFault] gives, in the message and the detail of an E_INVALID_TYPE_TAG issue.
const (
	tagFaultEmptyTag          = "empty type tag"
	tagFaultMustStartUpper    = "type name must start with uppercase letter"
	tagFaultInvalidChars      = "type name contains invalid characters"
	tagFaultLeadingDot        = "leading dot in qualified name"
	tagFaultTrailingDot       = "trailing dot in qualified name"
	tagFaultMultipleDots      = "multiple dots in qualified name"
	tagFaultReservedDatatype  = "reserved datatype keyword"
	tagFaultAliasInvalidChars = "alias contains invalid characters"
	tagFaultAliasStartLetter  = "alias must start with letter"
	tagFaultAliasReserved     = "alias is a reserved keyword"
)

// typeTagFault returns why typeName is no type name the DSL grammar admits, or "" when it is one: a name
// starting with an uppercase ASCII letter ("Person"), or an alias and such a name around one dot
// ("common.Entity").
func typeTagFault(typeName string) string {
	if typeName == "" {
		return tagFaultEmptyTag
	}

	if idx := strings.Index(typeName, "."); idx != -1 {
		return qualifiedFault(typeName, idx)
	}

	return typeNameFault(typeName)
}

// typeNameFault judges a type name: the whole of an unqualified tag, or the half after the dot.
func typeNameFault(typeName string) string {
	first, size := utf8.DecodeRuneInString(typeName)
	if !isUpperASCII(first) {
		return tagFaultMustStartUpper
	}

	for _, r := range typeName[size:] {
		if !isWordChar(r) {
			return tagFaultInvalidChars
		}
	}

	if parse.IsDatatypeKeyword(typeName) {
		return tagFaultReservedDatatype
	}

	return ""
}

// qualifiedFault judges a tag whose first dot is at dotIdx.
func qualifiedFault(typeName string, dotIdx int) string {
	if dotIdx == 0 {
		return tagFaultLeadingDot
	}

	if dotIdx == len(typeName)-1 {
		return tagFaultTrailingDot
	}

	if strings.Contains(typeName[dotIdx+1:], ".") {
		return tagFaultMultipleDots
	}

	alias := typeName[:dotIdx]
	typeNamePart := typeName[dotIdx+1:]

	firstAlias, sizeAlias := utf8.DecodeRuneInString(alias)
	if !isASCIILetter(firstAlias) {
		return tagFaultAliasStartLetter
	}

	for _, r := range alias[sizeAlias:] {
		if !isWordChar(r) {
			return tagFaultAliasInvalidChars
		}
	}

	if parse.IsReserved(alias) {
		return tagFaultAliasReserved
	}

	return typeNameFault(typeNamePart)
}

func isUpperASCII(r rune) bool {
	return r >= 'A' && r <= 'Z'
}

func isASCIILetter(r rune) bool {
	return (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z')
}

func isASCIIDigit(r rune) bool {
	return r >= '0' && r <= '9'
}

func isWordChar(r rune) bool {
	return isASCIILetter(r) || isASCIIDigit(r) || r == '_'
}
