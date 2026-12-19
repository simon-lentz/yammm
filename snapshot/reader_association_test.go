package snapshot_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/schema"
	"github.com/simon-lentz/yammm/snapshot"
)

func TestReader_RefusesARootDuplicateOfAnIneligibleType(t *testing.T) {
	t.Parallel()
	s := loadReaderSchema(t)
	doc := readerDoc(t, s,
		map[string]any{
			"$type": "Person", "id": "p1", "boss": map[string]any{"_target_id": "p1"}, "friends": []any{map[string]any{"_target_id": "p1"}},
			"tags": []any{map[string]any{"label": "a"}},
		},
		map[string]any{"$type": "Person", "id": "p1", "boss": map[string]any{"_target_id": "p1"}, "friends": []any{map[string]any{"_target_id": "p1"}}},
	)
	person, tag := tableRow(t, doc, "Person"), tableRow(t, doc, "Tag")
	edited := editOnce(t, doc, fmt.Sprintf(`"duplicates":[{"type":%d`, person), fmt.Sprintf(`"duplicates":[{"type":%d`, tag))
	requireReaderRule(t, "a part type", readBoth(t, s, edited), diag.E_SNAPSHOT_INVALID_ROOT, "duplicate record 0 denotes")
}

func TestReader_RefusesChildrenUnderAnUndeclaredComposition(t *testing.T) {
	t.Parallel()
	s := loadReaderSchema(t)
	doc := readerDoc(t, s,
		map[string]any{
			"$type": "Person", "id": "p1", "boss": map[string]any{"_target_id": "p1"}, "friends": []any{map[string]any{"_target_id": "p1"}},
			"tags": []any{map[string]any{"label": "a"}},
		},
	)
	requireReaderRule(t, "an undeclared name", readBoth(t, s, editOnce(t, doc, `"TAGS":[`, `"NOPE":[`)),
		diag.E_SNAPSHOT_INVALID_COMPOSED, `under "NOPE", which the type does not declare as a composition`)
}

// A keyless abstract type is keyless.
func TestReader_JudgesARootTypeInAddsOrder(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), "schema \"o\"\n\nabstract type A {\n\tname String\n}\n\ntype B {\n\tid String primary\n}\n", "o.yammm")
	if err != nil {
		t.Fatalf("schema: %s", err)
	}
	doc := readerDoc(t, s, map[string]any{"$type": "B", "id": "b1"})
	got := readBoth(t, s, editOnce(t, doc, `"name":"B"`, `"name":"A"`))
	requireReaderRule(t, "a keyless abstract type", got, diag.E_SNAPSHOT_INVALID_ROOT, "which has no primary key")
	for surface, res := range got {
		if strings.Contains(res.String(), "is abstract") {
			t.Errorf("%s named the abstract rule Graph.Add checks after the key: %s", surface, res)
		}
	}
}

func TestReader_RefusesAKeyComponentParseKeyCannotRead(t *testing.T) {
	t.Parallel()
	s := loadReaderSchema(t)
	doc := personDoc(t, s)
	for _, c := range []struct{ name, from, to, phrase string }{
		{"an instance key", `"key":["c1"]`, `"key":[["c1"]]`, "whose component 0 is not a scalar"},
		{"a record's target key", `"target_key":["c9"]`, `"target_key":[{"id":"c9"}]`, "whose component 0 is not a scalar"},
		{"a number no float64 holds", `"key":["c1"]`, `"key":[1e400]`, "whose component 0 is not a scalar"},
		{"a number past int64", `"key":["c1"]`, `"key":[18446744073709551615]`, "whose component 0 is not a scalar"},
		{"a whole number spelled 1.0", `"key":["c1"]`, `"key":[1.0]`, "whose component 0 is not a scalar"},
		{"a target key number past int64", `"target_key":["c9"]`, `"target_key":[18446744073709551615]`, "whose component 0 is not a scalar"},
	} {
		edited := editOnce(t, doc, c.from, c.to)
		requireReaderRule(t, c.name, readBoth(t, s, edited), diag.E_SNAPSHOT_MALFORMED, c.phrase)
		_, info := diagtest.Issues(t, func() (*snapshot.Info, error) {
			return snapshot.Stat(t.Context(), []byte(edited))
		})
		if !info.HasCode(diag.E_SNAPSHOT_MALFORMED) || !strings.Contains(info.String(), c.phrase) {
			t.Errorf("%s, Info: %s, want the component refused", c.name, info)
		}
	}
}
