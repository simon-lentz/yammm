package snapshot_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/cli"
	"github.com/simon-lentz/yammm/internal/cli/clitest"
	"github.com/simon-lentz/yammm/internal/cli/root"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

const (
	fullText = `Snapshot: test
  Version:    4
  Schema:     test
  Hash:       SCHEMA_HASH (algorithm vALGORITHM)
  Integrity:  ok (INTEGRITY_HASH)
  Created:    CREATED
  Metadata:   METADATA
  Attested:   ATTESTED

Types: 1
  test#Person: 2 instances

Summary:
  Total instances: 2
  Total edges:     0
  Duplicates:      0
  Unresolved:      0
  File size:       SIZE bytes
`
	headerText = `Snapshot: test
  Version:    4
  Schema:     test
  Hash:       SCHEMA_HASH (algorithm vALGORITHM)
  Integrity:  INTEGRITY_HASH (stored; not verified)
  Created:    CREATED
  Metadata:   METADATA
  Attested:   ATTESTED

Types: 1
  test#Person

File size: SIZE bytes
`
	headerMembers = `"version": 4, "schema_name": "test", "schema_hash": "SCHEMA_HASH", "schema_hash_algorithm": ALGORITHM,
	"integrity_hash": "INTEGRITY_HASH", "created_at": "CREATED", "metadata": METADATA, "types": ["test#Person"],
	"attestation": ATTESTED, "file_size": SIZE`
	headerJSON = "{" + headerMembers + "}"
	fullJSON   = "{" + headerMembers + `, "instance_counts": {"test#Person": 2}, "total_instances": 2, "total_edges": 0,
	"duplicate_count": 0, "unresolved_count": 0, "integrity_status": "ok"}`
)

// The stated time keeps its fraction and its offset, and the metadata prints in key order. The bare header
// states no time, metadata or attestation, and each report says so.
func TestInfo_ReportsTheHeaderAndTheTotals(t *testing.T) {
	t.Parallel()
	const (
		stamp       = "2026-01-01T12:00:00.123456+02:00"
		attestation = `,"attestation":{"values":true,"associations":true}`
	)
	valid := readFile(t, validSnapshot)
	stated := replaceIn(t, valid, `"features":[]`,
		`"created_at":"`+stamp+`","metadata":{"h":"8","g":"7","f":"6","e":"5","d":"4","c":"3","b":"2","a":"1"},"features":[]`)
	stated = replaceIn(t, stated, attestation, `,"attestation":{"values":true,"associations":false}`)

	for _, doc := range []struct {
		name, content string
		text, json    []string
	}{
		{
			"a header that states each member", seal(t, stated),
			[]string{"CREATED", stamp, "METADATA", "a=1, b=2, c=3, d=4, e=5, f=6, g=7, h=8", "ATTESTED", "values=true associations=false"},
			[]string{
				"CREATED", stamp, "METADATA", `{"a":"1","b":"2","c":"3","d":"4","e":"5","f":"6","g":"7","h":"8"}`,
				"ATTESTED", `{"values":true,"associations":false}`,
			},
		},
		{
			"a bare header", seal(t, replaceIn(t, valid, attestation, "")),
			[]string{"CREATED", "not set", "METADATA", "none", "ATTESTED", "not stated"},
			[]string{"CREATED", "", "METADATA", "{}", "ATTESTED", "null"},
		},
	} {
		t.Run(doc.name, func(t *testing.T) {
			t.Parallel()
			path := clitest.WriteFile(t, "a.ys", doc.content)
			common := []string{
				"SCHEMA_HASH", statFile(t, path).SchemaHash, "ALGORITHM", strconv.Itoa(schema.StructuralHashVersion),
				"INTEGRITY_HASH", integrityMember.FindStringSubmatch(doc.content)[1], "SIZE", strconv.Itoa(len(doc.content)),
			}
			text := strings.NewReplacer(append(doc.text, common...)...)
			wire := strings.NewReplacer(append(doc.json, common...)...)

			for _, mode := range []struct {
				args       []string
				text, wire string
			}{
				{[]string{"snapshot", "info", path}, fullText, fullJSON},
				{[]string{"snapshot", "info", "--header-only", path}, headerText, headerJSON},
			} {
				r := clitest.Run(t, mode.args...)
				require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
				assert.Empty(t, r.Stderr)
				assert.Empty(t, cmp.Diff(text.Replace(mode.text), r.Stdout), "%v", mode.args)

				r = clitest.Run(t, append(mode.args, "--json")...)
				require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
				assert.Empty(t, r.Issues(t))
				assert.JSONEq(t, wire.Replace(mode.wire), r.Stdout, "%v", mode.args)
			}
		})
	}
}

