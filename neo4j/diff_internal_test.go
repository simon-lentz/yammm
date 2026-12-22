package neo4j

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/schema/cypher"
)

// A kind the table lacks would leave the diff blind to every constraint of that kind.
func TestRemoteConstraintKind_ReadsEveryKindsSpelling(t *testing.T) {
	t.Parallel()
	named := 0
	for i := -64; i < 64; i++ {
		k := cypher.ConstraintKind(i)
		want := k
		if strings.HasPrefix(k.String(), "ConstraintKind(") {
			want = 0
		} else {
			named++
		}
		assert.Equal(t, want, remoteConstraintKind(k.String()))
		assert.Equal(t, want, remoteConstraintKind(strings.ToLower(k.String())))
	}
	assert.Equal(t, 6, named)
}
