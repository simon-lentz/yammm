package instance_test

import (
	"errors"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/schema"
)

// invariantHolds loads a one-type schema carrying inv and reports whether props satisfies it.
func invariantHolds(t *testing.T, decls, inv string, props map[string]any) (bool, string) {
	t.Helper()
	src := "schema \"x\"\n\ntype T {\n\tid String primary\n" + decls +
		"\t! \"probe\" " + inv + "\n}\n"
	s, err := schema.LoadString(t.Context(), src, "x.yammm")
	if err != nil {
		t.Fatalf("schema carrying %q did not load: %s", inv, err)
	}
	all := map[string]any{"id": "a"}
	maps.Copy(all, props)
	_, res := diagtest.Issues(t, func() (instance.ValidInstance, error) {
		return instance.NewValidator(s).ValidateOne(t.Context(), "T", instance.RawInstance{Properties: all})
	})
	return diagtest.Err(res) == nil, res.String()
}

// The value arrives as an immutable.Slice, not as a []any.
func TestIndexing_ListPropertyIsIndexable(t *testing.T) {
	const decls = "\ttags List<String>\n"
	props := map[string]any{"tags": []any{"alpha", "beta", "gamma"}}

	for _, tc := range []struct {
		name string
		inv  string
		want bool
	}{
		{"first element", `tags[0] == "alpha"`, true},
		{"middle element", `tags[1] == "beta"`, true},
		{"last element", `tags[2] == "gamma"`, true},
		{"wrong element fails", `tags[0] == "beta"`, false},
		{"out of range is nil", `tags[9] -> IsNil`, true},
		{"negative index is nil", `tags[-1] -> IsNil`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ok, detail := invariantHolds(t, decls, tc.inv, props)
			if ok != tc.want {
				t.Errorf("%s: passed = %v, want %v — %s", tc.inv, ok, tc.want, detail)
			}
		})
	}
}

func TestIndexing_StringPropertyStillIndexes(t *testing.T) {
	ok, detail := invariantHolds(t, "\tname String\n", `name[0] == "é"`,
		map[string]any{"name": "école"})
	if !ok {
		t.Errorf("string rune indexing broke: %s", detail)
	}
}

func TestIndexing_BracketHoldsOneIndex(t *testing.T) {
	for inv, want := range map[string]string{
		`tags[] -> IsNil`:     "expected an index before ']'",
		`tags[0, 1] -> IsNil`: "expected ']' after one index",
		`tags[0,] -> IsNil`:   "expected ']' after one index",
	} {
		src := "schema \"x\"\n\ntype T {\n\tid String primary\n\ttags List<String>\n\t! \"probe\" " + inv + "\n}\n"
		_, err := schema.LoadString(t.Context(), src, "x.yammm")
		if !errors.Is(err, diag.E_SYNTAX) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want E_SYNTAX %q; got %v", inv, want, err)
		}
	}
}

// The DSL has no map datatype, so $self is the one map an expression reads.
func TestLen_CountsSelfMapEntries(t *testing.T) {
	const decls = "\tname String\n"
	props := map[string]any{"name": "n"}

	if ok, detail := invariantHolds(t, decls, `$self -> TypeOf == "map"`, props); !ok {
		t.Errorf("$self is not named a map: %s", detail)
	}
	if ok, detail := invariantHolds(t, decls, `$self -> Len == 2`, props); !ok {
		t.Errorf("Len over $self's two properties: %s", detail)
	}
	if ok, _ := invariantHolds(t, decls, `$self -> Len == 3`, props); ok {
		t.Error("Len over $self accepted the wrong count — it cannot fail")
	}
}

// Coercion renders the value to text before an invariant reads it.
func TestTypeOf_NamesATimestampAsAString(t *testing.T) {
	for name, val := range map[string]any{
		"go native": time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC),
		"string":    "2020-01-02T03:04:05Z",
	} {
		if ok, detail := invariantHolds(t, "\tts Timestamp\n", `ts -> TypeOf == "string"`,
			map[string]any{"ts": val}); !ok {
			t.Errorf("TypeOf on a %s Timestamp: %s", name, detail)
		}
	}

	if ok, _ := invariantHolds(t, "\tts Timestamp\n", `ts -> TypeOf == "timestamp"`,
		map[string]any{"ts": time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)}); ok {
		t.Error(`TypeOf still yields "timestamp"`)
	}
}

