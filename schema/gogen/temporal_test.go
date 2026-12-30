package gogen_test

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/internal/jsondata"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

// A row holds at most one temporal position, so nothing else asks for the import or the Date type that it needs.
func TestMarshal_DeclaresWhatATemporalPositionNeeds(t *testing.T) {
	t.Parallel()
	const (
		importBoth = "import \"encoding/json\"\nimport \"time\"\n"
		importTime = "import \"time\"\n"
		date       = "type Date struct{ time.Time }\nfunc (Date) MarshalJSON\nfunc (*Date) UnmarshalJSON\nfunc (Date) AppendText\nfunc (Date) MarshalText\nfunc (*Date) UnmarshalText\n"
		day        = "type Day struct{ time.Time }\nfunc (Day) MarshalJSON\nfunc (*Day) UnmarshalJSON\nfunc (Day) AppendText\nfunc (Day) MarshalText\nfunc (*Day) UnmarshalText\n"
		at         = "type At struct{ time.Time }\n"
	)
	doc := func(field string) string { return `type Doc struct{ ID string "id"` + field + " }" }
	for body, want := range map[string]string{
		"type Doc {\n\tid String primary\n}":                                             doc(""),
		"type Doc {\n\tid String primary\n\td Date\n}":                                   importBoth + date + doc(`; D *Date "d,omitempty"`),
		"type Doc {\n\tid String primary\n\td Date required\n}":                          importBoth + date + doc(`; D Date "d"`),
		"type Doc {\n\tid String primary\n\tgrid List<List<Date>>\n}":                    importBoth + date + doc(`; Grid [][]Date "grid,omitzero"`),
		"type Days = List<Date>\ntype Doc {\n\tid String primary\n}":                     importBoth + date + "type Days []Date\n" + doc(""),
		"type Day = Date\ntype Doc {\n\tid String primary\n}":                            importBoth + day + doc(""),
		"type Day = Date\ntype Doc {\n\tid String primary\n\td Day\n}":                   importBoth + day + doc(`; D *Day "d,omitempty"`),
		"type Day = Date\ntype Doc {\n\tid String primary\n\tgrid List<List<Day>>\n}":    importBoth + day + doc(`; Grid [][]Day "grid,omitzero"`),
		"type Day = Date\ntype Days = List<Day>\ntype Doc {\n\tid String primary\n}":     importBoth + day + "type Days []Day\n" + doc(""),
		"type Doc {\n\tid String primary\n\tc Timestamp\n}":                              importTime + doc(`; C *time.Time "c,omitempty"`),
		"type Doc {\n\tid String primary\n\tgrid List<List<Timestamp>>\n}":               importTime + doc(`; Grid [][]time.Time "grid,omitzero"`),
		"type Stamps = List<Timestamp>\ntype Doc {\n\tid String primary\n}":              importTime + "type Stamps []time.Time\n" + doc(""),
		"type At = Timestamp\ntype Doc {\n\tid String primary\n}":                        importTime + at + doc(""),
		"type At = Timestamp\ntype Doc {\n\tid String primary\n\tc At\n}":                importTime + at + doc(`; C *At "c,omitempty"`),
		"type At = Timestamp\ntype Doc {\n\tid String primary\n\tgrid List<List<At>>\n}": importTime + at + doc(`; Grid [][]At "grid,omitzero"`),
		"type At = Timestamp\ntype Ats = List<At>\ntype Doc {\n\tid String primary\n}":   importTime + at + "type Ats []At\n" + doc(""),
	} {
		t.Run(body, func(t *testing.T) {
			t.Parallel()
			assertOutline(t, loadString(t, "schema \"cal\"\n\n"+body+"\n"), want)
		})
	}
}

// A consumer module compiles the generated file and runs testdata/consumer/temporal against it. What the Graph writes
// back of the document reads, as the CLI reads it, to the same graph and the same compositions.
func TestMarshal_TheCompiledFileWritesBackWhatTheCLIReads(t *testing.T) {
	t.Parallel()
	s := loadFixture(t, "temporal")
	module := consumerModule(t)
	pkg := filepath.Join(module, "temporal")
	require.NoError(t, os.CopyFS(pkg, os.DirFS(filepath.Join("testdata", "consumer", "temporal"))))
	require.NoFileExists(t, filepath.Join(pkg, "again.json"))
	require.NoError(t, os.WriteFile(filepath.Join(pkg, "temporal.go"), marshal(t, s), 0o600))
	runGo(t, module, "test", "-vet=all", "-count=1", "./...")

	doc, err := os.ReadFile(filepath.Join(pkg, "document.json"))
	require.NoError(t, err)
	again, err := os.ReadFile(filepath.Join(pkg, "again.json"))
	require.NoError(t, err)
	// Only a required unset field is written null, and the validator reads that null as the key left out.
	assert.Equal(t, 1, bytes.Count(again, []byte("null")), "%s", again)
	assert.Contains(t, string(again), `"feeds":null}`)
	assert.Equal(t, string(readSnapshot(t, s, doc)), string(readSnapshot(t, s, again)), "%s", again)

	// The snapshot does not keep an empty composition apart from an absent one, and the document does.
	want := compositionsOf(t, s, doc)
	require.Equal(t, []string{"HAS_READING", "IN_CASING"}, want[1], "the document's second sensor")
	assert.Equal(t, want, compositionsOf(t, s, again), "%s", again)
}

// readSnapshot reads doc as the CLI reads a data file and returns its graph's .ys document. Any diagnostic
// fails the test.
func readSnapshot(t *testing.T, s schema.Schema, doc []byte) []byte {
	t.Helper()
	parsed, result := jsondata.Parse(t.Context(), documentSource, doc)
	require.NoError(t, diagnostictest.Err(result), "%s", doc)
	v := instance.NewValidator(s)
	g := graph.New(s)
	for _, typeName := range slices.Sorted(maps.Keys(parsed)) {
		for _, raw := range parsed[typeName].Elements {
			valid, err := v.ValidateOne(t.Context(), typeName, raw.RawInstance)
			require.NoError(t, err, "%s", doc)
			require.NoError(t, g.Add(t.Context(), valid), "%s", doc)
		}
	}
	ys, result := diagnostictest.Issues(t, func() ([]byte, error) {
		return snapshot.Marshal(t.Context(), g.Snapshot())
	})
	require.NoError(t, diagnostictest.Err(result))
	return ys
}

// compositionsOf returns, per instance of doc, the sorted names of the compositions it states, an empty one
// included.
func compositionsOf(t *testing.T, s schema.Schema, doc []byte) [][]string {
	t.Helper()
	parsed, result := jsondata.Parse(t.Context(), documentSource, doc)
	require.NoError(t, diagnostictest.Err(result), "%s", doc)
	v := instance.NewValidator(s)
	sensor, ok := s.Type("Sensor")
	require.True(t, ok, "no type Sensor")
	var out [][]string
	for _, raw := range parsed["Sensor"].Elements {
		_, err := v.ValidateOne(t.Context(), "Sensor", raw.RawInstance)
		require.NoError(t, err, "%s", doc)
		var names []string
		for rel := range sensor.AllCompositions() {
			if held, ok := raw.Properties[rel.FieldName()]; ok && held != nil {
				names = append(names, rel.Name())
			}
		}
		slices.Sort(names)
		out = append(out, names)
	}
	return out
}

var documentSource = jsondata.Source{ID: yammmtest.Must(location.NewSourceID("test://document.json")), Name: "document.json"}
