package instance_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/graph"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/instance/path"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

// sites are the places in raw input where a value stands, each in an instance that is valid but for it.
var sites = []struct {
	name, schema, typeName string
	with                   func(value any) object
	null                   string // the issue a null draws, or "" when it reads as no value
	held                   string // the contents of the instance when a null reads as no value
	mismatch               string // the issue a value of no kind draws, with its Go type at %s
}{
	{
		name: "an optional property", schema: "values", typeName: "Values",
		with:     func(v any) object { return object{"id": "v", "text": v} },
		held:     `map[id:v]`,
		mismatch: `E_TYPE_MISMATCH $.text: property "text": expected string, got %s {type=Values, property=text}`,
	},
	{
		name: "a required property", schema: "values", typeName: "Labelled",
		with:     func(v any) object { return object{"id": "v", "label": v, "labels": []any{}} },
		null:     `E_MISSING_REQUIRED $: missing required property "label" {type=Labelled, property=label}`,
		mismatch: `E_TYPE_MISMATCH $.label: property "label": expected string, got %s {type=Labelled, property=label}`,
	},
	{
		name: "a list", schema: "values", typeName: "Values",
		with:     func(v any) object { return object{"id": "v", "tags": v} },
		held:     `map[id:v]`,
		mismatch: `E_TYPE_MISMATCH $.tags: property "tags": expected a slice for list, got %s {type=Values, property=tags}`,
	},
	{
		name: "a required list", schema: "values", typeName: "Labelled",
		with:     func(v any) object { return object{"id": "v", "label": "l", "labels": v} },
		null:     `E_MISSING_REQUIRED $: missing required property "labels" {type=Labelled, property=labels}`,
		mismatch: `E_TYPE_MISMATCH $.labels: property "labels": expected a slice for list, got %s {type=Labelled, property=labels}`,
	},
	{
		name: "a vector", schema: "values", typeName: "Values",
		with:     func(v any) object { return object{"id": "v", "point": v} },
		held:     `map[id:v]`,
		mismatch: `E_TYPE_MISMATCH $.point: property "point": expected a slice for vector, got %s {type=Values, property=point}`,
	},
	{
		name: "a list element", schema: "values", typeName: "Values",
		with:     func(v any) object { return object{"id": "v", "tags": []any{"a", v}} },
		null:     `E_TYPE_MISMATCH $.tags: property "tags": element [1]: expected string, got null {type=Values, property=tags}`,
		mismatch: `E_TYPE_MISMATCH $.tags: property "tags": element [1]: expected string, got %s {type=Values, property=tags}`,
	},
	{
		name: "an inner list", schema: "values", typeName: "Values",
		with:     func(v any) object { return object{"id": "v", "grid": []any{[]any{"a"}, v}} },
		null:     `E_TYPE_MISMATCH $.grid: property "grid": element [1]: expected list, got null {type=Values, property=grid}`,
		mismatch: `E_TYPE_MISMATCH $.grid: property "grid": element [1]: expected a slice for list, got %s {type=Values, property=grid}`,
	},
	{
		name: "a vector element", schema: "values", typeName: "Values",
		with:     func(v any) object { return object{"id": "v", "point": []any{1.5, v}} },
		null:     `E_TYPE_MISMATCH $.point: property "point": vector element [1]: expected float, got null {type=Values, property=point}`,
		mismatch: `E_TYPE_MISMATCH $.point: property "point": vector element [1]: expected float, got %s {type=Values, property=point}`,
	},
	{
		name: "a (one) association", schema: "people", typeName: "Person",
		with:     func(v any) object { return with(person, object{"employer": v}) },
		held:     `map[id:p] LEAD["c"] map[] PARTNERS["c"] map[]`,
		mismatch: `E_EDGE_SHAPE_MISMATCH $.employer: edge EMPLOYER: expected object, got %s {expected=object, got=%[1]s, relation=EMPLOYER, json_field=employer}`,
	},
	{
		name: "a (many) association", schema: "people", typeName: "Person",
		with:     func(v any) object { return with(person, object{"clients": v}) },
		held:     `map[id:p] LEAD["c"] map[] PARTNERS["c"] map[]`,
		mismatch: `E_EDGE_SHAPE_MISMATCH $.clients: edge CLIENTS: expected array, got %s {expected=array, got=%[1]s, relation=CLIENTS, json_field=clients}`,
	},
	{
		name: "a target", schema: "people", typeName: "Person",
		with:     func(v any) object { return with(person, object{"clients": []any{v}}) },
		null:     `E_EDGE_SHAPE_MISMATCH $.clients[0]: expected object for edge target, got null {expected=object, got=null, relation=CLIENTS, json_field=clients}`,
		mismatch: `E_EDGE_SHAPE_MISMATCH $.clients[0]: expected object for edge target, got %s {expected=object, got=%[1]s, relation=CLIENTS, json_field=clients}`,
	},
	{
		name: "a foreign key", schema: "people", typeName: "Person",
		with:     func(v any) object { return with(person, object{"backup": object{"_target_id": v}}) },
		null:     `E_TYPE_MISMATCH $.backup._target_id: FK field "_target_id": expected string, got null {relation=BACKUP, field=_target_id, expected=string, got=null}`,
		mismatch: `E_TYPE_MISMATCH $.backup._target_id: FK field "_target_id": expected string, got %s {relation=BACKUP, field=_target_id}`,
	},
	{
		name: "a required edge property", schema: "people", typeName: "Person",
		with:     func(v any) object { return with(person, object{"employer": with(to("c"), object{"role": v})}) },
		null:     `E_MISSING_REQUIRED $.employer: missing required edge property "role" {relation=EMPLOYER, property=role}`,
		mismatch: `E_TYPE_MISMATCH $.employer.role: edge property "role": expected string, got %s {relation=EMPLOYER, property=role}`,
	},
	{
		name: "an optional edge property", schema: "people", typeName: "Person",
		with: func(v any) object {
			return with(person, object{"employer": with(to("c"), object{"role": "r", "note": v})})
		},
		held:     `map[id:p] EMPLOYER["c"] map[role:r] LEAD["c"] map[] PARTNERS["c"] map[]`,
		mismatch: `E_TYPE_MISMATCH $.employer.note: edge property "note": expected string, got %s {relation=EMPLOYER, property=note}`,
	},
	{
		name: "a composition", schema: "documents", typeName: "Doc",
		with:     func(v any) object { return object{"id": "d", "lines": v} },
		held:     `map[id:d]`,
		mismatch: `E_EDGE_SHAPE_MISMATCH $.lines: composition "LINES": expected array, got %s {expected=array, got=%[1]s, relation=LINES, json_field=lines}`,
	},
	{
		name: "a composed child", schema: "documents", typeName: "Doc",
		with:     func(v any) object { return object{"id": "d", "lines": []any{v}} },
		null:     `E_EDGE_SHAPE_MISMATCH $.lines[0]: composition child must be an object, got null {expected=object, got=null, relation=LINES, json_field=lines}`,
		mismatch: `E_EDGE_SHAPE_MISMATCH $.lines[0]: composition child must be an object, got %s {expected=object, got=%[1]s, relation=LINES, json_field=lines}`,
	},
}

// person is a valid Person of testdata/schemas/people.yammm.
var person = object{"id": "p", "lead": to("c"), "partners": []any{to("c")}}

// contents renders what inst holds: its properties, each edge's target keys and properties, and its children.
func contents(inst instance.ValidInstance) string {
	var members []string
	for name, edge := range inst.Edges() {
		for target := range edge.Targets() {
			members = append(members, fmt.Sprint(" ", name, target.TargetKey(), target.Properties().Clone()))
		}
		if edge.IsEmpty() {
			members = append(members, " "+name+" to nothing")
		}
	}
	slices.Sort(members)
	for rel := range inst.Type().AllCompositions() {
		for child := range inst.Composed(rel.Name()) {
			members = append(members, " "+rel.Name()+child.PrimaryKey().String()+contents(child))
		}
	}
	return fmt.Sprint(inst.Properties().Clone()) + strings.Join(members, "")
}

func TestValidateOne_ANullHoldsNoValueWhateverItsGoType(t *testing.T) {
	t.Parallel()
	for _, site := range sites {
		t.Run(site.name, func(t *testing.T) {
			t.Parallel()
			v := instance.NewValidator(loadSchema(t, site.schema))
			for name, null := range map[string]any{
				"nil":                   nil,
				"a nil []any":           []any(nil),
				"a nil []string":        []string(nil),
				"a nil []float64":       []float64(nil),
				"a nil map":             object(nil),
				"a nil map of int keys": map[int]int(nil),
				"the zero Properties":   immutable.Properties{},
				"the Properties of nil": immutable.WrapProperties(nil),
				"the Key of nil":        immutable.WrapKey(nil),
				"the Slice of nil":      immutable.WrapSlice(nil),
			} {
				inst, got := outcome(t, v, site.typeName, site.with(null))
				if site.null != "" {
					assert.Equal(t, []string{site.null}, got, name)
					continue
				}
				require.Empty(t, got, name)
				assert.Equal(t, site.held, contents(inst), name)
			}
		})
	}
}

