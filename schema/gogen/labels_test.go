package gogen_test

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/schema/cypher"
	"github.com/simon-lentz/yammm/schema/gogen"
)

// A constant that meets a declared name moves both to their exact spellings.
func TestWithLabels_NamesEachLabelAndRelationshipType(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ body, want string }{
		"a part type, an abstract type and an inherited relation": {
			body: "abstract type Base {\n\t--> IN_AREA Area\n}\n\npart type Url_part {\n\tid String primary\n}\n\ntype Area extends Base {\n\tid String primary\n\t*-> HAS_PART Url_part\n}\n",
			want: `
const LabelURLPart = "s:Url_part"
const LabelArea = "s:Area"
const RelInArea = "IN_AREA"
const RelHasPart = "HAS_PART"
`,
		},
		"a relation that two types declare": {
			body: "type A {\n\tid String primary\n\t--> TO A\n}\n\ntype B {\n\tid String primary\n\t--> TO A\n}\n",
			want: `
const LabelA = "s:A"
const LabelB = "s:B"
const RelTo = "TO"
`,
		},
		"a declared type of a constant's name": {
			body: "type Foo {\n\tid String primary\n\t--> AT Foo\n}\n\ntype LabelFoo {\n\tid String primary\n}\n\ntype RelAt {\n\tid String primary\n}\n",
			want: `
const Label_s__Foo = "s:Foo"
const LabelLabelFoo = "s:LabelFoo"
const LabelRelAt = "s:RelAt"
const Rel_AT = "AT"
`,
		},
		"two relations and two types that the transform merges": {
			body: "type Url {\n\tid String primary\n\t--> A_1 Url\n\t--> A1 Url\n}\n\ntype URL {\n\tid String primary\n}\n",
			want: `
const Label_s__Url = "s:Url"
const Label_s__URL = "s:URL"
const Rel_A_5F_1 = "A_1"
const Rel_A1 = "A1"
`,
		},
		"no type but an abstract one": {body: "abstract type A {\n\tid String\n}\n"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := loadString(t, "schema \"s\"\n\n"+tc.body)
			label := func(typ schema.Type) string { return typ.SchemaName() + ":" + typ.Name() }
			var got []string
			for line := range strings.Lines(outline(t, marshal(t, s, gogen.WithLabels(label)))) {
				if strings.HasPrefix(line, "const ") {
					got = append(got, strings.TrimSpace(line))
				}
			}
			assert.Equal(t, strings.TrimSpace(tc.want), strings.Join(got, "\n"))
		})
	}
}

func TestWithLabels_TakesTheInitialisms(t *testing.T) {
	t.Parallel()
	s := loadString(t, "schema \"s\"\n\ntype JwtToken {\n\tid String primary\n\t--> JWT_OF JwtToken\n}\n")
	got := outline(t, marshal(t, s, gogen.WithInitialisms("JWT"), gogen.WithLabels(cypher.Config{}.Label)))
	assert.Contains(t, got, `const LabelJWTToken = "s__JwtToken"`)
	assert.Contains(t, got, `const RelJWTOf = "JWT_OF"`)
}

func TestWithLabels_QuotesEachLabel(t *testing.T) {
	t.Parallel()
	const label = "a \"b\" \\ `c`\n"
	s := loadString(t, "schema \"s\"\n\ntype A {\n\tid String primary\n}\n")
	src := marshal(t, s, gogen.WithLabels(func(schema.Type) string { return label }))
	assert.Equal(t, []string{"Label " + label}, graphConstants(t, src))
}

// The file without the option is each other fixture's golden.
func TestWithLabels_ANilFunctionIsNoOption(t *testing.T) {
	t.Parallel()
	s := loadFixture(t, "labels")
	assert.Equal(t, string(marshal(t, s)), string(marshal(t, s, gogen.WithLabels(cypher.Config{}.Label), gogen.WithLabels(nil))))
}

// The constants hold each label and each relationship type that the graph of the same settings has, and no other.
func TestWithLabels_HoldsTheNamesOfTheGraph(t *testing.T) {
	t.Parallel()
	c := cypher.Config{LabelPrefix: "app_", LabelSeparator: "_x_"}
	for _, name := range fixtures {
		s := loadFixture(t, name)
		var want []string
		for _, label := range c.Labels(s) {
			want = append(want, "Label "+label)
		}
		owned := c.Ownership(s)
		for member := range s.Closure() {
			for typ := range member.Types() {
				for _, rel := range slices.Concat(slices.Collect(typ.Associations()), slices.Collect(typ.Compositions())) {
					if _, ok := owned.Lookup("RELATIONSHIP", []string{rel.Name()}); ok && !slices.Contains(want, "Rel "+rel.Name()) {
						want = append(want, "Rel "+rel.Name())
					}
				}
			}
		}
		assert.ElementsMatch(t, want, graphConstants(t, marshal(t, s, gogen.WithLabels(c.Label))), name)
	}
}

// graphConstants returns the value of each constant that [gogen.WithLabels] writes, behind the word its name opens with.
func graphConstants(t *testing.T, src []byte) []string {
	t.Helper()
	var out []string
	for line := range strings.Lines(outline(t, src)) {
		name, value, ok := strings.Cut(strings.TrimPrefix(strings.TrimSpace(line), "const "), " = ")
		if !ok || strings.Contains(name, " ") {
			continue // an enum's constant names its type
		}
		text, err := strconv.Unquote(value)
		require.NoError(t, err)
		if strings.HasPrefix(name, "Label") {
			out = append(out, "Label "+text)
		} else {
			require.True(t, strings.HasPrefix(name, "Rel"), name)
			out = append(out, "Rel "+text)
		}
	}
	return out
}
