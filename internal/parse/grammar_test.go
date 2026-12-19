package parse_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/parse"
)

// A name refused at its span gives no usable name. A reserved word and a run of underscores are identifiers.
func TestParse_ASchemaNameIsAnIdentifier(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"a", "Geo", "geo_regions", "a__b", "type", "v2"} {
		assert.Equal(t, name, parseClean(t, "schema \""+name+"\"\n").Name)
	}
	for _, name := range []string{"", " ", "\\t", "my-schema", "a.b", "3d", "my schema", "café", "_x"} {
		src := "schema \"" + name + "\"\n"
		file, issues := parseString(src)
		require.Equal(t, []string{"E_INVALID_NAME@1:8"}, sites(issues), src)
		assert.Equal(t, `"`+name+`"`, textAt(src, issues[0].Span()))
		assert.Equal(t, `schema name "`+name+`" is not an identifier: it must begin with an ASCII letter and hold only `+
			"ASCII letters, digits and underscores", issues[0].Message())
		assert.True(t, file.SchemaNameFailed, src)
		assert.Empty(t, file.Name, src)
	}
}

// Any reserved lower-case word but six names a property, and recovery resumes at one so named.
func TestParse_AReservedWordNamesAProperty(t *testing.T) {
	t.Parallel()
	refused := []string{"as", "in", "nil", "true", "false", "part"}
	lower, builtin := reservedWords(t)
	for _, word := range append(lower, "self") {
		if slices.Contains(refused, word) {
			continue
		}
		file := parseClean(t, inType(word+" String"))
		assert.Equal(t, []string{"id", word}, outline(file)[1:])

		file, issues := parseString(inType("broken @\n\t" + word + " String"))
		assert.Equal(t, []string{"E_SYNTAX@4:9"}, sites(issues), word)
		assert.Equal(t, []string{"id", word}, outline(file)[1:])
	}
	for _, word := range append(refused, builtin...) {
		_, issues := parseString("schema \"s\"\ntype T {\n\t" + word + " String\n}\n")
		assert.NotEmpty(t, issues, word)
	}
}

func TestParse_AReservedWordIsNoTypeNameOrAlias(t *testing.T) {
	t.Parallel()
	lower, builtin := reservedWords(t)
	for _, word := range append(lower, builtin...) {
		file, issues := parseString("schema \"s\"\ntype " + word + " {\n\tid String primary\n}\n")
		assert.Equal(t, []string{"E_SYNTAX@2:6"}, sites(issues), word)
		assert.Empty(t, file.Types, word)

		file, issues = parseString("schema \"s\"\nimport \"a\" as " + word + "\n")
		assert.Equal(t, "E_SYNTAX@2:15", sites(issues)[0], word)
		_, declared := file.Imports[0].DeclaredAlias()
		assert.False(t, declared, word)
	}
}

// A modifier's word is the next property's name when a constraint follows it.
func TestParse_AModifierIsToldFromTheNextPropertysName(t *testing.T) {
	t.Parallel()
	for members, want := range map[string][]string{
		"id String primary\n\tname String":    {"id primary", "name"},
		"id String\n\tprimary String":         {"id", "primary"},
		"id String\n\trequired Integer":       {"id", "required"},
		"id String required\n\tother a.Thing": {"id required", "other"},
	} {
		var got []string
		for _, p := range parseClean(t, "schema \"s\"\ntype T {\n\t"+members+"\n}\n").Types[0].Properties {
			s := p.Name
			if p.IsPrimaryKey {
				s += " primary"
			}
			if p.IsRequired {
				s += " required"
			}
			got = append(got, s)
		}
		assert.Equal(t, want, got, members)
	}
}

func TestParse_RelationMultiplicity(t *testing.T) {
	t.Parallel()
	for arrow, kind := range map[string]parse.RelationKind{"-->": parse.RelationAssociation, "*->": parse.RelationComposition} {
		for written, want := range map[string]struct{ optional, many bool }{
			"":           {true, false},
			"(_)":        {true, false},
			"(_:one)":    {true, false},
			"(_:many)":   {true, true},
			"(one)":      {false, false},
			"(one:one)":  {false, false},
			"(one:many)": {false, true},
			"(many)":     {true, true},
		} {
			rel := parseClean(t, inType(arrow+" R "+written+" B")).Types[0].Relations[0]
			assert.Equal(t, kind, rel.Kind)
			assert.Equal(t, want.optional, rel.Optional, written)
			assert.Equal(t, want.many, rel.Many, written)
		}
		for _, written := range []string{"(many:one)", "(many:many)", "(:one)", "(one:)", "(two)", "(_:two)"} {
			file, issues := parseString(inType(arrow + " R " + written + " B"))
			assert.Equal(t, []string{"E_SYNTAX@4:8"}, sites(issues), written)
			assert.Empty(t, file.Types[0].Relations, written)
		}
	}
}

// The lower-case spelling is the field name, so a relation's name is in upper snake case. One refused at its span
// still gives its declaration.
func TestParse_ARelationNameIsUpperSnake(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"WHEELS", "W2", "HAS_2_PARTS", "X", "LIST"} {
		assert.Equal(t, name, parseClean(t, inType("--> "+name+" B")).Types[0].Relations[0].Name)
	}
	for _, name := range []string{"wheels", "Wheels", "w2", "WHEELs"} {
		src := inType("--> " + name + " B")
		file, issues := parseString(src)
		require.Equal(t, []string{"E_INVALID_NAME@4:6"}, sites(issues), name)
		assert.Equal(t, name, textAt(src, issues[0].Span()))
		assert.Len(t, file.Types[0].Relations, 1, name)
	}
}

func TestParse_EdgeProperties(t *testing.T) {
	t.Parallel()
	for body, want := range map[string]string{
		"":                               "[]",
		" {}":                            "[]",
		" { w Integer required x Date }": "[w true x false]",
	} {
		var got []string
		for _, p := range parseClean(t, inType("--> R B"+body)).Types[0].Relations[0].Properties {
			got = append(got, fmt.Sprint(p.Name, " ", p.IsRequired))
		}
		assert.Equal(t, want, "["+strings.Join(got, " ")+"]", body)
	}
}
