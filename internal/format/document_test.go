package format_test

import "testing"

func TestSource_NormalizesTheText(t *testing.T) {
	t.Parallel()
	const canonical = typeHead + "\tname String required\n}\n"
	checkLayouts(t, []layout{
		kept("a canonical file", canonical),
		{"blanks that end a line", "schema \"s\"   \n\ntype T {   \n\tname String required \t\n}\n", canonical},
		{"blanks that end a comment and an expression's line", typeHead + "\t// c \t\n\t! \"m\" a > 0 && \t\n\t\tb > 0\n}\n", typeHead + "\t// c\n\t! \"m\" a > 0 &&\n\t\tb > 0\n}\n"},
		{"blank lines that end the file", canonical + "\n\n\n", canonical},
		{"no newline at the end", "schema \"s\"\n\ntype T {\n\tname String required\n}", canonical},
		{"CRLF", "schema \"s\"\r\n\r\ntype T {\r\n\tname String required\r\n}\r\n", canonical},
		{"a lone CR", "schema \"s\"\r\rtype T {\r\tname String required\r}\r", canonical},
		{"a byte order mark before a canonical file", "\uFEFF" + canonical, canonical},
		{"a byte order mark before another", "\uFEFFschema \"s\"\ntype   T   {\nname    String    required\n}\n", canonical},
		{
			"spaces that indent an expression's later line",
			typeHead + "\t! \"m\" a > 0 &&\n      b > 0\n}\n",
			typeHead + "\t! \"m\" a > 0 &&\n\t  b > 0\n}\n",
		},
	})
}