// A pointer is never read through, and a nil one is no null.
func TestValidateOne_AValueOfNoKindIsNamedByItsGoType(t *testing.T) {
	t.Parallel()
	text, list, child := "x", []any{"x"}, object{"id": "x"}
	for _, site := range sites {
		t.Run(site.name, func(t *testing.T) {
			t.Parallel()
			v := instance.NewValidator(loadSchema(t, site.schema))
			for _, value := range []any{
				(*string)(nil), (*[]any)(nil), (*object)(nil), &text, &list, &child,
				(chan int)(nil), (func())(nil),
				struct{ A int }{},
				struct{ immutable.Slice }{},
				struct{ immutable.Properties }{},
				schema.Type{},
				schema.Schema{},
				instance.Provenance{},
				instance.ValidInstance{},
				graph.Instance{},
			} {
				wantOutcome(t, v, site.typeName, site.with(value), fmt.Sprintf(site.mismatch, fmt.Sprintf("%T", value)))
			}
		})
	}
}

// A row's want is the value held, of one Go type for each kind.
func TestValidateOne_AValueIsStoredInItsKindsForm(t *testing.T) {
	t.Parallel()
	type text string
	type flag bool
	const (
		id          = "550e8400-e29b-41d4-a716-446655440000"
		replacement = "a" + string(utf8.RuneError) + "b"
	)
	v := instance.NewValidator(loadSchema(t, "values"))
	for _, row := range []struct {
		property    string
		value, want any
	}{
		{"text", text("v"), "v"},
		{"text", replacement, replacement},
		{"short", "ab", "ab"},
		{"short", "abcd", "abcd"},
		{"count", int32(5), int64(5)},
		{"count", json.Number("42"), int64(42)},
		{"grade", 0, int64(0)},
		{"grade", 5, int64(5)},
		{"share", 7, float64(7)},
		{"share", json.Number("0.5"), 0.5},
		{"done", flag(true), true},
		{"at", time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC), "2020-01-02T03:04:05Z"},
		{"day", time.Date(2020, 1, 2, 0, 0, 0, 0, time.UTC), "2020-01-02"},
		{"uid", strings.ToUpper(id), id},
		{"uid", uuid.MustParse(id), id},
		{"kind", "cd", "cd"},
		{"code", replacement, replacement},
		{"tags", []text{"a", ""}, []any{"a", ""}},
		{"tags", []any{}, []any{}},
		{"counts", []int8{1, 2}, []any{int64(1), int64(2)}},
		{"counts", []any{json.Number("5")}, []any{int64(5)}},
		{"point", []any{1, 2.5}, []any{1.0, 2.5}},
	} {
		inst, issues := outcome(t, v, "Values", object{"id": "v", row.property: row.value})
		require.Empty(t, issues, "%#v", row.value)
		held, _ := inst.Property(row.property)
		got := held.Any()
		if list, ok := held.AsSlice(); ok {
			got = list.Clone()
		}
		assert.Equal(t, row.want, got, "%s from %#v", row.property, row.value)
	}
}

func TestValidateOne_AValueOutsideItsPropertysRulesIsRefused(t *testing.T) {
	t.Parallel()
	v := instance.NewValidator(loadSchema(t, "values"))
	for _, row := range []struct {
		property string
		value    any
		want     string
	}{
		{"grade", -1, `E_CONSTRAINT_FAIL $.grade: property "grade": integer -1 is less than minimum 0 {type=Values, property=grade}`},
		{"grade", 6, `E_CONSTRAINT_FAIL $.grade: property "grade": integer 6 exceeds maximum 5 {type=Values, property=grade}`},
		{"short", "a", `E_CONSTRAINT_FAIL $.short: property "short": string length 1 is less than minimum 2 {type=Values, property=short}`},
		{"short", "abcde", `E_CONSTRAINT_FAIL $.short: property "short": string length 5 exceeds maximum 4 {type=Values, property=short}`},
		{"kind", "ef", `E_CONSTRAINT_FAIL $.kind: property "kind": value "ef" not in enum ["ab" "cd"] {type=Values, property=kind}`},
		{"code", "abc", `E_CONSTRAINT_FAIL $.code: property "code": value "abc" does not match pattern "^a.b$" {type=Values, property=code}`},
		{"count", "1", `E_TYPE_MISMATCH $.count: property "count": expected integer, got string {type=Values, property=count}`},
		{"count", 3.0, `E_TYPE_MISMATCH $.count: property "count": expected integer, got float 3.0 {type=Values, property=count}`},
		{"text", json.Number("4200"), `E_TYPE_MISMATCH $.text: property "text": expected string, got json.Number {type=Values, property=text}`},
		// Spellings that strconv reads and no JSON reader does.
		{"count", json.Number("007"), `E_TYPE_MISMATCH $.count: property "count": expected integer, got a json.Number that is no JSON number literal: "007" {type=Values, property=count}`},
		{"share", json.Number("0x1p4"), `E_TYPE_MISMATCH $.share: property "share": expected float, got a json.Number that is no JSON number literal: "0x1p4" {type=Values, property=share}`},
		{"counts", []any{json.Number("+5")}, `E_TYPE_MISMATCH $.counts: property "counts": element [0]: expected integer, got a json.Number that is no JSON number literal: "+5" {type=Values, property=counts}`},
		// A fixed-size array is one value, not a list of its bytes.
		{"counts", uuid.Nil, `E_TYPE_MISMATCH $.counts: property "counts": expected a slice for list, got uuid.UUID {type=Values, property=counts}`},
	} {
		wantOutcome(t, v, "Values", object{"id": "v", row.property: row.value}, row.want)
	}
}

// RFC 3339 writes an offset under a minute as +00:00, which is stored as Z.
func TestValidateOne_ATimeAndItsTextReachOneKey(t *testing.T) {
	t.Parallel()
	v := instance.NewValidator(loadSchema(t, "keys"))
	const stored = "2024-01-02T03:04:05Z"
	for _, at := range []any{time.Date(2024, 1, 2, 3, 4, 5, 0, time.FixedZone("", 1)), "2024-01-02T03:04:05+00:00", stored} {
		inst, issues := outcome(t, v, "Event", object{"at": at, "seen": at})
		require.Empty(t, issues, "%v", at)
		assert.Equal(t, `["`+stored+`"]`, inst.PrimaryKey().String(), "%v", at)
		seen, _ := inst.Property("seen")
		assert.Equal(t, stored, seen.Any(), "%v", at)
	}
}

// time.Time encodes no offset of a day, so the stored text of one would not decode.
func TestValidateOne_AnOffsetOfADayIsRefused(t *testing.T) {
	t.Parallel()
	v := instance.NewValidator(loadSchema(t, "keys"))
	at := func(seconds int) time.Time {
		return time.Date(2024, 1, 2, 3, 4, 5, 0, time.FixedZone("", seconds))
	}
	const day = 24 * 3600
	for _, given := range []any{"2024-01-02T03:04:05+24:00", "2024-01-02T03:04:05-24:59", "2024-01-02T03:04:05+23:60", at(day), at(-day)} {
		for place, props := range map[string]object{
			"$.at":   {"at": given},
			"$.seen": {"at": at(0), "seen": given},
			"$.all":  {"at": at(0), "all": []any{at(0), given}},
		} {
			_, err := v.ValidateOne(t.Context(), "Event", instance.RawInstance{Properties: props})
			assert.Equal(t, place, onlyIssue(t, err, instance.E_CONSTRAINT_FAIL).Path(), "%v", given)
		}
	}

	for given, want := range map[any]string{
		"2024-01-02T03:04:05+23:59": "2024-01-02T03:04:05+23:59",
		"2024-01-02T03:04:05-23:59": "2024-01-02T03:04:05-23:59",
		at(day - 1):                 "2024-01-02T03:04:05+23:59",
		at(1 - day):                 "2024-01-02T03:04:05-23:59",
	} {
		inst, issues := outcome(t, v, "Event", object{"at": given})
		require.Empty(t, issues, "%v", given)
		held, _ := inst.Property("at")
		assert.Equal(t, want, held.Any())

		encoded := string(yammmtest.Must(json.Marshal(want)))
		var decoded time.Time
		require.NoError(t, json.Unmarshal([]byte(encoded), &decoded))
		assert.Equal(t, encoded, string(yammmtest.Must(json.Marshal(decoded))), "a time.Time decodes and encodes the stored text")
	}
}

// Go's regexp reads the invalid byte as U+FFFD, so the text matches the schema's patterns.
func TestValidateOne_TextThatIsNotUTF8IsRefused(t *testing.T) {
	t.Parallel()
	type named string
	const text = "a\xffb"
	for _, row := range []struct {
		schema, typeName string
		props            object
		path             string
	}{
		{"values", "Values", object{"id": text}, "$.id"},
		{"values", "Values", object{"id": "v", "text": text}, "$.text"},
		{"values", "Values", object{"id": "v", "text": named(text)}, "$.text"},
		{"values", "Values", object{"id": "v", "code": text}, "$.code"},
		{"values", "Values", object{"id": "v", "kind": "a\xff"}, "$.kind"},
		{"values", "Values", object{"id": "v", "uid": "6ba7b810-9dad-11d1-80b4-00c04fd430c\xff"}, "$.uid"},
		{"values", "Values", object{"id": "v", "day": "2026-01-0\xff"}, "$.day"},
		{"values", "Values", object{"id": "v", "at": "2026-01-02T03:04:05\xff"}, "$.at"},
		{"values", "Values", object{"id": "v", "tags": []any{"ok", text}}, "$.tags"},
		{"values", "Values", object{"id": "v", "tags": []string{"ok", text}}, "$.tags"},
		{"values", "Values", object{"id": "v", "codes": []any{text}}, "$.codes"},
		{"people", "Person", with(person, object{"backup": to(text)}), "$.backup._target_id"},
		{"people", "Person", with(person, object{"employer": with(to("c"), object{"role": text})}), "$.employer.role"},
	} {
		v := instance.NewValidator(loadSchema(t, row.schema))
		_, err := v.ValidateOne(t.Context(), row.typeName, instance.RawInstance{Properties: row.props})
		issue := onlyIssue(t, err, instance.E_TYPE_MISMATCH)
		assert.Equal(t, row.path, issue.Path())
		assert.True(t, utf8.ValidString(lineOf(issue)), "%q", lineOf(issue))
	}
}

