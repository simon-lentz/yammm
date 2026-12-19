package diag_test

import (
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/doclint"

	"github.com/simon-lentz/yammm/internal/raceskip"

	// These register their own codes with diag when imported.
	_ "github.com/simon-lentz/yammm/internal/clicode"
	_ "github.com/simon-lentz/yammm/neo4j"
	_ "github.com/simon-lentz/yammm/schema/cypher"
	_ "github.com/simon-lentz/yammm/snapshot"
)

// A code renamed or removed leaves its name behind in godoc and in Markdown.
func TestModuleCitesRegisteredCodes(t *testing.T) {
	t.Parallel()
	// The module is read on one goroutine, and the detector multiplies each read.
	raceskip.Skip(t)
	var codes []string
	for _, c := range diag.AllCodes() {
		codes = append(codes, c.String())
	}
	n := doclint.AssertCitedCodesExist(t, "..", doclint.CodeRules{
		Codes: codes,
		Exclude: []string{
			// Trigger queries are what a user might type, not claims about yammm.
			"claude-plugin/skills/*/evals/*.md",
		},
		// NewCode's example registers a code, so it names one diag does not hold.
		Placeholders: []string{"E_MY_ERROR"},
	})
	// A walk that stops reaching the source fails.
	if n.Comments < commentCitationFloor {
		t.Errorf("read only %d code names in Go comments; the walk is not reaching the source", n.Comments)
	}
	if n.Markdown < markdownCitationFloor {
		t.Errorf("read only %d code names in Markdown; the walk is not reaching the corpus", n.Markdown)
	}
	t.Logf("read %d code names in Go comments and %d in Markdown", n.Comments, n.Markdown)
}

const (
	commentCitationFloor  = 200
	markdownCitationFloor = 380
)
