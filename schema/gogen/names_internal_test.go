package gogen

import (
	"go/token"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The identities are short strings over few runes, an escape's own among them, so spellings that could meet do.
func TestExactSpelling_IsOneIdentitysAndNeverABareSpelling(t *testing.T) {
	t.Parallel()
	enums := []string{wordEnum, wordAssociationEnum, wordElement, wordDataType}
	arity := map[string]int{wordType: 2, wordDataType: 2, wordAssociation: 3, wordEnum: 3, wordAssociationEnum: 4, wordElement: 2, wordLabel: 2, wordRel: 1}
	words := slices.Sorted(maps.Keys(arity))

	rng := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // a fixed seed makes the draws repeatable
	draw := func() string {
		text := make([]rune, rng.IntN(4))
		for i := range text {
			text[i] = []rune("a2D_-é")[rng.IntN(6)]
		}
		return string(text)
	}
	holders := map[string]string{}
	hold := func(spelling, identity string) {
		holder, held := holders[spelling]
		require.True(t, !held || holder == identity, "%q is the spelling of %q and of %q", spelling, holder, identity)
		holders[spelling] = identity
		require.True(t, token.IsIdentifier(spelling) && token.IsExported(spelling), spelling)
	}
	for range 40000 {
		word := words[rng.IntN(len(words))]
		parts := make([]string, arity[word])
		for i := range parts {
			parts[i] = draw()
		}
		exact, identity := exactSpelling(word, parts...), word+"|"+strings.Join(parts, "|")
		hold(exact, identity)
		if slices.Contains(enums, word) {
			value := draw()
			hold(constExact(exact, value), wordConst+"|"+identity+"|"+value)
		}

		a, b := goExportedIdent(draw(), defaultInitialisms), goExportedIdent(draw(), defaultInitialisms)
		for _, bare := range append([]string{a, a + b, a + "Element", "EDGE_" + a + "_x_" + b, wordLabel + a, wordRel + a}, reservedNames...) {
			head, _, _ := strings.Cut(bare, "_")
			require.False(t, head != bare && slices.Contains(append(words, wordConst, wordField), head), bare)
		}
	}
	assert.Greater(t, len(holders), 20000)
}
