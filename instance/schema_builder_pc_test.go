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

// pcTestSchema is the fixture of the tests that need unexported access.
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

// Both locators are of one call site. runtime.CallersFrames maps the return address back to the calling
// instruction, which runtime.FuncForPC does not.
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

// The exact lines are pinned by TestSchemaBuilder_CallerLocator_SameFile and
// TestSchemaBuilder_CallerLocator_CrossFile.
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

// A successful call must allocate nothing for a locator it never renders.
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

// The edge object and its key field's name are all that an association's edge costs.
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
