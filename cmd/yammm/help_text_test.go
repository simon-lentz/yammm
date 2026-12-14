package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/cmd/yammm/internal/cli"
)

func helpText(t *testing.T, args ...string) string {
	t.Helper()
	code, out, errOut := executeCmdOutput(t, append(args, "--help")...)
	if code != cli.ExitOK {
		t.Fatalf("--help exit code = %d, want %d\nstderr:\n%s", code, cli.ExitOK, errOut)
	}
	return out
}

// --into alone satisfies the destination check, so "(required)" would refuse an accepted invocation.
func TestSnapshotSaveHelp_OutputIsNotUnconditionallyRequired(t *testing.T) {
	t.Parallel()

	out := helpText(t, "snapshot", "save")

	line := lineContaining(t, out, "--output")
	if strings.Contains(line, "(required)") {
		t.Errorf("--output is still called unconditionally required: %q", strings.TrimSpace(line))
	}
	if !strings.Contains(line, "--into") {
		t.Errorf("--output's help does not name the flag that makes it optional: %q", strings.TrimSpace(line))
	}
}

func TestSnapshotSaveHelp_MatchesTheCommandsOwnCheck(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	base, more := saveInto(t)

	code, _, errOut := executeCmdOutput(t, "snapshot", "save",
		"testdata/valid.yammm", more, "--into", base)
	if code != cli.ExitOK {
		t.Fatalf("--into alone exit code = %d, want %d — the help's claim is the one under test\nstderr:\n%s",
			code, cli.ExitOK, errOut)
	}

	code, _, _ = executeCmdOutput(t, "snapshot", "save",
		"testdata/valid.yammm", filepath.Join(dir, "unused.json"))
	if code != cli.ExitUsage {
		t.Errorf("with neither --output nor --into the exit code = %d, want %d", code, cli.ExitUsage)
	}
}

// [snapshot.Verify] decodes the instances section first, so its peak memory scales with the document.
func TestSnapshotVerifyHelp_DoesNotPromiseMemoryTheLibraryDisclaims(t *testing.T) {
	t.Parallel()

	out := helpText(t, "snapshot", "verify")

	if strings.Contains(out, "without loading the full snapshot into memory") {
		t.Errorf("the help promises a memory property snapshot.Verify's godoc disclaims:\n%s", out)
	}
	if !strings.Contains(out, "without materialising the snapshot") {
		t.Errorf("the help no longer states what verify actually avoids building:\n%s", out)
	}
}

func TestGenHelp_NamesTheTargetsGenWrites(t *testing.T) {
	t.Parallel()

	line := strings.TrimSpace(lineContaining(t, helpText(t, "gen"), "--to string"))
	if !strings.HasSuffix(line, "target: go, cypher or md (required)") {
		t.Errorf("--to's help does not name go, cypher and md alone: %q", line)
	}
}

func TestGenHelp_MarksEachCypherFlagAndItsDefault(t *testing.T) {
	t.Parallel()

	rows := map[string]string{}
	for line := range strings.SplitSeq(helpText(t, "gen"), "\n") {
		if row := strings.TrimSpace(line); strings.HasPrefix(row, "--") {
			// A bool flag's help reads "--name[=true|false]".
			name, _, _ := strings.Cut(strings.Fields(row)[0], "[")
			rows[name] = row
		}
	}
	for _, flag := range []string{"--edition", "--node-keys", "--prefix", "--separator", "--type-constraints"} {
		if !strings.Contains(rows[flag], "cypher target: ") {
			t.Errorf("%s's help does not name the cypher target: %q", flag, rows[flag])
		}
	}
	if !strings.HasSuffix(rows["--separator"], `(default "__")`) {
		t.Errorf("--separator's help does not state its default: %q", rows["--separator"])
	}
}

// words folds every run of white space to one space, so a phrase the help wraps still reads as the phrase.
func words(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// Only a required association's missing target is reported.
func TestCheckHelp_NamesTheTargetsCheckResolves(t *testing.T) {
	t.Parallel()

	out := words(helpText(t, "check"))
	if !strings.Contains(out, "every required association's target") {
		t.Errorf("check's help does not say it resolves every required association's target:\n%s", out)
	}
	if !strings.Contains(out, "A target the data holds but refuses is reported by its own refusal, not as missing.") {
		t.Errorf("check's help does not say how a refused target is reported:\n%s", out)
	}
	if !strings.Contains(out, "Several data files are one document, as snapshot save reads them.") {
		t.Errorf("check's help does not say several data files are one document:\n%s", out)
	}
	if !strings.Contains(out, "check <schema.yammm> <data-file> [data-file...]") {
		t.Errorf("check's usage does not take several data files:\n%s", out)
	}

	dir := t.TempDir()
	schemaPath := filepath.Join(dir, "s.yammm")
	schemaSrc := `schema "s"

type Company {
    cid String primary
}

type Person {
    id String primary
    --> EMPLOYER (_:one) Company
    --> OWNER (one) Company
}
`
	if err := os.WriteFile(schemaPath, []byte(schemaSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		doc      string
		wantCode int
		wantErr  string
	}{
		"optional": {`{"Company": [{"cid": "c"}], "Person": [{"id": "p", "employer": {"_target_cid": "nope"}, "owner": {"_target_cid": "c"}}]}`, cli.ExitOK, ""},
		"required": {`{"Company": [{"cid": "c"}], "Person": [{"id": "p", "employer": {"_target_cid": "c"}, "owner": {"_target_cid": "nope"}}]}`, cli.ExitValidation, "E_UNRESOLVED_REQUIRED"},
	} {
		dataPath := filepath.Join(dir, name+".json")
		if err := os.WriteFile(dataPath, []byte(tc.doc), 0o600); err != nil {
			t.Fatal(err)
		}
		code, _, errOut := executeCmdOutput(t, "check", schemaPath, dataPath)
		if code != tc.wantCode || (tc.wantErr == "") != (errOut == "") || !strings.Contains(errOut, tc.wantErr) {
			t.Errorf("%s association naming no instance: exit %d, stderr %q; want exit %d and %q", name, code, errOut, tc.wantCode, tc.wantErr)
		}
	}
}
