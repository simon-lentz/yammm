package snapshot_test

import (
	"bytes"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/graph/snapshot"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

// encoding/json writes members in field order and the integrity hash covers the bytes, so a reordering
// invalidates every saved .ys hash. The fixture writes every member the format writes.
func TestMarshal_WritesEveryMemberInItsDeclaredOrder(t *testing.T) {
	t.Parallel()
	s, err := schema.LoadString(t.Context(), `schema "every"

type Station {
	id String primary
	n Date primary
}

part type Part {
	name String primary
	weight Float
}

type Sensor {
	id String primary
	label String
	--> FEED (_:many) Station {
		gain Float
	}
	*-> PARTS (many) Part
}
`, "every.yammm")
	require.NoError(t, err)
	v := instance.NewValidator(s)
	sensor := func(id, label, target string, row int) instance.ValidInstance {
		valid, err := v.ValidateOne(t.Context(), "Sensor", instance.RawInstance{
			Properties: map[string]any{
				"id": id, "label": label,
				"feed":  []any{map[string]any{"_target_id": target, "_target_n": "2026-12-18", "gain": 0.5}},
				"parts": []any{map[string]any{"name": "p1", "weight": 2.5}},
			},
			Provenance: instance.NewProvenance("sensors.json", path.Root.Index(row), location.Span{}),
		})
		require.NoError(t, err)
		return valid
	}
	station, err := v.ValidateOne(t.Context(), "Station", instance.RawInstance{Properties: map[string]any{"id": "st1", "n": "2026-12-18"}})
	require.NoError(t, err)
	snap := buildSnapshot(t, s, station, sensor("s1", "first", "st1", 0), sensor("s2", "second", "ghost", 1), sensor("s1", "again", "st1", 2))
	data, err := snapshot.Marshal(t.Context(), snap, snapshot.WithIndent("\t"),
		snapshot.WithCreatedAt(time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)), snapshot.WithMetadata(map[string]string{"run": "r1"}))
	require.NoError(t, err)
	compact := strings.Join(strings.Fields(string(data)), "")
	for _, member := range []string{
		`"created_at":`, `"metadata":`, `"attestation":`, `"source_name":`, `"conflict":`, `"edges":`,
		`"composed":{"PARTS":[{"key":["p1"],"type":`, `"target_key":["ghost","2026-12-18"],"required":false,"reason":"target_missing","properties":`,
	} {
		require.Contains(t, compact, member, "the fixture writes no %s", member)
	}
	yammmtest.Golden(t, "marshal_every_member.ys", data)
}

// assertOneMalformed holds res to exactly one E_SNAPSHOT_MALFORMED whose message names want.
func assertOneMalformed(t *testing.T, res diagnostic.Result, want, where string) {
	t.Helper()
	if assert.Equal(t, 1, res.Len(), "%s: %s", where, res) {
		for issue := range res.Issues() {
			assert.Equal(t, snapshot.E_SNAPSHOT_MALFORMED, issue.Code(), where)
			assert.Contains(t, issue.Message(), want, where)
		}
	}
}

