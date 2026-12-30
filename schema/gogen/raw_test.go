package gogen_test

import (
	"bytes"
	"encoding/json"
	"maps"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/schema"
)

// fullBook sets every field of the Book that library_model_test.go declares.
func fullBook() *Book {
	at := time.Date(2026, 8, 21, 23, 30, 0, 500_000_000, time.FixedZone("", 2*60*60))
	next := at.AddDate(0, 0, 1)
	return &Book{
		ID: "b1", Pages: math.MaxInt64, Price: 9.5, Lent: true, Genre: GenreHistory, State: BookStateWorn,
		Bought: Day{at}, Audited: Stamp{at}, Tags: []string{"a", ""}, CreatedAt: at,
		Weight: new(int64(0)), Score: new(1e300), Signed: new(false), Serial: new("9F86D081-884C-4D65-9A2F-EAA0C55AD015"),
		Second: new(GenreFiction), Cover: new(BookCoverSoft), Sold: &Day{next}, Checked: &Stamp{next}, SeenAt: new(next),
		Notes: []string{"n"}, Moods: []BookMoods{BookMoodsLight, BookMoodsDark}, Genres: []Genre{GenreFiction},
		Embedding: Embedding{1, 0.5}, Position: []float64{-1, 2},
		Closed: Closed{{at}, {next}}, Audits: Audits{{at}}, Years: Years{{{at}}, {}},
		Loans: []Date{{at}}, Returns: []Day{{next}}, Reads: []time.Time{at, next}, Stamps: []Stamp{{at}},
		Grid: [][]Date{{{at}, {next}}, {}}, Groups: []Closed{{{next}}},
		Field_raw_properties: new(""), ClosedOn: &Date{at},
		HasChapter: []*Chapter{
			{Title: "one", Revised: &Stamp{at}, HasPage: []*Page{{Number: 1, Read: []Day{{at}}}, {Number: 2}}},
			{Title: "two"},
		},
		HasCover: []*Page{{Number: 0, Read: []Day{}}},
		HeldBy: &EDGE_Book_held_by_Branch{
			TargetOpened: Day{at}, TargetAt: Stamp{next}, TargetTown: "t",
			Since: Day{at}, Until: &Date{next}, Shelf: new(EDGE_Book_held_by_BranchShelfB),
		},
		SequelOf: &EDGE_Book_sequel_of_Book{TargetID: "b0"},
		Cites:    []*EDGE_Book_cites_Book{{TargetID: "b2", Noted: &Stamp{at}}, {TargetID: "b3"}},
	}
}

func bareBook() *Book {
	at := time.Date(2026, 8, 21, 0, 0, 0, 0, time.UTC)
	return &Book{
		ID: "b1", Genre: GenreFiction, State: BookStateNew, Bought: Day{at}, Audited: Stamp{at}, Tags: []string{}, CreatedAt: at,
		HasCover: []*Page{{Number: 1}}, HeldBy: &EDGE_Book_held_by_Branch{TargetOpened: Day{at}, TargetAt: Stamp{at}, Since: Day{at}},
	}
}

// A type that holds every kind of value gives one stored instance, or one set of issues, by either route.
func TestRawProperties_ReadsAsTheJSONDoes(t *testing.T) {
	t.Parallel()
	s := loadFixture(t, "library")
	for name, tc := range map[string]struct {
		change  func(b *Book)
		refused string // a code the issues hold
	}{
		"each field set":            {change: func(b *Book) { *b = *fullBook() }},
		"each optional field unset": {change: func(*Book) {}},
		"each list empty": {change: func(b *Book) {
			b.Notes, b.Closed, b.Loans, b.Grid, b.Cites, b.HasChapter = []string{}, Closed{}, []Date{}, [][]Date{}, []*EDGE_Book_cites_Book{}, []*Chapter{}
		}},
		"no field set":                      {func(b *Book) { *b = Book{} }, "E_CONSTRAINT_FAIL"},
		"a required list unset":             {func(b *Book) { b.Tags = nil }, "E_MISSING_REQUIRED"},
		"a required composition unset":      {func(b *Book) { b.HasCover = nil }, "E_UNRESOLVED_REQUIRED_COMPOSITION"},
		"an optional association unset":     {change: func(b *Book) { b.SequelOf = nil }},
		"a nil list in a list":              {func(b *Book) { b.Grid = [][]Date{nil} }, "E_TYPE_MISMATCH"},
		"a nil datatype list in a list":     {func(b *Book) { b.Years = Years{nil} }, "E_TYPE_MISMATCH"},
		"a nil child":                       {func(b *Book) { b.HasChapter = []*Chapter{nil} }, "E_EDGE_SHAPE_MISMATCH"},
		"a nil edge of many":                {func(b *Book) { b.Cites = []*EDGE_Book_cites_Book{nil} }, "E_EDGE_SHAPE_MISMATCH"},
		"a value outside its enum":          {func(b *Book) { b.Moods = []BookMoods{"grey"} }, "E_CONSTRAINT_FAIL"},
		"a vector of another length":        {func(b *Book) { b.Embedding = Embedding{1} }, "E_CONSTRAINT_FAIL"},
		"text that is no UUID":              {func(b *Book) { b.Serial = new("x") }, "E_CONSTRAINT_FAIL"},
		"an edge property outside its enum": {func(b *Book) { b.HeldBy.Shelf = new(EDGE_Book_held_by_BranchShelf("c")) }, "E_CONSTRAINT_FAIL"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := bareBook()
			tc.change(b)
			want, wantErr := stored(t, s, fromJSON(t, b))
			got, err := stored(t, s, b.RawProperties())
			if tc.refused == "" {
				require.NoError(t, wantErr)
				require.NoError(t, err)
				assert.Equal(t, string(want), string(got))
				return
			}
			require.ErrorContains(t, wantErr, tc.refused)
			assert.EqualError(t, err, wantErr.Error())
		})
	}
}

