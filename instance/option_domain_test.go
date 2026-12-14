package instance_test

import (
	"context"
	"errors"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/instance"
)

// Validate and ValidateOne refuse a negative limit with an error that names the
// call and the value and carries no diagnostic code, before they read the
// context, the type name or a row. The last limit given is the one judged.
func TestValidator_RefusesANegativeIssueLimit(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	s := loadSrc(t, personOnly)
	v := instance.NewValidator(s, instance.WithIssueLimit(1), instance.WithIssueLimit(-1))
	_, batch := v.Validate(ctx, "Nobody", nil)
	_, one := v.ValidateOne(ctx, "Nobody", instance.RawInstance{})
	for call, err := range map[string]error{"Validate": batch, "ValidateOne": one} {
		if want := "instance." + call + ": WithIssueLimit(-1): want 0 or more"; err == nil || err.Error() != want {
			t.Errorf("%s = %v, want %q", call, err, want)
		}
		if _, ok := errors.AsType[*diag.ResultError](err); ok {
			t.Errorf("%s = %#v; want an error with no diagnostics", call, err)
		}
	}

	later := instance.NewValidator(s, instance.WithIssueLimit(-1), instance.WithIssueLimit(0))
	if _, err := later.ValidateOne(ctx, "Person", instance.RawInstance{}); !errors.Is(err, diag.E_CONTEXT_CANCELLED) {
		t.Errorf("a later limit of 0 = %v, want the cancellation past the options", err)
	}
}
