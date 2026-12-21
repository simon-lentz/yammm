package instance_test

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/diagnostic"
	"github.com/simon-lentz/yammm/immutable"
	"github.com/simon-lentz/yammm/instance"
	"github.com/simon-lentz/yammm/internal/diagnostictest"
	"github.com/simon-lentz/yammm/internal/value"
)

// Whether a required association is present is graph.Graph.Check's to judge.
func TestValidateOne_AnAssociationTakesTheShapeOfItsMultiplicity(t *testing.T) {
	t.Parallel()
	v := instance.NewValidator(loadSchema(t, "people"))
	for _, c := range []struct {
		relation, field string
		many            bool
	}{
		{"BACKUP", "backup", false},
		{"LEAD", "lead", false},
		{"CLIENTS", "clients", true},
		{"PARTNERS", "partners", true},
	} {
		t.Run(c.relation, func(t *testing.T) {
			t.Parallel()
			accept := func(input any, want []string) {
				t.Helper()
				inst, issues := outcome(t, v, "Person", object{"id": "p", c.field: input})
				require.Empty(t, issues)
				assert.Equal(t, want, targetsOf(inst, c.relation))
			}
			refuse := func(input any, expected, got string) {
				t.Helper()
				wantOutcome(t, v, "Person", object{"id": "p", c.field: input},
					"E_EDGE_SHAPE_MISMATCH $."+c.field+": edge "+c.relation+": expected "+expected+", got "+got+
						" {expected="+expected+", got="+got+", relation="+c.relation+", json_field="+c.field+"}")
			}
			inst, issues := outcome(t, v, "Person", object{"id": "p"})
			require.Empty(t, issues)
			assert.Nil(t, targetsOf(inst, c.relation))
			accept(nil, nil)
			if c.many {
				accept([]any{}, []string{})
				accept([]any{to("c1")}, []string{`["c1"]`})
				accept([]any{to("c3"), to("c1"), to("c2")}, []string{`["c3"]`, `["c1"]`, `["c2"]`})
				refuse(to("c1"), "array", "object")
			} else {
				accept(to("c1"), []string{`["c1"]`})
				refuse([]any{to("c1")}, "object", "array")
				refuse([]any{to("c1"), to("c2")}, "object", "array")
			}
		})
	}
}