func TestReaders_HoldTheDocumentToFourTopLevelKeys(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "test_comp")
	data := v3Doc(t)
	empty := mustMarshal(t, buildSnapshot(t, s))
	require.Contains(t, string(empty), `"instances":[]`)
	for _, r := range wholeDocumentReaders {
		require.NoError(t, diagnostictest.Err(r.read(t, empty, s)), "control, %s: sections present and empty", r.name)
	}
	loaded, err := snapshot.Unmarshal(t.Context(), empty, s)
	require.NoError(t, err)
	assert.False(t, loaded.IsZero(), "control: Unmarshal returned no snapshot")
	info, err := snapshot.Stat(t.Context(), empty)
	require.NoError(t, err)
	assert.NotNil(t, info, "control: Stat returned no summary")
	for name, c := range map[string]struct {
		doc  []byte
		want string
	}{
		"a fifth key":        {spliceAfter(t, data, `,"`+strings.Repeat("k", 40)+`":1`), `document carries a fifth top-level key "` + strings.Repeat("k", 32) + `"… (40 bytes); the format has exactly 4`},
		"instances absent":   {dropSection(t, data, "instances"), `top-level key 2 is "diagnostics", expected "instances"`},
		"instances null":     {nullSection(t, data, "instances"), `top-level key "instances" is null`},
		"diagnostics absent": {dropSection(t, data, "diagnostics"), `document carries 3 top-level keys, expected 4; "diagnostics" is missing`},
		"diagnostics null":   {nullSection(t, data, "diagnostics"), `top-level key "diagnostics" is null`},
	} {
		for _, r := range wholeDocumentReaders {
			res := r.read(t, c.doc, s)
			assert.Equal(t, []string{c.want}, malformedMessages(res), "%s, %s: %s", name, r.name, res)
			assert.Equal(t, 1, res.Len(), "%s, %s: %s", name, r.name, res)
		}
		loaded, err := snapshot.Unmarshal(t.Context(), c.doc, s)
		require.Error(t, err, name)
		assert.True(t, loaded.IsZero(), "%s: Unmarshal returned a snapshot beside its refusal", name)
		info, err := snapshot.Stat(t.Context(), c.doc)
		require.Error(t, err, name)
		assert.Nil(t, info, "%s: Stat returned a summary beside its refusal", name)
	}
}

// textPosition is a place a document spells a string, as the edit that puts text there.
type textPosition struct {
	name string
	from string
	to   func(text string) string
}

func spelledAs(name, from, prefix, suffix string) textPosition {
	return textPosition{name, from, func(text string) string { return prefix + text + suffix }}
}

var (
	metadataValue = spelledAs("a metadata value", `"run":"META"`, `"run":"`, `"`)
	typesRow      = spelledAs("a types row", `"name":"Note"`, `"name":"Note`, `"`)
	pastTheTypes  = []textPosition{
		spelledAs("a value", `"body":"BODY"`, `"body":"`, `"`),
		spelledAs("a key component", `"key":["KEY"]`, `"key":["`, `"]`),
		spelledAs("a property name", `"body":"BODY"`, `"body`, `":"BODY"`),
		spelledAs("a list element", `"tags":["ELEMENT"]`, `"tags":["`, `"]`),
	}
)

func (p textPosition) edit(t *testing.T, doc, text string) []byte {
	t.Helper()
	return rehashDocument(t, []byte(editOnce(t, doc, p.from, p.to(text))))
}

