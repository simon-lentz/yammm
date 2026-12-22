package mdsnippet

import (
	"fmt"
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/diagnostic"
)

// TB is the slice of [testing.TB] these gates use. testing.TB cannot be implemented outside the standard
// library, so no test could reach a gate's failure path through it.
type TB interface {
	Helper()
	Errorf(format string, args ...any)
}

// AssertParses checks that [ParseErrors] finds nothing in any block but a [TagInvalid] one, and returns how
// many it checked.
func AssertParses(t TB, blocks []Block) (checked int) {
	t.Helper()
	for _, b := range blocks {
		if b.Tag == TagInvalid {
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

// AssertLoads checks that every [TagSchema] block loads and draws no issue at any severity, and returns how
// many it checked.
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

// AssertInvalid checks that every [TagInvalid] block names in its own comment the code that refuses it, and
// that loading it fails with that code and no other. It returns how many it checked.
func AssertInvalid(t TB, blocks []Block) (checked int) {
	t.Helper()
	for _, b := range blocks {
		if b.Tag != TagInvalid {
			continue
		}
		checked++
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

// AssertDocumentedDiagnostics checks that a block naming a diagnostic code in its own comment produces it,
// and returns how many it checked. It skips a [TagInvalid] block, which [AssertInvalid] judges.
func AssertDocumentedDiagnostics(t TB, blocks []Block) (checked int) {
	t.Helper()
	for _, b := range blocks {
		if b.Tag == TagInvalid {
			continue
		}
		want, ok := b.DiagnosticCode()
		if !ok {
			continue
		}
		checked++
		all := load(b.WrapForLoading()).all
		if !slices.ContainsFunc(all, func(iss diagnostic.Issue) bool { return iss.Code().String() == want }) {
			t.Errorf("%s documents %s but the loader reported [%s]",
				b.Ref(), want, strings.Join(distinctCodes(all), " "))
		}
	}
	return checked
}

func distinctCodes(issues []diagnostic.Issue) []string {
	var codes []string
	for _, iss := range issues {
		if c := iss.Code().String(); !slices.Contains(codes, c) {
			codes = append(codes, c)
		}
	}
	return codes
}

func describe(issues []diagnostic.Issue) string {
	lines := make([]string, 0, len(issues))
	for _, iss := range issues {
		span := iss.Span()
		lines = append(lines, fmt.Sprintf("%s %s at line %d: %s",
			iss.Severity(), iss.Code(), span.Start.Line, iss.Message()))
	}
	return strings.Join(lines, "\n    ")
}
