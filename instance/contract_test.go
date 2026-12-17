package instance_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

// contractFixture loads a schema and its data file, which holds {"TypeName": [instances...]}.
func contractFixture(t *testing.T, schemaFile, dataFile string) (schema.Schema, map[string][]map[string]any) {
	t.Helper()
	src, err := os.ReadFile(filepath.Join("testdata", "contract", schemaFile))
	if err != nil {
		t.Fatal(err)
	}
	s, loadErr := schema.LoadString(t.Context(), string(src), schemaFile)
	if loadErr != nil {
		t.Fatalf("load %s: %s", schemaFile, loadErr)
	}

	raw, err := os.ReadFile(filepath.Join("testdata", "contract", dataFile))
	if err != nil {
		t.Fatal(err)
	}
	// The yammm command decodes a data file this way, and an Integer refuses a float64.
	var data map[string][]map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&data); err != nil {
		t.Fatal(err)
	}
	return s, data
}

// Every invariant in the corpus states one documented behaviour and must hold. The floor on their count makes
// an emptied fixture fail.
func TestContract_PassCorpus(t *testing.T) {
	t.Parallel()
	s, data := contractFixture(t, "contract_pass.yammm", "data_pass.json")

	typ, ok := s.Type("T")
	if !ok {
		t.Fatal("contract_pass.yammm declares no type T")
	}
	if n := len(slices.Collect(typ.Invariants())); n < 100 {
		t.Fatalf("contract_pass.yammm declares %d invariants, floor is 100 — fixture emptied?", n)
	}

	v := instance.NewValidator(s)
	validated := 0
	for typeName, instances := range data {
		for _, props := range instances {
			valid, err := v.ValidateOne(t.Context(), typeName, instance.RawInstance{Properties: props})
			if err != nil {
				t.Errorf("pass corpus drew diagnostics: %s", err)
			}
			if valid.IsZero() {
				t.Error("pass corpus returned nil instance")
			}
			validated++
		}
	}

	// An emptied data file would leave every assertion above unreached.
	if validated == 0 {
		t.Fatal("data_pass.json drove no instance — every assertion above was skipped")
	}
	for typ := range s.Types() {
		typeName := typ.Name()
		// An abstract or part type has no ValidateOne entry point.
		if typ.IsAbstract() || typ.IsPart() {
			continue
		}
		if len(data[typeName]) == 0 {
			t.Errorf("type %q is declared in the corpus but has no instance in data_pass.json", typeName)
		}
	}
}

// Each probe draws exactly its predicted diagnostics. What the static checker refuses at load cannot appear
// here, and its rows are in invariant_contract_test.go.
func TestContract_ErrCorpus(t *testing.T) {
	t.Parallel()
	s, data := contractFixture(t, "contract_err.yammm", "data_err.json")

	want := []string{
		`E_EVAL_ERROR: invariant "x_int_div_zero": integer division by zero`,
		`E_EVAL_ERROR: invariant "x_min_empty": min of empty sequence`,
		`E_EVAL_ERROR: invariant "x_mod_zero": modulo by zero`,
		`E_EVAL_ERROR: invariant "x_nonbool_invariant_result": evaluates to an integer, and an invariant evaluates to a boolean`,
		`E_EVAL_ERROR: invariant "x_reduce_empty_no_init": reduce of empty sequence with no initial value`,
		"E_INVARIANT_FAIL: f_nil_result_is_falsey",
	}

	v := instance.NewValidator(s)
	var got []string
	for typeName, instances := range data {
		for _, props := range instances {
			valid, result := diagtest.Issues(t, func() (instance.ValidInstance, error) {
				return v.ValidateOne(t.Context(), typeName, instance.RawInstance{Properties: props})
			})
			if !valid.IsZero() {
				t.Error("err corpus returned a valid instance")
			}
			for issue := range result.Issues() {
				if c := issue.Code(); c != diag.E_EVAL_ERROR && c != diag.E_INVARIANT_FAIL {
					t.Errorf("unexpected code %s: %s", c, issue.Message())
				}
				got = append(got, issue.Code().String()+": "+issue.Message())
			}
		}
	}
	slices.Sort(got)
	yammmtest.Diff(t, want, got)
}
