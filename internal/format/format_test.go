package format

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

func TestSource_NoChanges(t *testing.T) {
	t.Parallel()

	input := `schema "test"

type Person {
	name String required
}
`
	tsResult, err := formatText(input)
	require.NoError(t, err, "Source returned error")
	assert.Equal(t, input, tsResult, "Source: expected no changes")
}

func TestSource_TrailingWhitespace(t *testing.T) {
	t.Parallel()

	input := "schema \"test\"   \n\ntype Person {   \n\tname String required   \n}\n"
	expected := "schema \"test\"\n\ntype Person {\n\tname String required\n}\n"

	tsResult, err := formatText(input)
	require.NoError(t, err, "Source returned error")
	assert.Equal(t, expected, tsResult, "formatText()")
}

func TestSource_NormalizeCRLF(t *testing.T) {
	t.Parallel()

	input := "schema \"test\"\r\n\r\ntype Person {\r\n\tname String\r\n}\r\n"
	expected := "schema \"test\"\n\ntype Person {\n\tname String\n}\n"

	tsResult, err := formatText(input)
	require.NoError(t, err, "Source returned error")
	assert.Equal(t, expected, tsResult, "formatText()")
}

func TestSource_NormalizeCR(t *testing.T) {
	t.Parallel()

	input := "schema \"test\"\r\rtype Person {\r\tname String\r}\r"
	expected := "schema \"test\"\n\ntype Person {\n\tname String\n}\n"

	tsResult, err := formatText(input)
	require.NoError(t, err, "Source returned error")
	assert.Equal(t, expected, tsResult, "formatText()")
}

func TestSource_RemoveTrailingBlankLines(t *testing.T) {
	t.Parallel()

	input := "schema \"test\"\n\ntype Person {\n\tname String\n}\n\n\n\n"
	expected := "schema \"test\"\n\ntype Person {\n\tname String\n}\n"

	tsResult, err := formatText(input)
	require.NoError(t, err, "Source returned error")
	assert.Equal(t, expected, tsResult, "formatText()")
}

func TestSource_EnsureTrailingNewline(t *testing.T) {
	t.Parallel()

	input := "schema \"test\"\n\ntype Person {\n\tname String\n}"
	expected := "schema \"test\"\n\ntype Person {\n\tname String\n}\n"

	tsResult, err := formatText(input)
	require.NoError(t, err, "Source returned error")
	assert.Equal(t, expected, tsResult, "formatText()")
}

func TestSource_PreservesComments(t *testing.T) {
	t.Parallel()

	input := `schema "test"

// This is a type
type Person {
	name String // inline comment
}
`
	tsResult, err := formatText(input)
	require.NoError(t, err, "Source returned error")
	assert.Equal(t, input, tsResult, "Source: comments should be preserved")
}

func TestSource_IdempotentInline(t *testing.T) {
	t.Parallel()

	input := `schema "test"


type Person {
	name String

	age Integer
}


`

	tsFirst, err := formatText(input)
	require.NoError(t, err, "Source first pass returned error")
	tsSecond, err := formatText(tsFirst)
	require.NoError(t, err, "Source second pass returned error")
	assert.Equal(t, tsFirst, tsSecond, "Source should be idempotent")
}

func TestSource_GoldenFile(t *testing.T) {
	t.Parallel()

	unformatted, err := os.ReadFile("testdata/golden/unformatted.yammm")
	require.NoError(t, err, "failed to read unformatted fixture")
	golden, err := os.ReadFile("testdata/golden/formatted.yammm.golden")
	require.NoError(t, err, "failed to read golden fixture")

	result, err := formatText(string(unformatted))
	require.NoError(t, err, "Source returned error")
	assert.Equal(t, string(golden), result, "formatText(unformatted) != golden")
}

func TestSource_GoldenIdempotent(t *testing.T) {
	t.Parallel()

	golden, err := os.ReadFile("testdata/golden/formatted.yammm.golden")
	require.NoError(t, err, "failed to read golden fixture")

	result, err := formatText(string(golden))
	require.NoError(t, err, "Source returned error")
	assert.Equal(t, string(golden), result, "formatText(golden) != golden")
}

