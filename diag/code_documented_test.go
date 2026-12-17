package diag_test

import (
	"os"
	"regexp"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/raceskip"

	// These register their own codes with diag when imported.
	_ "github.com/simon-lentz/yammm/internal/clicode"
	_ "github.com/simon-lentz/yammm/neo4j"
	_ "github.com/simon-lentz/yammm/schema/cypher"
)

const diagnosticsRefPath = "../claude-plugin/skills/yammm/references/diagnostics.md"

const specRefPath = "../docs/SPEC.md"

// The other direction, a documented name that is no registered code, is [TestModuleCitesRegisteredCodes]'s.
func TestRegisteredCodesDocumented(t *testing.T) {
	// The documents are read on one goroutine, and the detector multiplies each read.
	raceskip.Skip(t)
	for _, oracle := range []struct{ name, path string }{
		{"diagnostics.md", diagnosticsRefPath},
		{"SPEC.md", specRefPath},
	} {
		content, err := os.ReadFile(oracle.path)
		if os.IsNotExist(err) {
			t.Errorf("%s not found at %s; the gate has no oracle", oracle.name, oracle.path)
			continue
		}
		if err != nil {
			t.Fatalf("read %s: %v", oracle.name, err)
		}

		text := string(content)
		for _, c := range diag.AllCodes() {
			if !documents(text, c.String()) {
				t.Errorf("registered code %s is not documented in %s", c, oracle.name)
			}
		}
	}

	t.Logf("verified %d registered codes against both oracles", len(diag.AllCodes()))
}

// documents reports whether text names code as a whole word. One code can be a substring of another.
func documents(text, code string) bool {
	return regexp.MustCompile(`\b` + regexp.QuoteMeta(code) + `\b`).MatchString(text)
}

func TestDocuments(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		text string
		want bool
	}{
		{"| `E_UNRESOLVED_REQUIRED` | a required association |", true},
		{"E_UNRESOLVED_REQUIRED.", true},
		{"| `E_UNRESOLVED_REQUIRED_COMPOSITION` | a required part |", false},
		{"XE_UNRESOLVED_REQUIRED", false},
	} {
		if got := documents(c.text, "E_UNRESOLVED_REQUIRED"); got != c.want {
			t.Errorf("documents(%q) = %v, want %v", c.text, got, c.want)
		}
	}
}
