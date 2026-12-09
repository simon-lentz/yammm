package schema_test

import (
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
)

// An unknown type is reported at the name the reference writes, as
// E_INVALID_SUPERTYPE is, never at the whole declaration that holds it.
func TestLoad_AnUnknownTypeIsReportedAtItsName(t *testing.T) {
	t.Parallel()
	source := "schema \"main\"\n" +
		"type C extends NoSuper {\n    id String primary\n}\n" +
		"type D {\n    id String primary\n    p NoData\n    q List<NoElement>\n    --> R (one) NoTarget\n    --> E (one) C {\n        w NoEdge\n    }\n}\n" +
		"type Alias = List<NoAliased>\n"
	lines := strings.Split(source, "\n")
	res := loadStringErr(t, source)
	want := map[string]bool{"NoSuper": true, "NoData": true, "NoElement": true, "NoTarget": true, "NoEdge": true, "NoAliased": true}
	for issue := range res.Issues() {
		if issue.Code() != diag.E_UNKNOWN_TYPE {
			t.Errorf("unexpected %s: %s", issue.Code(), issue.Message())
			continue
		}
		sp := issue.Span()
		if sp.Start.Line != sp.End.Line {
			t.Errorf("%q spans lines %d to %d, want its name's line", issue.Message(), sp.Start.Line, sp.End.Line)
			continue
		}
		runes := []rune(lines[sp.Start.Line-1])
		got := string(runes[sp.Start.Column-1 : sp.End.Column-1])
		if !want[got] {
			t.Errorf("%q spans %q, want the unknown name", issue.Message(), got)
		}
		delete(want, got)
	}
	for name := range want {
		t.Errorf("no E_UNKNOWN_TYPE at %s", name)
	}
}
