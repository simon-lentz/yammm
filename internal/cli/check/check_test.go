package check_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/cli/clitest"
)

func TestCheck_RefusesWhatTheSchemaRefuses(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		data string
		want []string
	}{
		"a missing required property": {`{"Person": [{"id": "x"}]}`, []string{"E_MISSING_REQUIRED"}},
		// encoding/json would read both keys as U+FFFD and report a repeated key.
		"two keys that are not valid UTF-8": {
			"{\"Person\":[{\"id\":\"\xff\",\"name\":\"A\"},{\"id\":\"\xfe\",\"name\":\"B\"}]}", []string{"E_DATA_PARSE", "E_DATA_PARSE"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := clitest.Run(t, "--json", "check", "../testdata/valid.yammm", clitest.WriteFile(t, "data.json", c.data))
			assert.Equal(t, cli.ExitValidation, r.Code)
			assert.Equal(t, c.want, clitest.Codes(r.Issues(t)), r.Stderr)
		})
	}
}

// An instance refused for a text fault keeps its key: a referrer to it draws no missing-target issue, and
// another instance with its key is a duplicate.
func TestCheck_ATextFaultRefusesAnInstanceTheDocumentStillStates(t *testing.T) {
	t.Parallel()
	const referrer = `{"id":"a","name":"A","manager":{"_target_id":"m"}}`
	for name, c := range map[string]struct {
		persons []string
		want    []string
	}{
		"a referrer's target": {
			[]string{referrer, "{\"id\":\"m\",\"name\":\"M\xff\",\"manager\":{\"_target_id\":\"m\"}}"}, []string{"E_DATA_PARSE"},
		},
		"a key stated twice": {
			[]string{`{"id":"a","name":"A","manager":{"_target_id":"a"}}`, "{\"id\":\"a\",\"name\":\"B\xff\",\"manager\":{\"_target_id\":\"a\"}}"},
			[]string{"E_DATA_PARSE", "E_DUPLICATE_PK"},
		},
		"a faulted name alone": {
			[]string{referrer, "{\"id\":\"m\",\"name\":\"M\",\"n\xff\":1,\"manager\":{\"_target_id\":\"m\"}}"}, []string{"E_DATA_PARSE"},
		},
		// A refused instance is not in the graph, so the edges it states are not judged.
		"a faulted name's instance and its edge": {
			[]string{referrer, "{\"id\":\"m\",\"name\":\"M\",\"n\xff\":1,\"manager\":{\"_target_id\":\"nobody\"}}"}, []string{"E_DATA_PARSE"},
		},
		// The validator does not judge an instance refused for its text.
		"a faulted string where an association's object belongs": {
			[]string{referrer, "{\"id\":\"m\",\"name\":\"M\",\"manager\":\"\xff\"}"}, []string{"E_DATA_PARSE"},
		},
		"a faulted name the schema requires": {
			[]string{referrer, "{\"id\":\"m\",\"n\xffame\":\"M\",\"manager\":{\"_target_id\":\"m\"}}"}, []string{"E_DATA_PARSE"},
		},
		"a faulted string in a list at a string property": {
			[]string{referrer, "{\"id\":\"m\",\"name\":[\"\xff\"],\"manager\":{\"_target_id\":\"m\"}}"}, []string{"E_DATA_PARSE"},
		},
		"a validator's refusal and its edge": {
			[]string{referrer, `{"id":"m","manager":{"_target_id":"nobody"}}`}, []string{"E_MISSING_REQUIRED"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			data := `{"Person":[` + strings.Join(c.persons, ",") + `]}`
			r := clitest.Run(t, "--json", "check", "../testdata/managers.yammm", clitest.WriteFile(t, "data.json", data))
			assert.Equal(t, cli.ExitValidation, r.Code)
			assert.ElementsMatch(t, c.want, clitest.Codes(r.Issues(t)), r.Stderr)
		})
	}
}

// The validator's instance index counts a batch the command builds, so the path alone names the element.
func TestCheck_WritesNoInstanceIndex(t *testing.T) {
	t.Parallel()
	r := clitest.Run(t, "--json", "check", "../testdata/valid.yammm",
		clitest.WriteFile(t, "data.json", "{\"Person\":[{\"id\":\"a\",\"name\":\"\xff\"},{\"id\":\"b\"}]}"))
	assert.Equal(t, cli.ExitValidation, r.Code)
	issues := r.Issues(t)
	require.Equal(t, []string{"E_DATA_PARSE", "E_MISSING_REQUIRED"}, clitest.Codes(issues))
	assert.Equal(t, "$.Person[1]", issues[1].Path)
	for _, i := range issues {
		for _, d := range i.Details {
			assert.NotEqual(t, "instance_index", d.Key, i.Code)
		}
	}
}

func TestCheckHelp_StatesWhatItResolves(t *testing.T) {
	t.Parallel()
	r := clitest.Run(t, "check", "--help")
	require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
	// The help wraps its lines.
	help := strings.Join(strings.Fields(r.Stdout), " ")
	for _, want := range []string{
		"check <schema.yammm> <data-file> [data-file...]",
		"every required association's target",
		"Several data files are one document, as snapshot save reads them.",
		"A missing target of an optional association is not reported.",
		`such as {"Person": [{"id": "p1"}]}`,
	} {
		assert.Contains(t, help, want)
	}
}

func TestCheck_ReportsOnlyARequiredAssociationsMissingTarget(t *testing.T) {
	t.Parallel()
	schemaPath := clitest.WriteFile(t, "s.yammm", `schema "s"

type Company {
    cid String primary
}

type Person {
    id String primary
    --> EMPLOYER (_:one) Company
    --> OWNER (one) Company
}
`)
	for name, c := range map[string]struct {
		person string
		code   int
		want   []string
	}{
		"an optional one": {`{"id": "p", "employer": {"_target_cid": "nope"}, "owner": {"_target_cid": "c"}}`, cli.ExitOK, []string{}},
		"a required one": {
			`{"id": "p", "employer": {"_target_cid": "c"}, "owner": {"_target_cid": "nope"}}`, cli.ExitValidation, []string{"E_UNRESOLVED_REQUIRED"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			data := clitest.WriteFile(t, "data.json", `{"Company": [{"cid": "c"}], "Person": [`+c.person+`]}`)
			r := clitest.Run(t, "--json", "check", schemaPath, data)
			assert.Equal(t, c.code, r.Code)
			assert.Equal(t, c.want, clitest.Codes(r.Issues(t)), r.Stderr)
		})
	}
}