func TestValidateOne_AMemberIsReadUnderItsExactNameAlone(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		schema, typeName string
		props            object
		want             []string
	}{
		{"keys", "Site", object{"id": "s", "Name": "n"}, []string{`E_MISSING_REQUIRED $: missing required property "name" {type=Site, property=name}`, `E_UNKNOWN_FIELD $.Name: unknown field "Name" {type=Site, field=Name}`}},
		{"people", "Person", with(person, object{"Employer": with(to("c"), object{"role": "r"})}), []string{`E_UNKNOWN_FIELD $.Employer: unknown field "Employer" {type=Person, field=Employer}`}},
		// A member that was read would report the rules its value breaks.
		{"people", "Person", with(person, object{"EMPLOYER": object{"role": 5}}), []string{`E_UNKNOWN_FIELD $.EMPLOYER: unknown field "EMPLOYER" {type=Person, field=EMPLOYER}`}},
		{"documents", "Doc", object{"id": "d", "LINES": []any{line("a")}}, []string{`E_UNKNOWN_FIELD $.LINES: unknown field "LINES" {type=Doc, field=LINES}`}},
		{"documents", "Doc", object{"id": "d", "Lines": []any{object{"bogus": 1}}}, []string{`E_UNKNOWN_FIELD $.Lines: unknown field "Lines" {type=Doc, field=Lines}`}},
		{"documents", "Book", object{"id": "b", "HEAD": []any{line("a")}, "pages": []any{line("a")}}, []string{`E_UNRESOLVED_REQUIRED_COMPOSITION $: missing required composition "HEAD" {reason=absent, relation=HEAD, json_field=head}`, `E_UNKNOWN_FIELD $.HEAD: unknown field "HEAD" {type=Book, field=HEAD}`}},
	} {
		wantOutcome(t, instance.NewValidator(loadSchema(t, row.schema)), row.typeName, row.props, row.want...)
	}
}

// The detail holds the quoted spelling only where the name is not valid UTF-8.
func TestValidateOne_AnUnknownFieldIsQuoted(t *testing.T) {
	t.Parallel()
	v := instance.NewValidator(loadSchema(t, "people"))
	for field, want := range map[string][2]string{
		"nmae":     {`"nmae"`, "nmae"},
		`a"b\c`:    {`"a\"b\\c"`, `a"b\c`},
		"na\xffme": {`"na\xffme"`, `"na\xffme"`},
	} {
		wantOutcome(t, v, "Person", with(person, object{field: 1}),
			"E_UNKNOWN_FIELD "+path.Root.Key(field).String()+": unknown field "+want[0]+" {type=Person, field="+want[1]+"}")
		wantOutcome(t, v, "Person", with(person, object{"backup": with(to("c"), object{field: 1})}),
			"E_UNKNOWN_EDGE_FIELD "+path.Root.Key("backup").Key(field).String()+": unknown field in edge object: "+want[0]+" {relation=BACKUP, field="+want[1]+"}")
	}
}

func TestValidateOne_AnUnknownFieldStopsNoPass(t *testing.T) {
	t.Parallel()
	v := instance.NewValidator(loadSchema(t, "documents"))
	wantOutcome(t, v, "Book", object{"id": 5, "extra": "x"}, `E_UNKNOWN_FIELD $.extra: unknown field "extra" {type=Book, field=extra}`, `E_TYPE_MISMATCH $.id: property "id": expected string, got int {type=Book, property=id}`)
	wantOutcome(t, v, "Book", object{"id": "b", "extra": "x", "pages": []any{line("a")}}, `E_UNRESOLVED_REQUIRED_COMPOSITION $: missing required composition "HEAD" {reason=absent, relation=HEAD, json_field=head}`, `E_UNKNOWN_FIELD $.extra: unknown field "extra" {type=Book, field=extra}`)
}

func TestValidateOne_AnInheritedPropertyIsRequired(t *testing.T) {
	t.Parallel()
	v := instance.NewValidator(loadSchema(t, "keys"))
	wantOutcome(t, v, "Office", object{"id": "o"}, `E_MISSING_REQUIRED $: missing required property "name" {type=Office, property=name}`)
}

func TestValidateOne_AnImportedTypeIsNamedAsTheCallerNamesIt(t *testing.T) {
	t.Parallel()
	v := instance.NewValidator(loadGeo(t))
	wantOutcome(t, v, "common.Region", object{"id": "r", "zz": 1}, `E_MISSING_REQUIRED $: missing required property "name" {type=common.Region, property=name}`,
		`E_UNKNOWN_FIELD $.zz: unknown field "zz" {type=common.Region, field=zz}`)
}

func TestValidateOne_AnInstanceSharesNothingWithItsInput(t *testing.T) {
	t.Parallel()
	inner, tags := []any{"a"}, []string{"b"}
	grid := []any{inner}
	child := line("1")
	lines := []any{child}
	edge := with(to("c"), object{"role": "r"})
	for _, row := range []struct {
		schema, typeName string
		props            object
		mutate           func()
	}{
		{"values", "Values", object{"id": "v", "grid": grid, "tags": tags}, func() { inner[0], tags[0], grid[0] = "x", "x", nil }},
		{"documents", "Doc", object{"id": "d", "lines": lines}, func() { child["n"], child["qty"], lines[0] = "x", 9, nil }},
		{"people", "Person", with(person, object{"employer": edge}), func() { edge["_target_id"], edge["role"] = "x", "x" }},
	} {
		inst, issues := outcome(t, instance.NewValidator(loadSchema(t, row.schema)), row.typeName, row.props)
		require.Empty(t, issues)
		before := contents(inst)
		row.mutate()
		clear(row.props)
		assert.Equal(t, before, contents(inst))
	}
}

func TestValidate_ABatchHoldsOneEntryForEachRow(t *testing.T) {
	t.Parallel()
	v := instance.NewValidator(loadSchema(t, "documents"))
	insts, err := v.Validate(t.Context(), "Doc", []instance.RawInstance{
		{Properties: object{"id": "a"}},
		{Properties: object{"id": "b", "lines": []any{with(line("1"), object{"qty": "x"})}}},
		{Properties: object{"id": "c"}},
	})
	require.Len(t, insts, 3)
	assert.Equal(t, `["a"]`, insts[0].PrimaryKey().String())
	assert.True(t, insts[1].IsZero())
	assert.Equal(t, `["c"]`, insts[2].PrimaryKey().String())
	assert.Equal(t, []string{`E_TYPE_MISMATCH $.lines[0].qty: property "qty": expected integer, got string {type=Line, property=qty, relation=LINES, json_field=lines, instance_index=1}`}, linesOf(t, err))

	insts, err = v.Validate(t.Context(), "Doc", nil)
	require.NoError(t, err)
	assert.Nil(t, insts)
	insts, err = v.Validate(t.Context(), "Doc", []instance.RawInstance{})
	require.NoError(t, err)
	assert.Equal(t, []instance.ValidInstance{}, insts)
}

// rowAt is a row with props, read at $.Doc[i] of rows.json.
func rowAt(props object, i int) instance.RawInstance {
	source := yammmtest.Must(location.NewSourceID("rows.json"))
	at := location.Position{Line: i + 2, Column: 3}
	return instance.RawInstance{
		Properties: props,
		Provenance: instance.NewProvenance("rows.json", path.Root.Key("Doc").Index(i), location.Span{Source: source, Start: at, End: at}),
	}
}

// placeOf renders where issue is placed, in its source and in the source's text.
func placeOf(issue diagnostic.Issue) string {
	place := issue.SourceName() + " " + issue.Path()
	if !issue.Span().IsZero() {
		place += " " + issue.Span().String()
	}
	return place
}

