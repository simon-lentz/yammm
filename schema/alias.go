package schema

import (
	"strings"
)

func deriveAliasFromPath(path string) string {
	lastSlash := strings.LastIndex(path, "/")
	segment := path
	if lastSlash >= 0 {
		segment = path[lastSlash+1:]
	}

	segment = strings.TrimSuffix(segment, ".yammm")

	var sanitized strings.Builder
	for _, r := range segment {
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			sanitized.WriteRune(r)
		} else {
			sanitized.WriteRune('_')
		}
	}
	segment = sanitized.String()

	if len(segment) == 0 {
		return "n"
	}
	// An identifier starts with a letter.
	first := segment[0]
	isLetter := (first >= 'a' && first <= 'z') || (first >= 'A' && first <= 'Z')
	if !isLetter {
		segment = "n" + segment
	}

	return segment
}
