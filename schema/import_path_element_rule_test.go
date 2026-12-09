package schema_test

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/simon-lentz/yammm/diag"
	"github.com/simon-lentz/yammm/internal/diagtest"
	"github.com/simon-lentz/yammm/internal/moduleroot"
	"github.com/simon-lentz/yammm/internal/yammmtest"
	"github.com/simon-lentz/yammm/schema"
)

// The sentences the import-path rule states to a user, one per class.
const (
	controlRule = "an import path holds no control character"
	charRule    = `an import path holds none of the characters : * ? " < > |, which Windows refuses in a file name`
	endRule     = `an import path element ends in neither "." nor a space, which Windows drops from a file name`
	deviceRule  = `an import path element is not a Windows device name (CON, PRN, AUX, NUL, COM or LPT and a digit 1 to 9 or a superscript ¹, ² or ³, CONIN$ or CONOUT$), whatever follows its first "."`
)

// elementRuleRows are import paths, each written as a yammm string literal's
// content, that name another file or none on some host, and the rule each draws.
var elementRuleRows = []struct {
	name, literal, rule string
}{
	{"NUL", `./a\0b`, controlRule},
	{"a control byte", `./a\x01b`, controlRule},
	{"a newline", `./a\nb`, controlRule},
	{"the last C0 control", `./a\x1fb`, controlRule},
	{"a backslash before a control", `./a\\b\x01`, backslashRule},
	{"DEL", `./a\x7fb`, controlRule},
	{"NEL, a C1 control", `./a\u0085b`, controlRule},
	{"a colon", `./a:b`, charRule},
	{"an asterisk", `./a*b`, charRule},
	{"a question mark", `./a?b`, charRule},
	{"a double quote", `./a\"b`, charRule},
	{"a less-than sign", `./a<b`, charRule},
	{"a greater-than sign", `./a>b`, charRule},
	{"a vertical bar", `./a|b`, charRule},
	{"a colon in a path that names no file", `./a:/`, charRule},
	{"a directory ending in a dot", `./dir./x`, endRule + `: "dir."`},
	{"a directory ending in a space", `./dir /x`, endRule},
	{"a module-style directory ending in a dot", `lib./x`, endRule},
	{"CON", `./con`, deviceRule},
	{"CON with an extension", `./CON.txt`, deviceRule},
	{"CON with a space before its dot", `./con .types`, deviceRule},
	{"NUL with spaces before its dot, as a directory", `./nul  .x/y`, deviceRule},
	{"AUX with the extension", `./aux.yammm`, deviceRule},
	{"NUL as a directory", `./Nul/x`, `whatever follows its first ".": "Nul"`},
	{"PRN", `prn`, deviceRule},
	{"COM1", `./com1`, deviceRule},
	{"LPT9", `./LPT9`, deviceRule},
	{"COM5", `./COM5`, deviceRule},
	{"LPT5", `./lpt5.x`, deviceRule},
	{"COM with a superscript two", "./com²", deviceRule},
	{"COM with a superscript one", "./com¹", deviceRule},
	{"LPT with a superscript three", "./lpt³", deviceRule},
	{"CONIN$", `./conin$`, deviceRule},
	{"CONOUT$", `./CONOUT$.x`, deviceRule},
}

// TestImportPath_TheWindowsElementRuleHoldsOnEveryHost holds every import path
// that names another file or none on some host to one E_IMPORT_RESOLVE naming
// its rule, on every host and whatever the sources hold, under a module root on
// disk and under a synthetic root.
func TestImportPath_TheWindowsElementRuleHoldsOnEveryHost(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)
	for _, row := range elementRuleRows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			text := "schema \"main\"\n\nimport \"" + row.literal + "\" as d\n\ntype T {\n\tid String primary\n}\n"

			root := t.TempDir()
			entry := filepath.Join(root, "main.yammm")
			writeHostPathFile(t, entry, text)
			_, onDisk := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), entry, schema.WithModuleRoot(root), schema.WithWarnings(warn))
			})
			requireOneRefusal(t, "a module root on disk", onDisk, row.rule)

			_, synthetic := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{"main.yammm": []byte(text)}, "main.yammm",
					schema.WithSyntheticRoot("embedded://app"), schema.WithWarnings(warn))
			})
			requireOneRefusal(t, "a synthetic root", synthetic, row.rule)
		})
	}
}

