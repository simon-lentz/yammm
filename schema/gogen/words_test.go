package gogen_test

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/schema/gogen"
)

// An enum's value can hold any rune, so each name here is a value and is read back in its constant's name.
func TestMarshal_WritesTheWordsOfANameInUpperCamelCase(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		opts []gogen.Option
		rows [][2]string
	}{
		"words": {rows: [][2]string{
			{"blah", "Blah"},
			{"foo_bar_baz", "FooBarBaz"},
			{"St(range)___pCamelCase32_33Foo", "StRangePCamelCase32_33Foo"},
			{"ABC_number", "ABCNumber"},
			{"someXYZServer", "SomeXYZServer"},
			{"--", "X"},
		}},
		"numbers": {rows: [][2]string{
			{"foo123", "Foo123"},
			{"foo 1 2 bar", "Foo1_2Bar"},
			{"foo 0 0 bar", "Foo0_0Bar"},
			{"foo1bar2", "Foo1Bar2"},
			{"123", "X_123"},
			{"123name", "X_123Name"},
			{"9_lives", "X_9Lives"},
			{"0value", "X_0Value"},
			{"_42foo", "X_42Foo"},
		}},
		"runes past ASCII": {rows: [][2]string{
			{"åäö", "Åäö"},
			{"日本", "X日本"},
			{"x日語", "X日語"},
			{"ǅa", "Ǆa"},
			{"aǅ", "Aǅ"},
			{"ᾈa", "ᾈa"},
			{"٣foo", "X٣Foo"},
			{"a٣ ٤", "A٣_٤"},
			{"aⅧb", "AB"},
		}},
		"a name that is an exported identifier": {rows: [][2]string{
			{"FooBar", "FooBar"},
			{"UserID", "UserID"},
			{"HTTPServer", "HTTPServer"},
			{"Foo1_2Bar", "Foo1_2Bar"},
		}},
		"initialisms": {rows: [][2]string{
			{"id", "ID"},
			{"user_id", "UserID"},
			{"ownerId", "OwnerID"},
			{"idX", "IDX"},
			{"URLId", "URLID"},
			{"http_server", "HTTPServer"},
			{"idle", "Idle"},
			{"color", "Color"},
		}},
		"an initialism of the caller's": {opts: []gogen.Option{gogen.WithInitialisms("server")}, rows: [][2]string{
			{"someHTTPServer", "SomeHTTPSERVER"},
			{"servers", "Servers"},
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var values, constants []string
			for _, row := range tc.rows {
				values = append(values, strconv.Quote(row[0]))
				constants = append(constants, fmt.Sprintf("const E%s E = %q", row[1], row[0]))
			}
			s := loadString(t, "schema \"s\"\n\ntype E = Enum["+strings.Join(values, ", ")+"]\n\ntype T {\n\tid String primary\n}\n")
			want := "type E string\n" + strings.Join(constants, "\n") + "\ntype T struct{ ID string \"id\" }"
			assertOutline(t, s, want, tc.opts...)
		})
	}
}