func TestTypeOf_NamesAUUIDAsAString(t *testing.T) {
	for name, val := range map[string]any{
		"go native": uuid.MustParse("0a35ef0f-9d40-4b6b-a0a1-0d1a5a0e1f2b"),
		"string":    "0a35ef0f-9d40-4b6b-a0a1-0d1a5a0e1f2b",
	} {
		if ok, detail := invariantHolds(t, "\tu UUID\n", `u -> TypeOf == "string"`,
			map[string]any{"u": val}); !ok {
			t.Errorf("TypeOf on a %s UUID property: %s", name, detail)
		}
	}

	if ok, _ := invariantHolds(t, "\tu UUID\n", `u -> TypeOf == "uuid"`,
		map[string]any{"u": uuid.MustParse("0a35ef0f-9d40-4b6b-a0a1-0d1a5a0e1f2b")}); ok {
		t.Error(`TypeOf still yields "uuid"`)
	}
}

// A 32-bit build would wrap this index into range if it narrowed first. A 64-bit build cannot show that.
func TestIndexing_LargeIndexDoesNotWrap(t *testing.T) {
	const decls = "\ttags List<String>\n"
	props := map[string]any{"tags": []any{"alpha", "beta", "gamma"}}

	for _, inv := range []string{
		`tags[4294967296] -> IsNil`,
		`tags[4294967297] -> IsNil`,
		`tags[-4294967295] -> IsNil`,
	} {
		if ok, detail := invariantHolds(t, decls, inv, props); !ok {
			t.Errorf("%s: %s", inv, detail)
		}
	}

	// An index operator that always gave nil would pass the assertions above.
	if ok, detail := invariantHolds(t, decls, `tags[1] == "beta"`, props); !ok {
		t.Errorf("in-range index stopped resolving: %s", detail)
	}
}

// Coercion renders the value to text before an invariant reads it.
func TestComparison_TimestampOrdersBothRepresentations(t *testing.T) {
	const decl = "\tts Timestamp\n"

	for name, val := range map[string]any{
		"string":    "2020-06-01T00:00:00Z",
		"go native": time.Date(2020, 6, 1, 0, 0, 0, 0, time.UTC),
	} {
		ok, detail := invariantHolds(t, decl, `ts > "2020-01-01T00:00:00Z"`,
			map[string]any{"ts": val})
		if !ok {
			t.Errorf("comparing a %s Timestamp: %s", name, detail)
		}
		if strings.Contains(detail, "cannot rank") {
			t.Errorf("comparing a %s Timestamp still draws the strata error: %s", name, detail)
		}
	}

	// A comparison that always held would pass the assertions above.
	if ok, _ := invariantHolds(t, decl, `ts > "2020-12-01T00:00:00Z"`,
		map[string]any{"ts": time.Date(2020, 6, 1, 0, 0, 0, 0, time.UTC)}); ok {
		t.Error("a Timestamp compared greater than a later instant")
	}
}

func TestComparison_UUIDOrdersBothRepresentations(t *testing.T) {
	const decl = "\tu UUID\n"
	const low = "0a35ef0f-9d40-4b6b-a0a1-0d1a5a0e1f2b"
	const high = "fa35ef0f-9d40-4b6b-a0a1-0d1a5a0e1f2b"

	for name, val := range map[string]any{
		"string":    high,
		"go native": uuid.MustParse(high),
	} {
		ok, detail := invariantHolds(t, decl, `u > "`+low+`"`, map[string]any{"u": val})
		if !ok {
			t.Errorf("comparing a %s UUID: %s", name, detail)
		}
		if strings.Contains(detail, "cannot rank") {
			t.Errorf("comparing a %s UUID still draws the strata error: %s", name, detail)
		}
	}
}

// `in` reports an operand it cannot compare as absent, so a wrong answer would draw no diagnostic.
func TestIn_MatchesATimestampInEitherRepresentation(t *testing.T) {
	const decl = "\tts Timestamp\n"

	for name, val := range map[string]any{
		"string":    "2020-06-01T00:00:00Z",
		"go native": time.Date(2020, 6, 1, 0, 0, 0, 0, time.UTC),
	} {
		if ok, detail := invariantHolds(t, decl, `ts in ["2020-06-01T00:00:00Z"]`,
			map[string]any{"ts": val}); !ok {
			t.Errorf("a %s Timestamp in a list holding it: %s", name, detail)
		}
	}

	if ok, _ := invariantHolds(t, decl, `ts in ["2020-07-01T00:00:00Z"]`,
		map[string]any{"ts": time.Date(2020, 6, 1, 0, 0, 0, 0, time.UTC)}); ok {
		t.Error("a Timestamp matched a list that does not hold it")
	}
}

func TestIn_MatchesAUUIDInEitherRepresentation(t *testing.T) {
	const decl = "\tu UUID\n"
	const id = "0a35ef0f-9d40-4b6b-a0a1-0d1a5a0e1f2b"

	for name, val := range map[string]any{
		"string":    id,
		"go native": uuid.MustParse(id),
	} {
		if ok, detail := invariantHolds(t, decl, `u in ["`+id+`"]`,
			map[string]any{"u": val}); !ok {
			t.Errorf("a %s UUID in a list holding it: %s", name, detail)
		}
	}
}
