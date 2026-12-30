package jsondata_test

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/jsondata"
)

const (
	emptyTag          = "empty type tag"
	mustStartUpper    = "type name must start with uppercase letter"
	invalidChars      = "type name contains invalid characters"
	leadingDot        = "leading dot in qualified name"
	trailingDot       = "trailing dot in qualified name"
	multipleDots      = "multiple dots in qualified name"
	reservedDatatype  = "reserved datatype keyword"
	aliasInvalidChars = "alias contains invalid characters"
	aliasStartLetter  = "alias must start with letter"
	aliasReserved     = "alias is a reserved keyword"
)

// tagFault returns the reason Parse gives for refusing tag as a type name, or "" when it reads the tag.
func tagFault(t *testing.T, tag string) string {
	t.Helper()
	key, err := json.Marshal(tag)
	require.NoError(t, err)
	_, result := parseDoc(t, "{"+string(key)+": []}")
	issues := slices.Collect(result.Issues())
	if len(issues) == 0 {
		return ""
	}
	require.Len(t, issues, 1, describe(result))
	require.Equal(t, jsondata.E_INVALID_TYPE_TAG, issues[0].Code(), issues[0].Message())
	for _, d := range issues[0].Details() {
		if d.Key == diagnostic.DetailKeyDetail {
			return d.Value
		}
	}
	require.Fail(t, "the refusal states no reason", issues[0].Message())
	return ""
}

func TestParse_RefusesATypeNameTheGrammarRefuses(t *testing.T) {
	t.Parallel()
	for tag, want := range map[string]string{
		"Person": "", "My_Type": "", "Type123": "", "X": "", "MyComplexType_V2": "", "Zz09_Aa": "", "Az": "", "AZ": "",
		// A lowercase keyword's capitalized spelling is an ordinary name.
		"Type": "", "Schema": "",

		"":        emptyTag,
		"person":  mustStartUpper,
		"123Type": mustStartUpper,
		"_Type":   mustStartUpper,
		"Ütf8":    mustStartUpper,
		"My-Type": invalidChars,
		"My Type": invalidChars,
		"AÜ":      invalidChars,
		"A-":      invalidChars,
		"Ty-":     invalidChars,

		// Each boundary of the character classes.
		"@x": mustStartUpper, "[x": mustStartUpper,
		"A@": invalidChars, "A[": invalidChars, "A`": invalidChars, "A{": invalidChars, "A/": invalidChars, "A:": invalidChars,

		"Integer": reservedDatatype, "Float": reservedDatatype, "Boolean": reservedDatatype, "String": reservedDatatype,
		"Enum": reservedDatatype, "Pattern": reservedDatatype, "Timestamp": reservedDatatype, "Date": reservedDatatype,
		"UUID": reservedDatatype, "Vector": reservedDatatype, "List": reservedDatatype,

		"common.Entity": "", "Common.Entity": "", "my_module.MyType": "", "c.Type": "", "my_mod.My_Type": "",
		"az09_.Zz09_A": "", "mod2.Person": "", "common.Entity2": "",

		".Entity": leadingDot, ".": leadingDot,
		"common.": trailingDot,
		"a.b.c":   multipleDots, "a.b.C": multipleDots, "a..b": multipleDots, "a.b.": multipleDots,

		"123.Type":    aliasStartLetter,
		"_mod.Type":   aliasStartLetter,
		"my-mod.Type": aliasInvalidChars,
		"a-b.T":       aliasInvalidChars,
		"ab-.T":       aliasInvalidChars,

		// The alias half admits either case, so it refuses the whole vocabulary.
		"type.Person": aliasReserved, "true.Person": aliasReserved, "Integer.Person": aliasReserved, "List.Person": aliasReserved,
		// Both halves are defective, and the alias is the one reported.
		"type.entity": aliasReserved, "_mod.type": aliasStartLetter, "my-mod.type": aliasInvalidChars,

		"common.entity":  mustStartUpper,
		"common.123Type": mustStartUpper,
		"common.My-Type": invalidChars,
		"alias.Integer":  reservedDatatype, "alias.String": reservedDatatype, "common.UUID": reservedDatatype, "common.List": reservedDatatype,
	} {
		t.Run(tag, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, want, tagFault(t, tag))
		})
	}
}

// internal/parse holds the names file equal to the grammar's vocabulary. A lowercase name is refused before any
// vocabulary is read.
func TestParse_RefusesEveryReservedSpelling(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("../parse/testdata/reserved_words.txt")
	require.NoError(t, err)
	words := strings.Fields(string(data))
	require.NotEmpty(t, words)
	for _, kw := range words {
		t.Run(kw, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, aliasReserved, tagFault(t, kw+".Person"))
			want := mustStartUpper
			if 'A' <= kw[0] && kw[0] <= 'Z' {
				want = reservedDatatype
			}
			assert.Equal(t, want, tagFault(t, kw))
			assert.Equal(t, want, tagFault(t, "mod."+kw))
		})
	}
}

func TestParse_ARefusedTypeNameStatesTheReason(t *testing.T) {
	t.Parallel()
	_, result := parseDoc(t, `{"person": []}`)
	issues := slices.Collect(result.Errors())
	require.Len(t, issues, 1)
	issue := issues[0]
	require.Equal(t, jsondata.E_INVALID_TYPE_TAG, issue.Code(), issue.Message())
	assert.Equal(t, `invalid type name "person": `+mustStartUpper, issue.Message())
	assert.Equal(t, []diagnostic.Detail{{Key: diagnostic.DetailKeyGot, Value: "person"}, {Key: diagnostic.DetailKeyDetail, Value: mustStartUpper}}, issue.Details())
}

func TestParse_ReadsOnPastARefusedTypeName(t *testing.T) {
	t.Parallel()
	parsed, result := parseDoc(t, `{"person": [{"name": "Alice"}], "Person": [{"name": "Bob"}]}`)
	assert.Equal(t, 1, result.Len(), describe(result))
	assert.Len(t, parsed, 1)
	assert.Len(t, parsed["Person"].Elements, 1)
}
