package snapshot

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/instance"
)

func TestRowFindings_ReadsEachErrorItMayBeHanded(t *testing.T) {
	t.Parallel()
	assert.Zero(t, rowFindings(instance.ValidInstance{}, nil).Len())
	c := diagnostic.NewCollector(diagnostic.NoLimit)
	c.Collect(diagnostic.NewIssue(diagnostic.Error, instance.E_TYPE_MISMATCH, "bad").Build())
	if got := rowFindings(instance.ValidInstance{}, c.Err()); got.Len() != 1 || !got.HasCode(instance.E_TYPE_MISMATCH) {
		t.Errorf("rowFindings(ResultError) = %s, want its one E_TYPE_MISMATCH", got)
	}
	got := rowFindings(instance.ValidInstance{}, errors.New("x"))
	require.Equal(t, 1, got.Len())
	require.Equal(t, 1, got.SeverityCounts().Fatal)
	require.True(t, got.HasCode(diagnostic.E_INTERNAL), "rowFindings(another error) = %s, want one Fatal E_INTERNAL", got)
	for issue := range got.Issues() {
		assert.Equal(t, "x", issue.Message())
	}
}