func TestInfo_RefusesAWrongNumberOfInputs(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--dir", "../testdata", validSnapshot}, "--dir is mutually exclusive with a positional file argument"},
		{nil, "either --dir or a positional .ys file is required"},
	} {
		r := clitest.Run(t, append([]string{"snapshot", "info"}, c.args...)...)
		assert.Equal(t, cli.ExitUsage, r.Code)
		assert.Empty(t, r.Stdout)
		assert.Equal(t, "error: "+c.want+"\n", r.Stderr)
	}
}

// The path is named as typed, not cleaned. On Unix a directory opens and fails at its first read.
func TestInfo_AFileItCannotReadExitsRuntime(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	sep := string(filepath.Separator)
	require.NoError(t, os.Mkdir(filepath.Join(dir, "sub"), 0o750))
	require.NoError(t, os.Mkdir(filepath.Join(dir, "dd"), 0o750))
	missing := filepath.Join(dir, "missing.ys")
	climbing := dir + sep + "sub" + sep + ".." + sep + "dd"

	for _, mode := range [][]string{{"snapshot", "info"}, {"snapshot", "info", "--header-only"}} {
		for _, c := range []struct{ path, want string }{
			{missing, "open file: open " + missing + ": "},
			{climbing, "read " + climbing + ": "},
		} {
			r := clitest.Run(t, append(mode, c.path)...)
			assert.Equal(t, cli.ExitRuntime, r.Code, "%v %s", mode, c.path)
			assert.Empty(t, r.Stdout)
			assert.Contains(t, r.Stderr, c.want, "%v", mode)
		}
	}
}

func TestInfo_AnEndedContextIsOneCancellation(t *testing.T) {
	t.Parallel()
	path := clitest.CopyFile(t, validSnapshot)
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	expired, release := context.WithDeadline(t.Context(), time.Unix(1, 0))
	t.Cleanup(release)

	for name, ctx := range map[string]context.Context{"cancelled": cancelled, "past its deadline": expired} {
		for _, args := range [][]string{{path}, {"--header-only", path}, {"--dir", filepath.Dir(path)}} {
			r := clitest.RunContext(ctx, append([]string{"--json", "snapshot", "info"}, args...)...)
			assert.Equal(t, cli.ExitRuntime, r.Code, "%s: %v", name, args)
			assert.Empty(t, r.Stdout, "%s: %v", name, args)
			issues := r.Issues(t)
			require.Equal(t, []string{"E_CONTEXT_CANCELLED"}, clitest.Codes(issues), "%s: %v", name, args)
			assert.Equal(t, "fatal", issues[0].Severity, "%s: %v", name, args)

			r = clitest.RunContext(ctx, append([]string{"snapshot", "info"}, args...)...)
			assert.Equal(t, cli.ExitRuntime, r.Code, "%s: %v", name, args)
			assert.Empty(t, r.Stdout, "%s: %v", name, args)
		}
	}
}

// The file is named relative to the directory info runs in.
func TestInfo_NamesTheFileItRefuses(t *testing.T) {
	t.Chdir(writeDir(t, map[string]string{
		"bad.ys":      "{}",
		"text.ys":     "not json at all",
		"tampered.ys": replaceIn(t, readFile(t, validSnapshot), `"name":"Bob"`, `"name":"Rob"`),
	}))
	for _, name := range []string{"bad.ys", "text.ys"} {
		assertRefusesFile(t, "E_SNAPSHOT_MALFORMED", "\n", name, "snapshot", "info", name)
		assertRefusesFile(t, "E_SNAPSHOT_MALFORMED", "\n", name, "snapshot", "info", "--header-only", name)
	}
	assertRefusesFile(t, "E_SNAPSHOT_INTEGRITY_MISMATCH", "\n", "tampered.ys", "snapshot", "info", "tampered.ys")
}

