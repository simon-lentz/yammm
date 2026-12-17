package gogen

import (
	"strings"
	"testing"
)

func TestTypeCheck_RejectsForeignImport(t *testing.T) {
	t.Parallel()
	src := []byte("package p\n\nimport \"strconv\"\n\nvar _ = strconv.Itoa\n")
	err := typeCheck(src)
	if err == nil {
		t.Fatal("expected the stub importer to refuse strconv")
	}
	if !strings.Contains(err.Error(), "strconv") {
		t.Errorf("error does not name the refused path: %v", err)
	}
}

func TestTypeCheck_ServesTimeAndJSON(t *testing.T) {
	t.Parallel()
	src := []byte(`package p

import (
	"encoding/json"
	"time"
)

type Date struct{ time.Time }

func (v Date) MarshalJSON() ([]byte, error) { return json.Marshal(v.Format(time.DateOnly)) }

func (v *Date) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return err
	}
	v.Time = t
	return nil
}
`)
	if err := typeCheck(src); err != nil {
		t.Fatalf("typeCheck: %v", err)
	}
}

// Every type is given one Go name, which formats cleanly and does not type-check.
func TestGenerate_RefusesSourceThatDoesNotTypeCheck(t *testing.T) {
	t.Parallel()

	g, err := newGenerator(loadFixture(t, "relations"))
	if err != nil {
		t.Fatal(err)
	}
	if err := g.nameDeclarations(); err != nil {
		t.Fatal(err)
	}
	for id := range g.names.types {
		g.names.types[id] = "Dup"
	}
	data, err := g.emit()
	if err == nil || !strings.Contains(err.Error(), "did not type-check") {
		t.Errorf("generate = %v, want the type-check refusal", err)
	}
	if data != nil {
		t.Errorf("generate returned %d bytes with its error", len(data))
	}
}
