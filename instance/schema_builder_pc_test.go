package instance

import (
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/schema"
)

// Internal tests for the deferred-symbolization capture path. They live in
// package instance because one of the two symbolization sites is not reachable
// through the public API — see TestEdgeStateFor_ShapeMismatch_NamesFirstUse.

// pcTestSchema is the in-package fixture for these tests. The external suite's
// personSchema is not visible from package instance, and these tests need
// unexported access.
func pcTestSchema(t *testing.T) schema.Schema {
	t.Helper()
	s, err := schema.LoadString(t.Context(), `schema "pctest"

part type Address {
	id String primary
}

type Person {
	id String primary
	name String required
	--> KNOWS (one:many) Person
	*-> ADDRESSES (one:many) Address
}
`, "pctest.yammm")
	if err != nil {
		t.Fatalf("pcTestSchema: %s", err)
	}
	return s
}

func TestSymbolizePC_ZeroIsEmpty(t *testing.T) {
	t.Parallel()
	if got := symbolizePC(0); got != "" {
		t.Errorf("symbolizePC(0) = %q, want \"\" — a failed capture must render no locator at all", got)
	}
}

// TestSymbolizePC_MatchesEagerResolution is the correctness proof for deferring
// symbolization: a PC resolved later must name exactly the line an immediate
// resolution would have named. Both are taken from the SAME call site, so any
// disagreement is the deferral's fault.
//
// It also guards the pc-1 adjustment. runtime.Callers records return addresses;
// runtime.CallersFrames maps one back to the calling instruction and
// runtime.FuncForPC does not, so a switch to the latter would show up here as an
// off-by-one rather than passing silently.
func TestSymbolizePC_MatchesEagerResolution(t *testing.T) {
	t.Parallel()
	var pcs [1]uintptr
	if runtime.Callers(1, pcs[:]) == 0 { // 1 = this frame, so File:Line is the line above
		t.Fatal("runtime.Callers returned no frames")
	}

	frame, _ := runtime.CallersFrames(pcs[:1]).Next()
	eager := frame.File + ":" + strconv.Itoa(frame.Line)

	if got := symbolizePC(pcs[0]); got != eager {
		t.Errorf("deferred symbolization = %q, eager = %q", got, eager)
	}
	if got := symbolizePC(pcs[0]); !strings.Contains(got, "schema_builder_pc_test.go:") {
		t.Errorf("symbolizePC = %q, want a locator in this file", got)
	}
}

// TestCapturePC_SucceedsFromABuilderMethod pins that capturePC's frame skip is
// satisfiable at its real call depth: a non-zero PC that resolves to this file.
// The public-API equivalents (TestSchemaBuilder_CallerLocator_SameFile /
// _CrossFile in schema_builder_test.go) pin the exact line and the cross-file
// attribution; this one guards the primitive itself.
func TestCapturePC_SucceedsFromABuilderMethod(t *testing.T) {
	t.Parallel()
	s := pcTestSchema(t)
	b, err := BuilderFor(s, "Person")
	if err != nil {
		t.Fatalf("BuilderFor: %v", err)
	}

	b.Property("nope", 1)
	if len(b.faults) != 1 {
		t.Fatalf("recorded %d faults, want 1", len(b.faults))
	}
	if b.faults[0].callerPC == 0 {
		t.Fatal("capturePC returned the zero PC from a real builder call")
	}
	if got := symbolizePC(b.faults[0].callerPC); !strings.Contains(got, "schema_builder_pc_test.go:") {
		t.Errorf("locator = %q, want a line in this file", got)
	}
}

// TestSchemaBuilder_SuccessPath_IsAllocationFree is the ratchet for this change.
// The whole point of storing a PC is that a successful builder call allocates
// nothing for a locator it will never render; re-introducing eager symbolization
// would restore three allocations per call and pass every other test in the
// package.
func TestSchemaBuilder_SuccessPath_IsAllocationFree(t *testing.T) {
	s := pcTestSchema(t)
	b, err := BuilderFor(s, "Person")
	if err != nil {
		t.Fatalf("BuilderFor: %v", err)
	}
	b.Property("name", "warm") // warm the property map so growth is not measured

	if got := testing.AllocsPerRun(200, func() {
		b.Property("name", "Alice")
	}); got != 0 {
		t.Errorf("a successful Property call allocated %v times per run, want 0", got)
	}
}

// TestSchemaBuilder_EdgeTo_AllocatesOnlyItsEdge pins EdgeTo's per-call cost on
// an association: the edge object and its key field's name, and nothing for
// the edge-property check when there are no edge properties. Under -race the
// runtime adds an allocation of its own.
func TestSchemaBuilder_EdgeTo_AllocatesOnlyItsEdge(t *testing.T) {
	raceskip.Skip(t)
	b, err := BuilderFor(pcTestSchema(t), "Person")
	if err != nil {
		t.Fatalf("BuilderFor: %v", err)
	}
	b.EdgeTo("KNOWS", "warm")

	object := testing.AllocsPerRun(200, func() {
		m := make(map[string]any, 1)
		m["_target_id"] = "p2"
		edgeSink = m
	})
	if got := testing.AllocsPerRun(200, func() {
		b.EdgeTo("KNOWS", "p2")
	}); got > object+1 {
		t.Errorf("an EdgeTo call allocated %v times per run, want at most %v: the edge object and its key field's name", got, object+1)
	}
}

// edgeSink keeps the measured map on the heap, as the builder's edge object is.
var edgeSink map[string]any

// A fault whose call site was not captured renders with the type's name alone
// in front, and no stray locator.
func TestBuildFault_Render_OmitsLocatorForZeroPC(t *testing.T) {
	t.Parallel()
	issue := unknownField("Person", "nope", Provenance{}, path.Root)
	got := buildFault{issue: issue}.render("Person")
	if want := "Person: " + issue.Message(); got.Message() != want {
		t.Errorf("Message() = %q, want %q", got.Message(), want)
	}
	if got.Code() != issue.Code() || got.Severity() != issue.Severity() || got.Path() != issue.Path() {
		t.Errorf("render changed the issue's code, severity or path: %v, want %v", got, issue)
	}
}
