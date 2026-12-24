package doclint

import (
	"fmt"
	"slices"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/location"
)

// ExampleParseErrors returns every error the parser reports over source, as positioned message strings in
// position order. A refusal that needs names or bindings, such as a property named self, comes from a load.
func ExampleParseErrors(source string) []string {
	_, issues := parse.Parse([]byte(source), location.SourceID{})

	kept := slices.DeleteFunc(issues, func(iss diagnostic.Issue) bool {
		return iss.Severity() > diagnostic.Error
	})

	out := make([]string, 0, len(kept))
	for _, iss := range kept {
		span := iss.Span()
		out = append(out, fmt.Sprintf("line %d:%d %s",
			span.Start.Line, span.Start.Column-1, iss.Message()))
	}
	return out
}
