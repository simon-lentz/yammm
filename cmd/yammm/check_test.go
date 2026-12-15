package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/cli"
)

func TestCheck_InvalidData_ExitCode(t *testing.T) {
	t.Parallel()

	// The required name is missing.
	tmpDir := t.TempDir()
	dataPath := filepath.Join(tmpDir, "bad.json")
	require.NoError(t, os.WriteFile(dataPath, []byte(`{"Person": [{"id": "x"}]}`), 0o600))

	code := executeCmd(t, "check", "testdata/valid.yammm", dataPath)
	assert.Equal(t, cli.ExitValidation, code)
}

// encoding/json would read both keys as U+FFFD and report a repeated key.
func TestCheck_AKeyThatIsNotItsTextIsRefusedNotRepeated(t *testing.T) {
	dir := t.TempDir()
	schemaPath := filepath.Join(dir, "u.yammm")
	dataPath := filepath.Join(dir, "k.json")
	require.NoError(t, os.WriteFile(schemaPath, []byte("schema \"u\"\n\ntype T {\n\tid String primary\n}\n"), 0o600))
	require.NoError(t, os.WriteFile(dataPath, []byte("{\"T\":[{\"id\":\"\xff\"},{\"id\":\"\xfe\"}]}"), 0o600))

	code, _, stderr := runCLI(t, "--json", "check", schemaPath, dataPath)
	assert.Equal(t, cli.ExitValidation, code)
	var codes []string
	for _, iss := range decodeDocument(t, stderr).Issues {
		codes = append(codes, iss.Code)
	}
	assert.Equal(t, []string{"E_DATA_PARSE", "E_DATA_PARSE"}, codes)
}

// An instance refused for a text fault keeps its key: a referrer to it draws no missing-target issue, and
// another instance with its key is a duplicate.
func TestCheck_ATextFaultRefusesAnInstanceTheDocumentStillStates(t *testing.T) {
	dir := t.TempDir()
	schemaPath := filepath.Join(dir, "linked.yammm")
	require.NoError(t, os.WriteFile(schemaPath, []byte("schema \"linked\"\n\ntype Person {\n\tid String primary\n"+
		"\tname String required\n\t--> MANAGER (one) Person\n}\n"), 0o600))
	for name, c := range map[string]struct {
		data  string
		codes []string
	}{
		"a referrer's target": {
			"{\"Person\":[{\"id\":\"a\",\"name\":\"A\",\"manager\":{\"_target_id\":\"m\"}}," +
				"{\"id\":\"m\",\"name\":\"M\xff\",\"manager\":{\"_target_id\":\"m\"}}]}",
			[]string{"E_DATA_PARSE"},
		},
		"a key stated twice": {
			"{\"Person\":[{\"id\":\"a\",\"name\":\"A\",\"manager\":{\"_target_id\":\"a\"}}," +
				"{\"id\":\"a\",\"name\":\"B\xff\",\"manager\":{\"_target_id\":\"a\"}}]}",
			[]string{"E_DATA_PARSE", "E_DUPLICATE_PK"},
		},
		"a faulted name alone": {
			"{\"Person\":[{\"id\":\"a\",\"name\":\"A\",\"manager\":{\"_target_id\":\"m\"}}," +
				"{\"id\":\"m\",\"name\":\"M\",\"n\xff\":1,\"manager\":{\"_target_id\":\"m\"}}]}",
			[]string{"E_DATA_PARSE"},
		},
		// A refused instance is not in the graph, so the edges it states are not judged.
		"a faulted name's instance and its edge": {
			"{\"Person\":[{\"id\":\"a\",\"name\":\"A\",\"manager\":{\"_target_id\":\"m\"}}," +
				"{\"id\":\"m\",\"name\":\"M\",\"n\xff\":1,\"manager\":{\"_target_id\":\"nobody\"}}]}",
			[]string{"E_DATA_PARSE"},
		},
		// The validator does not judge an instance refused for its text.
		"a faulted string where an association's object belongs": {
			"{\"Person\":[{\"id\":\"a\",\"name\":\"A\",\"manager\":{\"_target_id\":\"m\"}}," +
				"{\"id\":\"m\",\"name\":\"M\",\"manager\":\"\xff\"}]}",
			[]string{"E_DATA_PARSE"},
		},
		"a faulted name the schema requires": {
			"{\"Person\":[{\"id\":\"a\",\"name\":\"A\",\"manager\":{\"_target_id\":\"m\"}}," +
				"{\"id\":\"m\",\"n\xffame\":\"M\",\"manager\":{\"_target_id\":\"m\"}}]}",
			[]string{"E_DATA_PARSE"},
		},
		"a faulted string in a list at a string property": {
			"{\"Person\":[{\"id\":\"a\",\"name\":\"A\",\"manager\":{\"_target_id\":\"m\"}}," +
				"{\"id\":\"m\",\"name\":[\"\xff\"],\"manager\":{\"_target_id\":\"m\"}}]}",
			[]string{"E_DATA_PARSE"},
		},
		"a validator's refusal and its edge": {
			"{\"Person\":[{\"id\":\"a\",\"name\":\"A\",\"manager\":{\"_target_id\":\"m\"}}," +
				"{\"id\":\"m\",\"manager\":{\"_target_id\":\"nobody\"}}]}",
			[]string{"E_MISSING_REQUIRED"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			dataPath := filepath.Join(t.TempDir(), "d.json")
			require.NoError(t, os.WriteFile(dataPath, []byte(c.data), 0o600))
			code, _, stderr := runCLI(t, "--json", "check", schemaPath, dataPath)
			assert.Equal(t, cli.ExitValidation, code)
			var codes []string
			for _, iss := range decodeDocument(t, stderr).Issues {
				codes = append(codes, iss.Code)
			}
			assert.ElementsMatch(t, c.codes, codes, "stderr: %s", stderr)
		})
	}
}

// The validator's instance index counts a batch the CLI builds, so the path alone names the element.
func TestCheck_WritesNoInstanceIndex(t *testing.T) {
	dir := t.TempDir()
	schemaPath := filepath.Join(dir, "people.yammm")
	require.NoError(t, os.WriteFile(schemaPath, []byte("schema \"people\"\n\ntype Person {\n\tid String primary\n"+
		"\tname String required\n}\n"), 0o600))
	dataPath := filepath.Join(dir, "d.json")
	require.NoError(t, os.WriteFile(dataPath, []byte("{\"Person\":[{\"id\":\"a\",\"name\":\"\xff\"},{\"id\":\"b\"}]}"), 0o600))
	code, _, stderr := runCLI(t, "--json", "check", schemaPath, dataPath)
	assert.Equal(t, cli.ExitValidation, code)
	var paths []string
	for _, iss := range decodeDocument(t, stderr).Issues {
		for _, d := range iss.Details {
			assert.NotEqual(t, "instance_index", d.Key, "%s carries an instance index", iss.Code)
		}
		if iss.Code == "E_MISSING_REQUIRED" {
			paths = append(paths, iss.Path)
		}
	}
	assert.Equal(t, []string{"$.Person[1]"}, paths, "stderr: %s", stderr)
}