func TestSource_InvalidInputReturnsError(t *testing.T) {
	t.Parallel()

	input := `schema "test"

type Person {
	name String
`

	_, err := formatText(input)
	require.Error(t, err, "expected Source to return error for malformed input")
}

func TestSource_ListAngleBracketSpacing(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name: "basic list",
			input: `schema "test"

type T {
	tags List <String>
}
`,
			expected: `schema "test"

type T {
	tags List<String>
}
`,
		},
		{
			name: "list with element constraint",
			input: `schema "test"

type T {
	tags List <String[_, 6]>
}
`,
			expected: `schema "test"

type T {
	tags List<String[_, 6]>
}
`,
		},
		{
			name: "list with bounds",
			input: `schema "test"

type T {
	tags List <String> [1, 5]
}
`,
			expected: `schema "test"

type T {
	tags List<String>[1, 5]
}
`,
		},
		{
			name: "nested list",
			input: `schema "test"

type T {
	matrix List <List <Integer>>
}
`,
			expected: `schema "test"

type T {
	matrix List<List<Integer>>
}
`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			result, err := formatText(tt.input)
			require.NoError(t, err, "Source returned error")
			assert.Equal(t, tt.expected, result, "formatText()")
		})
	}
}

func TestNormalizeIndentation_NoLeading(t *testing.T) {
	t.Parallel()

	input := "name String"
	result := normalizeIndentation(input)

	assert.Equal(t, input, result, "normalizeIndentation(%q)", input)
}

func TestNormalizeIndentation_Tabs(t *testing.T) {
	t.Parallel()

	input := "\tname String"
	result := normalizeIndentation(input)

	assert.Equal(t, input, result, "tabs should be preserved")
}

func TestNormalizeIndentation_SpacesToTabs(t *testing.T) {
	t.Parallel()

	input := "    name String"  // 4 spaces
	expected := "\tname String" // 1 tab

	result := normalizeIndentation(input)

	assert.Equal(t, expected, result, "normalizeIndentation(%q)", input)
}

func TestNormalizeIndentation_MixedSpaces(t *testing.T) {
	t.Parallel()

	input := "      name String"  // 6 spaces
	expected := "\t  name String" // 1 tab + 2 spaces

	result := normalizeIndentation(input)

	assert.Equal(t, expected, result, "normalizeIndentation(%q)", input)
}

func TestNormalizeIndentation_Empty(t *testing.T) {
	t.Parallel()

	input := ""
	result := normalizeIndentation(input)

	assert.Empty(t, result, "empty input should return empty")
}

func TestSource_MultibyteParseable(t *testing.T) {
	t.Parallel()

	input := `schema "cjk"

type JapaneseUser {
	id String primary
	name Enum["テスト", "日本語"]
}
`

	ctx := t.Context()

	tsResult, err := formatText(input)
	require.NoError(t, err, "Source returned error")
	s, diagResult := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadString(ctx, tsResult, "test", schema.WithWarnings(warn))
	})
	if diagtest.Err(diagResult) != nil {
		for issue := range diagResult.Issues() {
			t.Logf("issue: %v", issue)
		}
		assert.Fail(t, "Source: formatted multibyte content should be parseable without errors")
	}
	if !s.IsZero() {
		user, _ := s.Type("JapaneseUser")
		name, _ := user.Property("name")
		assert.Equal(t, `Enum["テスト", "日本語"]`, name.Constraint().String(), "Source: the Enum's values")
	}
}

// A phase reads which declaration a line begins from the parse tree, so the phase tests run one phase over a
// whole schema: these are its header and the head of the type that holds members.
const (
	fileHead = "schema \"s\"\n\n"
	typeHead = fileHead + "type T {\n"
)

// asMembers runs phase over a schema whose type T holds members and returns the members after it.
func asMembers(t *testing.T, phase func(string) string, members string) string {
	t.Helper()
	return between(t, phase(parsing(t, typeHead+members+"}\n")), typeHead, "}\n")
}

// asDeclarations runs phase over a schema whose file holds decls after its header and returns them after it.
func asDeclarations(t *testing.T, phase func(string) string, decls string) string {
	t.Helper()
	return between(t, phase(parsing(t, fileHead+decls)), fileHead, "")
}

