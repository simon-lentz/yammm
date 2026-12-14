package instance

import (
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/value"
)

func TestCheckIssue_ClassifiesEveryKind(t *testing.T) {
	t.Parallel()
	internal := &internalError{Kind: kindConstraintPanic, Stack: "goroutine 1"}
	is := checkIssue(internal, "FK field \"x\"").Build()
	if is.Code() != diag.E_INTERNAL || is.Severity() != diag.Fatal {
		t.Errorf("a recovered panic is %s %s, want Fatal E_INTERNAL", is.Severity(), is.Code())
	}
	cf := checkIssue(&value.CheckError{Kind: value.KindConstraintFail, Msg: "too big"}, "FK field \"x\"").Build()
	if cf.Code() != diag.E_CONSTRAINT_FAIL {
		t.Errorf("a constraint failure is %s, want E_CONSTRAINT_FAIL", cf.Code())
	}
	tm := checkIssue(&value.CheckError{Kind: value.KindTypeMismatch, Msg: "wrong"}, "FK field \"x\"").Build()
	if tm.Code() != diag.E_TYPE_MISMATCH {
		t.Errorf("a type mismatch is %s, want E_TYPE_MISMATCH", tm.Code())
	}
}
