package mdsnippet

import (
	"fmt"
	"slices"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/location"
)

// ParseErrors runs the parser over source and returns, as positioned message
// strings in position order, every error it reports: E_SYNTAX, and each
// refusal the parser decides from a construct's own text, such as a lower-case
// relation name, an Enum of one value or an inverted bound.
//
// The Grammar Summary's refusals that need names or bindings, such as a
// property named self or a List edge property, come from a load, which
// [AssertLoads] and [AssertInvalid] run.
func ParseErrors(source string) []string {
	_, issues := parse.Parse([]byte(source), location.SourceID{})

	kept := slices.DeleteFunc(issues, func(iss diag.Issue) bool {
		return iss.Severity() > diag.Error
	})

	out := make([]string, 0, len(kept))
	for _, iss := range kept {
		span := iss.Span()
		out = append(out, fmt.Sprintf("line %d:%d %s",
			span.Start.Line, span.Start.Column-1, iss.Message()))
	}
	return out
}
