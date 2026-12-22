package diagnostic

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// AllCodes returns every registered code, sorted.
func AllCodes() []Code {
	mu.Lock()
	defer mu.Unlock()
	return slices.SortedFunc(maps.Values(registry), func(a, b Code) int { return strings.Compare(a.value, b.value) })
}

// A consumer can register a code that holds any text. This one is not registered, since the tests of the
// registry read every code in it.
func TestCode_IsRenderedWithNoControlCharacter(t *testing.T) {
	t.Parallel()
	c := NewCollector(NoLimit)
	c.Collect(NewIssue(Error, Code{value: "E_A\nb\x1b[31m"}, "m").Build())
	assert.Equal(t, "error[E_A␊b␛[31m]: m", NewRenderer().FormatResult(c.Result()))
	assert.Equal(t, "1 error(s)\n  E_A␊b␛[31m: m", c.Result().String())
}
