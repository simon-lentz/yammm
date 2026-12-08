package mdsnippet

import (
	"fmt"
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/diag"
)

// TB is the slice of [testing.TB] these gates use, which *testing.T satisfies.
//
// It is an interface of this package's own rather than testing.TB itself
// because testing.TB is deliberately unimplementable outside the standard
// library, and a gate whose failure path is unreachable from a test is a gate
// that can silently stop failing. This one is stubbed in this package's test to
// prove each Assert actually reports when its condition is violated.
type TB interface {
	Helper()
	Errorf(format string, args ...any)
}

// Each Assert function reports and continues (Errorf), per the repo's test
// helper conventions, and returns how many blocks it actually checked. The
// count is returned rather than asserted internally because a corpus may
// legitimately contain none of a given genre; where a corpus is REQUIRED to
// exercise a gate, the caller asserts the count, keeping that expectation
// visible in the test body.

// AssertParses checks that every block claiming to be real yammm code parses
// and that [ParseErrors] finds nothing in it.
// [TagInvalid] blocks are excluded: failing to parse is one of the ways they
// are allowed to be wrong.
func AssertParses(t TB, blocks []Block) (checked int) {
	t.Helper()
	for _, b := range blocks {
		if b.Tag == TagInvalid {
			continue
		}
		if b.SkipReason() != "" {
			continue
		}
		wrapped := b.WrapForParsing()
		if errs := ParseErrors(wrapped); len(errs) > 0 {
			t.Errorf("%s failed to parse:\n  source:\n%s  errors:\n    %s",
				b.Ref(), Indent(wrapped), strings.Join(errs, "\n    "))
		}
		checked++
	}
	return checked
}

// AssertLoads checks that every [TagSchema] block loads and draws no issue
// at any severity: a warning in a complete model is a defect of the example.
func AssertLoads(t TB, blocks []Block) (checked int) {
	t.Helper()
	for _, b := range blocks {
		if b.Tag != TagSchema {
			continue
		}
		wrapped := b.WrapForLoading()
		if got := load(wrapped).all; len(got) > 0 {
			t.Errorf("%s does not load clean:\n    %s\n  source:\n%s", b.Ref(), describe(got), Indent(wrapped))
		}
		checked++
	}
	return checked
}

// AssertInvalid checks that every [TagInvalid] block names in its own comment
// the code that refuses it, and that loading it fails with that code and no
// other.
//
// An example marked WRONG that a loosened loader has made valid still reads
// as a warning, so the document goes on teaching a lesson that stopped being
// true. One that fails for a reason of its own, such as a type it never
// declares, teaches nothing the gate can see, so the code is exact. A block
// [Block.SkipReason] would skip is refused here: a WRONG example the gate
// cannot load is one it cannot hold to its lesson.
func AssertInvalid(t TB, blocks []Block) (checked int) {
	t.Helper()
	for _, b := range blocks {
		if b.Tag != TagInvalid {
			continue
		}
		checked++
		if reason := b.SkipReason(); reason != "" {
			t.Errorf("%s is tagged %s but is a %s, which the gate cannot load", b.Ref(), TagInvalid, reason)
			continue
		}
		want, ok := b.DiagnosticCode()
		if !ok {
			t.Errorf("%s is tagged %s but names no diagnostic code: name the code that refuses it in its own comment",
				b.Ref(), TagInvalid)
			continue
		}
		wrapped := b.WrapForLoading()
		failures := load(wrapped).failures
		if len(failures) == 0 {
			t.Errorf("%s is tagged %s but loads CLEAN — either the example is no "+
				"longer wrong (retag it, and check the prose around it still holds) "+
				"or the loader stopped rejecting it:\n  source:\n%s",
				b.Ref(), TagInvalid, Indent(wrapped))
			continue
		}
		if codes := distinctCodes(failures); len(codes) != 1 || codes[0] != want {
			t.Errorf("%s documents %s but the load fails with [%s]: a WRONG example fails with its own code alone\n    %s\n  source:\n%s",
				b.Ref(), want, strings.Join(codes, " "), describe(failures), Indent(wrapped))
		}
	}
	return checked
}

// AssertDocumentedDiagnostics checks that a block naming a diagnostic code in
// its own comment produces it. [AssertInvalid] judges a [TagInvalid] block's
// code exactly, so this skips one.
//
// This is the direction that rots silently: prose saying "this is reported as
// E_INVALID_ANNOTATION" stays readable and convincing long after the loader
// stopped reporting it, or started reporting something else.
func AssertDocumentedDiagnostics(t TB, blocks []Block) (checked int) {
	t.Helper()
	for _, b := range blocks {
		if b.Tag == TagInvalid || b.SkipReason() != "" {
			continue
		}
		want, ok := b.DiagnosticCode()
		if !ok {
			continue
		}
		checked++
		all := load(b.WrapForLoading()).all
		if !slices.ContainsFunc(all, func(iss diag.Issue) bool { return iss.Code().String() == want }) {
			t.Errorf("%s documents %s but the loader reported [%s]",
				b.Ref(), want, strings.Join(distinctCodes(all), " "))
		}
	}
	return checked
}

// distinctCodes returns the codes of issues, each once, in first-seen order.
// A code is read as a string: [diag.NewCode] panics on a registered name.
func distinctCodes(issues []diag.Issue) []string {
	var codes []string
	for _, iss := range issues {
		if c := iss.Code().String(); !slices.Contains(codes, c) {
			codes = append(codes, c)
		}
	}
	return codes
}

// describe renders issues one per line for a failure message.
func describe(issues []diag.Issue) string {
	lines := make([]string, 0, len(issues))
	for _, iss := range issues {
		span := iss.Span()
		lines = append(lines, fmt.Sprintf("%s %s at line %d: %s",
			iss.Severity(), iss.Code(), span.Start.Line, iss.Message()))
	}
	return strings.Join(lines, "\n    ")
}