// asHead runs phase over a schema whose type head, opening an empty body, is head, and returns the head after
// it.
func asHead(t *testing.T, phase func(string) string, head string) string {
	t.Helper()
	return between(t, phase(parsing(t, fileHead+head+"}\n")), fileHead, "}\n")
}

// parsing returns src, which must parse: a phase reads no declaration from a source the grammar refuses, so a
// test over one would hold nothing.
func parsing(t *testing.T, src string) string {
	t.Helper()
	if file, _, _ := parse.LexAndParse(src, location.SourceID{}); len(file.Unparsed) > 0 {
		t.Fatalf("the test's schema does not parse: %s\n%s", file.Unparsed[0].Message(), src)
	}
	return src
}

// between returns out without prefix and suffix, which the phase must keep.
func between(t *testing.T, out, prefix, suffix string) string {
	t.Helper()
	body, ok := strings.CutPrefix(out, prefix)
	if ok {
		body, ok = strings.CutSuffix(body, suffix)
	}
	if !ok {
		t.Fatalf("the phase rewrote the schema around the lines under test:\n%s", out)
	}
	return body
}

func TestAlignColumns_PropertyNamePadding(t *testing.T) {
	t.Parallel()

	input := "\tname String required\n\tage Integer\n\tscore Float[0.0, 100.0]\n"
	expected := "\tname  String required\n\tage   Integer\n\tscore Float[0.0, 100.0]\n"

	result := asMembers(t, AlignColumns, input)
	assert.Equal(t, expected, result, "AlignColumns()")
}

func TestAlignColumns_PropertyInlineCommentAlignment(t *testing.T) {
	t.Parallel()

	input := "\tname String required // the name\n\tage Integer // age\n"
	expected := "\tname String required // the name\n\tage  Integer         // age\n"

	result := asMembers(t, AlignColumns, input)
	assert.Equal(t, expected, result, "AlignColumns()")
}

func TestAlignColumns_RelationshipNamePadding(t *testing.T) {
	t.Parallel()

	input := "\t--> REL (_:many) Target\n\t--> REL2 (_:one) Target\n\t*-> REL3 (one:many) Target\n"
	expected := "\t--> REL  (_:many) Target\n\t--> REL2 (_:one) Target\n\t*-> REL3 (one:many) Target\n"

	result := asMembers(t, AlignColumns, input)
	assert.Equal(t, expected, result, "AlignColumns()")
}

func TestAlignColumns_AliasNamePadding(t *testing.T) {
	t.Parallel()

	input := "type Email = Pattern[\"^.+@.+$\"]\ntype Country = String[2, 2]\n"
	expected := "type Email   = Pattern[\"^.+@.+$\"]\ntype Country = String[2, 2]\n"

	result := asDeclarations(t, AlignColumns, input)
	assert.Equal(t, expected, result, "AlignColumns()")
}

func TestAlignColumns_GroupBreakAtBlankLine(t *testing.T) {
	t.Parallel()

	input := "\tname String\n\n\tage Integer\n"
	expected := "\tname String\n\n\tage Integer\n"

	result := asMembers(t, AlignColumns, input)
	assert.Equal(t, expected, result, "AlignColumns()")
}

func TestAlignColumns_GroupBreakAtComment(t *testing.T) {
	t.Parallel()

	input := "\tname String\n\t// standalone comment\n\tage Integer\n"
	expected := "\tname String\n\t// standalone comment\n\tage Integer\n"

	result := asMembers(t, AlignColumns, input)
	assert.Equal(t, expected, result, "AlignColumns()")
}

func TestAlignColumns_GroupBreakAtKindChange(t *testing.T) {
	t.Parallel()

	input := "\tname String\n\tage Integer\n\t--> REL (one) Target\n\t--> REL2 (many) Target\n"
	expected := "\tname String\n\tage  Integer\n\t--> REL  (one) Target\n\t--> REL2 (many) Target\n"

	result := asMembers(t, AlignColumns, input)
	assert.Equal(t, expected, result, "AlignColumns()")
}

