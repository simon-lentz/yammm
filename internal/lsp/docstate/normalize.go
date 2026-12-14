package docstate

import "strings"

var lineEndingReplacer = strings.NewReplacer("\r\n", "\n", "\r", "\n")

// NormalizeLineEndings converts CRLF and CR line endings to LF. Byte offsets are computed on the normalized
// text.
func NormalizeLineEndings(text string) string {
	return lineEndingReplacer.Replace(text)
}
