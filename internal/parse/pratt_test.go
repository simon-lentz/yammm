package parse_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/parse"
)

func TestIsReserved(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected bool
	}{
		{name: "schema", input: "schema", expected: true},
		{name: "import", input: "import", expected: true},
		{name: "as", input: "as", expected: true},
		{name: "type", input: "type", expected: true},
		{name: "datatype", input: "datatype", expected: true},
		{name: "required", input: "required", expected: true},
		{name: "primary", input: "primary", expected: true},
		{name: "extends", input: "extends", expected: true},
		{name: "includes", input: "includes", expected: true},
		{name: "abstract", input: "abstract", expected: true},
		{name: "part", input: "part", expected: true},
		{name: "one", input: "one", expected: true},
		{name: "many", input: "many", expected: true},
		{name: "in", input: "in", expected: true},

		{name: "Integer", input: "Integer", expected: true},
		{name: "Float", input: "Float", expected: true},
		{name: "Boolean", input: "Boolean", expected: true},
		{name: "String", input: "String", expected: true},
		{name: "Enum", input: "Enum", expected: true},
		{name: "Pattern", input: "Pattern", expected: true},
		{name: "Timestamp", input: "Timestamp", expected: true},
		{name: "Date", input: "Date", expected: true},
		{name: "UUID", input: "UUID", expected: true},
		{name: "Vector", input: "Vector", expected: true},

		{name: "true", input: "true", expected: true},
		{name: "false", input: "false", expected: true},

		{name: "nil", input: "nil", expected: true},

		{name: "parts", input: "parts", expected: false},
		{name: "User", input: "User", expected: false},
		{name: "my_alias", input: "my_alias", expected: false},
		{name: "Schema", input: "Schema", expected: false},
		{name: "TYPE", input: "TYPE", expected: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := parse.IsReserved(tt.input)
			assert.Equal(t, tt.expected, result, "IsReserved(%q)", tt.input)
		})
	}
}

func TestIsIdentifier(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected bool
	}{
		{name: "lowercase", input: "parts", expected: true},
		{name: "uppercase", input: "PARTS", expected: true},
		{name: "mixed case", input: "MyAlias", expected: true},
		{name: "with underscore", input: "my_alias", expected: true},
		{name: "with digits", input: "parts2", expected: true},
		{name: "single letter", input: "a", expected: true},
		{name: "single uppercase", input: "A", expected: true},
		{name: "each range end after the first letter", input: "Az09", expected: true},
		{name: "a lower-case z first", input: "zone", expected: true},
		{name: "an upper-case Z first", input: "Zone", expected: true},

		{name: "starts with digit", input: "2parts", expected: false},
		{name: "starts with underscore", input: "_parts", expected: false},
		{name: "contains hyphen", input: "my-alias", expected: false},
		{name: "contains dot", input: "my.alias", expected: false},
		{name: "empty string", input: "", expected: false},
		{name: "contains space", input: "my alias", expected: false},
		{name: "contains special char", input: "my@alias", expected: false},
		{name: "the character after Z", input: "A[", expected: false},
		{name: "the character after 9", input: "a:", expected: false},
		{name: "the character before a", input: "a`", expected: false},
		{name: "the character after z first", input: "{a", expected: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := parse.IsIdentifier(tt.input)
			assert.Equal(t, tt.expected, result, "IsIdentifier(%q)", tt.input)
		})
	}
}