func TestAlignColumns_MultilineBreaksGroup(t *testing.T) {
	t.Parallel()

	input := "\tname String\n\tstatus Enum[\n\t\t\"a\",\n\t\t\"b\"\n\t]\n\tage Integer\n"
	expected := "\tname String\n\tstatus Enum[\n\t\t\"a\",\n\t\t\"b\"\n\t]\n\tage Integer\n"

	result := asMembers(t, AlignColumns, input)
	assert.Equal(t, expected, result, "AlignColumns()")
}

func TestAlignColumns_EdgePropertyBlockAlignment(t *testing.T) {
	t.Parallel()

	input := "\t--> REL (one) Target {\n\t\tweight Float required\n\t\tscore Integer\n\t}\n"
	expected := "\t--> REL (one) Target {\n\t\tweight Float required\n\t\tscore  Integer\n\t}\n"

	result := asMembers(t, AlignColumns, input)
	assert.Equal(t, expected, result, "AlignColumns()")
}

func TestAlignColumns_SingleMemberNoChange(t *testing.T) {
	t.Parallel()

	input := "\tname String required\n"
	expected := "\tname String required\n"

	result := asMembers(t, AlignColumns, input)
	assert.Equal(t, expected, result, "AlignColumns()")
}

func TestAlignColumns_Idempotent(t *testing.T) {
	t.Parallel()

	inputs := []struct {
		as    func(*testing.T, func(string) string, string) string
		lines string
	}{
		{asMembers, "\tname String required\n\tage Integer\n\tscore Float\n"},
		{asMembers, "\t--> REL (_:many) Target\n\t--> REL2 (_:one) Target\n"},
		{asDeclarations, "type Email = Pattern[\"^.+@.+$\"]\ntype Country = String[2, 2]\n"},
		{asMembers, "\tname String // the name\n\tage Integer // age\n"},
	}

	for _, in := range inputs {
		first := in.as(t, AlignColumns, in.lines)
		second := in.as(t, AlignColumns, first)
		assert.Equal(t, first, second, "alignColumns not idempotent for input:\n%q", in.lines)
	}
}

func TestAlignColumns_EmptyAndPassthrough(t *testing.T) {
	t.Parallel()

	assert.Empty(t, AlignColumns(""), "empty input should return empty")

	nonAlignable := "schema \"test\"\n\n// comment\ntype T {\n\t! \"msg\" a  > 0\n\t! \"two\" b > 0\n}\n"
	assert.Equal(t, nonAlignable, AlignColumns(nonAlignable), "non-alignable input should pass through unchanged")
}

func TestDisplayWidth(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input string
		want  int
	}{
		{"empty", "", 0},
		{"ascii", "hello", 5},
		{"tab", "\t", 4},
		{"tab_and_text", "\tname String", 15},
		{"two_tabs", "\t\tvalue", 13},
		{"mixed", "\t  abc", 9},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := displayWidth(tt.input)
			assert.Equal(t, tt.want, got, "displayWidth(%q)", tt.input)
		})
	}
}

func TestWrapLongLines_ShortEnumUnchanged(t *testing.T) {
	t.Parallel()

	input := "\tstatus Enum[\"active\", \"inactive\"] required\n"
	result := asMembers(t, WrapLongLines, input)
	assert.Equal(t, input, result, "short Enum should be unchanged")
}

func TestWrapLongLines_LongEnumWraps(t *testing.T) {
	t.Parallel()

	input := "\tstatus Enum[\"pending_review\", \"approved\", \"rejected\", \"needs_revision\", \"escalated\", \"archived\", \"deleted\"] required\n"
	require.Greater(t, displayWidth(strings.TrimSuffix(input, "\n")), lineWidthThreshold, "test input should exceed threshold")

	result := asMembers(t, WrapLongLines, input)

	assert.Contains(t, result, "Enum[\n", "expected Enum[ on first line with newline after")
	assert.Contains(t, result, "\t\t\"pending_review\",\n", "expected values indented with trailing commas")
	assert.Contains(t, result, "\t\t\"deleted\",\n", "expected last value with trailing comma")
	assert.Contains(t, result, "\t] required\n", "expected ] with modifier on closing line")
}

