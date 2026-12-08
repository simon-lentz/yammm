package mdsnippet

import (
	"fmt"
	"slices"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/location"
)

// ParseErrors runs the parser over source and returns, as positioned message
// strings, the refusals under the Grammar Summary of docs/SPEC.md that the
// parser decides: E_SYNTAX and the [parse.File.Ungrammatical] issues, such as
// a lower-case relation name or an Enum of one value. An empty slice means the
// parser refuses nothing the Grammar Summary refuses.
//
// The Grammar Summary's other refusals, such as a property named self or a
// List edge property, come from later checks of a load, which [AssertLoads]
// and [AssertInvalid] run. ParseErrors drops the parser's other findings, such
// as an inverted bound: an AssertParses block may be semantically invalid.
func ParseErrors(source string) []string {
	file, issues := parse.Parse([]byte(source), location.SourceID{})

	kept := slices.Concat(file.Ungrammatical, slices.DeleteFunc(issues, func(iss diag.Issue) bool {
		return iss.Code() != diag.E_SYNTAX
	}))
	slices.SortStableFunc(kept, func(a, b diag.Issue) int { return a.Span().Compare(b.Span()) })

	out := make([]string, 0, len(kept))
	for _, iss := range kept {
		span := iss.Span()
		out = append(out, fmt.Sprintf("line %d:%d %s",
			span.Start.Line, span.Start.Column-1, iss.Message()))
	}
	return out
}