// The name is at fault in a batch, and no row, so the issue is the batch's and is drawn for an empty one too.
func TestValidator_ANameOfNoRootTypeIsRefused(t *testing.T) {
	t.Parallel()
	v := instance.NewValidator(loadSchema(t, "keys"))
	row := rowAt(object{"id": "x"}, 1)
	for name, want := range map[string]string{
		"Ghost":  `E_INSTANCE_TYPE_NOT_FOUND PATH: type "Ghost" not found`,
		"":       `E_INSTANCE_TYPE_NOT_FOUND PATH: type "" not found`,
		".Site":  `E_INSTANCE_TYPE_NOT_FOUND PATH: type ".Site" not found`,
		"Entity": `E_ABSTRACT_TYPE PATH: cannot instantiate abstract type "Entity"`,
		"Room":   `E_PART_TYPE_DIRECT PATH: part type "Room" cannot be instantiated directly`,
	} {
		for _, batch := range []struct {
			raws  []instance.RawInstance
			place string
		}{{nil, " $"}, {[]instance.RawInstance{}, " $"}, {[]instance.RawInstance{row, row}, "rows.json $"}} {
			insts, err := v.Validate(t.Context(), name, batch.raws)
			assert.Nil(t, insts, name)
			assert.Equal(t, []string{strings.Replace(want, "PATH", "$", 1)}, linesOf(t, err))
			for issue := range diagnostictest.Failures(t, err).Issues() {
				assert.Equal(t, batch.place, placeOf(issue))
			}
		}
		inst, err := v.ValidateOne(t.Context(), name, row)
		assert.True(t, inst.IsZero(), name)
		assert.Equal(t, []string{strings.Replace(want, "PATH", "$.Doc[1]", 1)}, linesOf(t, err))
		for issue := range diagnostictest.Failures(t, err).Issues() {
			assert.Equal(t, "rows.json $.Doc[1] rows.json:3:3", placeOf(issue))
		}
	}
}

func TestValidator_AnIssueIsPlacedWhereItsRowWasRead(t *testing.T) {
	t.Parallel()
	v := instance.NewValidator(loadSchema(t, "documents"))
	for _, row := range []struct {
		props object
		want  string
	}{
		{object{}, "rows.json $.Doc[4] rows.json:6:3"},
		{object{"id": nil}, "rows.json $.Doc[4] rows.json:6:3"},
		{object{"id": 5}, "rows.json $.Doc[4].id rows.json:6:3"},
		{object{"id": "d", "lines": []any{object{"n": 5}}}, "rows.json $.Doc[4].lines[0].n rows.json:6:3"},
	} {
		raw := rowAt(row.props, 4)
		_, one := v.ValidateOne(t.Context(), "Doc", raw)
		_, batch := v.Validate(t.Context(), "Doc", []instance.RawInstance{raw})
		for _, err := range []error{one, batch} {
			issues := slices.Collect(diagnostictest.Failures(t, err).Issues())
			require.Len(t, issues, 1)
			assert.Equal(t, row.want, placeOf(issues[0]))
		}
	}

	for base, want := range map[path.Path]string{"": "$.zz", path.Root: "$.zz", path.Root.Index(3): "$[3].zz"} {
		raw := instance.RawInstance{Properties: object{"id": "d", "zz": 1}, Provenance: instance.NewProvenance("", base, location.Span{})}
		_, one := v.ValidateOne(t.Context(), "Doc", raw)
		assert.Equal(t, want, onlyIssue(t, one, instance.E_UNKNOWN_FIELD).Path())
		_, batch := v.Validate(t.Context(), "Doc", []instance.RawInstance{raw})
		assert.Equal(t, want, onlyIssue(t, batch, instance.E_UNKNOWN_FIELD).Path())
	}
}

// validDoc and refusedDoc reach every pass, and the second is refused by the last child's property.
func validDoc() object {
	return object{"id": "d", "next": []any{to("a"), to("b")}, "lines": []any{line("1"), line("2")}}
}

func refusedDoc() object {
	return with(validDoc(), object{"lines": []any{line("1"), with(line("2"), object{"qty": "x"})}})
}

// A caller must not read the partial findings of a validation that did not run as findings about the data.
func TestValidator_ACancelledCallReportsTheCancellationAlone(t *testing.T) {
	t.Parallel()
	v := instance.NewValidator(loadSchema(t, "documents"))
	for _, props := range []object{validDoc(), refusedDoc(), {"id": 5}} {
		one := func(ctx context.Context) (instance.ValidInstance, error) {
			return v.ValidateOne(ctx, "Doc", rowAt(props, 4))
		}
		checks := yammmtest.CountChecks(t.Context(), func(ctx context.Context) { _, _ = one(ctx) })
		require.NotZero(t, checks)
		for at := range checks {
			inst, err := one(yammmtest.NewCheckContext(t.Context(), at+1))
			assert.True(t, inst.IsZero())
			assert.Equal(t, []string{"fatal E_CONTEXT_CANCELLED $.Doc[4]: context canceled"}, linesOf(t, err))
			assert.Equal(t, "rows.json $.Doc[4] rows.json:6:3", placeOf(onlyIssue(t, err, diagnostic.E_CONTEXT_CANCELLED)))
		}
	}

	// A row that ran before the cancellation keeps its issues.
	raws := []instance.RawInstance{rowAt(validDoc(), 4), rowAt(refusedDoc(), 5), rowAt(validDoc(), 6)}
	batch := func(ctx context.Context) ([]instance.ValidInstance, error) { return v.Validate(ctx, "Doc", raws) }
	checks := yammmtest.CountChecks(t.Context(), func(ctx context.Context) { _, _ = batch(ctx) })
	var got []string
	for at := range checks {
		insts, err := batch(yammmtest.NewCheckContext(t.Context(), at+1))
		assert.Nil(t, insts)
		got = append(got, strings.Join(linesOf(t, err), "\n"))
		for issue := range diagnostictest.Failures(t, err).Issues() {
			assert.Equal(t, "rows.json", issue.SourceName())
		}
	}
	assert.Equal(t, []string{
		"fatal E_CONTEXT_CANCELLED $: context canceled",
		"fatal E_CONTEXT_CANCELLED $.Doc[4]: context canceled {instance_index=0}",
		"fatal E_CONTEXT_CANCELLED $.Doc[5]: context canceled {instance_index=1}",
		"E_TYPE_MISMATCH $.Doc[5].lines[1].qty: property \"qty\": expected integer, got string {type=Line, property=qty, relation=LINES, json_field=lines, instance_index=1}\n" +
			"fatal E_CONTEXT_CANCELLED $.Doc[6]: context canceled {instance_index=2}",
	}, slices.Compact(got))
}

func TestValidator_ACancelledCallsErrorReadsAsTheContexts(t *testing.T) {
	t.Parallel()
	v := instance.NewValidator(loadSchema(t, "documents"), instance.WithIssueLimit(1))
	raws := []instance.RawInstance{{Properties: validDoc()}, {Properties: refusedDoc()}}
	for _, raw := range raws {
		yammmtest.AssertCancelledCallsUnwrap(t, func(ctx context.Context) error {
			_, err := v.ValidateOne(ctx, "Doc", raw)
			return err
		})
	}
	yammmtest.AssertCancelledCallsUnwrap(t, func(ctx context.Context) error {
		_, err := v.Validate(ctx, "Doc", raws)
		return err
	})
}

// An invariant's run time grows with its data, so a cancellation has to stop it between two elements.
func TestValidator_ACancellationStopsARunningInvariant(t *testing.T) {
	t.Parallel()
	const n = 20
	counts := make([]any, n)
	for i := range counts {
		counts[i] = int64(n - i)
	}
	for expression, elements := range map[string]int64{
		"counts -> All |$a| { counts -> All |$b| { $a + $b >= 0 } }": n * n,
		"counts -> Sort -> Len == 20":                                n,
		"counts -> Unique -> Len == 20":                              n,
	} {
		t.Run(expression, func(t *testing.T) {
			t.Parallel()
			v := instance.NewValidator(probe(t, "values", "Values", expression))
			one := func(ctx context.Context) error {
				_, err := v.ValidateOne(ctx, "Values", instance.RawInstance{Properties: object{"id": "v", "counts": counts}})
				return err
			}
			checks := yammmtest.CountChecks(t.Context(), func(ctx context.Context) { assert.NoError(t, one(ctx)) })
			require.GreaterOrEqual(t, checks, elements, "a check for each element")
			for at := int64(1); at <= checks; at++ {
				ctx := yammmtest.NewCheckContext(t.Context(), at)
				assert.Equal(t, []string{"fatal E_CONTEXT_CANCELLED $: context canceled"}, linesOf(t, one(ctx)))
				assert.LessOrEqual(t, ctx.Checks()-at, int64(3), "the checks after the one that cancels")
			}
		})
	}
}

// panicsAtChecks panics at each Err call whose number at lists, and is cancelled once they all have.
type panicsAtChecks struct {
	context.Context //nolint:containedctx // a decorator holds the context it wraps
	at              []int64
	seen            int64
}

func (c *panicsAtChecks) Err() error {
	c.seen++
	if len(c.at) == 0 {
		return context.Canceled
	}
	if c.seen == c.at[0] {
		c.at = c.at[1:]
		panic("a check panics")
	}
	return nil
}

// recovering returns call's error, or nil when a panic leaves it.
func recovering(call func() error) (err error) {
	defer func() { _ = recover() }()
	return call()
}