func TestWrapLongLines_EnumCollapseToSingleLine(t *testing.T) {
	t.Parallel()

	input := "\tstatus Enum[\n\t\t\"a\",\n\t\t\"b\",\n\t] required\n"
	result := asMembers(t, WrapLongLines, input)

	expected := "\tstatus Enum[\"a\", \"b\"] required\n"
	assert.Equal(t, expected, result, "multiline Enum should collapse")
}

func TestWrapLongLines_EnumCollapseStillLong(t *testing.T) {
	t.Parallel()

	input := "\tstatus Enum[\n\t\t\"pending_review\",\n\t\t\"approved\",\n\t\t\"rejected\",\n\t\t\"needs_revision\",\n\t\t\"escalated\",\n\t\t\"archived\",\n\t\t\"deleted\",\n\t] required\n"

	result := asMembers(t, WrapLongLines, input)

	assert.Contains(t, result, "Enum[\n", "long Enum should stay multiline")
	assert.Contains(t, result, "\t] required\n", "expected ] with modifier")
}

func TestWrapLongLines_EnumEscapedQuotes(t *testing.T) {
	t.Parallel()

	input := "\tval Enum[\"say \\\"hello\\\"\", \"say \\\"bye\\\"\", \"normal\", \"another\", \"more_values\", \"extra_long_value_here\", \"padding_it\"] required\n"
	result := asMembers(t, WrapLongLines, input)

	if displayWidth(strings.TrimSuffix(input, "\n")) > lineWidthThreshold {
		assert.Contains(t, result, "Enum[\n", "long Enum with escaped quotes should wrap")
		assert.Contains(t, result, "\\\"hello\\\"", "escaped quotes should be preserved")
	}
}

func TestWrapLongLines_EnumInlineComment(t *testing.T) {
	t.Parallel()

	input := "\tstatus Enum[\"pending_review\", \"approved\", \"rejected\", \"needs_revision\", \"escalated\", \"archived\"] required // status field\n"
	require.Greater(t, displayWidth(strings.TrimSuffix(input, "\n")), lineWidthThreshold, "test input should exceed threshold")

	result := asMembers(t, WrapLongLines, input)

	lines := strings.Split(strings.TrimSuffix(result, "\n"), "\n")
	lastLine := lines[len(lines)-1]
	assert.Contains(t, lastLine, "] required // status field", "inline comment should reattach to ] line")
}

func TestWrapLongLines_ShortExtendsUnchanged(t *testing.T) {
	t.Parallel()

	input := "type Concrete extends Base, Audit {\n"
	result := asHead(t, WrapLongLines, input)
	assert.Equal(t, input, result, "short extends should be unchanged")
}

func TestWrapLongLines_LongExtendsWraps(t *testing.T) {
	t.Parallel()

	input := "type ComplexEntity extends Auditable, Trackable, Validatable, Serializable, Cacheable, Observable, Publishable {\n"
	require.Greater(t, displayWidth(strings.TrimSuffix(input, "\n")), lineWidthThreshold, "test input should exceed threshold")

	result := asHead(t, WrapLongLines, input)

	assert.Contains(t, result, "type ComplexEntity extends\n", "expected header on first line")
	assert.Contains(t, result, "\tAuditable,\n", "expected types indented with trailing comma")
	assert.Contains(t, result, "\tPublishable,\n", "expected last type with trailing comma")
	lines := strings.Split(strings.TrimSuffix(result, "\n"), "\n")
	lastLine := strings.TrimSpace(lines[len(lines)-1])
	assert.Equal(t, "{", lastLine, "expected { on own line")
}

func TestWrapLongLines_ExtendsCollapseToSingleLine(t *testing.T) {
	t.Parallel()

	input := "type Concrete extends\n\tBase,\n\tAudit,\n{\n"
	result := asHead(t, WrapLongLines, input)

	expected := "type Concrete extends Base, Audit {\n"
	assert.Equal(t, expected, result, "multiline extends should collapse")
}

