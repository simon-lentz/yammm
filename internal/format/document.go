package format

import "strings"

func finalizeFormattedText(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " \t")
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n") + "\n"
}

// normalizeIndentation rewrites blanks, spaces and tabs, as tabs and then spaces, four columns to a tab.
func normalizeIndentation(blanks string) string {
	return indentation(len(blanks) + 3*strings.Count(blanks, "\t"))
}

// indentation returns the blanks that reach column n: tabs, four columns each, and then spaces.
func indentation(n int) string {
	return strings.Repeat("\t", n/4) + strings.Repeat(" ", n%4)
}
