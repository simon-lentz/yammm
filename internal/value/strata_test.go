package value_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/value"
)

func TestTypeStrata(t *testing.T) {
	t.Parallel()
	for name, r := range readings() {
		assert.Equal(t, r.strata, value.TypeStrata(r.v), name)
	}
}
