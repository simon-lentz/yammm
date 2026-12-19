package diag_test

import (
	"iter"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
)

func severities() []diag.Severity {
	return []diag.Severity{diag.Fatal, diag.Error, diag.Warning, diag.Info, diag.Hint}
}

// spanAt returns the point line:column of one synthetic schema.
func spanAt(line, column int) location.Span {
	pos := location.Position{Line: line, Column: column}
	return location.Span{Source: yammmtest.Must(location.NewSourceID("test://schema.yammm")), Start: pos, End: pos}
}

func build(sev diag.Severity, code diag.Code, message string) diag.Issue {
	return diag.NewIssue(sev, code, message).Build()
}

// details returns one detail for each key and value pair.
func details(pairs ...string) []diag.Detail {
	var out []diag.Detail
	for pair := range slices.Chunk(pairs, 2) {
		out = append(out, diag.Detail{Key: pair[0], Value: pair[1]})
	}
	return out
}

// collected returns the Result of a collector of the given limit that collected issues in order.
func collected(limit int, issues ...diag.Issue) diag.Result {
	c := diag.NewCollector(limit)
	for _, issue := range issues {
		c.Collect(issue)
	}
	return c.Result()
}

func messages(issues iter.Seq[diag.Issue]) []string {
	var out []string
	for issue := range issues {
		out = append(out, issue.Message())
	}
	return out
}

// failure returns the Result err holds, which must be a *diag.ResultError.
func failure(tb testing.TB, err error) diag.Result {
	tb.Helper()
	var re *diag.ResultError
	require.ErrorAs(tb, err, &re)
	return re.Result
}

// sameIssue and sameSeverity are the merge function and the retag that change nothing.
func sameIssue(issue diag.Issue) diag.Issue { return issue }

func sameSeverity(sev diag.Severity, _ diag.Code) (diag.Severity, bool) { return sev, true }
