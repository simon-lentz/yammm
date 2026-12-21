package cypher_test

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema/cypher"
)

// A kind outside the enum names no remote type.
func TestIndexKind_NamesItsRemoteType(t *testing.T) {
	t.Parallel()
	named := map[cypher.IndexKind]string{
		cypher.IndexRange: "RANGE", cypher.IndexVector: "VECTOR", cypher.IndexFulltext: "FULLTEXT",
	}
	for i := -64; i < 64; i++ {
		want, ok := named[cypher.IndexKind(i)]
		if !ok {
			want = "IndexKind(" + strconv.Itoa(i) + ")"
		}
		assert.Equal(t, want, cypher.IndexKind(i).String())
	}
}

// In the collision fixtures two indexes join to one readable name, and the server would skip the second. In
// indexes_duplicate_decl a property and its type declare one index, which is emitted once.
func TestIndexes_Golden(t *testing.T) {
	t.Parallel()
	for _, fixture := range []string{
		"indexes", "indexes_inherited", "indexes_collision", "indexes_fulltext_collision", "indexes_duplicate_decl",
	} {
		t.Run(fixture, func(t *testing.T) {
			t.Parallel()
			indexes := indexesOf(t, cypher.Config{}, loadFixture(t, fixture))
			seen := make(map[string]bool)
			for _, idx := range indexes {
				assert.False(t, seen[idx.Name], "two indexes share the name %s", idx.Name)
				seen[idx.Name] = true
				assert.Contains(t, idx.Statement, " INDEX `"+idx.Name+"` IF NOT EXISTS FOR (n:`"+idx.Label+"`) ")
			}
			yammmtest.GoldenJSON(t, fixture, indexes)
		})
	}
}

// A name that changed between runs would read as drift. A schema's construction is where map iteration could
// decide an order, so each run loads the source again.
func TestIndexes_DeterministicAcrossLoads(t *testing.T) {
	t.Parallel()
	for _, fixture := range []string{"indexes", "indexes_collision"} {
		first := indexesOf(t, cypher.Config{}, loadFixture(t, fixture))
		for range 5 {
			assert.Equal(t, first, indexesOf(t, cypher.Config{}, loadFixture(t, fixture)))
		}
	}
}

// The two composites join to one readable name, and the digests of their identities share their first six
// digits, so the second takes a longer one.
func TestIndexes_ADigestInUseIsLengthened(t *testing.T) {
	t.Parallel()
	indexes := indexesOf(t, cypher.Config{}, loadFixture(t, "indexes_digest_collision"))
	require.Len(t, indexes, 2)
	const readable = "col__Item_a_b_c_d_e_f_g_h_i_j_k_l_m_n_o_idx_"
	assert.Equal(t, readable+"4d4618", indexes[0].Name)
	assert.Equal(t, readable+"4d4618b6", indexes[1].Name)
}
