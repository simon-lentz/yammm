package doclint

import (
	"fmt"
	"slices"
	"strings"

	"github.com/simon-lentz/yammm/diagnostic"
)

// AssertExamplesParse checks that [ExampleParseErrors] finds nothing in any block but a [TagInvalid] one, and
// returns how many it checked.
func AssertExamplesParse(t TB, blocks []Example) (checked int) {
	t.Helper()
	for _, b := range blocks {
		if b.Tag == TagInvalid {
			continue
		}
		wrapped := b.WrapForParsing()
		if errs := ExampleParseErrors(wrapped); len(errs) > 0 {
			t.Errorf("%s failed to parse:\n  source:\n%s  errors:\n    %s",
				b.Ref(), indent(wrapped), strings.Join(errs, "\n    "))
		}
		checked++
	}
	return checked
}

// AssertExamplesLoad checks that every [TagSchema] block loads and draws no issue at any severity, and
// returns how many it checked.
func AssertExamplesLoad(t TB, blocks []Example) (checked int) {
	t.Helper()
	for _, b := range blocks {
		if b.Tag != TagSchema {
			continue
		}
		wrapped := b.WrapForLoading()
		if got := loadExample(wrapped).all; len(got) > 0 {
			t.Errorf("%s does not load clean:\n    %s\n  source:\n%s", b.Ref(), describe(got), indent(wrapped))
		}
		checked++
	}
	return checked
}

// AssertInvalidExamplesFail checks that every [TagInvalid] block names in its own comment the code that
// refuses it, and that loading it fails with that code and no other. It returns how many it checked.
func AssertInvalidExamplesFail(t TB, blocks []Example) (checked int) {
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
		failures := loadExample(wrapped).failures
		if len(failures) == 0 {
			t.Errorf("%s is tagged %s but loads CLEAN — either the example is no "+
				"longer wrong (retag it, and check the prose around it still holds) "+
				"or the loader stopped rejecting it:\n  source:\n%s",
				b.Ref(), TagInvalid, indent(wrapped))
			continue
		}
		if codes := distinctCodes(failures); len(codes) != 1 || codes[0] != want {
			t.Errorf("%s documents %s but the load fails with [%s]: a WRONG example fails with its own code alone\n    %s\n  source:\n%s",
				b.Ref(), want, strings.Join(codes, " "), describe(failures), indent(wrapped))
		}
	}
	return checked
}

// AssertExamplesDrawTheirCodes checks that a block naming a diagnostic code in its own comment produces it,
// and returns how many it checked. It skips a [TagInvalid] block, which [AssertInvalidExamplesFail] judges.
func AssertExamplesDrawTheirCodes(t TB, blocks []Example) (checked int) {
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
		all := loadExample(b.WrapForLoading()).all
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
