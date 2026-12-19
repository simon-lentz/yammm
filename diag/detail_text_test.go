package diag

import (
	"strconv"
	"testing"
	"unicode/utf8"
)

// detailInputs holds valid text, and each way a byte sequence fails to be UTF-8.
var detailInputs = []string{
	"amount",
	"",
	"naïve ✓",
	"a\uFFFDb",
	`a"b\c`,
	"te\xffxt",
	"abcde\xff",
	"\xc3",
	"é\xffé",
	"\xed\xa0\x80",
	"\xc0\xaf",
	"\xf5\x80\x80\x80",
	"\xe2\x82",
	"ok\x00nul",
}

// wantDetail restates the detail rule without the library's own check.
func wantDetail(v string) string {
	for i := 0; i < len(v); {
		r, size := utf8.DecodeRuneInString(v[i:])
		if r == utf8.RuneError && size == 1 {
			return strconv.Quote(v)
		}
		i += size
	}
	return v
}

func TestIssueBuilder_HoldsEveryDetailValueToValidUTF8(t *testing.T) {
	t.Parallel()
	base := NewIssue(Error, codeE, "m").Build()
	for _, v := range detailInputs {
		builds := map[string]Issue{
			"WithDetail":  NewIssue(Error, codeE, "m").WithDetail(DetailKeyField, v).Build(),
			"WithDetails": NewIssue(Error, codeE, "m").WithDetails(Detail{Key: DetailKeyField, Value: v}).Build(),
			"FromIssue":   FromIssue(base).WithDetail(DetailKeyField, v).Build(),
		}
		for how, issue := range builds {
			if len(issue.Details()) == 0 {
				t.Fatalf("%s(%q): no detail", how, v)
			}
			for _, d := range issue.Details() {
				if !utf8.ValidString(d.Value) {
					t.Errorf("%s(%q): detail %s is not valid UTF-8: %q", how, v, d.Key, d.Value)
				}
				if d.Value != wantDetail(v) {
					t.Errorf("%s(%q): detail %s = %q, want %q", how, v, d.Key, d.Value, wantDetail(v))
				}
			}
		}
	}
}