// A panic in an invariant is a library defect, and reporting it as the deadline would hide it.
func TestValidator_AnInternalErrorOutlivesTheCancellation(t *testing.T) {
	t.Parallel()
	v := instance.NewValidator(loadSchema(t, "documents"), instance.WithIssueLimit(1))
	parcels := object{"id": "d", "parcels": []any{object{"id": "1", "grams": 1}, object{"id": "2", "grams": 1}}}
	one := func(ctx context.Context) error {
		_, err := v.ValidateOne(ctx, "Doc", instance.RawInstance{Properties: parcels})
		return err
	}
	batch := func(ctx context.Context) error {
		_, err := v.Validate(ctx, "Doc", []instance.RawInstance{{Properties: parcels}})
		return err
	}

	var defects map[string]int64 // the check that panics, by the path of the issue it draws
	for _, call := range []func(context.Context) error{one, batch} {
		defects = map[string]int64{}
		for at := range yammmtest.CountChecks(t.Context(), func(ctx context.Context) { _ = call(ctx) }) {
			err := recovering(func() error { return call(&panicsAtChecks{Context: t.Context(), at: []int64{at + 1}}) })
			if err == nil {
				continue // the check that panicked is made outside the invariants
			}
			require.ErrorIs(t, err, diagnostic.E_CONTEXT_CANCELLED)
			for issue := range diagnostictest.Failures(t, err).Issues() {
				if issue.Code() == diagnostic.E_INTERNAL {
					assert.Equal(t, "invariant evaluation panic: a check panics", issue.Message())
					assert.Contains(t, lineOf(issue), "stack_trace=goroutine")
					defects[issue.Path()] = at + 1
				}
			}
		}
		require.Equal(t, []string{"$", "$.parcels[0]", "$.parcels[1]"}, slices.Sorted(maps.Keys(defects)))
	}

	err := batch(&panicsAtChecks{Context: t.Context(), at: []int64{defects["$.parcels[0]"], defects["$.parcels[1]"]}})
	res := diagnostictest.Failures(t, err)
	assert.Equal(t, map[diagnostic.Code]int{diagnostic.E_INTERNAL: 2, diagnostic.E_CONTEXT_CANCELLED: 1}, res.CodeCounts(diagnostic.Fatal), "a defect the limit dropped is counted")
	assert.Equal(t, 2, res.Len())
	assert.Equal(t, 1, res.DroppedCount())
	assert.True(t, res.LimitReached())
}

func TestValidator_PrimaryKeyOfReadsTheKeyWhateverTheRestHolds(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "keys")
	v := instance.NewValidator(s)
	account := object{"region": "eu", "opened": "2024-01-05", "owner": "8F14E45F-CEEA-467A-9575-1C2B5B5C3B7A"}
	const accountKey = `["eu","2024-01-05","8f14e45f-ceea-467a-9575-1c2b5b5c3b7a"]`
	for _, row := range []struct {
		typeName string
		props    object
		want     string // "" for no key
	}{
		{"Account", account, accountKey},
		{"Account", with(account, object{"label": 5, "nope": 1}), accountKey},
		{"Office", object{"id": "s1"}, `["s1"]`},
		{"Code", object{"code": "ab"}, `["ab"]`},
		{"Account", object{"region": "eu", "opened": "2024-01-05"}, ""},
		{"Account", with(account, object{"opened": nil}), ""},
		{"Account", with(account, object{"region": []any(nil)}), ""},
		{"Account", with(account, object{"opened": "seven"}), ""},
		{"Account", with(account, object{"opened": 7.0}), ""},
		{"Code", object{"code": ""}, ""},
		{"Code", object{"code": "abcd"}, ""},
		{"Code", object{"code": "a\xff"}, ""},
		{"Site", object{"ID": "s1"}, ""},
		{"Site", object{"": "s1"}, ""},
		{"Entity", object{"id": "e1"}, ""},
		{"Room", object{"code": "r1"}, ""},
		{"Ghost", object{"id": "g1"}, ""},
	} {
		id, key, ok := v.PrimaryKeyOf(row.typeName, instance.RawInstance{Properties: row.props})
		if row.want == "" {
			assert.False(t, ok, "%s %v", row.typeName, row.props)
			assert.Zero(t, id)
			assert.Zero(t, key)
			continue
		}
		require.True(t, ok, "%s %v", row.typeName, row.props)
		assert.Equal(t, row.want, key.String())
		typ, _ := s.Type(row.typeName)
		assert.Equal(t, typ.ID(), id)
	}
}

// Each label is valid, so Validate refuses an account for its key alone.
func TestValidator_PrimaryKeyOfAgreesWithValidateOne(t *testing.T) {
	t.Parallel()
	v := instance.NewValidator(loadSchema(t, "keys"))
	read := 0
	for _, region := range []any{"eu", "", 3, nil} {
		for _, opened := range []any{"2024-01-05", "2024-02-30", int64(1), nil} {
			for _, owner := range []any{"8f14e45f-ceea-467a-9575-1c2b5b5c3b7a", "8F14E45F-CEEA-467A-9575-1C2B5B5C3B7A", "not-a-uuid"} {
				for _, field := range []string{"opened", "Opened"} {
					raw := instance.RawInstance{Properties: object{"region": region, field: opened, "owner": owner, "label": "l"}}
					inst, err := v.ValidateOne(t.Context(), "Account", raw)
					id, key, ok := v.PrimaryKeyOf("Account", raw)
					require.Equal(t, err == nil, ok, "%v", raw.Properties)
					if ok {
						read++
						assert.Equal(t, inst.Type().ID(), id)
						assert.Equal(t, inst.PrimaryKey(), key)
					}
				}
			}
		}
	}
	assert.Equal(t, 4, read)
}

func TestValidator_AnAbsentReceiverSchemaOrContextPanics(t *testing.T) {
	t.Parallel()
	var (
		none   *instance.Validator
		nilCtx context.Context
	)
	v := instance.NewValidator(loadSchema(t, "keys"))
	for want, call := range map[string]func(){
		"instance.NewValidator: zero Schema":            func() { instance.NewValidator(schema.Schema{}) },
		"instance.Validate: nil validator receiver":     func() { _, _ = none.Validate(t.Context(), "Site", nil) },
		"instance.ValidateOne: nil validator receiver":  func() { _, _ = none.ValidateOne(t.Context(), "Site", instance.RawInstance{}) },
		"instance.PrimaryKeyOf: nil validator receiver": func() { none.PrimaryKeyOf("Site", instance.RawInstance{}) },
		"instance.Validate: nil context":                func() { _, _ = v.Validate(nilCtx, "Site", nil) },
		"instance.ValidateOne: nil context":             func() { _, _ = v.ValidateOne(nilCtx, "Site", instance.RawInstance{}) },
	} {
		assert.PanicsWithValue(t, want, call)
	}
}

// wantProbe checks that props satisfies the invariant when holds is true, and otherwise fails it with no
// evaluation error.
func wantProbe(tb testing.TB, s schema.Schema, typeName string, props object, holds bool) {
	tb.Helper()
	if holds {
		wantOutcome(tb, instance.NewValidator(s), typeName, props)
		return
	}
	wantOutcome(tb, instance.NewValidator(s), typeName, props, "E_INVARIANT_FAIL $: probe {type="+typeName+", invariant=probe}")
}

// corpus loads testdata/contract/<name>.yammm and the rows of its type T.
func corpus(tb testing.TB, name string) (schema.Schema, []object) {
	tb.Helper()
	s := loadText(tb, string(yammmtest.Must(os.ReadFile("testdata/contract/contract_"+name+".yammm"))))
	var data map[string][]object
	decodeJSON(tb, "testdata/contract/data_"+name+".json", &data)
	require.Equal(tb, []string{"T"}, slices.Collect(maps.Keys(data)))
	require.NotEmpty(tb, data["T"])
	return s, data["T"]
}

// decodeJSON reads a data file as the yammm command does, since an Integer refuses a float64.
func decodeJSON(tb testing.TB, name string, into any) {
	tb.Helper()
	decoder := json.NewDecoder(bytes.NewReader(yammmtest.Must(os.ReadFile(name))))
	decoder.UseNumber()
	require.NoError(tb, decoder.Decode(into))
}

// Every invariant of the corpus states one documented behavior and holds.
func TestInvariant_EveryDocumentedBehaviorHolds(t *testing.T) {
	t.Parallel()
	s, rows := corpus(t, "pass")
	typ, _ := s.Type("T")
	assert.Greater(t, len(slices.Collect(typ.Invariants())), 100, "an emptied fixture proves nothing")
	for _, row := range rows {
		wantOutcome(t, instance.NewValidator(s), "T", row)
	}
}

func TestInvariant_AFailureIsToldFromAnEvaluationError(t *testing.T) {
	t.Parallel()
	s, rows := corpus(t, "err")
	require.Len(t, rows, 1)
	wantOutcome(t, instance.NewValidator(s), "T", rows[0],
		`E_EVAL_ERROR $: invariant "x_int_div_zero": integer division by zero {type=T, invariant=x_int_div_zero}`,
		`E_EVAL_ERROR $: invariant "x_min_empty": min of empty sequence {type=T, invariant=x_min_empty}`,
		`E_EVAL_ERROR $: invariant "x_mod_zero": modulo by zero {type=T, invariant=x_mod_zero}`,
		`E_EVAL_ERROR $: invariant "x_nonbool_invariant_result": evaluates to an integer, and an invariant evaluates to a boolean {type=T, invariant=x_nonbool_invariant_result}`,
		`E_EVAL_ERROR $: invariant "x_reduce_empty_no_init": reduce of empty sequence with no initial value {type=T, invariant=x_reduce_empty_no_init}`,
		"E_INVARIANT_FAIL $: f_nil_result_is_falsey {type=T, invariant=f_nil_result_is_falsey}",
	)
}