func TestValidateOne_AnEdgeObjectHoldsItsTargetsKey(t *testing.T) {
	t.Parallel()
	v := instance.NewValidator(loadSchema(t, "people"))
	for name, c := range map[string]struct {
		field string
		edge  object
		want  []string
	}{
		"no field of a one-property key": {"lead", object{}, []string{
			"E_MISSING_FK_TARGET $.lead: missing FK field(s): _target_id {relation=LEAD, expected=_target_id}",
		}},
		"no field of a two-property key": {"site", object{}, []string{
			"E_MISSING_FK_TARGET $.site: missing FK field(s): _target_region, _target_number {relation=SITE, expected=_target_region, _target_number}",
		}},
		"one field of two": {"site", object{"_target_region": "us"}, []string{
			"E_PARTIAL_COMPOSITE_FK $.site: incomplete composite FK: missing _target_number {relation=SITE, expected=_target_region, _target_number, got=_target_region}",
		}},
		// A null names the kind under the key's alias.
		"a null field": {"lead", object{"_target_id": nil}, []string{
			`E_TYPE_MISMATCH $.lead._target_id: FK field "_target_id": expected string, got null {relation=LEAD, field=_target_id, expected=string, got=null}`,
		}},
		"a field of another kind": {"lead", object{"_target_id": int64(999)}, []string{
			`E_TYPE_MISMATCH $.lead._target_id: FK field "_target_id": expected string, got int64 {relation=LEAD, field=_target_id}`,
		}},
		"a null field beside a sound one": {"site", object{"_target_region": nil, "_target_number": "1"}, []string{
			`E_TYPE_MISMATCH $.site._target_region: FK field "_target_region": expected string, got null {relation=SITE, field=_target_region, expected=string, got=null}`,
		}},
		// A refused field is present, so only the other is missing.
		"a null field beside a missing one": {"site", object{"_target_region": nil}, []string{
			"E_PARTIAL_COMPOSITE_FK $.site: incomplete composite FK: missing _target_number {relation=SITE, expected=_target_region, _target_number, got=_target_region}",
			`E_TYPE_MISMATCH $.site._target_region: FK field "_target_region": expected string, got null {relation=SITE, field=_target_region, expected=string, got=null}`,
		}},
		"a refused field beside a missing one": {"site", object{"_target_region": 5}, []string{
			"E_PARTIAL_COMPOSITE_FK $.site: incomplete composite FK: missing _target_number {relation=SITE, expected=_target_region, _target_number, got=_target_region}",
			`E_TYPE_MISMATCH $.site._target_region: FK field "_target_region": expected string, got int {relation=SITE, field=_target_region}`,
		}},
		"two refused fields": {"site", object{"_target_region": nil, "_target_number": 5}, []string{
			`E_TYPE_MISMATCH $.site._target_number: FK field "_target_number": expected string, got int {relation=SITE, field=_target_number}`,
			`E_TYPE_MISMATCH $.site._target_region: FK field "_target_region": expected string, got null {relation=SITE, field=_target_region, expected=string, got=null}`,
		}},
		"a field in another case": {"lead", object{"_Target_ID": "c1"}, []string{
			"E_MISSING_FK_TARGET $.lead: missing FK field(s): _target_id {relation=LEAD, expected=_target_id}",
			`E_UNKNOWN_EDGE_FIELD $.lead._Target_ID: unknown field in edge object: "_Target_ID" {relation=LEAD, field=_Target_ID}`,
		}},
		"a misspelled field": {"lead", object{"_target_di": "c1"}, []string{
			"E_MISSING_FK_TARGET $.lead: missing FK field(s): _target_id {relation=LEAD, expected=_target_id}",
			`E_UNKNOWN_EDGE_FIELD $.lead._target_di: unknown field in edge object: "_target_di" {relation=LEAD, field=_target_di}`,
		}},
		"a field the target's key has not": {"lead", object{"_target_id": "c1", "_target_bogus": "z"}, []string{
			`E_UNKNOWN_EDGE_FIELD $.lead._target_bogus: unknown field in edge object: "_target_bogus" {relation=LEAD, field=_target_bogus}`,
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			wantOutcome(t, v, "Person", object{"id": "p", c.field: c.edge}, c.want...)
		})
	}

	inst, issues := outcome(t, v, "Person", object{"id": "p", "site": object{"_target_number": "7", "_target_region": "us"}})
	require.Empty(t, issues)
	assert.Equal(t, []string{`["us","7"]`}, targetsOf(inst, "SITE"), "the key is in the order of the target's declaration")
}

func TestValidateOne_AnEdgeObjectHoldsItsProperties(t *testing.T) {
	t.Parallel()
	v := instance.NewValidator(loadSchema(t, "people"))
	job := func(over object) object {
		return object{"id": "p", "employer": with(object{"_target_id": "c1", "role": "dev"}, over)}
	}
	const missingRole = `E_MISSING_REQUIRED $.employer: missing required edge property "role" {relation=EMPLOYER, property=role}`

	inst, issues := outcome(t, v, "Person", job(object{"grade": int8(3), "note": nil}))
	require.Empty(t, issues)
	edge, _ := inst.Edge("EMPLOYER")
	targets := slices.Collect(edge.Targets())
	require.Len(t, targets, 1)
	assert.Equal(t, object{"role": "dev", "grade": int64(3)}, targets[0].Properties().Clone(), "a null property is left out")

	wantOutcome(t, v, "Person", object{"id": "p", "employer": to("c1")}, missingRole)
	wantOutcome(t, v, "Person", job(object{"role": nil}), missingRole)
	// A refused value is present, so it is not missing too.
	wantOutcome(t, v, "Person", job(object{"role": 42}),
		`E_TYPE_MISMATCH $.employer.role: edge property "role": expected string, got int {relation=EMPLOYER, property=role}`)
	wantOutcome(t, v, "Person", job(object{"grade": 6}),
		`E_CONSTRAINT_FAIL $.employer.grade: edge property "grade": integer 6 exceeds maximum 5 {relation=EMPLOYER, property=grade}`)
	wantOutcome(t, v, "Person", object{"id": "p", "employer": object{"_target_id": "c1", "Role": "dev"}},
		missingRole,
		`E_UNKNOWN_EDGE_FIELD $.employer.Role: unknown field in edge object: "Role" {relation=EMPLOYER, field=Role}`)
}

