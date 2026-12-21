package diagnostic_test

import (
	"iter"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
)

func severities() []diagnostic.Severity {
	return []diagnostic.Severity{diagnostic.Fatal, diagnostic.Error, diagnostic.Warning, diagnostic.Info, diagnostic.Hint}
}

// spanAt returns the point line:column of one synthetic schema.
func spanAt(line, column int) location.Span {
	pos := location.Position{Line: line, Column: column}
	return location.Span{Source: yammmtest.Must(location.NewSourceID("test://schema.yammm")), Start: pos, End: pos}
}

func build(sev diagnostic.Severity, code diagnostic.Code, message string) diagnostic.Issue {
	return diagnostic.NewIssue(sev, code, message).Build()
}

// details returns one detail for each key and value pair.
func details(pairs ...string) []diagnostic.Detail {
	var out []diagnostic.Detail
	for pair := range slices.Chunk(pairs, 2) {
		out = append(out, diagnostic.Detail{Key: pair[0], Value: pair[1]})
	}
	return out
}

// collected returns the Result of a collector of the given limit that collected issues in order.
func collected(limit int, issues ...diagnostic.Issue) diagnostic.Result {
	c := diagnostic.NewCollector(limit)
	for _, issue := range issues {
		c.Collect(issue)
	}
	return c.Result()
}

func messages(issues iter.Seq[diagnostic.Issue]) []string {
	var out []string
	for issue := range issues {
		out = append(out, issue.Message())
	}
	return out
}

// failure returns the Result err holds, which must be a *diagnostic.ResultError.
func failure(tb testing.TB, err error) diagnostic.Result {
	tb.Helper()
	var re *diagnostic.ResultError
	require.ErrorAs(tb, err, &re)
	return re.Result
}

// sameIssue and sameSeverity are the merge function and the retag that change nothing.
func sameIssue(issue diagnostic.Issue) diagnostic.Issue { return issue }

func sameSeverity(sev diagnostic.Severity, _ diagnostic.Code) (diagnostic.Severity, bool) {
	return sev, true
}
