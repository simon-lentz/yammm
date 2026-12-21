package jsondata_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/internal/clicode"
	"github.com/simon-lentz/yammm/internal/jsondata"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
)

var testSource = yammmtest.Must(location.NewSourceID("test://data.json"))

func parseDoc(t *testing.T, doc string) (map[string]jsondata.Batch, diagnostic.Result) {
	t.Helper()
	return jsondata.Parse(t.Context(), testSource, []byte(doc))
}

// issueAt reports whether result holds an E_DATA_PARSE error at line:column whose message contains text.
func issueAt(result diagnostic.Result, text string, line, column int) bool {
	for issue := range result.Issues() {
		if issue.Severity() == diagnostic.Error && issue.Code() == clicode.DataParse &&
			strings.Contains(issue.Message(), text) &&
			issue.Span().Start.Line == line && issue.Span().Start.Column == column {
			return true
		}
	}
	return false
}

// detailAt returns the parse detail of the E_DATA_PARSE issue whose message contains text, or "".
func detailAt(result diagnostic.Result, text string) string {
	for issue := range result.Issues() {
		if issue.Code() != clicode.DataParse || !strings.Contains(issue.Message(), text) {
			continue
		}
		for _, d := range issue.Details() {
			if d.Key == diagnostic.DetailKeyDetail {
				return d.Value
			}
		}
	}
	return ""
}

func describe(result diagnostic.Result) string {
	var b strings.Builder
	for issue := range result.Issues() {
		b.WriteString("\n  ")
		b.WriteString(issue.Code().String())
		b.WriteString(" ")
		b.WriteString(issue.Message())
		b.WriteString(" at ")
		b.WriteString(issue.Span().Start.String())
	}
	return b.String()
}

// decoderFaults are the messages of the diagnostics a failed decoder read reports.
var decoderFaults = []string{
	"invalid JSON",
	"error reading key",
	"error skipping value",
	"error reading array",
	"error reading array element",
	"error reading closing bracket",
	"error reading closing brace",
}

// isDecoderFault reports whether issue is a failed decoder read. An element that is not an object shares a
// message with one and names a type error.
func isDecoderFault(issue diagnostic.Issue) bool {
	if !slices.Contains(decoderFaults, issue.Message()) {
		return false
	}
	for _, d := range issue.Details() {
		if d.Key == diagnostic.DetailKeyDetail && strings.HasPrefix(d.Value, "json: cannot unmarshal") {
			return false
		}
	}
	return true
}

// decoderFaultOffsets returns the byte offset of each failed decoder read in result.
func decoderFaultOffsets(result diagnostic.Result) []int {
	var offsets []int
	for issue := range result.Issues() {
		if isDecoderFault(issue) {
			offsets = append(offsets, issue.Span().Start.Offset)
		}
	}
	return offsets
}