// The failure's message and the details hold the name as the schema wrote it, and an evaluation error quotes it.
func TestInvariant_AnIssueNamesItsInvariant(t *testing.T) {
	t.Parallel()
	s := loadText(t, `schema "s"

type T {
	id String primary
	n Integer
	! "\"n\" is positive" n > 0
	! "ten over \"n\" is whole" 10 % n == 0
}
`)
	wantOutcome(t, instance.NewValidator(s), "T", object{"id": "x", "n": 0},
		`E_EVAL_ERROR $: invariant "ten over \"n\" is whole": modulo by zero {type=T, invariant=ten over "n" is whole}`,
		`E_INVARIANT_FAIL $: "n" is positive {type=T, invariant="n" is positive}`,
	)
}

func TestInvariant_AnInheritedInvariantIsEvaluated(t *testing.T) {
	t.Parallel()
	v := instance.NewValidator(loadSchema(t, "keys"))
	wantOutcome(t, v, "Office", object{"id": "o", "name": "n", "floors": 1})
	wantOutcome(t, v, "Office", object{"id": "o", "name": "n", "floors": 0},
		"E_INVARIANT_FAIL $: has a floor {type=Office, invariant=has a floor}")
}

// Each invariant holds on the first object, and fails on the second where there is one.
func TestInvariant_ReadsAPropertyAsItIsStored(t *testing.T) {
	t.Parallel()
	const low, high = "0a35ef0f-9d40-4b6b-a0a1-0d1a5a0e1f2b", "fa35ef0f-9d40-4b6b-a0a1-0d1a5a0e1f2b"
	june := time.Date(2020, 6, 1, 0, 0, 0, 0, time.UTC)
	greek := object{"tags": []any{"alpha", "beta", "gamma"}}
	for _, row := range []struct {
		invariant    string
		holds, fails object
	}{
		{`text == nil || text != ""`, object{}, object{"text": ""}},
		{`text == _ || text -> Len > 0`, object{"text": "x"}, object{"text": ""}},
		{`tags == nil && (tags -> IsNil)`, object{}, object{"tags": []any{}}},
		{`tags != nil && (tags -> Len) == 0`, object{"tags": []any{}}, object{}},

		{`tags[0] == "alpha" && tags[2] == "gamma"`, greek, object{"tags": []any{"beta"}}},
		{`tags[9] == nil && tags[-1] == nil`, greek, nil},
		// A 32-bit int would wrap each index into the list's range.
		{`tags[4294967296] == nil && tags[4294967297] == nil && tags[-4294967295] == nil`, greek, nil},
		{`text[0] == "é"`, object{"text": "école"}, object{"text": "ecole"}},

		{`tags == ["alpha", "beta"]`, object{"tags": []any{"alpha", "beta"}}, object{"tags": []any{"alpha"}}},
		{`tags != "x" && tags > "z" && !(tags < "z")`, greek, nil},
		{`point == [1.0, 2.0]`, object{"point": []any{1, 2}}, object{"point": []any{1, 3}}},
		{`([tags, tags] -> Unique -> Len) == 1`, greek, nil},
		{`tags in [["a"], ["b"]]`, object{"tags": []any{"a"}}, object{"tags": []any{"c"}}},
		{`(grid -> Unique -> Len) == 1`, object{"grid": []any{[]any{"a"}, []any{"a"}}}, object{"grid": []any{[]any{"a"}, []any{"b"}}}},
		{`!(tags -> Contains(["a"])) && (tags -> Contains("a"))`, object{"tags": []any{"a"}}, object{"tags": []any{"b"}}},

		{`(at -> TypeOf) == "string" && at > "2020-01-01T00:00:00Z"`, object{"at": june}, object{"at": june.AddDate(-1, 0, 0)}},
		{`at in ["2020-06-01T00:00:00Z"]`, object{"at": june}, object{"at": june.AddDate(0, 1, 0)}},
		{`(uid -> TypeOf) == "string" && uid > "` + low + `"`, object{"uid": uuid.MustParse(high)}, object{"uid": uuid.MustParse(low)}},
		{`uid in ["` + high + `"]`, object{"uid": uuid.MustParse(high)}, object{"uid": uuid.MustParse(low)}},

		// The type has no map, so $self is the one map an invariant reads.
		{`($self -> TypeOf) == "map" && ($self -> Len) == 2`, object{"text": "x"}, object{}},

		// A literal is read as a property's enum or pattern reads it.
		{`text == 'abc'`, object{"text": "abc"}, object{"text": "abcx"}},
		{`text == "don\'t"`, object{"text": "don't"}, object{"text": `don\'t`}},
		{`text == 'don\'t'`, object{"text": "don't"}, object{"text": `don\'t`}},
		{`text == 'say "hi"'`, object{"text": `say "hi"`}, object{"text": "say hi"}},
		{`text == "a\tb"`, object{"text": "a\tb"}, object{"text": `a\tb`}},
		{`text == "\x41"`, object{"text": "A"}, object{"text": `\x41`}},
		{`text == "caf\u00e9"`, object{"text": "café"}, object{"text": "cafe"}},
		{`text == "\012"`, object{"text": "\x0012"}, object{"text": "\n"}},

		// A lambda over the empty list literal never binds its parameter.
		{`[] -> All |$x| { !$x && $x % 2 == 0 } && [] -> Map { $0 -> Upper } -> Len == 0 && ([] + tags)[0] -> Upper != "A"`, object{"tags": []any{"b"}}, object{"tags": []any{"a"}}},
	} {
		s := probe(t, "values", "Values", row.invariant)
		wantProbe(t, s, "Values", with(object{"id": "v"}, row.holds), true)
		if row.fails != nil {
			wantProbe(t, s, "Values", with(object{"id": "v"}, row.fails), false)
		}
	}
}

// The load makes no claim about an operand whose kind it does not know, and the evaluator answers for it.
func TestInvariant_AnOperandOfUnknownKindIsJudgedByItsValue(t *testing.T) {
	t.Parallel()
	props := object{
		"id": "v", "text": "north", "count": 7, "share": 4.0, "done": true,
		"tags": []any{"alpha", "beta"}, "counts": []any{1, 2},
	}
	for _, invariant := range []string{
		`(count -> Default(1.5)) % 2 == 1`,
		`(count -> Default(1.5)) > 0`,
		`(done ? { count : share }) % 2 == 1`,
		`([1, "a"][0]) % 2 == 1`,
		`[true, "a"][0]`,
		`tags[(tags -> Reduce(0) |$a, $b| { 0 }) - 0] == "alpha"`,
		`tags[-(tags -> Reduce(0) |$a, $b| { 0 })] == "alpha"`,
		`tags[(tags -> Reduce(0) |$a, $b| { 0 }) -> Abs] == "alpha"`,
		`tags[count % 2] == "beta"`,
		`(text -> Len) % 2 == 1`,
		`tags[(text -> Len) - 4] == "beta"`,
		`tags[share -> Compare(1.0)] == "beta"`,
		`(counts -> Sum) % 2 == 1`,
		`([] -> Sum) % 2 == 0`,
		`[] -> Sum == 0`,
		`share - 1.5 > 0`,
		`(-share) > -9.0`,
		`text >= "a"`,
		`text <= "z"`,
		// A list function over nil gives the empty list.
		`(nil -> Compact)[0] == nil`,
		`(nil -> Sort) -> TypeOf == "list"`,
		`([nil -> Unique, true][0] + [[1], 2][0]) -> Len == 1`,
		`((nil -> Reverse) + [1]) -> Len == 1`,
		`((nil -> Filter { true }) + counts) -> Len == 2`,
	} {
		wantProbe(t, probe(t, "values", "Values", invariant), "Values", props, true)
	}

	// Max yields the higher side, or the lower when the higher is absent.
	s := probe(t, "values", "Values", `(text -> Max(1)) -> Abs > 0 && !(text -> Max(done))`)
	wantProbe(t, s, "Values", object{"id": "v", "done": false}, true)
	wantOutcome(t, instance.NewValidator(s), "Values", object{"id": "v", "done": false, "text": "n"},
		`E_EVAL_ERROR $: invariant "probe": Abs takes a number, and its receiver is a string {type=Values, invariant=probe}`)
}

// A graph holds no record of a relation that is left out or empty, so an instance rebuilt from one reads alike.
func TestInvariant_ReadsARelationAsItsRecordsHoldIt(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		schema, typeName, invariant string
		holds                       []object
		fails                       object
	}{
		{"people", "Person", `BACKUP == nil && $BACKUP == nil && (SITE -> IsNil)`, []object{person}, with(person, object{"backup": to("c")})},
		{"people", "Person", `BACKUP == "c1" && $BACKUP == "c1"`, []object{with(person, object{"backup": to("c1")})}, person},
		{"people", "Person", `SITE == ["r", "1"]`, []object{with(person, object{"site": object{"_target_region": "r", "_target_number": "1"}})}, person},
		{
			"people", "Person", `CLIENTS != nil && $CLIENTS != nil && !(CLIENTS -> IsNil) && (CLIENTS -> Len) == 0`,
			[]object{person, with(person, object{"clients": []any{}})},
			with(person, object{"clients": []any{to("c")}}),
		},
		// The targets are a set, so the order a listing wrote them in is not read.
		{
			"people", "Person", `CLIENTS == ["Acme", "Acme Corp"]`,
			[]object{with(person, object{"clients": []any{to("Acme Corp"), to("Acme")}}), with(person, object{"clients": []any{to("Acme"), to("Acme Corp")}})},
			person,
		},
		{"documents", "Doc", `COVER == nil && $COVER == nil`, []object{{"id": "d"}}, object{"id": "d", "cover": []any{line("1")}}},
		{
			"documents", "Doc", `LINES != nil && $LINES != nil && !(LINES -> IsNil) && (LINES -> Len) == 0`,
			[]object{{"id": "d"}, {"id": "d", "lines": []any{}}},
			object{"id": "d", "lines": []any{line("1")}},
		},
	} {
		s := probe(t, row.schema, row.typeName, row.invariant)
		for _, props := range row.holds {
			wantProbe(t, s, row.typeName, props, true)
		}
		wantProbe(t, s, row.typeName, row.fails, false)
	}
}

