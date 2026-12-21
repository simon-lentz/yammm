package doclint_test

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/simon-lentz/yammm/internal/doclint"
	"github.com/simon-lentz/yammm/internal/gittree"
	"github.com/simon-lentz/yammm/internal/yammmtest"
)

// Each name of the fixture is a row: a process reference is reported, and a legitimate name is not.
func TestAssertProcessFreeNames_ReportsEveryProcessName(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"pkg/pkg.go":                               "package pkg\n",
		"pkg/residue_group1_test.go":               "package pkg\n",
		"pkg/tier1_group4_test.go":                 "package pkg\n",
		"pkg/gate_fixes_test.go":                   "package pkg\n",
		"pkg/step5_fixes_test.go":                  "package pkg\n",
		"pkg/roundtrip_p2_test.go":                 "package pkg\n",
		"pkg/slate_rows_test.go":                   "package pkg\n",
		"pkg/clause5_validator_test.go":            "package pkg\n",
		"pkg/testdata/g11_wraps.yammm":             "",
		"pkg/testdata/cases/a01_empty.yammm":       "",
		"pkg/testdata/group_3/input.yammm":         "",
		"pkg/testdata/clause_2/input.yammm":        "",
		"pkg/hash_v2_test.go":                      "package pkg\n",
		"pkg/roundtrip_test.go":                    "package pkg\n",
		"pkg/testdata/fuzz/FuzzX/7fa2d0e7b207d272": "",
		"pkg/g20a_rows_test.go":                    "package pkg\n",
		"pkg/k8s_client_test.go":                   "package pkg\n",
		"pkg/group3a_test.go":                      "package pkg\n",
		"pkg/residues_test.go":                     "package pkg\n",
		"pkg/testdata/fixpasses.yammm":             "",
		"pkg/gatefix_test.go":                      "package pkg\n",
		"pkg/testdata/a_323/input.yammm":           "",
		"pkg/testdata/A-551.yammm":                 "",
		"pkg/fixdiffs_test.go":                     "package pkg\n",
		"pkg/fix_passes_test.go":                   "package pkg\n",
		"pkg/fix_diffs_test.go":                    "package pkg\n",
		"pkg/group_3a_test.go":                     "package pkg\n",
		"pkg/testdata/contract_6/input.yammm":      "",
		"pkg/wire_v_2_test.go":                     "package pkg\n",
		"pkg/e2e_test.go":                          "package pkg\n",
		"pkg/s3_upload_test.go":                    "package pkg\n",
		"pkg/.d/x_test.go":                         "package d\n\nimport \"testing\"\n\nfunc TestGroup3(t *testing.T) {}\n",
		"pkg/names_test.go": `package pkg

import "testing"

func TestRoundTripP2_Identity(t *testing.T) {}
func TestCheck_Group3Rows(t *testing.T)     {}
func TestFixPass_Repair(t *testing.T)       {}
func TestClause34_Rows(t *testing.T)        {}
func TestGetFold_O1Performance(t *testing.T) {}
func TestWireV3_Table(t *testing.T)          {}
func TestUTF8Int64Keys(t *testing.T)         {}
func TestRoundTrip_Identity(t *testing.T)    {}
func TestA_551Rows(t *testing.T)             {}
func TestG20bRows(t *testing.T)              {}
func TestContract6_Form(t *testing.T)        {}
func TestDecode_A_Record(t *testing.T)       {}
func TestWire_V_2(t *testing.T)              {}
func TestLookup_O_1(t *testing.T)            {}
func TestCurveP_256(t *testing.T)            {}
func TestParse_X_509Chain(t *testing.T)      {}
func TestServe_H2(t *testing.T)              {}
func TestE2E_Cluster(t *testing.T)           {}
func TestK8SClient(t *testing.T)             {}
func TestI18N(t *testing.T)                  {}
func TestL10n(t *testing.T)                  {}
func TestA11Y(t *testing.T)                  {}
func TestCurveP384(t *testing.T)             {}
func TestCurveP_521(t *testing.T)            {}
func TestServe_H3(t *testing.T)              {}
func TestServe_H2c(t *testing.T)             {}
func TestE2EHTTP(t *testing.T)               {}
func TestK8SV1(t *testing.T)                 {}
func TestA11YS3(t *testing.T)                {}
func TestI18NUTF8(t *testing.T)              {}
func TestRun_E_2E(t *testing.T)              {}
func TestPod_K_8S(t *testing.T)              {}
func TestServe_H2C(t *testing.T)             {}
func TestG11API(t *testing.T)                {}
func helperGroup3() {}
`,
	}
	root := writeModule(t, files)
	r := &recorder{}
	paths, tests := doclint.AssertProcessFreeNames(r, root)
	yammmtest.Diff(t, []string{
		`pkg/clause5_validator_test.go: the name "clause5_validator_test.go" carries the process reference "clause5"; name it for what it holds`,
		`pkg/fix_diffs_test.go: the name "fix_diffs_test.go" carries the process reference "fix_diffs"; name it for what it holds`,
		`pkg/fix_passes_test.go: the name "fix_passes_test.go" carries the process reference "fix_passes"; name it for what it holds`,
		`pkg/fixdiffs_test.go: the name "fixdiffs_test.go" carries the process reference "fixdiffs"; name it for what it holds`,
		`pkg/g20a_rows_test.go: the name "g20a_rows_test.go" carries the process reference "g20a"; name it for what it holds`,
		`pkg/gate_fixes_test.go: the name "gate_fixes_test.go" carries the process reference "gate_fixes"; name it for what it holds`,
		`pkg/gatefix_test.go: the name "gatefix_test.go" carries the process reference "gatefix"; name it for what it holds`,
		`pkg/group3a_test.go: the name "group3a_test.go" carries the process reference "group3a"; name it for what it holds`,
		`pkg/group_3a_test.go: the name "group_3a_test.go" carries the process reference "group_3a"; name it for what it holds`,
		`pkg/residue_group1_test.go: the name "residue_group1_test.go" carries the process reference "residue"; name it for what it holds`,
		`pkg/residues_test.go: the name "residues_test.go" carries the process reference "residues"; name it for what it holds`,
		`pkg/roundtrip_p2_test.go: the name "roundtrip_p2_test.go" carries the process reference "p2"; name it for what it holds`,
		`pkg/slate_rows_test.go: the name "slate_rows_test.go" carries the process reference "slate"; name it for what it holds`,
		`pkg/step5_fixes_test.go: the name "step5_fixes_test.go" carries the process reference "step5"; name it for what it holds`,
		`pkg/testdata/A-551.yammm: the name "A-551.yammm" carries the process reference "a_551"; name it for what it holds`,
		`pkg/testdata/a_323/input.yammm: the name "a_323" carries the process reference "a_323"; name it for what it holds`,
		`pkg/testdata/cases/a01_empty.yammm: the name "a01_empty.yammm" carries the process reference "a01"; name it for what it holds`,
		`pkg/testdata/clause_2/input.yammm: the name "clause_2" carries the process reference "clause_2"; name it for what it holds`,
		`pkg/testdata/contract_6/input.yammm: the name "contract_6" carries the process reference "contract_6"; name it for what it holds`,
		`pkg/testdata/fixpasses.yammm: the name "fixpasses.yammm" carries the process reference "fixpasses"; name it for what it holds`,
		`pkg/testdata/g11_wraps.yammm: the name "g11_wraps.yammm" carries the process reference "g11"; name it for what it holds`,
		`pkg/testdata/group_3/input.yammm: the name "group_3" carries the process reference "group_3"; name it for what it holds`,
		`pkg/tier1_group4_test.go: the name "tier1_group4_test.go" carries the process reference "tier1"; name it for what it holds`,
		`pkg/names_test.go:5:1: TestRoundTripP2_Identity carries the process reference "p2"; name it for what it pins`,
		`pkg/names_test.go:6:1: TestCheck_Group3Rows carries the process reference "group3"; name it for what it pins`,
		`pkg/names_test.go:7:1: TestFixPass_Repair carries the process reference "fix_pass"; name it for what it pins`,
		`pkg/names_test.go:8:1: TestClause34_Rows carries the process reference "clause34"; name it for what it pins`,
		`pkg/names_test.go:13:1: TestA_551Rows carries the process reference "a_551"; name it for what it pins`,
		`pkg/names_test.go:14:1: TestG20bRows carries the process reference "g20b"; name it for what it pins`,
		`pkg/names_test.go:15:1: TestContract6_Form carries the process reference "contract6"; name it for what it pins`,
		`pkg/names_test.go:30:1: TestServe_H2c carries the process reference "h2c"; name it for what it pins`,
		`pkg/names_test.go:37:1: TestServe_H2C carries the process reference "h2c"; name it for what it pins`,
		`pkg/names_test.go:38:1: TestG11API carries the process reference "g11"; name it for what it pins`,
	}, relativeReports(root, r.msgs))
	// The .d directory holds no package, so its TestGroup3 is not read.
	assert.Equal(t, 34, paths)
	assert.Equal(t, 34, tests)
}

// The repository lists nothing under the copy, and an empty listing would read as a clean run.
func TestAssertProcessFreeNames_ReadsACopyInsideARepositoryThatTracksNoneOfIt(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	gittree.WriteFile(t, dir, "top.txt", []byte("top\n"))
	gittree.Index(t, dir, "top.txt")
	root := filepath.Join(dir, "copy")
	gittree.WriteFile(t, root, "go.mod", []byte("module example.com/copy\n\ngo 1.26\n"))
	gittree.WriteFile(t, root, "copy_test.go", []byte("package copy\n\nimport \"testing\"\n\nfunc TestCopy(t *testing.T) {}\n"))

	r := &recorder{}
	paths, tests := doclint.AssertProcessFreeNames(r, root)
	assert.Empty(t, r.msgs)
	assert.Equal(t, 2, paths)
	assert.Equal(t, 1, tests)
}