// encoding/json would store the text with U+FFFD, and refuses the year before a validator sees it.
func TestRawProperties_LeavesEachValueToTheValidator(t *testing.T) {
	t.Parallel()
	s := loadFixture(t, "library")
	for name, change := range map[string]func(b *Book){
		"text that is not UTF-8":    func(b *Book) { b.Tags = []string{"a\xff"} },
		"a year past 9999":          func(b *Book) { b.Bought = Day{time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)} },
		"a float that is no number": func(b *Book) { b.Price = math.NaN() },
	} {
		b := bareBook()
		change(b)
		_, err := stored(t, s, b.RawProperties())
		assert.Error(t, err, name)
	}
}

func TestRawProperties_HoldsAKeyForEachFieldThatIsNotNil(t *testing.T) {
	t.Parallel()
	assert.Nil(t, (*Book)(nil).RawProperties())
	assert.Equal(t, map[string]any{"opened": time.Time{}, "at": time.Time{}, "town": ""}, (&Branch{}).RawProperties())
	for _, b := range []*Book{fullBook(), bareBook(), {}} {
		want := fromJSON(t, b)
		for key, v := range want {
			if v == nil { // a required field that is nil
				delete(want, key)
			}
		}
		assert.ElementsMatch(t, mapKeys(want), mapKeys(b.RawProperties()))
	}
}

// A property that two parents declare with different annotations is a merged copy in the subtype.
func TestRawProperties_WritesAMergedPropertyOfADataType(t *testing.T) {
	t.Parallel()
	s := loadString(t, "schema \"s\"\n\ntype Day = Date\n\nabstract type A {\n\tdays List<Day> @writeOnce\n}\n\nabstract type B {\n\tdays List<Day>\n}\n\ntype T extends B, A {\n\tid String primary\n}\n")
	assert.Contains(t, string(marshal(t, s)), `rawList[Day, any](v.Days, func(e Day) any { return e.Time })`)
}

func TestRawProperties_WritesADateUnderManyLists(t *testing.T) {
	t.Parallel()
	const depth = 60
	marshal(t, loadString(t, "schema \"s\"\n\ntype T {\n\tid String primary\n\tdays "+strings.Repeat("List<", depth)+"Date"+strings.Repeat(">", depth)+"\n}\n"))
}

func TestRawProperties_AnAbstractTypeAloneNeedsNoListHelper(t *testing.T) {
	t.Parallel()
	const list = "abstract type A {\n\tid String primary\n\tdays List<Date>\n}\n\n"
	s := loadString(t, "schema \"s\"\n\n"+list+"type T {\n\tid String primary\n}\n")
	assert.NotContains(t, string(marshal(t, s)), "rawList")
	s = loadString(t, "schema \"s\"\n\n"+list+"type T extends A {\n\tname String\n}\n")
	assert.Contains(t, string(marshal(t, s)), "func rawList[")
}

func TestRawProperties_TakesTheNameInAConcreteTypeAlone(t *testing.T) {
	t.Parallel()
	const body = " {\n\tid String primary\n\traw_properties String\n}\n\n"
	s := loadString(t, "schema \"s\"\n\nabstract type A"+body+"part type P"+body+"type T"+body+
		"type U {\n\tid String primary\n\t--> TO T {\n\t\traw_properties String\n\t}\n}\n")
	got := map[string]string{}
	for line := range strings.Lines(outline(t, marshal(t, s))) {
		if rest, ok := strings.CutPrefix(line, "type "); ok {
			for _, field := range []string{"RawProperties", "Field_raw_properties"} {
				if strings.Contains(rest, " "+field+" ") {
					name, _, _ := strings.Cut(rest, " ")
					got[name] = field
				}
			}
		}
	}
	assert.Equal(t, map[string]string{
		"A": "RawProperties", "P": "RawProperties", "T": "Field_raw_properties", "EDGE_U_to_T": "RawProperties",
	}, got)
}

func mapKeys(m map[string]any) []string {
	return slices.Collect(maps.Keys(m))
}

// fromJSON returns the object that v's JSON holds, with each number as its text.
func fromJSON(t *testing.T, v any) map[string]any {
	t.Helper()
	data, err := json.Marshal(v)
	require.NoError(t, err)
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var out map[string]any
	require.NoError(t, dec.Decode(&out))
	return out
}

// stored returns the .ys document of the one Book that props describes, or the validator's refusal.
func stored(t *testing.T, s schema.Schema, props map[string]any) ([]byte, error) {
	t.Helper()
	valid, err := instance.NewValidator(s).ValidateOne(t.Context(), "Book", instance.RawInstance{Properties: props})
	if err != nil {
		return nil, err
	}
	g := graph.New(s)
	require.NoError(t, g.Add(t.Context(), valid))
	ys, err := snapshot.Marshal(t.Context(), g.Snapshot())
	require.NoError(t, err)
	return ys, nil
}