// order decodes testdata/schemas/order.json, a conforming Order, with value in place of what stands at place, a
// dotted path of field names and indices.
func order(tb testing.TB, place string, value any) object {
	tb.Helper()
	var props object
	decodeJSON(tb, "testdata/schemas/order.json", &props)
	if place == "" {
		return props
	}
	var at any = props
	steps := strings.Split(place, ".")
	for _, step := range steps[:len(steps)-1] {
		if list, ok := at.([]any); ok {
			at = list[yammmtest.Must(strconv.Atoi(step))]
		} else {
			at = at.(object)[step]
		}
	}
	at.(object)[steps[len(steps)-1]] = value
	return props
}

// Each invariant holds on a conforming order. Where a row names a place, it fails with no evaluation error
// once value stands there.
func TestInvariant_WhatTheLoadAcceptsTheEvaluatorAnswers(t *testing.T) {
	t.Parallel()
	// Each invariant is loaded on one goroutine, and the detector multiplies each load.
	raceskip.Skip(t)
	for _, row := range []struct {
		invariant string
		place     string
		value     any
	}{
		{`name -> TrimPrefix("n") == "orth"`, "name", "x"},
		{`name -> Substring(1) == "orth"`, "name", "x"},
		{`name -> Substring(1, 3) == "or"`, "name", "x"},
		{`name -> Match(/n.*/) -> Len > 0`, "name", "x"},
		{`name -> Replace("n", "N") == "North"`, "name", "x"},
		{`name -> Split("r") -> Len == 2`, "name", "x"},
		{`name -> Compare("m") > 0`, "name", "a"},
		{`name -> Min("z") == "north"`, "name", "zz"},
		// A float divided by zero is ±Inf, and a divisor read from the data is no constant.
		{`(MAIN_LINE.qty / 0.0) > 0`, "main_line.0.qty", -1},
		{`(1.0 / 0) > MAIN_LINE.qty`, "", nil},
		{`tags -> All { $0 != "" }`, "tags", []any{""}},
		{`(name -> Max(nil)) -> Upper == "NORTH"`, "name", "x"},
		{`LINES -> All |$l| { $l.qty > 0 }`, "lines.0.qty", 0},
		{`LINES -> All { $0.qty > 0 }`, "lines.0.qty", 0},
		{`LINES[0].qty > 0`, "lines.0.qty", 0},
		{`MAIN_LINE.qty > 0`, "main_line.0.qty", 0},
		{`LINES -> First.qty > 0`, "lines.0.qty", 0},
		{`LINES -> Filter |$l| { $l.qty > 6 } -> All |$l| { $l.id != "" }`, "", nil},
		{`LINES -> Map |$l| { $l.qty } -> Sum > 11`, "lines.0.qty", 0},
		{`LINES -> Reduce(0) |$acc, $l| { $acc + $l.qty } > 11`, "lines.0.qty", 0},
		{`LINES -> All |$l| { $l.tags[0] != "" }`, "lines.0.tags", []any{""}},
		{`LINES -> All |$l| { $l.tags -> Len > 0 }`, "lines.0.tags", []any{}},
		{`LINES -> Map |$l| { $l.ITEM } -> All |$x| { $x.sku != "" }`, "lines.0.item.0.sku", ""},
		{`LINES -> All |$l| { $l.ITEM.sku != "" }`, "lines.0.item.0.sku", ""},
		{`MAIN_LINE.ITEM.sku == "s3"`, "", nil},
		{`$self.name -> Len > 0`, "name", ""},
		{`$self.tags[0] != ""`, "tags", []any{""}},
		{`name -> Then |$n| { $n -> Len > 0 }`, "name", ""},
		{`MAIN_LINE -> Then |$l| { $l.qty > 0 }`, "main_line.0.qty", 0},
		// Lest binds nothing, so its body reads the caller's scope.
		{`(note -> Lest { name -> Upper }) == "NORTH"`, "name", "x"},
		{`(note -> Lest { name }) == "north"`, "name", "x"},
		{`PLACED_BY != nil`, "", nil},
		{`CUSTOMERS -> Len > 1`, "customers", []any{to("c1")}},
		{`CUSTOMERS -> All |$c| { $c != nil }`, "", nil},
		{`PLACED_BY == "c1"`, "placed_by._target_id", "c9"},
		// A bare self reads the owner's members, and a parameter named self shadows it.
		{`self.name -> Len > 0`, "name", ""},
		{`self.LINES -> Len > 0`, "", nil},
		{`$name -> Len > 0`, "name", ""},
		{`$LINES -> Len > 0`, "", nil},
		{`$PLACED_BY != nil`, "", nil},
		{`$note == nil`, "note", "x"},
		{`LINES -> All |$l| { l != nil }`, "", nil},
		{`LINES -> All |$name| { name.qty > 0 }`, "lines.0.qty", 0},
		{`LINES -> All |$self| { $self.qty > 0 }`, "lines.0.qty", 0},
		{`(STAG -> Default(NTAG)).label -> Len > 0`, "", nil},
		{`STAG.tag -> Len > 0`, "", nil},
		{`NTAG.tag > 0`, "", nil},
		{`STAG.tag -> Upper == "T"`, "", nil},
		{`NTAG.tag -> Abs == 7`, "", nil},
		{`name[0] == "n"`, "name", "south"},
		{`LINES -> Map |$l| { $l.qty } -> Max == 7`, "lines.0.qty", 9},
		{`MAIN_LINE != nil`, "", nil},
		// A (one) composition is the single child, so Len counts its members: id, qty, tags and ITEM.
		{`MAIN_LINE -> Len == 4`, "main_line.0.tags", nil},
		{`LINES -> All |$l| { $l.ITEM != nil }`, "", nil},
		{`(3 -> Max(4)) == 4`, "", nil},
		{`(LINES -> Flatten) -> All |$l| { $l.qty > 0 }`, "lines.0.qty", 0},
		{`(name -> Then |$n| { nil }) == nil`, "", nil},
		{`(name -> Then |$n| { _ }) == nil`, "", nil},
		{`(name -> Then |$n| { nil }) == nil && name -> Len > 0`, "name", ""},
		{`([1] + [2]) -> First == 1`, "", nil},
		{`(tags + ["x"]) -> Len == 3`, "tags", []any{}},
		{`(tags + ["x"]) -> Last == "x"`, "", nil},
		{`("a" + "b") -> Len == 2`, "", nil},
		{`name -> Upper == "NORTH"`, "name", "south"},
		{`MAIN_LINE.qty -> Abs == 9`, "main_line.0.qty", 1},
		{`MAIN_LINE.qty -> Max(1) == 9`, "main_line.0.qty", 0},
		{`name -> Compare("a") > 0`, "name", ""},
		{`tags -> Join(",") == "alpha,beta"`, "tags", []any{"x"}},
		{`LINES -> Map |$l| { $l.qty } -> Sum == 12`, "lines.0.qty", 0},
		{`name -> Len == 5`, "name", ""},
		// Branches of two kinds give a value of no known kind, which loads.
		{`(name != "" ? { name : MAIN_LINE.qty }) -> Upper == "NORTH"`, "name", "south"},
		// Two members of one slot differ by key, so an instance is compared with itself.
		{`LINES[0] == LINES[0]`, "", nil},
		{`MAIN_LINE == MAIN_LINE`, "", nil},
		{`LINES[0] != LINES[1]`, "", nil},
		{`!(LINES[0] == LINES[1])`, "", nil},
		{`[LINES[0], LINES[0]] -> Unique -> Len == 1`, "", nil},
		{`[LINES[0], LINES[1]] -> Unique -> Len == 2`, "", nil},
		{`LINES -> Contains(LINES[0])`, "", nil},
		{`!([LINES[0]] -> Contains(LINES[1]))`, "", nil},
		{`LINES[0] in LINES`, "", nil},
		{`!(MAIN_LINE in LINES)`, "", nil},
		{`[1, 1.0, 2] -> Unique -> Len == 2`, "", nil},
		// An association reads as its target's primary key, and a composite key as a list.
		{`PLACED_BY + "!" == "c1!"`, "placed_by._target_id", "c9"},
		{`REGION -> Len == 2`, "", nil},
		{`REGION[0] == "r1"`, "", nil},
		{`REGION -> Default(["a", "b"]) -> Len == 2`, "", nil},
		{`(tags -> Default(nil)) -> Len == 2`, "tags", []any{"a"}},
		{`(LINES -> Default(nil)) -> Len == 2`, "", nil},
		{`(MAIN_LINE -> Default(nil)) != nil`, "", nil},
		{`(LINES -> Default([])) -> Len == 2`, "", nil},
		{`(CUSTOMERS -> Default([])) -> Len == 2`, "", nil},
		{`(note -> Coalesce("x")) -> Upper == "X"`, "note", "y"},
		{`(name -> Coalesce(nil, "x")) -> Upper == "NORTH"`, "name", "x"},
		{`(extras -> Coalesce([]) -> Len) == 0`, "extras", []any{"a"}},
		{`(note -> Lest { "x" }) -> Upper == "X"`, "note", "y"},
		{`(MAIN_LINE -> Then |$l| { $l.qty }) -> Abs > 0`, "main_line.0.qty", 0},
		{`(MAIN_LINE -> Then |$l| { $l.ITEM }).sku == "s3"`, "main_line.0.item", []any{object{"id": "i", "sku": "x"}}},
		// Two instances join to a union, whose members are those every alternative declares.
		{`(ALT -> Default(OTHER)).at == "t1"`, "alt.0.at", "x"},
		{`(ALT -> Default(OTHER)).label == "L"`, "alt.0.label", "x"},
		{`(ALT -> Default(OTHER)).id == "a1"`, "alt.0.id", "x"},
		{`(OTHER -> Default(ALT)).at == "t1"`, "alt.0.at", "x"},
		{`(OTHER -> Lest { ALT }).label == "L"`, "alt.0.label", "x"},
		{`(OTHER -> Coalesce(nil, ALT)).id == "a1"`, "alt.0.id", "x"},
		{`(MAIN_LINE -> Default(MAIN_LINE.ITEM)).id == "m1"`, "main_line.0.id", "x"},
		{`(f1 ? { MAIN_LINE : MAIN_LINE.ITEM }).id == "m1"`, "f1", false},
		{`[MAIN_LINE, MAIN_LINE.ITEM] -> All |$x| { $x.id -> Len < 5 }`, "main_line.0.id", "longer"},
		{`(f1 ? { nil : name }) -> Default("x") -> Upper == "X"`, "f1", false},
		{`(name -> Len) -> Abs == 5`, "name", "x"},
		{`(name -> Upper) -> Len == 5`, "name", "x"},
		{`(name -> StartsWith("n")) == true`, "name", "x"},
		{`(tags -> Count |$t| { true }) -> Abs == 2`, "tags", []any{"a"}},
		{`(name -> TypeOf) -> Upper == "STRING"`, "name", nil},
		{`(MAIN_LINE.qty -> Compare(1)) -> Abs == 1`, "main_line.0.qty", 1},
		{`(name -> Substring(1)) -> Upper == "ORTH"`, "name", "x"},
		{`(name -> Min("z")) -> Upper == "NORTH"`, "name", "zz"},
		{`(name -> Min(1)) == 1`, "name", nil},
		// Min and Max with an argument can yield either side, so the stage after them loads.
		{`(name -> Min(MAIN_LINE.qty)) -> Abs == 9`, "main_line.0.qty", 1},
		{`(name -> Max(1)) -> Upper == "NORTH"`, "name", "x"},
		{`(name -> Coalesce(nil)) -> Upper == "NORTH"`, "name", "x"},
		{`(name -> Default(nil)) -> Upper == "NORTH"`, "name", "x"},
		{`tags -> Contains(nil) == false`, "", nil},
		{`(tags -> Join(",")) -> Len == 10`, "tags", []any{"a"}},
		{`!(1 in nil)`, "", nil},
		{`REGION -> Compare("a") > 0`, "", nil},
		{`matrix -> Compare("a") > 0`, "", nil},
		{`(matrix -> Sort -> First -> First) == 1`, "", nil},
		{`([[2], [1]] -> Sort) == [[1], [2]]`, "", nil},
		{`(matrix -> Min -> Len) == 2`, "", nil},
		{`matrix < [[9]]`, "", nil},
		{`tags[MAIN_LINE.qty - 9] == "alpha"`, "main_line.0.qty", 10},
		{`tags[MAIN_LINE.qty -> Abs -> Min(1)] == "beta"`, "main_line.0.qty", 0},
		{`(MAIN_LINE.qty / 2) % 2 == 0`, "main_line.0.qty", 6},
		{`(MAIN_LINE.qty -> Floor) % 2 == 1`, "main_line.0.qty", 6},
		{`name -> Substring(name -> Len - 2) == "th"`, "name", "south-west"},
		{`tags[tags -> Len - 1] == "beta"`, "tags", []any{"a", "b", "c"}},
		{`tags[name -> Compare("z") + 1] == "alpha"`, "name", "zz"},
		{`(LINES -> Map |$l| { $l.qty } -> Sum) % 5 == 2`, "lines.0.qty", 6},
		{`(vec[2] -> TypeOf) == "float"`, "", nil},
		{`(vec -> Sum -> TypeOf) == "float"`, "", nil},
		{`(vec[2] -> Floor -> TypeOf) == "float"`, "", nil},
		{`(MAIN_LINE.qty -> TypeOf) == "integer"`, "", nil},
		{`((MAIN_LINE.qty * 1.0) -> TypeOf) == "float"`, "", nil},
		{`((MAIN_LINE.qty + MAIN_LINE.qty) -> TypeOf) == "integer"`, "", nil},
		// The least int64 is one literal.
		{`MAIN_LINE.qty > -9223372036854775808`, "", nil},
		{`MAIN_LINE.qty - -1 == 10`, "main_line.0.qty", 1},
		{`(-1.5 -> TypeOf) == "float"`, "", nil},
		{`-(MAIN_LINE.qty) == -9`, "main_line.0.qty", 1},
		{`name -> Len == 5 && name -> Upper -> Lower == "north"`, "name", "x"},
		{`LINES -> Reduce(0) |$acc| { $acc + $1.qty } == 12`, "lines.0.qty", 0},
		{`LINES -> Reduce(0) { $0 + $1.qty } == 12`, "lines.0.qty", 0},
		{`name =~ /^n/ && name !~ /^s/`, "name", "south"},
		{`name =~ /rt/`, "name", "south"},
		{`nil < name`, "", nil},
		{`(nil -> Compare(name)) == -1`, "", nil},
		{`(nil -> Sum) == 0 && (nil -> Len) == 0 && (nil -> Sort -> Len) == 0`, "", nil},
		{`(nil -> Join(",")) == "" && (nil -> Min(name)) == nil && (nil -> Reduce(7) |$a, $b| { $a }) == 7`, "", nil},
		{`(LINES + LINES) -> First.qty > 0`, "lines.0.qty", 0},
		{`(matrix + [[9]]) -> First -> Sum > 0`, "", nil},
		{`(vec -> Sum) > 0.0`, "", nil},
		{`vec -> All |$x| { $x > 0.0 }`, "", nil},
		{`matrix -> Flatten -> Len == 3`, "", nil},
		{`matrix -> Flatten -> Sum == 6`, "", nil},
	} {
		t.Run(row.invariant, func(t *testing.T) {
			t.Parallel()
			s := probe(t, "order", "Order", row.invariant)
			wantProbe(t, s, "Order", order(t, "", nil), true)
			if row.place != "" {
				wantProbe(t, s, "Order", order(t, row.place, row.value), false)
			}
		})
	}
}