func TestWrapLongLines_ExtendsCollapseStillLong(t *testing.T) {
	t.Parallel()

	input := "type ComplexEntity extends\n\tAuditable,\n\tTrackable,\n\tValidatable,\n\tSerializable,\n\tCacheable,\n\tObservable,\n\tPublishable,\n{\n"
	result := asHead(t, WrapLongLines, input)

	assert.Contains(t, result, "type ComplexEntity extends\n", "long extends should stay multiline")
	assert.Contains(t, result, "{\n", "expected { on last line")
}

func TestWrapLongLines_ExtendsQualifiedTypes(t *testing.T) {
	t.Parallel()

	input := "type ComplexEntity extends base.Auditable, other.Trackable, third.Validatable, fourth.Serializable, fifth.Cacheable {\n"
	require.Greater(t, displayWidth(strings.TrimSuffix(input, "\n")), lineWidthThreshold, "test input should exceed threshold")

	result := asHead(t, WrapLongLines, input)

	assert.Contains(t, result, "\tbase.Auditable,\n", "qualified types should be preserved")
	assert.Contains(t, result, "\tother.Trackable,\n", "qualified types should be preserved")
}

func TestWrapLongLines_ExtendsAbstractType(t *testing.T) {
	t.Parallel()

	input := "abstract type ComplexEntity extends Auditable, Trackable, Validatable, Serializable, Cacheable, Observable {\n"
	require.Greater(t, displayWidth(strings.TrimSuffix(input, "\n")), lineWidthThreshold, "test input should exceed threshold")

	result := asHead(t, WrapLongLines, input)

	assert.Contains(t, result, "abstract type ComplexEntity extends\n", "abstract prefix should be preserved")
}

func TestWrapLongLines_ShortDatatypeAliasUnchanged(t *testing.T) {
	t.Parallel()

	input := "type Status = Enum[\"active\", \"inactive\"]\n"
	result := asDeclarations(t, WrapLongLines, input)
	assert.Equal(t, input, result, "short alias should be unchanged")
}

func TestWrapLongLines_LongDatatypeAliasWraps(t *testing.T) {
	t.Parallel()

	input := "type RetirementReason = Enum[\"deprecated_entry\", \"replaced\", \"merged\", \"manual\", \"consolidated\", \"corrected\"]\n"
	require.Greater(t, displayWidth(strings.TrimSuffix(input, "\n")), lineWidthThreshold, "test input should exceed threshold")

	result := asDeclarations(t, WrapLongLines, input)

	assert.Contains(t, result, "= Enum[\n", "expected Enum[ on first line")
	assert.Contains(t, result, "\t\"deprecated_entry\",\n", "expected values indented")
}

func TestWrapLongLines_DatatypeAliasCollapses(t *testing.T) {
	t.Parallel()

	input := "type Status = Enum[\n\t\"a\",\n\t\"b\",\n]\n"
	result := asDeclarations(t, WrapLongLines, input)

	expected := "type Status = Enum[\"a\", \"b\"]\n"
	assert.Equal(t, expected, result, "multiline alias should collapse")
}

func TestWrapLongLines_ShortInvariantUnchanged(t *testing.T) {
	t.Parallel()

	input := "\t! \"check\" a > 0 && b < 100\n"
	result := asMembers(t, WrapLongLines, input)
	assert.Equal(t, input, result, "short invariant should be unchanged")
}

func TestWrapLongLines_LongInvariantWrapsAtOr(t *testing.T) {
	t.Parallel()

	input := "\t! \"size_check\" (kind == \"small\" && code -> Len == 2) || (kind == \"medium\" && code -> Len == 5) || (kind == \"large\" && code -> Len == 7)\n"
	require.Greater(t, displayWidth(strings.TrimSuffix(input, "\n")), lineWidthThreshold, "test input should exceed threshold")

	result := asMembers(t, WrapLongLines, input)

	lines := strings.Split(strings.TrimSuffix(result, "\n"), "\n")
	require.GreaterOrEqual(t, len(lines), 2, "expected multiple lines")
	assert.Equal(t, "! \"size_check\"", strings.TrimSpace(lines[0]), "first line should be just the prefix")
	assert.True(t, strings.HasSuffix(strings.TrimSpace(lines[1]), "||"), "operator should be at end of line, got: %q", lines[1])
}

