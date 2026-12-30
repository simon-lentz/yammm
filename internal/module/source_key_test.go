package module_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/module"
	"github.com/simon-lentz/yammm/location"
)

// absoluteStartText is how the refusal of an absolute-looking name ends.
const absoluteStartText = "; it starts as a file-backed source's path does: with a slash, two backslashes, or a drive letter, a colon and a separator"

func TestNormalizeSyntheticKey(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		key, want string
	}{
		{"main.yammm", "main.yammm"},
		{"a/b/x.yammm", "a/b/x.yammm"},
		{"./main.yammm", "main.yammm"},
		{"a//b/./x.yammm", "a/b/x.yammm"},
		{"a/../main.yammm", "main.yammm"},
		{"../main.yammm", "../main.yammm"},
		{"a/../../x.yammm", "../x.yammm"},
		{"cafe\u0301/x.yammm", "caf\u00e9/x.yammm"},
		{"C:app/x.yammm", "C:app/x.yammm"},
		{"../C:/x.yammm", "../C:/x.yammm"},
		{"sub/C:/x.yammm", "sub/C:/x.yammm"},
		{"my schema.yammm", "my schema.yammm"},
		{"caf\u00e9/r\u00e9sum\u00e9.yammm", "caf\u00e9/r\u00e9sum\u00e9.yammm"},
		{"\u65e5\u672c.yammm", "\u65e5\u672c.yammm"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			t.Parallel()
			got, err := module.NormalizeSyntheticKey(tc.key)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
			again, err := module.NormalizeSyntheticKey(got)
			require.NoError(t, err)
			assert.Equal(t, got, again, "a normalized key is a fixed point")
		})
	}

	for _, tc := range []struct {
		key, msg string
		is       error
	}{
		{`a\b.yammm`, "holds a backslash", nil},
		{`sub\main.yammm`, "holds a backslash", nil},
		{`..\x.yammm`, "holds a backslash", nil},
		{"/abs/main.yammm", "must be relative to the synthetic root", location.ErrAbsolutePathSourceID},
		{"/abs.yammm", "must be relative to the synthetic root", location.ErrAbsolutePathSourceID},
		{"C:/main.yammm", "must be relative to the synthetic root", location.ErrAbsolutePathSourceID},
		{`C:\main.yammm`, "must be relative to the synthetic root", location.ErrAbsolutePathSourceID},
		{`\\srv\share\x.yammm`, "must be relative to the synthetic root", location.ErrAbsolutePathSourceID},
		{"a\xffb.yammm", `source key "a\xffb.yammm": location: path is not valid UTF-8`, location.ErrInvalidUTF8Path},
		{"", "resolves to the synthetic root itself", module.ErrDirectoryKey},
		{".", "resolves to the synthetic root itself", module.ErrDirectoryKey},
		{"a/..", "resolves to the synthetic root itself", module.ErrDirectoryKey},
		{"..", "names a directory above the synthetic root", module.ErrDirectoryKey},
		{"sub/main.yammm/", "so it names a directory, not a file", module.ErrDirectoryKey},
		{"sub/main.yammm/.", "so it names a directory, not a file", module.ErrDirectoryKey},
		{"main.yammm//", "so it names a directory, not a file", module.ErrDirectoryKey},
		{"sub/x/..", "so it names a directory, not a file", module.ErrDirectoryKey},
		{"../..", "names a directory above the synthetic root", module.ErrDirectoryKey},
		{"a/../..", "names a directory above the synthetic root", module.ErrDirectoryKey},
		{"../x/..", "names a directory above the synthetic root", module.ErrDirectoryKey},
		{"./C:/x.yammm", "once normalized", location.ErrAbsolutePathSourceID},
		{"a/../C:/x.yammm", "once normalized", location.ErrAbsolutePathSourceID},
		{"./c:/x.yammm", "once normalized", location.ErrAbsolutePathSourceID},
		{"\u212a:/x.yammm", "once normalized", location.ErrAbsolutePathSourceID},
	} {
		t.Run(tc.key, func(t *testing.T) {
			t.Parallel()
			_, err := module.NormalizeSyntheticKey(tc.key)
			require.ErrorContains(t, err, tc.msg)
			if tc.is != nil {
				require.ErrorIs(t, err, tc.is)
			}
			// A scheme is no remedy: a relative key holding one is joined under the root, and an absolute one
			// is still refused.
			if errors.Is(err, location.ErrAbsolutePathSourceID) {
				assert.True(t, strings.HasSuffix(err.Error(), absoluteStartText), err.Error())
				assert.NotContains(t, err.Error(), "scheme")
			}
		})
	}
}

func TestNormalizeSyntheticKey_RefusesACharacterThatDoesNotPrint(t *testing.T) {
	t.Parallel()
	for _, key := range []string{"a\x00b.yammm", "a\nb.yammm", "a\tb.yammm", "a\x7fb.yammm", "a\u202eb.yammm", "a\u2066b.yammm", "a\u200db.yammm", "a\ufeffb.yammm", "a\ue000b.yammm", "a\ufffeb.yammm"} {
		t.Run(key, func(t *testing.T) {
			t.Parallel()
			_, err := module.NormalizeSyntheticKey(key)
			require.ErrorIs(t, err, location.ErrUnprintableSourceID)
			assert.Contains(t, err.Error(), "U+")
			assert.NotContains(t, err.Error(), "must be relative")
		})
	}
}