// The load types a read of MAIN_LINE and cannot type the same value as a Reduce yields it, so one spelling is
// judged by each.
func TestInvariant_TheLoadAndTheEvaluatorReadARelationsNameByOneRule(t *testing.T) {
	t.Parallel()
	for receiver, spellings := range map[string]map[string]bool{
		"MAIN_LINE": {"ITEM": true, "item": false, "Item": false, "iTEM": false, "ItEm": false},
		"$self":     {"PLACED_BY": true, "placed_by": false, "Placed_By": false, "pLACED_BY": false},
	} {
		for spelling, want := range spellings {
			typed := probeText(t, "order", "Order", receiver+"."+spelling+" != nil")
			_, err := schema.LoadString(t.Context(), typed, "s.yammm")
			if want {
				require.NoError(t, err, spelling)
			} else {
				require.ErrorIs(t, err, schema.E_INVALID_NAME, spelling)
			}
			untyped := probe(t, "order", "Order", "(["+receiver+"] -> Reduce(nil) |$a, $x| { $x })."+spelling+" != nil")
			wantProbe(t, untyped, "Order", order(t, "", nil), want)
		}
	}
}

// Allocations stand in for time, because they are deterministic. A child's scope is built once, so each equal
// step of depth costs the same, where rebuilding it for each ancestor would cost more at each step.
func TestInvariant_AComposedTreesEvaluationIsLinearInItsDepth(t *testing.T) {
	const step = 6
	s := loadText(t, `schema "chain"

part type Link {
	n Integer
	*-> NEXT (_) Link
	! "ordered" NEXT == nil || NEXT.n > n
}

type Chain {
	id String primary
	*-> NEXT (_) Link
	! "ordered" NEXT.n == 0
}
`)
	v := instance.NewValidator(s)
	allocs := func(depth int) float64 {
		props := object{}
		for n := depth - 1; n >= 0; n-- {
			props = object{"next": []any{with(props, object{"n": n})}}
		}
		props["id"] = "c"
		wantOutcome(t, v, "Chain", props)
		return testing.AllocsPerRun(20, func() {
			_, _ = v.ValidateOne(t.Context(), "Chain", instance.RawInstance{Properties: props})
		})
	}
	one, two, three := allocs(step), allocs(2*step), allocs(3*step)
	require.Greater(t, two, one)
	assert.InEpsilon(t, two-one, three-two, 0.15, "%v, %v and %v allocations", one, two, three)
}
