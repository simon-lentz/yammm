package parse

import "fmt"

// InvalidNumberMessage returns the diagnostic text for a literal the lexer classified as a malformed number,
// the same at every position that can hold one.
func InvalidNumberMessage(text string) string {
	return fmt.Sprintf(
		"malformed numeric literal %q: numeric literals are decimal "+
			"(hexadecimal and suffixed forms are not supported)", text,
	)
}