func TestInfo_ASummaryFollowsAStructuralError(t *testing.T) {
	t.Parallel()
	valid := readFile(t, validSnapshot)
	for name, hash := range map[string]string{"a hash of other content": "sha256:00", "no hash": ""} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := clitest.WriteFile(t, "a.ys", integrityMember.ReplaceAllLiteralString(valid, `"integrity_hash":"`+hash+`"`))

			var out bytes.Buffer
			code := root.Run(t.Context(), clitest.Version, []string{"snapshot", "info", path}, &out, &out)
			assert.Equal(t, cli.ExitValidation, code)
			diagnostic, summary, found := strings.Cut(out.String(), "Snapshot: test\n")
			require.True(t, found, out.String())
			assert.Contains(t, diagnostic, "error[E_SNAPSHOT_INTEGRITY_MISMATCH]")
			assert.Contains(t, summary, "Integrity:  mismatch ("+hash+")\n")
			assert.Contains(t, summary, "Total instances: 2\n")

			r := clitest.Run(t, "--json", "snapshot", "info", path)
			assert.Equal(t, cli.ExitValidation, r.Code)
			assert.Equal(t, []string{"E_SNAPSHOT_INTEGRITY_MISMATCH"}, clitest.Codes(r.Issues(t)))
			var report struct {
				Instances int    `json:"total_instances"`
				Status    string `json:"integrity_status"`
			}
			require.NoError(t, json.Unmarshal([]byte(r.Stdout), &report), r.Stdout)
			assert.Equal(t, 2, report.Instances)
			assert.Equal(t, "mismatch", report.Status)
		})
	}
}

func TestInfo_HeaderOnlyWarnsOfAnUnsupportedHashAlgorithm(t *testing.T) {
	t.Chdir(filepath.Dir(hashAlgoSnapshot))
	const message = "unrecognized schema hash algorithm version 99; schema hash verification skipped"
	name := filepath.Base(hashAlgoSnapshot)
	id, err := location.SourceIDFromPath(name)
	require.NoError(t, err)

	r := clitest.Run(t, "snapshot", "info", "--header-only", "--json", name)
	assert.Equal(t, cli.ExitOK, r.Code)
	assert.Equal(t, []clitest.Issue{{
		Severity: "warning",
		Code:     "E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM",
		Message:  message,
		Span:     &clitest.Span{Source: id.String()},
		Details:  []clitest.Detail{{Key: "hash_algorithm", Value: "99"}},
	}}, r.Issues(t))

	r = clitest.Run(t, "snapshot", "info", "--header-only", name)
	assert.Equal(t, cli.ExitOK, r.Code)
	assert.Equal(t, name+": warning[E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM]: "+message+"\n", r.Stderr)
	assert.Contains(t, r.Stdout, "Snapshot: test\n")
}

// The entries' own issues are in the report alone, so the diagnostic document states the exit, and text
// output prints nothing for it.
func TestInfoDir_ExitsAsItsWorstEntry(t *testing.T) {
	t.Parallel()
	valid := readFile(t, validSnapshot)
	for _, c := range []struct {
		name  string
		files map[string]string
		link  string // a link to no file, when not empty
		code  int
		want  string
	}{
		{"a malformed entry first", map[string]string{"a.ys": "{", "b.ys": valid}, "", cli.ExitValidation, "1 of 2"},
		{"a malformed entry last", map[string]string{"a.ys": valid, "b.ys": valid, "c.ys": "{"}, "", cli.ExitValidation, "1 of 3"},
		{"two malformed entries", map[string]string{"a.ys": valid, "b.ys": "{", "c.ys": "{"}, "", cli.ExitValidation, "2 of 3"},
		{"an unreadable entry before a malformed one", map[string]string{"b.ys": "{"}, "a.ys", cli.ExitRuntime, "2 of 2"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := writeDir(t, c.files)
			if c.link != "" {
				symlinkOrSkip(t, "missing.ys", filepath.Join(dir, c.link))
			}
			r := clitest.Run(t, "snapshot", "info", "--dir", dir)
			assert.Equal(t, c.code, r.Code)
			assert.Empty(t, r.Stderr)

			r = clitest.Run(t, "snapshot", "info", "--dir", dir, "--json")
			assert.Equal(t, c.code, r.Code)
			assert.Equal(t, []clitest.Issue{{
				Severity: "error",
				Code:     "E_COMMAND_FAILED",
				Message:  c.want + " snapshot files failed; each entry's diagnostics are in the report",
				Details:  []clitest.Detail{{Key: "exit_code", Value: strconv.Itoa(c.code)}},
			}}, r.Issues(t))
		})
	}
}

