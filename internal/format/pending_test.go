package format_test

import "testing"

// pendingRepairs names each instrument case that fails and the defect it observes. A listed case must keep
// failing, so a repair turns it red until its entry is deleted.
var pendingRepairs = map[string]string{}

func checkRepairState(t *testing.T, key, failure string) {
	t.Helper()
	defect, pinned := pendingRepairs[key]
	switch {
	case pinned && failure == "":
		t.Errorf("%s: the pinned defect (%s) no longer reproduces; delete its pendingRepairs entry", key, defect)
	case pinned:
		t.Logf("%s: pinned defect reproduces (%s): %s", key, defect, failure)
	case failure != "":
		t.Error(failure)
	}
}