// requireOneRefusal holds res to exactly one issue, an E_IMPORT_RESOLVE whose
// message states rule.
func requireOneRefusal(t *testing.T, where string, res diag.Result, rule string) {
	t.Helper()
	issues := slices.Collect(res.Issues())
	if len(issues) != 1 || issues[0].Code() != diag.E_IMPORT_RESOLVE || !strings.Contains(issues[0].Message(), rule) {
		var got []string
		for _, issue := range issues {
			got = append(got, issue.Severity().String()+" "+issue.Code().String()+": "+issue.Message())
		}
		t.Errorf("under %s: want one E_IMPORT_RESOLVE stating %q; got %q", where, rule, got)
	}
}

// TestImportPath_ElementsTheRuleLeavesLoad holds the rule to the names Windows
// takes: a device name's prefix inside a longer name, COM0 and COM10, a leading dot, dots
// inside an element, and a last element ending in a dot or a space, which the
// extension rule follows with ".yammm".
func TestImportPath_ElementsTheRuleLeavesLoad(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"console", "com0", "lpt0", "com10", "lpt", "auxiliary.v2", ".hidden", "a..b", "nulls", "x.", "x ", "a.yammm."} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dep := []byte("schema \"dep\"\n\ntype D {\n\tid String primary\n}\n")
			main := []byte("schema \"main\"\n\nimport \"./" + name + "\" as d\n\ntype T {\n\tid String primary\n\t--> USES (one) d.D\n}\n")
			s, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{name + ".yammm": dep, "main.yammm": main}, "main.yammm",
					schema.WithSyntheticRoot("embedded://app"), schema.WithWarnings(warn))
			})
			if s.IsZero() {
				t.Errorf("import %q was refused: %v", name, diagtest.Err(res))
			}
		})
	}
}

// TestImportPath_ARefusedPathDerivesNoAlias holds two imports the rule refuses,
// each without an as clause, to their own refusals: a refused path derives no
// alias, so no duplicate is drawn, and no root takes a path refused on its text,
// so a defaulted root's message offers no wider one.
func TestImportPath_ARefusedPathDerivesNoAlias(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)
	for _, pair := range [][2]string{{"./x/nul", "./y/nul"}, {"./a:x/lib", "./b:x/lib"}, {"./x./lib", "./y./lib"}, {"./nul", "./nul"}} {
		t.Run(pair[0], func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			entry := filepath.Join(root, "main.yammm")
			writeHostPathFile(t, entry, "schema \"main\"\n\nimport \""+pair[0]+"\"\nimport \""+pair[1]+"\"\n")
			_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), entry, schema.WithWarnings(warn))
			})
			var got []string
			for issue := range res.Issues() {
				got = append(got, issue.Code().String()+": "+issue.Message())
				if issue.Code() != diag.E_IMPORT_RESOLVE || strings.Contains(issue.Message(), "would widen") {
					t.Errorf("want only E_IMPORT_RESOLVE offering no wider root; got %s", got[len(got)-1])
				}
			}
			if len(got) != 2 {
				t.Errorf("want two refusals; got %q", got)
			}
		})
	}
}

// TestImportPath_ANameLongerThanTheHostAllowsNamesNoFile holds an import whose
// element no file on the host can carry to the not-found class: E_IMPORT_RESOLVE
// at the declaration, never a Fatal read failure, under a module root and with
// no module root.
func TestImportPath_ANameLongerThanTheHostAllowsNamesNoFile(t *testing.T) {
	t.Parallel()
	long := "./" + strings.Repeat("n", 300)
	text := "schema \"main\"\n\nimport \"" + long + "\" as d\n\ntype T {\n\tid String primary\n}\n"
	root := t.TempDir()
	entry := filepath.Join(root, "main.yammm")
	writeHostPathFile(t, entry, text)

	_, rooted := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), entry, schema.WithModuleRoot(root), schema.WithWarnings(warn))
	})
	requireOneRefusal(t, "a module root", rooted, "not found")

	_, rootless := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadSourcesWithEntry(t.Context(), map[string][]byte{entry: []byte(text)}, entry, schema.WithWarnings(warn))
	})
	for issue := range rootless.Issues() {
		if issue.Severity() == diag.Fatal || issue.Code() == diag.E_LOAD_IO_FAILURE {
			t.Errorf("with no module root: %s %s: %s", issue.Severity(), issue.Code(), issue.Message())
		}
	}
}