// dirEntries runs a JSON scan of dir, which must exit with code, and returns its entries.
func dirEntries(t *testing.T, code int, dir string) []map[string]json.RawMessage {
	t.Helper()
	r := clitest.Run(t, "snapshot", "info", "--dir", dir, "--json")
	require.Equal(t, code, r.Code, r.Stderr)
	var entries []map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(r.Stdout), &entries), r.Stdout)
	return entries
}

// A file that did not parse has a size and a null header.
func TestInfoDir_JSONStatesEachEntry(t *testing.T) {
	t.Parallel()
	valid := readFile(t, validSnapshot)
	dir := writeDir(t, map[string]string{"clean.ys": valid, "corrupt.ys": "{}", "overflow.ys": readFile(t, overflowSnapshot)})
	header := clitest.Run(t, "snapshot", "info", "--header-only", "--json", filepath.Join(dir, "clean.ys")).Stdout

	entries := dirEntries(t, cli.ExitValidation, dir)
	require.Len(t, entries, 3)
	for i, want := range []struct {
		name, header string
		size         int
		codes        []string
		wireKeys     []string
	}{
		{"clean.ys", header, len(valid), []string{}, []string{"issues"}},
		{"corrupt.ys", "null", 2, []string{"E_SNAPSHOT_MALFORMED"}, []string{"issues"}},
		{
			"overflow.ys", "null", len(readFile(t, overflowSnapshot)),
			slices.Repeat([]string{"E_SNAPSHOT_UNSUPPORTED_FEATURE"}, 100),
			[]string{"droppedCount", "issues", "limitReached"},
		},
	} {
		entry := entries[i]
		assert.Equal(t, []string{"diagnostics", "file_size", "header", "mod_time", "name", "path"}, slices.Sorted(maps.Keys(entry)))
		path, err := json.Marshal(filepath.Join(dir, want.name))
		require.NoError(t, err)
		assert.JSONEq(t, strconv.Quote(want.name), string(entry["name"]))
		assert.JSONEq(t, string(path), string(entry["path"]))
		assert.JSONEq(t, strconv.Itoa(want.size), string(entry["file_size"]), want.name)
		assert.JSONEq(t, want.header, string(entry["header"]), want.name)

		var wire map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(entry["diagnostics"], &wire))
		assert.Equal(t, want.wireKeys, slices.Sorted(maps.Keys(wire)), want.name)
		assert.NotEqual(t, "null", string(wire["issues"]), want.name)
		assert.Equal(t, want.codes, clitest.Codes(clitest.Issues(t, string(entry["diagnostics"]))), want.name)
	}
}

func TestInfoDir_TextStatesEachEntry(t *testing.T) {
	t.Parallel()
	const stamp = "2026-01-01T12:00:00.123456+02:00"
	dir := writeDir(t, map[string]string{
		"clean.ys":        readFile(t, validSnapshot),
		"corrupt.ys":      "{}",
		"overflow.ys":     readFile(t, overflowSnapshot),
		"stamped.ys":      readFile(t, sealedWith(t, `"created_at":"`+stamp+`"`)),
		"unverifiable.ys": readFile(t, hashAlgoSnapshot),
	})
	r := clitest.Run(t, "snapshot", "info", "--dir", dir)
	assert.Equal(t, cli.ExitValidation, r.Code, r.Stderr)

	row := func(name, status, rest string) string { return fmt.Sprintf("  %-40s  %-12s%s\n", name, status, rest) }
	assert.Empty(t, cmp.Diff("Directory: "+dir+"\n"+
		row("clean.ys", "ok", "schema=test  v4  created=not set")+
		row("corrupt.ys", "malformed", `E_SNAPSHOT_MALFORMED: yammm_snapshot must be the first key in the top-level object; got ""`)+
		row("overflow.ys", "error", `E_SNAPSHOT_UNSUPPORTED_FEATURE: unrecognized feature "bogus_000"`)+
		row("stamped.ys", "ok", "schema=test  v4  created="+stamp)+
		row("unverifiable.ys", "warn", "schema=test  v4  created=not set  E_SNAPSHOT_UNSUPPORTED_HASH_ALGORITHM: "+
			"unrecognized schema hash algorithm version 99; schema hash verification skipped")+
		"\nSummary: 2 ok, 1 warn, 1 malformed, 1 other, 5 scanned\n", r.Stdout))
}