// The issue kept under a limit is the first in the fields' sorted order on every run.
func TestValidateOne_UnknownEdgeFieldsAreReportedInSortedOrder(t *testing.T) {
	t.Parallel()
	s := loadSchema(t, "people")
	all, one := instance.NewValidator(s), instance.NewValidator(s, instance.WithIssueLimit(1))
	lead := object{"_target_id": "c1"}
	var want []string
	for _, name := range []string{"aa", "bb", "yy", "zz"} {
		lead[name] = 1
		want = append(want, `E_UNKNOWN_EDGE_FIELD $.lead.`+name+`: unknown field in edge object: "`+name+`" {relation=LEAD, field=`+name+`}`)
	}
	for range 20 {
		wantOutcome(t, all, "Person", object{"id": "p", "lead": lead}, want...)
		wantOutcome(t, one, "Person", object{"id": "p", "lead": lead}, want[0])
	}
}

const (
	assetUpper = "6BA7B810-9DAD-11D1-80B4-00C04FD430C8"
	assetLower = "6ba7b810-9dad-11d1-80b4-00c04fd430c8"
	otherAsset = "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11"
)

// Two listings of one target may state other edge properties, so a repeat is refused, once each.
func TestValidateOne_ARepeatedTargetIsRefused(t *testing.T) {
	t.Parallel()
	v := instance.NewValidator(loadSchema(t, "people"))
	repeat := func(first, at string) string {
		const key = `["` + assetLower + `"]`
		return "E_DUPLICATE_EDGE $.assets[" + at + "]: edge ASSETS: target key " + diagnostic.CutValue(key) + " listed at indices " + first + " and " + at +
			" {relation=ASSETS, json_field=assets, target_pk=" + key + "}"
	}
	mismatch := func(at string) string {
		return "E_TYPE_MISMATCH $.assets[" + at + `].since: edge property "since": expected string, got int {relation=ASSETS, property=since}`
	}
	refused := object{"_target_id": assetUpper, "since": 2020}
	for name, c := range map[string]struct {
		assets []any
		want   []string
	}{
		"listed twice alike":                      {[]any{to(assetLower), to(otherAsset), to(assetLower)}, []string{repeat("0", "2")}},
		"listed twice with other edge properties": {[]any{object{"_target_id": assetLower, "since": "2020"}, object{"_target_id": assetLower, "since": "2021"}}, []string{repeat("0", "1")}},
		"two spellings of one UUID":               {[]any{to(assetUpper), to(assetLower)}, []string{repeat("0", "1")}},
		"listed three times":                      {[]any{to(assetLower), to(assetLower), to(assetUpper)}, []string{repeat("0", "1"), repeat("0", "2")}},
		// A refused listing is compared with no other, and the two around it still are.
		"refused, then sound":      {[]any{refused, to(assetLower)}, []string{mismatch("0")}},
		"sound, then refused":      {[]any{to(assetLower), refused}, []string{mismatch("1")}},
		"refused between a repeat": {[]any{to(assetLower), refused, to(assetLower)}, []string{mismatch("1"), repeat("0", "2")}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			wantOutcome(t, v, "Person", object{"id": "p", "assets": c.assets}, c.want...)
		})
	}

	inst, issues := outcome(t, v, "Person", object{"id": "p", "assets": []any{to(otherAsset), to(assetUpper)}})
	require.Empty(t, issues)
	assert.Equal(t, []string{`["` + otherAsset + `"]`, `["` + assetLower + `"]`}, targetsOf(inst, "ASSETS"))
}

// A consumer reads the two shapes from the details and parses no message.
func TestValidateOne_AShapeMismatchNamesTheShapeItGot(t *testing.T) {
	t.Parallel()
	type (
		text  string
		flag  bool
		count int32
		ratio float32
	)
	v := instance.NewValidator(loadSchema(t, "people"))
	for _, c := range []struct {
		input any
		want  string
	}{
		{"x", "string"},
		{text("x"), "string"},
		{true, "boolean"},
		{flag(true), "boolean"},
		{42, "number"},
		{uint8(42), "number"},
		{1.5, "number"},
		{count(42), "number"},
		{ratio(1.5), "number"},
		{json.Number("42"), "number"},
		{json.Number("+5"), "json.Number"},
		{json.Number(""), "json.Number"},
		{[]string{"x"}, "array"},
		{immutable.WrapSlice([]any{"x"}), "array"},
		{map[int]any{1: "c"}, "map[int]interface {}"},
		{time.Time{}, "time.Time"},
		{new(any), "*interface {}"},
	} {
		wantOutcome(t, v, "Person", object{"id": "p", "lead": c.input},
			"E_EDGE_SHAPE_MISMATCH $.lead: edge LEAD: expected object, got "+c.want+" {expected=object, got="+c.want+", relation=LEAD, json_field=lead}")
	}
	for _, c := range []struct {
		input any
		want  string
	}{
		{map[text]string{"a": "b"}, "object"},
		{immutable.WrapProperties(to("c1")), "object"},
		{[2]any{}, "[2]interface {}"},
	} {
		wantOutcome(t, v, "Person", object{"id": "p", "clients": c.input},
			"E_EDGE_SHAPE_MISMATCH $.clients: edge CLIENTS: expected array, got "+c.want+" {expected=array, got="+c.want+", relation=CLIENTS, json_field=clients}")
	}
	wantOutcome(t, v, "Person", object{"id": "p", "clients": []any{to("c1"), "c2", nil}},
		"E_EDGE_SHAPE_MISMATCH $.clients[1]: expected object for edge target, got string {expected=object, got=string, relation=CLIENTS, json_field=clients}",
		"E_EDGE_SHAPE_MISMATCH $.clients[2]: expected object for edge target, got null {expected=object, got=null, relation=CLIENTS, json_field=clients}")
}

