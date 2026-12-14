package snapshot_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/instancetest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
)

// oneSlotReaderSchema declares a (one) ADDRESS composition beside a (_:many) LINES.
func oneSlotReaderSchema(t *testing.T) schema.Schema {
	t.Helper()
	const src = `schema "one_slot_reader"

type Order {
	id String primary
	*-> ADDRESS (one) Address
	*-> LINES (_:many) Line
}

part type Address {
	street String primary
}

part type Line {
	sku String primary
}
`
	s, err := schema.LoadString(t.Context(), src, "one_slot_reader.yammm")
	if err != nil {
		t.Fatalf("load: %s", err)
	}
	return s
}

// oneSlotDocument returns a document whose (one) ADDRESS slot holds one child, and a copy with a second one
// spliced in. Every writer refuses the shape, and the reader requires yammm_snapshot first, so the splice is
// on the bytes.
func oneSlotDocument(t *testing.T, s schema.Schema) (sole, twoOccupants []byte) {
	t.Helper()
	order := instancetest.Valid(t, s, "Order", map[string]any{
		"id":      "o1",
		"address": []any{map[string]any{"street": "first"}},
	})

	g := graph.New(s)
	if err := g.Add(t.Context(), order); err != nil {
		t.Fatalf("add: %s", err)
	}
	data, err := snapshot.Marshal(t.Context(), g.Snapshot())
	if err != nil {
		t.Fatalf("marshal: %s", err)
	}

	occupant, ok := soleArrayElement(data, `"ADDRESS":[`)
	if !ok {
		t.Fatal("the composed ADDRESS array does not hold exactly one occupant")
	}
	second := strings.NewReplacer(`"first"`, `"second"`).Replace(occupant)
	at := bytes.Index(data, []byte(occupant)) + len(occupant)
	spliced := append(append(append([]byte{}, data[:at]...), ","+second...), data[at:]...)
	return data, rehashDocument(t, spliced)
}

// soleArrayElement returns the one JSON object of the array opening at marker, and false for any other array.
func soleArrayElement(data []byte, marker string) (string, bool) {
	at := bytes.Index(data, []byte(marker))
	if at < 0 {
		return "", false
	}
	body := data[at+len(marker):]
	depth := 0
	for i, b := range body {
		switch b {
		case '{', '[':
			depth++
		case '}', ']':
			depth--
			if depth == 0 {
				return string(body[:i+1]), i+1 < len(body) && body[i+1] == ']'
			}
			if depth < 0 {
				return "", false
			}
		}
	}
	return "", false
}

// Two occupants would take one byte-identical _composed_key, since a (one) hop's segment names no child.
func TestLoad_RefusesASecondOccupantInAOneSlot(t *testing.T) {
	t.Parallel()
	s := oneSlotReaderSchema(t)
	sole, twoOccupants := oneSlotDocument(t, s)

	// The control: a sole occupant loads.
	if _, err := snapshot.Unmarshal(t.Context(), sole, s); err != nil {
		t.Fatalf("a sole occupant of a (one) composition was refused: %s", err)
	}

	_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (graph.Snapshot, error) {
		return snapshot.Unmarshal(t.Context(), twoOccupants, s, snapshot.WithWarnings(warn))
	})
	if diagtest.Err(res) == nil {
		t.Fatal("two occupants of a (one) composition loaded clean")
	}
	if !hasCode(res, diag.E_DUPLICATE_COMPOSED_PK) {
		t.Errorf("want E_DUPLICATE_COMPOSED_PK; got %s", res)
	}
	if !hasCode(diagtest.CaptureErr(t, func(warn func(diag.Issue)) error {
		return snapshot.Verify(t.Context(), twoOccupants, s, snapshot.WithWarnings(warn))
	}), diag.E_DUPLICATE_COMPOSED_PK) {
		t.Error("Verify did not refuse the shape Load refuses")
	}
}