// A fixed-width time sorts as text, where a trimmed whole second would sort above one 10 µs later.
func TestInfoDir_AModificationTimeHasAFixedWidth(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	second := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for name, stamp := range map[string]time.Time{"a.ys": second, "b.ys": second.Add(10123 * time.Nanosecond)} {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, []byte(readFile(t, validSnapshot)), 0o600))
		require.NoError(t, os.Chtimes(path, stamp, stamp))
		stat, err := os.Stat(path)
		require.NoError(t, err)
		if !stat.ModTime().Equal(stamp) {
			t.Skipf("the filesystem truncated the modification time to %s", stat.ModTime().UTC().Format(time.RFC3339Nano))
		}
	}
	entries := dirEntries(t, cli.ExitOK, dir)
	require.Len(t, entries, 2)
	assert.JSONEq(t, `"2026-01-01T00:00:00.000000000Z"`, string(entries[0]["mod_time"]))
	assert.JSONEq(t, `"2026-01-01T00:00:00.000010123Z"`, string(entries[1]["mod_time"]))
}

// The zero time would render as a value that parses and sorts first.
func TestInfoDir_AnEntryThatDoesNotOpenHasNoTime(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	symlinkOrSkip(t, "missing.ys", filepath.Join(dir, "a.ys"))
	entries := dirEntries(t, cli.ExitRuntime, dir)
	require.Len(t, entries, 1)
	assert.JSONEq(t, `""`, string(entries[0]["mod_time"]))
	assert.JSONEq(t, "0", string(entries[0]["file_size"]))
	assert.JSONEq(t, "null", string(entries[0]["header"]))
	assert.Equal(t, []string{"E_SNAPSHOT_IO"}, clitest.Codes(clitest.Issues(t, string(entries[0]["diagnostics"]))))
}

// The failure earns the exit itself, so nothing else accounts for it. A JSON document writes an invalid byte
// as U+FFFD, so a name that is not UTF-8 is quoted.
func TestInfoDir_ADirectoryThatCannotBeReadIsOneFatalIssue(t *testing.T) {
	t.Parallel()
	missing := filepath.Join(t.TempDir(), "missing")
	for dir, named := range map[string]string{missing: missing, missing + "\xff": strconv.Quote(missing + "\xff")} {
		r := clitest.Run(t, "snapshot", "info", "--json", "--dir", dir)
		assert.Equal(t, cli.ExitRuntime, r.Code)
		assert.Empty(t, r.Stdout)
		issues := r.Issues(t)
		require.Equal(t, []string{"E_SNAPSHOT_IO"}, clitest.Codes(issues))
		assert.Equal(t, "fatal", issues[0].Severity)
		assert.Contains(t, issues[0].Message, "open "+named+": ")
		assert.Equal(t, []clitest.Detail{{Key: "detail", Value: issues[0].Message}}, issues[0].Details)
	}
}

func TestInfoDir_NamesAClimbingDirectoryOnceAsTyped(t *testing.T) {
	cwd := filepath.Join(t.TempDir(), "a", "b")
	require.NoError(t, os.MkdirAll(cwd, 0o750))
	t.Chdir(cwd)
	typed := filepath.Join("..", "..", "missing")
	r := clitest.Run(t, "snapshot", "info", "--dir", typed)
	assert.Equal(t, cli.ExitRuntime, r.Code)
	assert.Contains(t, r.Stderr, "open "+typed+":")
	assert.Equal(t, 1, strings.Count(r.Stderr, "missing"), r.Stderr)
}