func TestValidateOne_AnEdgeReadsEveryContainerOfObjects(t *testing.T) {
	t.Parallel()
	type name string
	v := instance.NewValidator(loadSchema(t, "people"))
	for _, lead := range []any{
		to("c1"),
		map[string]string{"_target_id": "c1"},
		map[name]any{"_target_id": "c1"},
		immutable.WrapProperties(to("c1")),
	} {
		inst, issues := outcome(t, v, "Person", object{"id": "p", "lead": lead})
		require.Empty(t, issues, "%T", lead)
		assert.Equal(t, []string{`["c1"]`}, targetsOf(inst, "LEAD"), "%T", lead)
	}
	for _, clients := range []any{
		[]any{to("c1"), to("c2")},
		[]object{to("c1"), to("c2")},
		immutable.WrapSlice([]any{to("c1"), to("c2")}),
	} {
		inst, issues := outcome(t, v, "Person", object{"id": "p", "clients": clients})
		require.Empty(t, issues, "%T", clients)
		assert.Equal(t, []string{`["c1"]`, `["c2"]`}, targetsOf(inst, "CLIENTS"), "%T", clients)
	}
	// An unknown field is refused by its name, and its value is never read.
	unread := object{"_target_id": "c1", "junk": map[int]any{0: []any{"x"}}}
	for _, lead := range []any{unread, immutable.WrapProperties(unread)} {
		wantOutcome(t, v, "Person", object{"id": "p", "lead": lead},
			`E_UNKNOWN_EDGE_FIELD $.lead.junk: unknown field in edge object: "junk" {relation=LEAD, field=junk}`)
	}
}

func TestValidateOne_AResolvedTargetKeyIsNotJudged(t *testing.T) {
	t.Parallel()
	v := instance.NewValidator(loadSchema(t, "people"))
	asset := func(since any) object {
		return object{"id": "p", "assets": []any{object{"_target_id": value.Resolved{Value: "no uuid"}, "since": since}}}
	}
	inst, issues := outcome(t, v, "Person", asset("2020"))
	require.Empty(t, issues)
	assert.Equal(t, []string{`["no uuid"]`}, targetsOf(inst, "ASSETS"))
	wantOutcome(t, v, "Person", asset(5),
		`E_TYPE_MISMATCH $.assets[0].since: edge property "since": expected string, got int {relation=ASSETS, property=since}`)
}

// A relation's target is the type its declaring schema names. The entry knows no alias for base, and declares
// a Region of its own under another key.
func TestValidateOne_AnEdgesTargetIsResolvedWhereItIsDeclared(t *testing.T) {
	t.Parallel()
	v := instance.NewValidator(loadGeo(t))

	inst, issues := outcome(t, v, "common.Region", object{"id": "r", "name": "n", "in_basin": to("b")})
	require.Empty(t, issues)
	assert.Equal(t, []string{`["b"]`}, targetsOf(inst, "IN_BASIN"))

	for typeName, props := range map[string]object{"City": {"code": "c"}, "common.Box": {"id": "b"}} {
		inst, issues := outcome(t, v, typeName, with(props, object{"in_region": to("r")}))
		require.Empty(t, issues)
		assert.Equal(t, []string{`["r"]`}, targetsOf(inst, "IN_REGION"), typeName)
		_, err := v.ValidateOne(t.Context(), typeName, instance.RawInstance{Properties: with(props, object{"in_region": object{"_target_code": "r"}})})
		require.ErrorIs(t, err, instance.E_MISSING_FK_TARGET, typeName)
		assert.Equal(t, 2, diagnostictest.Failures(t, err).Len(), typeName)
	}
}
