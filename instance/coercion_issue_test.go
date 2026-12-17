package instance

import (
	"errors"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
)

// No value that passes value.Check fails value.Coerce under a constraint a schema can hold, so the classifier
// is called directly.
func TestCoercionIssue_ClassifiesAPanicApartFromAConversionFailure(t *testing.T) {
	t.Run("recovered panic is Fatal E_INTERNAL carrying its stack", func(t *testing.T) {
		internal := &internalError{
			Kind:  kindConstraintPanic,
			Cause: errors.New("boom"),
			Stack: "goroutine 1 [running]:\nmain.main()",
		}

		issue := coercionIssue(internal, `edge property "role"`).Build()

		if issue.Severity() != diag.Fatal {
			t.Errorf("severity = %v, want Fatal", issue.Severity())
		}
		if issue.Code() != diag.E_INTERNAL {
			t.Errorf("code = %s, want E_INTERNAL", issue.Code())
		}
		if !hasDetail(issue, diag.DetailKeyStackTrace, "goroutine") {
			t.Error("a recovered panic carries no stack trace detail")
		}
	})

	t.Run("an ordinary failure is an Error type mismatch naming the slot", func(t *testing.T) {
		issue := coercionIssue(errors.New("cannot convert"), `FK field "_target_id"`).Build()

		if issue.Severity() != diag.Error {
			t.Errorf("severity = %v, want Error", issue.Severity())
		}
		if issue.Code() != diag.E_TYPE_MISMATCH {
			t.Errorf("code = %s, want %s", issue.Code(), diag.E_TYPE_MISMATCH)
		}
		if !strings.Contains(issue.Message(), `FK field "_target_id"`) {
			t.Errorf("message does not name the slot: %s", issue.Message())
		}
		if !strings.Contains(issue.Message(), "coercion error") {
			t.Errorf("message does not say what failed: %s", issue.Message())
		}
		if hasDetail(issue, diag.DetailKeyStackTrace, "") {
			t.Error("an ordinary conversion failure carries a stack trace")
		}
	})
}

func hasDetail(issue diag.Issue, key, substr string) bool {
	for _, d := range issue.Details() {
		if d.Key == key {
			return substr == "" || strings.Contains(d.Value, substr)
		}
	}
	return false
}
