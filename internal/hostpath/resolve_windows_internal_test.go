//go:build windows

package hostpath

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// No test can make a volume with no drive letter, whose final path keeps its prefix.
func TestDropExtendedPrefix_WritesTheFormEveryAPIReads(t *testing.T) {
	t.Parallel()
	for _, row := range []struct{ name, in, want string }{
		{"a drive path", `\\?\C:\Users\x`, `C:\Users\x`},
		{"a drive root", `\\?\C:\`, `C:\`},
		{"a UNC path", `\\?\UNC\host\share\x`, `\\host\share\x`},
		{"a volume GUID path", `\\?\Volume{0f7e0a5b-0000-0000-0000-500600000000}\x`, `\\?\Volume{0f7e0a5b-0000-0000-0000-500600000000}\x`},
		{"a path with no prefix", `C:\x`, `C:\x`},
	} {
		assert.Equal(t, row.want, dropExtendedPrefix(row.in), row.name)
	}
}

// A device form and a relative path name no file a test can compare an answer with.
func TestLookupName_KeepsEveryPrefixedForm(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ in, want string }{
		{`C:\x\y`, `\\?\C:\x\y`},
		{`C:\x\..\y`, `\\?\C:\y`},
		{`\\host\share\x`, `\\?\UNC\host\share\x`},
		{`\\?\C:\x`, `\\?\C:\x`},
		{`//?/C:/x`, `//?/C:/x`},
		{`\??\C:\x`, `\??\C:\x`},
		{`\\.\pipe\p`, `\\.\pipe\p`},
		{`//./pipe/p`, `//./pipe/p`},
		{`x\y`, `x\y`},
	} {
		assert.Equal(t, tc.want, lookupName(tc.in), tc.in)
	}
}