// uEscape returns the six bytes of a JSON unicode escape.
func uEscape(hex string) string { return `\` + "u" + hex }

// unreadableText holds each spelling encoding/json reads as U+FFFD with no error, and the refusal it draws.
var unreadableText = []struct{ name, spelling, want string }{
	{"a raw invalid byte", "\xff", "not valid UTF-8"},
	{"a raw lead byte with no continuation", "\xc3", "not valid UTF-8"},
	{"a raw surrogate in UTF-8", "\xed\xa0\x80", "not valid UTF-8"},
	{"a high surrogate alone", `\ud800`, `the surrogate escape \ud800`},
	{"a low surrogate alone", `\udc00`, `the surrogate escape \udc00`},
	{"a high surrogate before a letter", `\ud800x`, `the surrogate escape \ud800`},
	{"a high surrogate before a hex digit", `\ud800A`, `the surrogate escape \ud800`},
	{"two high surrogates", `\ud800\ud800`, `the surrogate escape \ud800`},
	{"a high surrogate before an escape that is no surrogate", uEscape("d83d") + uEscape("0041"), "the surrogate escape " + uEscape("d83d")},
	{"a pair in the wrong order", `\ude00\ud83d`, `the surrogate escape \ude00`},
	{"a lone surrogate after a valid pair", uEscape("d83d") + uEscape("de00") + uEscape("d800"), "the surrogate escape " + uEscape("d800")},
	{"a high surrogate alone in upper case", uEscape("D800"), "the surrogate escape " + uEscape("D800")},
	{"a low surrogate alone in upper case", uEscape("DC00"), "the surrogate escape " + uEscape("DC00")},
	{"a high surrogate alone in mixed case", uEscape("D83d"), "the surrogate escape " + uEscape("D83d")},
	{"a lone surrogate after an escaped backslash", `\\` + uEscape("d800"), "the surrogate escape " + uEscape("d800")},
}

func TestReaders_RefuseTextEncodingJSONWouldRewrite(t *testing.T) {
	t.Parallel()
	doc, s := textDocument(t)
	for _, r := range wholeDocumentReaders {
		require.NoError(t, diagnostictest.Err(r.read(t, []byte(doc), s)), "control, %s", r.name)
	}
	for _, p := range append([]textPosition{metadataValue, typesRow}, pastTheTypes...) {
		for _, c := range unreadableText {
			edited := p.edit(t, doc, c.spelling)
			for _, r := range wholeDocumentReaders {
				assertOneMalformed(t, r.read(t, edited, s), c.want, r.name+", "+p.name+", "+c.name)
			}
		}
	}
}

// Both names would read as U+FFFD, one repeated member, so the text rule runs before any name compares.
func TestReaders_RefuseInvalidMemberNamesAsTextNotAsARepeat(t *testing.T) {
	t.Parallel()
	doc, s := textDocument(t)
	for name, members := range map[string]string{
		"raw bytes":        "\"k\xff\":1,\"k\xfe\":2",
		"surrogate halves": `"k\ud800":1,"k\ud801":2`,
	} {
		edited := []byte(editOnce(t, doc, `"body":"BODY"`, members+`,"body":"BODY"`))
		for _, r := range wholeDocumentReaders {
			assertOneMalformed(t, r.read(t, edited, s), "the string at byte", r.name+", "+name)
		}
	}
}

// readableText holds each spelling the rule leaves alone, and the text it reads back as.
var readableText = []struct{ name, spelling, want string }{
	{"a pair as two escapes", uEscape("d83d") + uEscape("de00"), "\U0001F600"},
	{"a pair as two escapes in upper case", uEscape("D83D") + uEscape("DE00"), "\U0001F600"},
	{"a pair raw", "\U0001F600", "\U0001F600"},
	{"U+FFFD raw", "�", "�"},
	{"U+FFFD as an escape", uEscape("fffd"), "\xef\xbf\xbd"},
	{"an escaped backslash before the text of a surrogate", `\\ud800`, `\ud800`},
	{"text around a pair", "a" + uEscape("d83d") + uEscape("de00") + "b", "a\U0001F600b"},
}

func TestReaders_ReadValidTextBackUnchanged(t *testing.T) {
	t.Parallel()
	base, s := textDocument(t)
	note, ok := s.Type("Note")
	require.True(t, ok)
	for _, c := range readableText {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			doc := base
			doc = editOnce(t, doc, `"run":"META"`, `"run":"`+c.spelling+`"`)
			doc = editOnce(t, doc, `"key":["KEY"]`, `"key":["`+c.spelling+`"]`)
			doc = editOnce(t, doc, `"id":"KEY"`, `"id":"`+c.spelling+`"`)
			doc = editOnce(t, doc, `"body":"BODY"`, `"body":"`+c.spelling+`"`)
			doc = editOnce(t, doc, `"tags":["ELEMENT"]`, `"tags":["`+c.spelling+`"]`)
			data := rehashDocument(t, []byte(doc))

			for _, r := range wholeDocumentReaders {
				require.NoError(t, diagnostictest.Err(r.read(t, data, s)), r.name)
			}

			written := mustMarshal(t, loadTextNote(t, data, s, note.ID(), c.want))
			loadTextNote(t, written, s, note.ID(), c.want)

			info, err := snapshot.Stat(ctx, data)
			require.NoError(t, err)
			assert.Equal(t, c.want, info.Metadata["run"], "Stat")
			header, err := snapshot.ReadHeader(ctx, bytes.NewReader(data))
			require.NoError(t, err)
			assert.Equal(t, c.want, header.Metadata["run"], "ReadHeader")

			updated, err := snapshot.UpdateMetadata(ctx, data, yammmtest.ReplaceMetadata(map[string]string{"run": c.want}))
			require.NoError(t, err)
			assert.Contains(t, string(updated), `"body":"`+c.spelling+`"`, "UpdateMetadata changed the body's spelling")
			loadTextNote(t, updated, s, note.ID(), c.want)
			after, err := snapshot.ReadHeader(ctx, bytes.NewReader(updated))
			require.NoError(t, err)
			assert.Equal(t, c.want, after.Metadata["run"], "after UpdateMetadata")
		})
	}
}

func loadTextNote(t *testing.T, doc []byte, s schema.Schema, id schema.TypeID, want string) graph.Snapshot {
	t.Helper()
	snap, err := snapshot.Unmarshal(t.Context(), rehashDocument(t, doc), s)
	require.NoError(t, err)
	notes := slices.Collect(snap.InstancesOf(id))
	require.Len(t, notes, 1)
	assert.Equal(t, []any{want}, notes[0].PrimaryKey().Clone())
	props := notes[0].Properties().Clone()
	assert.Equal(t, want, props["id"])
	assert.Equal(t, want, props["body"])
	assert.Equal(t, []any{want}, props["tags"])
	return snap
}

func TestHeaderReaders_RefuseBadTextUpToTheEndOfTheTypes(t *testing.T) {
	t.Parallel()
	doc, _ := textDocument(t)
	for _, r := range headerReaders {
		for _, p := range []textPosition{metadataValue, typesRow} {
			for _, c := range unreadableText {
				where := r.name + ", " + p.name + ", " + c.name
				info, res := r.read(t, p.edit(t, doc, c.spelling))
				assert.Nil(t, info, where)
				assertOneMalformed(t, res, c.want, where)
			}
		}
	}
}

func TestHeaderReaders_LeaveBadTextPastTheTypesUnread(t *testing.T) {
	t.Parallel()
	doc, _ := textDocument(t)
	for _, r := range headerReaders {
		for _, p := range pastTheTypes {
			for _, c := range unreadableText {
				where := r.name + ", " + p.name + ", " + c.name
				edited := p.edit(t, doc, c.spelling)
				info, res := r.read(t, edited)
				require.NoError(t, diagnostictest.Err(res), where)
				assert.NotNil(t, info, where)
				_, err := snapshot.Stat(t.Context(), edited)
				assert.ErrorIs(t, err, snapshot.E_SNAPSHOT_MALFORMED, "Stat, "+where)
			}
		}
	}
}

func TestHeaderReaders_ReadValidTextBackUnchanged(t *testing.T) {
	t.Parallel()
	doc, _ := textDocument(t)
	for _, r := range headerReaders {
		for _, c := range readableText {
			where := r.name + ", " + c.name
			edited := metadataValue.edit(t, doc, c.spelling)
			edited = typesRow.edit(t, string(edited), c.spelling)
			info, res := r.read(t, edited)
			require.NoError(t, diagnostictest.Err(res), where)
			require.NotNil(t, info, where)
			assert.Equal(t, map[string]string{"run": c.want}, info.Metadata, where)
			assert.True(t, slices.ContainsFunc(info.Types, func(ref snapshot.TypeRef) bool { return ref.Name == "Note"+c.want }),
				"%s: types = %q, want the name %q", where, info.Types, "Note"+c.want)
		}
	}
}

// A whole-document reader judges the text first, and a reader of the header alone the version.
func TestReaders_JudgeTextBeforeVersionOverTheWholeDocument(t *testing.T) {
	t.Parallel()
	doc, s := textDocument(t)
	doc = editOnce(t, doc, `"version":4`, `"version":3`)
	onlyVersion := []byte(doc)
	badText := []byte(editOnce(t, doc, `"run":"META"`, "\"run\":\"\xff\""))
	for _, r := range wholeDocumentReaders {
		assertOneMalformed(t, r.read(t, badText, s), "not valid UTF-8", r.name+", bad text under an unsupported version")
		res := r.read(t, onlyVersion, s)
		assert.True(t, res.HasCode(snapshot.E_SNAPSHOT_UNSUPPORTED_VERSION), "%s, an unsupported version alone: %s", r.name, res)
	}
	_, res := headerIssues(t, bytes.NewReader(badText))
	assert.Equal(t, 1, res.Len(), "%s", res)
	assert.True(t, res.HasCode(snapshot.E_SNAPSHOT_UNSUPPORTED_VERSION), "%s", res)
}

// encoding/json would keep the last of two members, or match a recased name to the declared one. Each edit is
// signed again, so the hash check passes.
func TestReaders_RefuseAnObjectThatRepeatsAMember(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "rd")
	doc := readerDoc(t, s,
		map[string]any{"$type": "Company", "id": "c1"},
		map[string]any{"$type": "Person", "id": "p0"},
		map[string]any{"$type": "Person", "id": "p1", "boss": map[string]any{"_target_id": "p0"}, "works_at": map[string]any{"_target_id": "c1"}},
	)
	for _, r := range wholeDocumentReaders {
		require.NoError(t, diagnostictest.Err(r.read(t, rehashDocument(t, []byte(doc)), s)), "control, %s", r.name)
	}
	for _, c := range []struct{ name, from, to, member string }{
		{"an edges relation", `"WORKS_AT":[`, `"WORKS_AT":[],"WORKS_AT":[`, "WORKS_AT"},
		{"an edges relation spelled with an escape", `"WORKS_AT":[`, `"WORKS_AT":[],"WORKS\u005fAT":[`, "WORKS_AT"},
		{"an instance's properties object in another case", `"key":["p1"],"properties":{"id":"p1"}`, `"key":["p1"],"properties":{"id":"p1"},"Properties":{"id":"p0"}`, "Properties"},
		{"an instance's key spelled with the Kelvin sign", `"key":["p1"]`, "\"key\":[\"p1\"],\"\u212aey\":[\"p0\"]", "\u212aey"},
		{"an edge's target key in another case", `"WORKS_AT":[{"target_type":0,"target_key":["c1"]`, `"WORKS_AT":[{"target_type":0,"target_key":["c1"],"TARGET_KEY":["c9"]`, "TARGET_KEY"},
		{"a property repeating the first of an object of 18 names", `"key":["p1"],"properties":{"id":"p1"}`, `"key":["p1"],"properties":{"id":"p1","n01":1,"n02":1,"n03":1,"n04":1,"n05":1,"n06":1,"n07":1,"n08":1,"n09":1,"n10":1,"n11":1,"n12":1,"n13":1,"n14":1,"n15":1,"n16":1,"id":"p0"}`, "id"},
		{"a property repeating the ninth of an object of 18 names", `"key":["p1"],"properties":{"id":"p1"}`, `"key":["p1"],"properties":{"id":"p1","n01":1,"n02":1,"n03":1,"n04":1,"n05":1,"n06":1,"n07":1,"n08":1,"n09":1,"n10":1,"n11":1,"n12":1,"n13":1,"n14":1,"n15":1,"n16":1,"n08":2}`, "n08"},
		{"a property repeating the last of an object of 16 names", `"key":["p1"],"properties":{"id":"p1"}`, `"key":["p1"],"properties":{"id":"p1","n01":1,"n02":1,"n03":1,"n04":1,"n05":1,"n06":1,"n07":1,"n08":1,"n09":1,"n10":1,"n11":1,"n12":1,"n13":1,"n14":1,"n14":2}`, "n14"},
		{"a property repeating the last of an object of 17 names", `"key":["p1"],"properties":{"id":"p1"}`, `"key":["p1"],"properties":{"id":"p1","n01":1,"n02":1,"n03":1,"n04":1,"n05":1,"n06":1,"n07":1,"n08":1,"n09":1,"n10":1,"n11":1,"n12":1,"n13":1,"n14":1,"n15":1,"n15":2}`, "n15"},
		{"a property whose name holds an escaped quote", `"key":["p1"],"properties":{"id":"p1"}`, `"key":["p1"],"properties":{"id":"p1","a\"b":1,"a\u0022b":2}`, `a\"b`},
		{"a header member whose last value breaks a header rule", `"version":4`, `"version":4,"version":5`, "version"},
		{"a header member in another case", `"schema_name":"rd"`, `"schema_name":"rd","Schema_Name":"zz"`, "Schema_Name"},
		{"the edges object", `"edges":{`, `"edges":{},"edges":{`, "edges"},
		{"a property", `"key":["p1"],"properties":{"id":"p1"}`, `"key":["p1"],"properties":{"id":"p0","id":"p1"}`, "id"},
		{"an instance's properties object", `"key":["p1"],"properties":{"id":"p1"}`, `"key":["p1"],"properties":{"id":"p1"},"properties":{"id":"p1"}`, "properties"},
		{"an instance's key", `"key":["p1"]`, `"key":["p0"],"key":["p1"]`, "key"},
		{"a header member", `"schema_name":"rd"`, `"schema_name":"zz","schema_name":"rd"`, "schema_name"},
		{"a type-table member", `"name":"Company"`, `"name":"Person","name":"Company"`, "name"},
	} {
		edited := rehashDocument(t, []byte(editOnce(t, doc, c.from, c.to)))
		for _, r := range wholeDocumentReaders {
			res := r.read(t, edited, s)
			assert.True(t, slices.ContainsFunc(slices.Collect(res.Issues()), func(issue diagnostic.Issue) bool {
				return issue.Code() == snapshot.E_SNAPSHOT_MALFORMED && strings.Contains(issue.Message(), `"`+c.member+`"`)
			}), "%s, %s: want E_SNAPSHOT_MALFORMED naming %q, got %s", c.name, r.name, c.member, res)
		}
	}
}

// Metadata keys that differ only in case are three keys.
func TestReaders_KeepMapKeysThatDifferOnlyInCase(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "rd")
	meta := map[string]string{"key": "a", "Key": "b", "KEY": "c"}
	data := mustMarshal(t, graph.New(s).Snapshot(), snapshot.WithMetadata(meta))
	_, err := snapshot.Unmarshal(t.Context(), data, s)
	require.NoError(t, err)
	info, err := snapshot.ReadHeader(t.Context(), bytes.NewReader(data))
	require.NoError(t, err)
	assert.True(t, maps.Equal(meta, info.Metadata), "metadata reads back %q", info.Metadata)
}

// encoding/json writes an invalid byte as U+FFFD, so two such keys would read back as one.
func TestMetadata_RefusesTextThatIsNotValidUTF8(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := loadSchema(t, "rd")
	g := graph.New(s)
	doc := readerDoc(t, s, map[string]any{"$type": "Company", "id": "c1"})
	for name, c := range map[string]struct {
		meta map[string]string
		want string
	}{
		"a key":                  {map[string]string{"run\xff": "a"}, `metadata key "run\xff" is not valid UTF-8`},
		"a value":                {map[string]string{"run": "a\xff"}, `metadata value of "run" is not valid UTF-8`},
		"two keys of one decode": {map[string]string{"\xff": "a", "\xfe": "b"}, `metadata key "\xfe" is not valid UTF-8`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			data, err := snapshot.Marshal(ctx, g.Snapshot(), snapshot.WithMetadata(c.meta))
			assert.Nil(t, data)
			require.EqualError(t, err, "snapshot.Marshal: WithMetadata: "+c.want)
			out, res := updateIssues(t, doc, yammmtest.ReplaceMetadata(c.meta))
			assert.Nil(t, out)
			assertOneMalformed(t, res, c.want, "UpdateMetadata")
		})
	}
}

func TestMetadata_ValidTextReadsBackAsWritten(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := loadSchema(t, "rd")
	meta := map[string]string{"run": "a�b", "étape": "日本", "": "empty key"}
	data := mustMarshal(t, graph.New(s).Snapshot(), snapshot.WithMetadata(meta))
	updated, err := snapshot.UpdateMetadata(ctx, []byte(readerDoc(t, s, map[string]any{"$type": "Company", "id": "c1"})), yammmtest.ReplaceMetadata(meta))
	require.NoError(t, err)
	for surface, doc := range map[string][]byte{"Marshal": data, "UpdateMetadata": updated} {
		_, err := snapshot.Unmarshal(ctx, doc, s)
		require.NoError(t, err, surface)
		info, err := snapshot.ReadHeader(ctx, bytes.NewReader(doc))
		require.NoError(t, err, surface)
		assert.Equal(t, meta, info.Metadata, surface)
	}
}
