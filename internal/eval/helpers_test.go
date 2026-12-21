package eval_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

// row is an invariant on Values in testdata/values.yammm, and what validation reports of it over
// testdata/values.json: "true", "false", "nil", which fails as false does, or the text of the evaluation's
// error.
type row struct {
	invariant string
	want      string
}

// Values of unknown kind at load: the static check claims nothing of a Reduce over a list it does not know
// to be empty.
const (
	anInteger = `(xs -> Reduce(0) |$a, $x| { $x })`
	aString   = `(xs -> Reduce(nil) |$a, $x| { "a" })`
	aBoolean  = `(xs -> Reduce(nil) |$a, $x| { true })`
	aFloat    = `(xs -> Reduce(nil) |$a, $x| { 1.5 })`
	aList     = `(xs -> Reduce(nil) |$a, $x| { xs })`
	aMap      = `(LINES -> Reduce(nil) |$a, $x| { $x })`
	// maps is a list of the two lines, each of unknown kind.
	maps = `(LINES -> Map |$l| { [$l] -> Reduce(nil) |$a, $x| { $x } })`
	// anError is an operand whose evaluation fails with plusNil.
	anError = `(absentInt + 1)`
	plusNil = "+ takes two numbers, two strings or two lists, and its operands are nil and an integer"
)

// check loads every row's invariant into one schema, validates the instance, and asserts each row's outcome.
func check(t *testing.T, rows []row) {
	t.Helper()
	text, found := strings.CutSuffix(string(yammmtest.Must(os.ReadFile("testdata/values.yammm"))), "}\n")
	require.True(t, found)
	var src strings.Builder
	src.WriteString(text)
	for i, r := range rows {
		fmt.Fprintf(&src, "\t! \"e%d\" %s\n", i, r.invariant)
		// A probe tells a false from a nil, which an invariant reads as false.
		switch r.want {
		case "false":
			fmt.Fprintf(&src, "\t! \"p%d\" !(%s)\n", i, r.invariant)
		case "nil":
			fmt.Fprintf(&src, "\t! \"p%d\" (%s) == nil\n", i, r.invariant)
		}
	}
	src.WriteString("}\n")
	s, err := schema.LoadString(t.Context(), src.String(), "values.yammm")
	require.NoError(t, err)

	got := make([]string, len(rows))
	for i := range got {
		got[i] = "true"
	}
	probeFailed := make([]bool, len(rows))
	_, err = instance.NewValidator(s, instance.WithIssueLimit(0)).ValidateOne(t.Context(), "Values", instance.RawInstance{Properties: values(t)})
	if err != nil {
		re, ok := errors.AsType[*diagnostic.ResultError](err)
		require.True(t, ok, err)
		for issue := range re.Result.Issues() {
			name := detail(issue, diagnostic.DetailKeyInvariant)
			if probe, ok := strings.CutPrefix(name, "p"); ok {
				i, err := strconv.Atoi(probe)
				require.NoError(t, err, issue.Message())
				probeFailed[i] = true
				continue
			}
			i, err := strconv.Atoi(strings.TrimPrefix(name, "e"))
			require.NoError(t, err, issue.Message())
			switch issue.Code() {
			case instance.E_INVARIANT_FAIL:
				got[i] = "false"
			case instance.E_EVAL_ERROR:
				got[i] = strings.TrimPrefix(issue.Message(), fmt.Sprintf("invariant %q: ", name))
			default:
				require.Fail(t, "the instance drew an issue that is no invariant's", issue.Message())
			}
		}
	}
	for i, r := range rows {
		probed := r.want == "false" || r.want == "nil"
		if got[i] == "false" && probed && probeFailed[i] == (r.want == "false") {
			got[i] = "nil"
		}
		assert.Equal(t, r.want, got[i], r.invariant)
	}
}

// values returns the properties of testdata/values.json, its numbers as the json.Number a decoder gives.
func values(t *testing.T) map[string]any {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(string(yammmtest.Must(os.ReadFile("testdata/values.json")))))
	decoder.UseNumber()
	var props map[string]any
	require.NoError(t, decoder.Decode(&props))
	return props
}

func detail(issue diagnostic.Issue, key string) string {
	for _, d := range issue.Details() {
		if d.Key == key {
			return d.Value
		}
	}
	return ""
}