func TestWrapLongLines_LongInvariantWrapsAtAnd(t *testing.T) {
	t.Parallel()

	input := "\t! \"complex_check\" very_long_field_name_one == \"expected_value_one\" && very_long_field_name_two == \"expected_value_two\" && third_field > 0\n"
	require.Greater(t, displayWidth(strings.TrimSuffix(input, "\n")), lineWidthThreshold, "test input should exceed threshold")

	result := asMembers(t, WrapLongLines, input)

	lines := strings.Split(strings.TrimSuffix(result, "\n"), "\n")
	require.GreaterOrEqual(t, len(lines), 3, "expected at least 3 lines")
	for _, line := range lines[1 : len(lines)-1] {
		trimmed := strings.TrimSpace(line)
		assert.True(t, strings.HasSuffix(trimmed, "&&") || strings.HasSuffix(trimmed, "||"),
			"continuation line should end with operator, got: %q", trimmed)
	}
}

func TestWrapLongLines_InvariantNeverCollapse(t *testing.T) {
	t.Parallel()

	input := "\t! \"check\"\n\t\ta > 0 &&\n\t\tb < 100\n"
	result := asMembers(t, WrapLongLines, input)
	assert.Equal(t, input, result, "multiline invariant should not be collapsed")
}

func TestWrapLongLines_InvariantNestedOpsSkipped(t *testing.T) {
	t.Parallel()

	input := "\t! \"check\" (very_long_condition_name && another_very_long_condition_name) || (yet_another_long_condition && final_long_condition_name)\n"
	require.Greater(t, displayWidth(strings.TrimSuffix(input, "\n")), lineWidthThreshold, "test input should exceed threshold")

	result := asMembers(t, WrapLongLines, input)

	lines := strings.Split(strings.TrimSuffix(result, "\n"), "\n")

	foundOr := false
	for _, line := range lines[1:] {
		trimmed := strings.TrimSpace(line)
		if strings.HasSuffix(trimmed, "||") {
			foundOr = true
		}
		if strings.Contains(trimmed, "&&") && !strings.Contains(trimmed, "(") {
			assert.Fail(t, "& outside parens should not appear on a continuation line", "line: %q", trimmed)
		}
	}
	assert.True(t, foundOr, "expected || as wrap point:\n%s", result)
}

func TestWrapLongLines_InvariantNoTopLevelOps(t *testing.T) {
	t.Parallel()

	input := "\t! \"check\" very_long_field_name_that_makes_line_exceed_one_hundred_characters_by_quite_a_bit_actually -> Len > 0\n"
	require.Greater(t, displayWidth(strings.TrimSuffix(input, "\n")), lineWidthThreshold, "test input should exceed threshold")

	result := asMembers(t, WrapLongLines, input)

	assert.Equal(t, input, result, "invariant with no top-level ops should be unchanged")
}

func TestWrapLongLines_InvariantBraceExprPreserved(t *testing.T) {
	t.Parallel()

	input := "\t! \"all_valid\" ITEMS -> All |$item| { $item.qty > 0 && $item.price > 0 }\n"
	result := asMembers(t, WrapLongLines, input)

	assert.Equal(t, input, result, "invariant with brace expr should be unchanged")
}

func TestWrapLongLines_InvariantBracketExprPreserved(t *testing.T) {
	t.Parallel()

	input := "\t! \"list_logic\" value in [cond_a && cond_b, cond_c || cond_d] || very_long_field_name_that_pushes_past_the_one_hundred_character_threshold > 0\n"
	require.Greater(t, displayWidth(strings.TrimSuffix(input, "\n")), lineWidthThreshold, "test input should exceed threshold")

	result := asMembers(t, WrapLongLines, input)

	lines := strings.Split(strings.TrimSuffix(result, "\n"), "\n")
	require.GreaterOrEqual(t, len(lines), 2, "expected multiple lines")

	for _, line := range lines[1:] {
		trimmed := strings.TrimSpace(line)
		assert.False(t, strings.HasPrefix(trimmed, "cond_a &&"),
			"operator inside brackets was treated as top-level wrap point: %q", trimmed)
		assert.False(t, strings.HasPrefix(trimmed, "cond_c ||"),
			"operator inside brackets was treated as top-level wrap point: %q", trimmed)
	}
}