// TestDuplicateImport_ThePathDetailIsThePathAsWritten holds E_DUPLICATE_IMPORT's
// path detail to the second declaration's path as written, as every other import
// diagnostic writes it; the message names the file both reach.
func TestDuplicateImport_ThePathDetailIsThePathAsWritten(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "dep.yammm"), []byte("schema \"dep\"\n\ntype D {\n\tid String primary\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(root, "main.yammm")
	writeHostPathFile(t, entry, "schema \"main\"\n\nimport \"./dep\" as a\nimport \"./dep.yammm\" as b\n\ntype T {\n\tid String primary\n}\n")
	_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.Load(t.Context(), entry, schema.WithModuleRoot(root), schema.WithWarnings(warn))
	})
	found := false
	for issue := range res.Issues() {
		if issue.Code() != diag.E_DUPLICATE_IMPORT {
			continue
		}
		found = true
		for _, d := range issue.Details() {
			if d.Key == diag.DetailKeyImportPath && d.Value != "./dep.yammm" {
				t.Errorf("path detail %q, want the second declaration's path as written, %q", d.Value, "./dep.yammm")
			}
		}
	}
	if !found {
		t.Fatalf("no E_DUPLICATE_IMPORT: %v", diagtest.Err(res))
	}
}

// TestImportPath_AReferenceThroughARefusedPathsAliasDefers holds a reference
// through the alias a refused path would derive to the refusal alone, as one
// through a failed import is held, under Load and LoadString. The alias claims
// no slot: one another declaration holds keeps its binding in either order, so
// a reference through it to a type the import lacks is E_UNKNOWN_TYPE.
func TestImportPath_AReferenceThroughARefusedPathsAliasDefers(t *testing.T) {
	t.Parallel()
	yammmtest.RequireNoModuleRoot(t, moduleroot.Find)
	codes := func(res diag.Result) map[diag.Code]int {
		got := make(map[diag.Code]int)
		for issue := range res.Issues() {
			got[issue.Code()]++
		}
		return got
	}
	tests := []struct {
		name, imports, body string
		want                map[diag.Code]int
	}{
		{"a supertype", "import \"./con\"\n", "type A extends con.B {\n\tid String primary\n}\n", map[diag.Code]int{diag.E_IMPORT_RESOLVE: 1}},
		{"a property's datatype", "import \"./x/nul\"\n", "type A {\n\tid String primary\n\tc nul.Code\n}\n", map[diag.Code]int{diag.E_IMPORT_RESOLVE: 1}},
		{
			"an alias held before", "import \"./dep\" as nul\nimport \"./x/nul\"\n", "type A extends nul.Missing {\n\tid String primary\n}\n",
			map[diag.Code]int{diag.E_IMPORT_RESOLVE: 1, diag.E_UNKNOWN_TYPE: 1},
		},
		{
			"an alias held after", "import \"./x/nul\"\nimport \"./dep\" as nul\n", "type A extends nul.Missing {\n\tid String primary\n}\n",
			map[diag.Code]int{diag.E_IMPORT_RESOLVE: 1, diag.E_UNKNOWN_TYPE: 1},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			if err := os.WriteFile(filepath.Join(root, "dep.yammm"), []byte("schema \"dep\"\n\ntype D {\n\tid String primary\n}\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			text := "schema \"main\"\n\n" + tt.imports + "\n" + tt.body
			entry := filepath.Join(root, "main.yammm")
			writeHostPathFile(t, entry, text)
			_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
				return schema.Load(t.Context(), entry, schema.WithModuleRoot(root), schema.WithWarnings(warn))
			})
			if got := codes(res); !maps.Equal(got, tt.want) {
				t.Errorf("Load: got %v, want %v", got, tt.want)
			}
		})
	}
	_, res := diagtest.Capture(t, func(warn func(diag.Issue)) (schema.Schema, error) {
		return schema.LoadString(t.Context(), "schema \"main\"\n\nimport \"./con\"\n\ntype A extends con.B {\n\tid String primary\n}\n", "main.yammm", schema.WithWarnings(warn))
	})
	if got, want := codes(res), map[diag.Code]int{diag.E_IMPORT_NOT_ALLOWED: 1}; !maps.Equal(got, want) {
		t.Errorf("LoadString: got %v, want %v", got, want)
	}
}
