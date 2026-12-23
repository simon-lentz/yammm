package format

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The phases never break the postcondition, so each row passes the output of a phase that does.
func TestTokenStream_RefusesAnOutputThatDoesNotPreserveTheSource(t *testing.T) {
	t.Parallel()
	const src = "schema \"s\"\n\n/*\na\n\nb\n*/\ntype T {\n\tid String primary // note\n\tv Enum[\"a\", \"b\"]\n\t--> R (one) T\n\t! \"m\" $self.id != \"\"&&$self.v != \"a\"\n}\n"
	for _, tt := range []struct{ name, old, put, want string }{
		{"a variable split over lines", "$self.v", "$\n\tself.v", "token 31: source VARIABLE \"$self\", output DOLLAR \"$\""},
		{"an Enum's value dropped", "\"a\", \"b\"", "\"b\"", "token 13: source STRING \"\\\"a\\\"\", output STRING \"\\\"b\\\"\""},
		{"a literal changed", "\"b\"]", "\"B\"]", "token 15: source STRING \"\\\"b\\\"\", output STRING \"\\\"B\\\"\""},
		{"a line comment changed", "// note", "// note,", "token 9: source SL_COMMENT \"// note\", output SL_COMMENT \"// note,\""},
		{"code inside a comment", "note\n\tv", "note v", "token 9: source SL_COMMENT \"// note\", output SL_COMMENT \"// note v Enum[\\\"a\\\", \\\"b\\\"]\""},
		{"a documentation line indented", "\nb\n", "\n  b\n", "token 2: source DOC_COMMENT \"/*\\na\\n\\nb\\n*/\", output DOC_COMMENT \"/*\\na\\n\\n  b\\n*/\""},
		{"a documentation's blank line dropped", "a\n\nb", "a\nb", "token 2: source DOC_COMMENT \"/*\\na\\n\\nb\\n*/\", output DOC_COMMENT \"/*\\na\\nb\\n*/\""},
		{"a line before a documentation dropped", "/*\na", "/*a", "token 2: source DOC_COMMENT \"/*\\na\\n\\nb\\n*/\", output DOC_COMMENT \"/*a\\n\\nb\\n*/\""},
		{"a comma before a parenthesis", "(one)", "(one,)", "token 21: source RPAR \")\", output COMMA \",\""},
		{"the end dropped", "\n}\n", "\n", "source has 37 significant tokens, output 36"},
		{"the end replaced by a comma", "\n}\n", "\n,", "token 36: source RBRACE \"}\", output COMMA \",\""},
		{"a type added", "\n}\n", "\n}\ntype U {\n}\n", "source has 37 significant tokens, output 41"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			require.Contains(t, src, tt.old)
			out, err := tokenStream(src, func([]line) (string, error) { return strings.Replace(src, tt.old, tt.put, 1), nil })
			assert.Empty(t, out)
			require.ErrorIs(t, err, ErrNotPreserved)
			assert.EqualError(t, err, ErrNotPreserved.Error()+": "+tt.want)
		})
	}

	// The comment's column is compared before its tokens are.
	_, err := tokenStream("/* a\n b */\nschema \"s\"\n", func([]line) (string, error) { return "schema \"s\"\n", nil })
	require.ErrorIs(t, err, ErrNotPreserved)

	const owned = "schema \"s\"\n\n/*\n  a\n\n  b\n*/\ntype T {\n\tid   String primary   // note  \n\tv Enum[\n\t\t\"a\",\n\t\t\"b\",\n\t]\n\t--> R (one) T\n\t! \"m\" $self.id != \"\"&&$self.v != \"a\"\n}\n"
	out, err := tokenStream(src, func([]line) (string, error) { return owned, nil })
	require.NoError(t, err, "white space and a trailing comma are the formatter's")
	assert.Equal(t, owned, out)
}
