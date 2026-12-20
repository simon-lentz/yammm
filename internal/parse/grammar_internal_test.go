package parse

import (
	"maps"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A package outside this one reads testdata/reserved_words.txt for the whole vocabulary, which [IsReserved]
// answers only a name at a time.
func TestReservedWords_TheFileListsTheVocabulary(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("testdata/reserved_words.txt")
	require.NoError(t, err)
	want := slices.Sorted(maps.Keys(reservedLC))
	want = slices.Sorted(slices.Values(slices.AppendSeq(want, maps.Keys(datatypeKeywords))))
	assert.Equal(t, want, strings.Fields(string(data)))
}

var (
	lookahead = regexp.MustCompile(`\(\?!([^)]*)\)`)
	spelling  = regexp.MustCompile(`'(\w+)'`)
)

// spellings returns the quoted words of a lookahead group in one order, and the group itself when it names token
// classes instead.
func spellings(group string) string {
	var words []string
	for _, m := range spelling.FindAllStringSubmatch(group, -1) {
		words = append(words, m[1])
	}
	if words == nil {
		return group
	}
	slices.Sort(words)
	return strings.Join(slices.Compact(words), " ")
}

// A struct tag is a compile-time string, so the grammar repeats each reserved-word list by hand.
func TestGrammar_EachLookaheadHoldsItsWholeWordList(t *testing.T) {
	t.Parallel()
	set := func(words map[string]bool) string { return strings.Join(slices.Sorted(maps.Keys(words)), " ") }
	reserved, builtin, noProperty := set(reservedLC), set(datatypeKeywords), set(propertyNameExclusions)
	const constraintStart = `UC_WORD | LC_WORD '.'`
	want := map[string][]string{
		"anyNameNode.LC":       {reserved},
		"anyNameNode.UC":       {builtin},
		"dtDeclNode.Name":      {builtin},
		"typeHeadNode.Name":    {builtin},
		"typeRefNode.Qual":     {reserved, builtin},
		"typeRefNode.Name":     {builtin},
		"relPropNode.Name":     {noProperty},
		"relPropNode.Required": {constraintStart},
		"typeAnnNode.Name":     {noProperty},
		"propNode.Name":        {noProperty},
		"propNode.Primary":     {constraintStart},
		"propNode.Required":    {constraintStart},
		"annNode.Name":         {noProperty},
		"argNode.Ident":        {noProperty},
		"argNode.UC":           {builtin},
		"aliasC.Qual":          {reserved, builtin},
		"aliasC.Name":          {builtin},
	}

	got := map[string][]string{}
	seen := map[reflect.Type]bool{}
	var walk func(reflect.Type)
	walk = func(rt reflect.Type) {
		for rt.Kind() == reflect.Pointer || rt.Kind() == reflect.Slice {
			rt = rt.Elem()
		}
		if rt.Kind() != reflect.Struct || seen[rt] {
			return
		}
		seen[rt] = true
		for f := range rt.Fields() {
			for _, m := range lookahead.FindAllStringSubmatch(f.Tag.Get("parser"), -1) {
				site := rt.Name() + "." + f.Name
				got[site] = append(got[site], spellings(strings.TrimSpace(m[1])))
			}
			walk(f.Type)
		}
	}
	// The types the parsers are built from.
	walk(reflect.TypeFor[schemaHeadNode]())
	walk(reflect.TypeFor[importNode]())
	walk(reflect.TypeFor[dtDeclNode]())
	walk(reflect.TypeFor[typeHeadNode]())
	walk(reflect.TypeFor[memberNode]())
	assert.Equal(t, want, got)
}
