package format

import (
	"slices"
	"strings"
)

func collapseBlankLines(ls []line) []line {
	if len(ls) == 0 {
		return ls
	}

	var result []line

	for i, ln := range ls {
		if ln.class != lineBlank {
			result = append(result, ln)
			continue
		}

		if len(result) == 0 {
			continue
		}

		if resultEndsWithBlank(result) {
			continue
		}

		if prevNonBlankEndsWithBrace(result) {
			continue
		}

		if nextNonBlankStartsWithCloseBrace(ls, i) {
			continue
		}

		result = append(result, blankLine())
	}

	result = ensureBlankAfterSchema(result)
	result = ensureBlankAfterLastImport(result)
	return result
}

func resultEndsWithBlank(result []line) bool {
	return len(result) > 0 && result[len(result)-1].class == lineBlank
}

// prevNonBlankEndsWithBrace reports whether the previous non-blank line's code ends with '{'. A comment line
// answers false, so a blank line after it is kept.
func prevNonBlankEndsWithBrace(result []line) bool {
	for _, ln := range slices.Backward(result) {
		if ln.class == lineBlank {
			continue
		}
		return strings.HasSuffix(ln.trimmedCode(), "{")
	}
	return false
}

func nextNonBlankStartsWithCloseBrace(ls []line, startIdx int) bool {
	for _, ln := range ls[startIdx+1:] {
		if ln.class == lineBlank {
			continue
		}
		return strings.HasPrefix(ln.trimmedCode(), "}")
	}
	return false
}

func ensureBlankAfterSchema(ls []line) []line {
	for i, ln := range ls {
		if ln.class != lineContent {
			continue
		}
		if !ln.declaresWith("schema") {
			continue
		}
		if i+1 < len(ls) && ls[i+1].class != lineBlank {
			return slices.Insert(slices.Clone(ls), i+1, blankLine())
		}
		break
	}
	return ls
}

func ensureBlankAfterLastImport(ls []line) []line {
	lastImportIdx := -1
	for i, ln := range ls {
		if ln.class != lineContent {
			continue
		}
		if ln.declaresWith("import") {
			lastImportIdx = i
		}
	}
	if lastImportIdx < 0 {
		return ls
	}
	if lastImportIdx+1 < len(ls) && ls[lastImportIdx+1].class != lineBlank {
		return slices.Insert(slices.Clone(ls), lastImportIdx+1, blankLine())
	}
	return ls
}
