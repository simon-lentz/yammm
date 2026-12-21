package source_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/source"
	"github.com/simon-lentz/yammm/location"
)

func TestCheckImportPath(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ path, msg string }{
		{"b", ""},
		{"sub/b.yammm", ""},
		{"./b", ""},
		{"../b", ""},
		{"./a/../b", ""},
		{"..b", ""},
		{"b.", ""},
		{"my schema", ""},
		{"\u65e5\u672c", ""},
		{"COM0", ""},
		{"COM10", ""},
		{"LPT", ""},
		{"console", ""},
		{"con$", ""},
		{`a\b`, "holds no backslash"},
		{`C:\x`, "holds no backslash"},
		{"a\x01b", "holds no control character"},
		{"a\x7fb", "holds no control character"},
		{"a:b", "which Windows refuses in a file name"},
		{"a*b", "which Windows refuses in a file name"},
		{"a?b", "which Windows refuses in a file name"},
		{`a"b`, "which Windows refuses in a file name"},
		{"a<b", "which Windows refuses in a file name"},
		{"a>b", "which Windows refuses in a file name"},
		{"a|b", "which Windows refuses in a file name"},
		{"", "ends in none"},
		{"sub/", "ends in none"},
		{".", "ends in none"},
		{"..", "ends in none"},
		{"a/..", "ends in none"},
		{"a/.", "ends in none"},
		{"x/a./y", `which Windows drops from a file name: "a."`},
		{"x/a /y", `which Windows drops from a file name: "a "`},
		{"con", `whatever follows its first ".": "con.yammm"`},
		{"lib/NUL.txt", `whatever follows its first ".": "NUL.txt.yammm"`},
		{"a/aux .b", `whatever follows its first ".": "aux .b.yammm"`},
		{"lpt9", `whatever follows its first ".": "lpt9.yammm"`},
		{"COM\u00b9", `whatever follows its first ".": "COM¹.yammm"`},
		{"CONIN$/x", `whatever follows its first ".": "CONIN$"`},
		{"conout$", `whatever follows its first ".": "conout$.yammm"`},
	} {
		t.Run(tc.path, func(t *testing.T) {
			t.Parallel()
			err := source.CheckImportPath(tc.path)
			if tc.msg == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.msg)
		})
	}
}

func TestSyntheticImportKey(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ importer, path, want string }{
		{"m.yammm", "b", "b.yammm"},
		{"sub/m.yammm", "b", "b.yammm"},
		{"sub/m.yammm", "./b", "sub/b.yammm"},
		{"sub/m.yammm", "../b.yammm", "b.yammm"},
		{"sub/m.yammm", "x/../b", "b.yammm"},
		{"./sub//m.yammm", "./b", "sub/b.yammm"},
		{"cafe\u0301/m.yammm", "./b", "caf\u00e9/b.yammm"},
		{"../m.yammm", "b", "b.yammm"},
	} {
		t.Run(tc.importer+" imports "+tc.path, func(t *testing.T) {
			t.Parallel()
			got, err := source.SyntheticImportKey(tc.importer, tc.path)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}

	type refusal struct {
		importer, path, msg string
		is                  error
	}
	refusals := []refusal{
		{"m.yammm", "../b", `resolves to "../b.yammm"`, source.ErrKeyAboveRoot},
		{"../m.yammm", "./b", `resolves to "../b.yammm"`, source.ErrKeyAboveRoot},
		{"sub/m.yammm", "../../b", `resolves to "../b.yammm"`, source.ErrKeyAboveRoot},
		{"/abs.yammm", "b", "importer: ", location.ErrAbsolutePathSourceID},
		{`sub\m.yammm`, "b", "importer: ", nil},
		{"m.yammm", "a\u202eb", `import "a\u202eb": `, location.ErrUnprintableSourceID},
		{"m.yammm", `a\b`, "holds no backslash", nil},
	}
	for importer, paths := range map[string][]string{
		"m.yammm":     {"sub/b/", "sub/b//", "sub/b.yammm/", "./sub/b/", "/"},
		"sub/m.yammm": {"", "./", "../", ".", "..", "./a/..", "/", "//"},
	} {
		for _, path := range paths {
			refusals = append(refusals, refusal{importer, path, "ends in none", nil})
		}
	}
	for _, tc := range refusals {
		t.Run(tc.importer+" refuses "+tc.path, func(t *testing.T) {
			t.Parallel()
			_, err := source.SyntheticImportKey(tc.importer, tc.path)
			require.ErrorContains(t, err, tc.msg)
			if tc.is != nil {
				require.ErrorIs(t, err, tc.is)
			}
		})
	}
}

// A key that only cleaning or NFC makes absolute leaves the root too.
func TestKeyLeavesRoot_JudgesTheNormalizedKey(t *testing.T) {
	t.Parallel()
	for key, want := range map[string]bool{
		"dep.yammm":         false,
		"a/../dep.yammm":    false,
		"..x/dep.yammm":     false,
		"../dep.yammm":      true,
		"a/../../dep.yammm": true,
		"/dep.yammm":        true,
		"//dep.yammm":       true,
		"C:/dep.yammm":      true,
		"./C:/dep.yammm":    true,
		"\u212a:/dep.yammm": true,
		"a/C:/dep.yammm":    false,
		"..":                true,
		"a/../..":           true,
		"/dep\x7f.yammm":    true,
		"/de\u200bp.yammm":  true,
		"C:/de\x00p.yammm":  true,
		"/dep\xff.yammm":    true,
		"dep\x01.yammm":     false,
	} {
		assert.Equal(t, want, source.KeyLeavesRoot(key), "KeyLeavesRoot(%q)", key)
	}
}
