package gogen_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/yammmtest"
)

// A row holds at most one temporal position, so nothing else asks for the import or the Date type that it needs.
func TestMarshal_DeclaresWhatATemporalPositionNeeds(t *testing.T) {
	t.Parallel()
	const (
		importBoth = "import \"encoding/json\"\nimport \"time\"\n"
		importTime = "import \"time\"\n"
		date       = "type Date struct{ time.Time }\nfunc (Date) MarshalJSON\nfunc (*Date) UnmarshalJSON\n"
		day        = "type Day struct{ time.Time }\nfunc (Day) MarshalJSON\nfunc (*Day) UnmarshalJSON\n"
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

// internal/jsondata decodes documents into the package internal/temporal, which this test writes under -update.
func TestMarshal_TheCompiledTemporalPackageIsCurrent(t *testing.T) {
	t.Parallel()
	path := filepath.Join("..", "..", "internal", "temporal", "temporal_gen.go")
	src := marshal(t, loadFixture(t, "temporal"))
	if yammmtest.Update() {
		require.NoError(t, os.WriteFile(path, src, 0o600))
	}
	want, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, string(want), string(src))
}
