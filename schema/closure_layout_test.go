package schema_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/schema"
)

const unionLayoutEntry = `schema "app"

import "lib/item" as x

type Account {
	id String primary
	*-> LOCAL (_:one) Local
	*-> REMOTE (_:one) x.Item
	! "either" (LOCAL -> Default(REMOTE)).missing != ""
}

part type Local {
	id String primary
}
`

const unionLayoutLib = `schema "lib"

part type Item {
	id String primary
}
`

func unionLayoutMessages(t *testing.T, entryPath string) []string {
	t.Helper()
	_, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		entryPath:        []byte(unionLayoutEntry),
		"lib/item.yammm": []byte(unionLayoutLib),
	}, entryPath, schema.WithSourcesOnly(true), schema.WithModuleRoot("/project"))
	var re *diag.ResultError
	if !errors.As(err, &re) {
		t.Fatalf("load with the entry at %s: %v, want a *diag.ResultError", entryPath, err)
	}
	var messages []string
	for issue := range re.Result.Issues() {
		messages = append(messages, issue.Message())
	}
	return messages
}

func TestLoad_ClosureLayoutDoesNotMoveAUnionsMessage(t *testing.T) {
	t.Parallel()

	atRoot, inDir := unionLayoutMessages(t, "main.yammm"), unionLayoutMessages(t, "a/main.yammm")
	want := `unknown property "missing" on type "Local", one of the types the value may be (Local or x.Item), in invariant "either" on type "Account"`
	if !slices.Contains(atRoot, want) {
		t.Errorf("entry at the root: messages %q, want one %q", atRoot, want)
	}
	if !slices.Equal(atRoot, inDir) {
		t.Errorf("one closure in two layouts refuses with two message lists:\n%q\n---\n%q", atRoot, inDir)
	}
}

const oneNameEntry = `schema "s"

import "lib/s" as x

type Account {
	id String primary
	*-> LOCAL (_:one) T
	*-> REMOTE (_:one) x.T
	! "lr" (LOCAL -> Default(REMOTE)).foo != ""
	! "rl" (REMOTE -> Default(LOCAL)).foo != ""
}

part type T {
	id String primary
	*-> FOO (_:one) P
}

part type P {
	id String primary
}
`

const oneNameLib = `schema "s"

part type T {
	id String primary
}
`

// In one completion, the entry's union invariants would read two types of one name as one.
func TestLoad_ASecondSchemaOfOneNameIsRefusedBeforeCompletion(t *testing.T) {
	t.Parallel()
	_, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		"main.yammm":  []byte(oneNameEntry),
		"lib/s.yammm": []byte(oneNameLib),
	}, "main.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("/project"))
	var re *diag.ResultError
	if !errors.As(err, &re) {
		t.Fatalf("load: %v, want a *diag.ResultError", err)
	}
	codes := slices.Collect(func(yield func(diag.Code) bool) {
		for issue := range re.Result.Issues() {
			if !yield(issue.Code()) {
				return
			}
		}
	})
	if !slices.Equal(codes, []diag.Code{diag.E_DUPLICATE_SCHEMA}) {
		t.Fatalf("codes %v, want E_DUPLICATE_SCHEMA alone", codes)
	}
	for issue := range re.Result.Issues() {
		if got := issue.Span().Start.Line; got != 1 {
			t.Errorf("E_DUPLICATE_SCHEMA at line %d, want the entry's schema declaration, line 1", got)
		}
	}
}

const deepEntry = `schema "main"

import "lib/item" as x

type Account {
	id String primary
	*-> LOCAL (_:one) Local
	*-> REMOTE (_:one) x.Item
	! "own" LOCAL.missing != ""
	! "imported" REMOTE.missing != ""
	! "further" REMOTE.DEEP.missing != ""
}

part type Local {
	id String primary
}
`

func TestLoad_AnInvariantNamesATypeAsAReferenceWritesIt(t *testing.T) {
	t.Parallel()
	_, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		"main.yammm":     []byte(deepEntry),
		"lib/item.yammm": []byte("schema \"lib\"\n\nimport \"lib/deep\" as d\n\npart type Item {\n\tid String primary\n\t*-> DEEP (_:one) d.Deep\n}\n"),
		"lib/deep.yammm": []byte("schema \"deeplib\"\n\npart type Deep {\n\tid String primary\n}\n"),
	}, "main.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("/project"))
	var re *diag.ResultError
	if !errors.As(err, &re) {
		t.Fatalf("load: %v, want a *diag.ResultError", err)
	}
	var messages []string
	for issue := range re.Result.Issues() {
		messages = append(messages, issue.Message())
	}
	for inv, name := range map[string]string{"own": "Local", "imported": "x.Item", "further": "deeplib#Deep"} {
		want := `unknown property "missing" on type "` + name + `" in invariant "` + inv + `" on type "Account"`
		if !slices.Contains(messages, want) {
			t.Errorf("messages %q, want one %q", messages, want)
		}
	}
}

func TestLoad_EveryInvariantMessageNamesATypeAsAReferenceWritesIt(t *testing.T) {
	t.Parallel()
	const entry = `schema "main"

import "lib/item" as x

type Account {
	id String primary
	*-> LOCAL (_:one) Local
	*-> REMOTE (_:one) x.Item
	! "miscased" REMOTE.deep != nil
	! "lacking" (LOCAL -> Default(REMOTE)).extra != ""
	! "disjoint" (LOCAL -> Default(REMOTE)).name -> Upper != ""
	! "indexed" REMOTE[0] != nil
	! "indexed union" (LOCAL -> Default(REMOTE))[0] != nil
}

part type Local {
	id String primary
	extra String
	name Integer
}
`
	_, err := schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{
		"main.yammm":     []byte(entry),
		"lib/item.yammm": []byte("schema \"lib\"\n\nimport \"lib/deep\" as d\n\npart type Item {\n\tid String primary\n\tname String\n\t*-> DEEP (_:one) d.Deep\n}\n"),
		"lib/deep.yammm": []byte("schema \"deeplib\"\n\npart type Deep {\n\tid String primary\n}\n"),
	}, "main.yammm", schema.WithSourcesOnly(true), schema.WithModuleRoot("/project"))
	var re *diag.ResultError
	if !errors.As(err, &re) {
		t.Fatalf("load: %v, want a *diag.ResultError", err)
	}
	messages := map[string]string{}
	for issue := range re.Result.Issues() {
		for _, inv := range []string{"miscased", "lacking", "disjoint", "indexed", "indexed union"} {
			if strings.Contains(issue.Message(), `in invariant "`+inv+`"`) {
				messages[inv] = issue.Message()
			}
		}
	}
	for inv, want := range map[string][]string{
		"miscased": {`relation DEEP on type "x.Item"`},
		"lacking":  {`on type "x.Item", one of the types`, "x.Item or Local"},
		"disjoint": {"(x.Item or Local)", "disjoint kinds"},
		"indexed":  {`type "x.Item" cannot be indexed`},
		// One type is quoted, and several are listed unquoted.
		"indexed union": {"the types the value may be (x.Item or Local) cannot be indexed"},
	} {
		for _, w := range want {
			if !strings.Contains(messages[inv], w) {
				t.Errorf("invariant %q drew %q, want it to hold %q", inv, messages[inv], w)
			}
		}
	}
}