func TestWrapLongLines_InvariantRegexLiteralPreserved(t *testing.T) {
	t.Parallel()

	input := "\t! \"pattern_check\" field =~ /very_long_pattern_foo||bar_baz_qux/ && other_very_long_field_name_exceeding_threshold > 0\n"
	require.Greater(t, displayWidth(strings.TrimSuffix(input, "\n")), lineWidthThreshold, "test input must exceed threshold")

	result := asMembers(t, WrapLongLines, input)

	for line := range strings.SplitSeq(strings.TrimSuffix(result, "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		assert.Equal(t, 0, strings.Count(trimmed, "/")%2, "regex literal split across lines: %q", trimmed)
	}
}

func TestWrapLongLines_NonWrappable(t *testing.T) {
	t.Parallel()

	input := "\tregex Pattern[\"^[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\\\\.[a-zA-Z]{2,}$\"] required // this is a very very long line that exceeds\n"

	result := asMembers(t, WrapLongLines, input)
	assert.Equal(t, input, result, "non-wrappable line should pass through")
}

func TestWrapLongLines_Idempotent(t *testing.T) {
	t.Parallel()

	inputs := []struct {
		as    func(*testing.T, func(string) string, string) string
		lines string
	}{
		{asMembers, "\tstatus Enum[\"pending_review\", \"approved\", \"rejected\", \"needs_revision\", \"escalated\", \"archived\", \"deleted\"] required\n"},
		{asHead, "type ComplexEntity extends Auditable, Trackable, Validatable, Serializable, Cacheable, Observable, Publishable {\n"},
		{asDeclarations, "type RetirementReason = Enum[\"deprecated_entry\", \"replaced\", \"merged\", \"manual\", \"consolidated\", \"corrected\"]\n"},
		{asMembers, "\t! \"size_check\" (kind == \"small\" && code -> Len == 2) || (kind == \"medium\" && code -> Len == 5) || (kind == \"large\" && code -> Len == 7)\n"},
		{asMembers, "\tstatus Enum[\n\t\t\"a\",\n\t\t\"b\",\n\t] required\n"},
		{asHead, "type Concrete extends\n\tBase,\n\tAudit,\n{\n"},
		{asMembers, "\tname String required\n"},
	}

	for _, in := range inputs {
		first := in.as(t, WrapLongLines, in.lines)
		second := in.as(t, WrapLongLines, first)
		assert.Equal(t, first, second, "wrapLongLines not idempotent for input:\n%q", in.lines)
	}
}

func TestWrapLongLines_EmptyAndPassthrough(t *testing.T) {
	t.Parallel()

	assert.Empty(t, WrapLongLines(""), "empty input should return empty")

	input := "schema \"test\"\n\ntype T {\n\tname String\n}\n"
	assert.Equal(t, input, WrapLongLines(input), "short content should pass through")
}

func TestWrapLongLines_ExactlyAtThreshold(t *testing.T) {
	t.Parallel()

	// A tab is 4 cells, and `c Enum["` and `"]` are 10 more, so the value holds 86.
	line := "\tc Enum[\"" + strings.Repeat("x", 86) + "\"]\n"
	require.Equal(t, 100, displayWidth(strings.TrimSuffix(line, "\n")), "test line should be exactly 100 chars")

	result := asMembers(t, WrapLongLines, line)
	assert.Equal(t, line, result, "line at exactly 100 chars should NOT be wrapped")
}

func TestSource_SpacingAfterExclamationAndRelationArrows(t *testing.T) {
	t.Parallel()

	src := "schema \"test\"\n\ntype T {\n\tid String primary\n\t! \"id must be set\" id != \"\"\n\t--> OWNS (one) T\n\t*-> HAS (many) T\n}\n"

	out, err := formatText(src)
	if err != nil {
		t.Fatalf("Source: %v", err)
	}

	for _, want := range []string{`! "id must be set"`, "--> OWNS", "*-> HAS"} {
		if !strings.Contains(out, want) {
			t.Errorf("spacing lost for %q:\n%s", want, out)
		}
	}
}
