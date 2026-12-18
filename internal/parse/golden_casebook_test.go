package parse

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/yammmtest"
)

// Where the casebook's sources and goldens are, relative to the repo root.
const (
	casebookSources = "internal/parse/testdata/casebook/"
	casebookGoldens = "internal/parse/testdata/golden/casebook/"
)

// caseManifest lists malformed cases, each planting known defects. Their goldens freeze the diagnostics and
// the declarations that survive, since diagnostics alone do not show a well-formed property that recovery
// deleted.
type caseManifest struct {
	Cases []caseSpec `json:"cases"`
}

type caseSpec struct {
	File         string             `json:"file"`
	Category     string             `json:"category"`
	Defects      []defectSpec       `json:"defects"`
	OracleOnly   []oracleOnlySpec   `json:"oracle_only,omitempty"`
	AllowedNoise []allowedNoiseSpec `json:"allowed_noise,omitempty"`
}

type defectSpec struct {
	ID            string `json:"id"`
	Kind          string `json:"kind"` // "syntax" | "semantic"
	ExpectCode    string `json:"expect_code"`
	Anchor        [2]int `json:"anchor"`
	AllowSpanless bool   `json:"allow_spanless,omitempty"`
	// OracleOnly marks a defect a reference parser reports and this one does not. Such a defect must stay
	// unmatched, so the flag cannot cover one that comes back.
	OracleOnly bool   `json:"oracle_only,omitempty"`
	Note       string `json:"note,omitempty"`
}

type oracleOnlySpec struct {
	Decl string `json:"decl"`
	Why  string `json:"why"`
}

type allowedNoiseSpec struct {
	Code string `json:"code"`
	Why  string `json:"why"`
}

func TestGoldenCasebook(t *testing.T) {
	cases, dir := loadCasebook(t)
	for _, cs := range cases {
		t.Run(cs.File, func(t *testing.T) {
			src := readCase(t, dir, cs.File)
			got, _ := project(cs.File, src)
			yammmtest.GoldenJSON(t, filepath.Join("golden", "casebook", cs.File), got)
		})
	}
}

// Manifest, sources and goldens must name the same cases: a golden outlives a case that leaves the other two.
func TestGoldenCasebook_ManifestSourcesAndGoldensAgree(t *testing.T) {
	cases, _ := loadCasebook(t)
	manifest := make([]string, 0, len(cases))
	for _, c := range cases {
		manifest = append(manifest, c.File)
	}
	var sources, goldens []string
	for _, f := range trackedFiles(t) {
		if name, ok := strings.CutPrefix(f, casebookSources); ok && path.Ext(name) == ".yammm" {
			sources = append(sources, name)
		}
		if name, ok := strings.CutPrefix(f, casebookGoldens); ok {
			goldens = append(goldens, strings.TrimSuffix(name, ".golden"))
		}
	}
	require.NotEmpty(t, manifest)
	assert.Equal(t, manifest, sources, "tracked casebook sources")
	assert.Equal(t, manifest, goldens, "tracked casebook goldens")
}

// The golden names each planted defect a case's diagnostics reach and each declaration that comes out of the
// parse, so a lost declaration is a one-line diff.
func TestGoldenCasebookSurvival(t *testing.T) {
	cases, dir := loadCasebook(t)
	var b strings.Builder
	b.WriteString("# Golden set 2 — casebook defect reporting and declaration survival\n")
	b.WriteString("# 'matched' means a diagnostic of the expected code overlaps the planted\n")
	b.WriteString("# anchor lines. 'oracle_only' entries are deliberate differences from the\n")
	b.WriteString("# retired reference parser, kept with the reason each was accepted.\n")

	for _, cs := range cases {
		src := readCase(t, dir, cs.File)
		got, _ := project(cs.File, src)

		fmt.Fprintf(&b, "\n## %s [%s]\n", cs.File, cs.Category)

		matched := map[string]bool{}
		noise, firstHit := 0, ""
		for i, d := range got.Diags {
			id := classify(cs.Defects, d.Code, !d.Spanless, d.Line, d.EndLine)
			if id == "" {
				noise++
				continue
			}
			matched[id] = true
			if i == 0 {
				firstHit = id
			}
		}
		fmt.Fprintf(&b, "first-hit: %s\nnoise: %d\n", orNone(firstHit), noise)

		b.WriteString("defects:\n")
		for _, d := range cs.Defects {
			status := "unmatched"
			if matched[d.ID] {
				status = "matched"
			}
			if d.OracleOnly {
				status += " (oracle-only: must stay unmatched)"
			}
			fmt.Fprintf(&b, "  %-4s %-8s %-28s %s\n", d.ID, d.Kind, d.ExpectCode, status)
			assert.False(t, matched[d.ID] && d.OracleOnly,
				"%s: defect %s is flagged oracle-only but is matched; the flag must not cover a defect this parser reports",
				cs.File, d.ID)
		}

		b.WriteString("decls:\n")
		for _, d := range declInventory(got) {
			fmt.Fprintf(&b, "  %s\n", d)
		}

		if len(cs.OracleOnly) > 0 {
			b.WriteString("oracle_only (the reference parser built these; this one deliberately does not):\n")
			for _, o := range cs.OracleOnly {
				fmt.Fprintf(&b, "  %s — %s\n", o.Decl, o.Why)
			}
		}
		for _, n := range cs.AllowedNoise {
			fmt.Fprintf(&b, "allowed_noise: %s — %s\n", n.Code, n.Why)
		}
	}
	yammmtest.Golden(t, filepath.Join("golden", "casebook_survival"), []byte(b.String()))
}

func declInventory(s *projSchema) []string {
	var out []string
	for _, d := range s.DataTypes {
		out = append(out, "datatype "+d.Name)
	}
	for _, t := range s.Types {
		out = append(out, "type "+t.Name)
		for _, p := range t.Props {
			out = append(out, t.Name+"."+p.Name)
		}
		for _, r := range t.Rels {
			out = append(out, t.Name+" --> "+r.Name)
		}
	}
	sort.Strings(out)
	return out
}

// classify returns the id of the first defect an issue satisfies, by code and anchor-line overlap or spanless
// tolerance, or "" for noise.
func classify(defects []defectSpec, code string, hasSpan bool, startLine, endLine int) string {
	for _, d := range defects {
		if code != d.ExpectCode {
			continue
		}
		if !hasSpan {
			if d.AllowSpanless {
				return d.ID
			}
			continue
		}
		if startLine <= d.Anchor[1] && endLine >= d.Anchor[0] {
			return d.ID
		}
	}
	return ""
}

func loadCasebook(tb testing.TB) ([]caseSpec, string) {
	tb.Helper()
	dir := filepath.Join("testdata", "casebook")
	b, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	require.NoError(tb, err)
	var m caseManifest
	require.NoError(tb, json.Unmarshal(b, &m), "parse casebook manifest")
	sort.Slice(m.Cases, func(i, j int) bool { return m.Cases[i].File < m.Cases[j].File })
	return m.Cases, dir
}

func readCase(tb testing.TB, dir, file string) string {
	tb.Helper()
	b, err := os.ReadFile(filepath.Join(dir, file))
	require.NoError(tb, err)
	return string(b)
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}
