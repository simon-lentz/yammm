package instance_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
)

func TestWithIssueLimit_KeepsTheFirstIssuesAndCountsTheRest(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "keys")
	props := object{"id": "s", "name": "n"}
	for i := range 150 {
		props[fmt.Sprintf("unknown%03d", i)] = i
	}
	for _, row := range []struct {
		opts []instance.Option
		kept int
	}{
		{nil, 100},
		{[]instance.Option{instance.WithIssueLimit(10)}, 10},
		{[]instance.Option{instance.WithIssueLimit(0)}, 150},
		{[]instance.Option{instance.WithIssueLimit(-1), instance.WithIssueLimit(1)}, 1},
	} {
		v := instance.NewValidator(s, row.opts...)
		_, one := v.ValidateOne(t.Context(), "Site", instance.RawInstance{Properties: props})
		_, batch := v.Validate(t.Context(), "Site", []instance.RawInstance{{Properties: props}})
		for _, err := range []error{one, batch} {
			res := diagnostictest.Failures(t, err)
			assert.Equal(t, row.kept, res.Len())
			assert.Equal(t, 150-row.kept, res.DroppedCount())
			assert.Equal(t, row.kept < 150, res.LimitReached())
			assert.Equal(t, 150, res.SeverityCounts().Errors)
			i := 0
			for issue := range res.Issues() {
				require.Equal(t, fmt.Sprintf("$.unknown%03d", i), issue.Path())
				i++
			}
		}
	}
}

// The refusal comes before the context and the type name are read, and holds no diagnostics.
func TestWithIssueLimit_ANegativeLimitIsRefusedByEachCall(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	v := instance.NewValidator(loadSchema(t, "keys"), instance.WithIssueLimit(1), instance.WithIssueLimit(-1))
	insts, err := v.Validate(ctx, "Ghost", nil)
	assert.Nil(t, insts)
	require.EqualError(t, err, "instance.Validate: WithIssueLimit(-1): want 0 or more")
	var res *diagnostic.ResultError
	require.NotErrorAs(t, err, &res)

	inst, err := v.ValidateOne(ctx, "Ghost", instance.RawInstance{})
	assert.True(t, inst.IsZero())
	require.EqualError(t, err, "instance.ValidateOne: WithIssueLimit(-1): want 0 or more")
	require.NotErrorAs(t, err, &res)
}
