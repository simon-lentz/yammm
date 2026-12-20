package path_test

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/instance/path"
)

func TestPath_AppendsASegmentToTheTextItHolds(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		got  path.Path
		want string
	}{
		{path.Root, "$"},
		{"", ""},
		{"$[ 0 ]", "$[ 0 ]"},
		{path.Root.Index(0).Index(1000000), "$[0][1000000]"},
		{path.Root.Key("data").Key("users").Index(0).Key("profile"), "$.data.users[0].profile"},
		{path.Path(`$["a"]`).Key("b"), `$["a"].b`},
		{path.Path("").Key("b"), ".b"},
	} {
		assert.Equal(t, row.want, row.got.String())
	}
	assert.PanicsWithValue(t, "path.Path.Index: negative index -1; the grammar spells none", func() { path.Root.Index(-1) })
}

func TestPath_SpellsAKey(t *testing.T) {
	t.Parallel()
	for key, want := range map[string]string{
		"name":                   ".name",
		"_private":               "._private",
		"firstName1":             ".firstName1",
		"1st":                    `["1st"]`,
		"":                       `[""]`,
		"a.b":                    `["a.b"]`,
		"my-key":                 `["my-key"]`,
		"with spaces":            `["with spaces"]`,
		"日本語":                    `["日本語"]`,
		`say "hello"`:            `["say \"hello\""]`,
		`path\to`:                `["path\\to"]`,
		"\n\r\t\b\f":             `["\n\r\t\b\f"]`,
		"\x00\x1f":               `["\u0000\u001f"]`,
		"a\xffb":                 `["a�b"]`,
		strings.Repeat("a", 999): "." + strings.Repeat("a", 999),
	} {
		assert.Equal(t, "$"+want, path.Root.Key(key).String())
	}
}

var identifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// A key stands as it is when it is an identifier, and as a JSON string of it otherwise.
func FuzzPath_Key(f *testing.F) {
	for _, key := range []string{"name", "", "1st", "name\n", "with \"quotes\" and \\", "\xffkey", "\x01\x7f", "🎉"} {
		f.Add(key)
	}
	f.Fuzz(func(t *testing.T, key string) {
		text, _ := strings.CutPrefix(path.Root.Key(key).String(), "$")
		if identifier.MatchString(key) {
			require.Equal(t, "."+key, text)
			return
		}
		var keys []string
		require.NoError(t, json.Unmarshal([]byte(text), &keys), text)
		// A conversion to runes writes each byte of invalid UTF-8 as U+FFFD.
		require.Equal(t, []string{string([]rune(key))}, keys, text)
	})
}