// forgedJSON is a JSON string body that decodes to forgedRaw, an ESC and a line break that would start a
// forged line. forgedShown is the text a terminal may show for it.
const (
	forgedJSON  = `X\u001b[31mY\nForged`
	forgedRaw   = "X\x1b[31mY\nForged"
	forgedShown = "X\u241b[31mY\u240aForged"
)

func assertNoControlText(t *testing.T, out string) {
	t.Helper()
	assert.NotContains(t, out, "\x1b")
	assert.NotContains(t, out, "\nForged")
}

// A header-only read never verifies the integrity hash, so it can print a forged one.
func TestInfo_EscapesEveryTextOfTheDocument(t *testing.T) {
	t.Parallel()
	doc := readFile(t, validSnapshot)
	for _, r := range [][2]string{
		{`"schema_name":"test"`, `"schema_name":"` + forgedJSON + `"`},
		{`"schema_hash":"sha256:`, `"schema_hash":"` + forgedJSON + `sha256:`},
		{`"features":[]`, `"metadata":{"k` + forgedJSON + `":"` + forgedJSON + `"},"features":[]`},
		{`"name":"Person"`, `"name":"Per` + forgedJSON + `"`},
	} {
		doc = replaceIn(t, doc, r[0], r[1])
	}
	forgedHash := integrityMember.ReplaceAllLiteralString(doc, `"integrity_hash":"`+forgedJSON+`"`)

	for _, c := range []struct {
		args  []string
		lines []string
	}{
		{
			[]string{clitest.WriteFile(t, "sealed.ys", seal(t, doc))},
			[]string{"Snapshot: ", "  Schema: ", "  Hash: ", "  Metadata: ", "  test#Per"},
		},
		{
			[]string{"--header-only", clitest.WriteFile(t, "header.ys", forgedHash)},
			[]string{"Snapshot: ", "  Schema: ", "  Hash: ", "  Integrity: ", "  Metadata: ", "  test#Per"},
		},
	} {
		r := clitest.Run(t, append([]string{"snapshot", "info"}, c.args...)...)
		require.Equal(t, cli.ExitOK, r.Code, r.Stderr)
		assertNoControlText(t, r.Stdout)
		for _, start := range c.lines {
			_, rest, found := strings.Cut("\n"+r.Stdout, "\n"+start)
			require.True(t, found, "no line starts with %q:\n%s", start, r.Stdout)
			line, _, _ := strings.Cut(rest, "\n")
			assert.Contains(t, line, forgedShown, start)
		}
	}
}

// The texts are the directory's path, the name of an entry of each status, a schema name and an error
// message.
func TestInfoDir_EscapesEveryRow(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows refuses a control character in a file name")
	}
	valid := readFile(t, validSnapshot)
	dir := filepath.Join(t.TempDir(), "d"+forgedRaw)
	require.NoError(t, os.Mkdir(dir, 0o750))
	for name, content := range map[string]string{
		"ok":         replaceIn(t, valid, `"schema_name":"test"`, `"schema_name":"`+forgedJSON+`"`),
		"malformed":  "{not json",
		"refused":    replaceIn(t, valid, `"features":[]`, `"features":["zz"]`),
		"unreadable": valid,
	} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name+forgedRaw+".ys"), []byte(content), 0o600))
	}
	unreadable := filepath.Join(dir, "unreadable"+forgedRaw+".ys")
	require.NoError(t, os.Chmod(unreadable, 0))
	if _, err := os.ReadFile(unreadable); err == nil {
		t.Skip("the process reads a file whose mode grants nothing")
	}

	r := clitest.Run(t, "snapshot", "info", "--dir", dir)
	assert.Equal(t, cli.ExitRuntime, r.Code)
	assertNoControlText(t, r.Stdout)
	assert.Contains(t, r.Stdout, "Directory: ")
	for _, name := range []string{"ok", "malformed", "refused", "unreadable"} {
		assert.Contains(t, r.Stdout, "\n  "+name+forgedShown+".ys ")
	}
	assert.Contains(t, r.Stdout, "schema="+forgedShown+" ")
	// The directory, four names, a schema name, and an error message that names the directory and a file.
	assert.Equal(t, 8, strings.Count(r.Stdout, forgedShown), r.Stdout)
	assert.Contains(t, r.Stdout, "\nSummary: 1 ok, 1 malformed, 1 I/O-error, 1 other, 4 scanned\n")
}
