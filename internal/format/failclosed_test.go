package format

import (
	"os"
	"strings"
	"testing"
)

// failClosedFixture parses and is semantically invalid, so it must still format: a filter that refused any
// diagnostic would refuse it.
const failClosedFixture = "testdata/golden/semantically_invalid.yammm"

func TestSource_FormatsSemanticallyInvalidSource(t *testing.T) {
	t.Parallel()

	src, err := os.ReadFile(failClosedFixture)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	got, err := formatText(string(src))
	if err != nil {
		t.Fatalf("a syntactically clean source must format, got: %v", err)
	}

	golden, err := os.ReadFile(failClosedFixture + ".golden")
	if err != nil {
		t.Fatalf("read golden: %v", err)
	}
	if got != string(golden) {
		t.Errorf("formatted output differs from the golden:\n got %q\nwant %q", got, string(golden))
	}

	again, err := formatText(got)
	if err != nil {
		t.Fatalf("re-formatting the output must succeed, got: %v", err)
	}
	if again != got {
		t.Error("formatting is not idempotent on this fixture")
	}
}

// The test above means something only while its fixture has no syntax error and at least one semantic one.
func TestSource_FailClosedFixtureIsStillSemanticallyInvalid(t *testing.T) {
	t.Parallel()

	src, err := os.ReadFile(failClosedFixture)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	if !strings.Contains(string(src), "Integer[10, 1]") && !strings.Contains(string(src), "Integer[10,1]") {
		t.Error("the fixture no longer carries inverted bounds; it cannot pin the " +
			"semantically-invalid-but-parseable case")
	}
}

func TestSource_RejectsUnparseableSource(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct{ name, src string }{
		{"unclosed body", "schema \"s\"\ntype T {\n\tname String\n"},
		{"stray bracket", "schema \"s\"\ntype T {\n\tname String]\n}\n"},
		{"no schema header", "type T {\n\tid String primary\n}\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if _, err := formatText(tt.src); err == nil {
				t.Error("a source that does not parse must not be rewritten")
			}
		})
	}
}
