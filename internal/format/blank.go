package format

import (
	"slices"
	"strings"
)

func collapseBlankLines(ls []line) []line {
	var result []line

	for i, ln := range ls {
		if ln.class != lineBlank {
			result = append(result, ln)
			continue
		}

		if len(result) == 0 {
			continue
		}

		// A comment line has no code, so a blank line after one that ends in "{" is kept.
		if last := result[len(result)-1]; last.class == lineBlank || strings.HasSuffix(last.trimmedCode(), "{") {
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
		if !ln.lex.endsHeader {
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
		if ln.lex.endsImport {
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
