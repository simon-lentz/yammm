package instance_test

import (
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/instance"
)

// Each excess target of a (one) association is reported at its own call, the
// one the caller has to delete.
func TestCardinalityLocator_NamesEachExcessCall(t *testing.T) {
	s := personSchema(t)
	b, err := instance.BuilderFor(s, "Person")
	if err != nil {
		t.Fatalf("BuilderFor: %v", err)
	}

	b.Property("id", "p1").Property("name", "Alice")
	b.EdgeTo("WORKS_AT", "c1")

	_, _, captureLine, ok := runtime.Caller(0)
	mustCaller(t, ok)
	b.EdgeTo("WORKS_AT", "c2") // DO NOT MOVE: the offsets below count from captureLine.
	b.EdgeTo("WORKS_AT", "c3")

	_, err = b.Build()
	if err == nil {
		t.Fatal("three targets on a single-valued relation must fail")
	}
	for i, offset := range []int{2, 3} {
		want := "cardinality_locator_test.go:" + strconv.Itoa(captureLine+offset) +
			": Person: edge WORKS_AT: expected object, got array: this call adds target " + strconv.Itoa(i+2)
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %v, want it to hold %q", err, want)
		}
	}
	if got := strings.Count(err.Error(), "E_EDGE_SHAPE_MISMATCH"); got != 2 {
		t.Errorf("%d issues, want one per excess call: %v", got, err)
	}
}

// A single target on a single-valued relation still builds clean, so the
// locator field cannot be reported when there is nothing to report.
func TestCardinalityLocator_OneTargetStillBuilds(t *testing.T) {
	s := personSchema(t)
	b, err := instance.BuilderFor(s, "Person")
	if err != nil {
		t.Fatalf("BuilderFor: %v", err)
	}

	if _, err := b.Property("id", "p1").Property("name", "Alice").
		EdgeTo("WORKS_AT", "c1").Build(); err != nil {
		t.Errorf("a single target must build: %v", err)
	}
}

// mustCaller keeps the runtime.Caller check to a single line so the DO NOT MOVE
// offset above stays at +2, matching the convention the other locator tests use.
func mustCaller(t *testing.T, ok bool) {
	t.Helper()
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
}
