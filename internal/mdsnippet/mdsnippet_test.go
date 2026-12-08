package mdsnippet

import (
	"slices"
	"strings"
	"testing"
)

// recorder is a [TB] that captures failures instead of reporting them, so each
// gate's failure path can be exercised. A gate is only worth having if it
// fails when it should, and every Assert here is checked in both directions.
type recorder struct{ msgs []string }

func (r *recorder) Helper() {}
func (r *recorder) Errorf(format string, args ...any) {
	r.msgs = append(r.msgs, format)
	_ = args
}
func (r *recorder) failed() bool { return len(r.msgs) > 0 }

func block(tag, content string) Block {
	return Block{Tag: tag, Content: content, File: "test.md", Line: 1}
}

func TestExtract_CollectsTaggedBlocksAndIgnoresOthers(t *testing.T) {
	t.Parallel()
	src := strings.Join([]string{
		"# Doc",
		"```yammm",
		"type A { id UUID primary }",
		"```",
		"```go",
		"func main() {}",
		"```",
		"```text",
		"--> NAME (multiplicity) Target",
		"```",
		"```yammm-invalid",
		"id UUID primary required",
		"```",
	}, "\n")

	blocks := Extract("test.md", src)
	if len(blocks) != 2 {
		t.Fatalf("Extract returned %d blocks, want 2 (go and text must be ignored): %+v", len(blocks), blocks)
	}
	if got, want := blocks[0].Tag, TagYammm; got != want {
		t.Errorf("first block tag = %q, want %q", got, want)
	}
	// The line must point at the OPENING fence so a failure message names a
	// line the reader can search for.
	if got, want := blocks[0].Line, 2; got != want {
		t.Errorf("first block line = %d, want %d (the opening fence)", got, want)
	}
	if got, want := blocks[1].Tag, TagInvalid; got != want {
		t.Errorf("second block tag = %q, want %q", got, want)
	}
	if got, want := blocks[1].Line, 11; got != want {
		t.Errorf("second block line = %d, want %d", got, want)
	}
}

func TestExtract_UnterminatedFenceIsDropped(t *testing.T) {
	t.Parallel()
	// A fence that never closes has no well-defined content, and silently
	// treating the rest of the document as yammm would produce a failure
	// pointing at unrelated prose.
	blocks := Extract("test.md", "```yammm\ntype A { id UUID primary }\n")
	if len(blocks) != 0 {
		t.Errorf("Extract returned %d blocks for an unterminated fence, want 0", len(blocks))
	}
}

func TestWrap_HoistsImportsAboveTheTypeShell(t *testing.T) {
	t.Parallel()
	// An "import plus member line" fragment spans two scopes: the import
	// belongs at schema level and the relation inside a type. Forcing both
	// into the type shell is a syntax error the example did not commit.
	b := block(TagSnippet, "import \"./products\" as products\n--> PRODUCT (one) products.Product\n")

	wrapped := b.WrapForParsing()
	if errs := ParseErrors(wrapped); len(errs) > 0 {
		t.Fatalf("hoisted fragment failed to parse: %v\nwrapped:\n%s", errs, wrapped)
	}

	importAt := strings.Index(wrapped, "import ")
	typeAt := strings.Index(wrapped, "type W {")
	if importAt < 0 || typeAt < 0 {
		t.Fatalf("wrapped output missing import or type shell:\n%s", wrapped)
	}
	if importAt > typeAt {
		t.Errorf("import was not hoisted above the type shell:\n%s", wrapped)
	}
}

func TestWrap_SchemaBearingContentIsUntouched(t *testing.T) {
	t.Parallel()
	content := "schema \"Own\"\ntype A { id UUID primary }\n"
	if got := block(TagSchema, content).WrapForLoading(); got != content {
		t.Errorf("content declaring its own schema was rewritten:\n%s", got)
	}
}

func TestWrap_OnlyLoadingInjectsAPrimaryKey(t *testing.T) {
	t.Parallel()
	b := block(TagSnippet, "name String required\n")

	// The key exists so the synthesized SHELL does not fail E_NO_PRIMARY_KEY
	// and mask the example. Parsing does not need it, and injecting it there
	// would put a line in the parse gate's failure output that the author
	// never wrote.
	if strings.Contains(b.WrapForParsing(), probeKey) {
		t.Error("WrapForParsing injected a primary key; only WrapForLoading should")
	}
	if !strings.Contains(b.WrapForLoading(), probeKey) {
		t.Error("WrapForLoading did not inject a primary key into the synthesized shell")
	}
}

func TestWrap_BlockDeclaringItsOwnTypesKeepsItsOwnKeys(t *testing.T) {
	t.Parallel()
	// A block bringing its own type declarations must not receive the probe
	// key, or an example ABOUT a missing primary key would silently acquire one.
	b := block(TagInvalid, "type Doc {\n    content String required\n}\n")
	if strings.Contains(b.WrapForLoading(), probeKey) {
		t.Errorf("probe key leaked into a block that declares its own types:\n%s", b.WrapForLoading())
	}
}

func TestDiagnosticCode(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		content string
		want    string
		wantOK  bool
	}{
		{"named in a line comment", "// WRONG: E_SYNTAX\nid UUID primary required\n", "E_SYNTAX", true},
		{"warning code", "// drops it: W_ANNOTATION_SHADOWED\nx String\n", "W_ANNOTATION_SHADOWED", true},
		{"no comment", "id UUID primary\n", "", false},
		// Anchored to a comment so a property whose name merely starts with
		// E_ is not mistaken for an expectation.
		{"property named like a code", "E_NOT_A_CODE String required\n", "", false},
		{"named in a block comment", "/* E_UNKNOWN_TYPE */\nx Missing\n", "E_UNKNOWN_TYPE", true},
		{"a line comment's text inside a string", "x String = \"// E_NOT_A_CODE\"\n", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, ok := block(TagSnippet, tc.content).DiagnosticCode()
			if ok != tc.wantOK || got != tc.want {
				t.Errorf("DiagnosticCode() = (%q, %v), want (%q, %v)", got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestAssertParses_ReportsAndSkipsInvalidBlocks(t *testing.T) {
	t.Parallel()

	var r recorder
	if n := AssertParses(&r, []Block{block(TagSnippet, "id UUID primary required\n")}); n != 1 {
		t.Errorf("checked %d blocks, want 1", n)
	}
	if !r.failed() {
		t.Error("AssertParses did not report an unparseable block")
	}

	// The same source under TagInvalid must be skipped: failing to parse is
	// one of the ways an invalid example is allowed to be wrong.
	var r2 recorder
	if n := AssertParses(&r2, []Block{block(TagInvalid, "id UUID primary required\n")}); n != 0 {
		t.Errorf("checked %d invalid blocks, want 0", n)
	}
	if r2.failed() {
		t.Error("AssertParses reported a TagInvalid block; it must skip them")
	}
}

// A block is held to the language's grammar, not to be valid: a constraint
// finding such as an inverted bound is no parse error, and text the parser
// matches and SPEC's Grammar Summary refuses is one.
func TestParseErrors_HoldsTheLanguagesGrammar(t *testing.T) {
	t.Parallel()

	member := func(decl string) string {
		return "schema \"s\"\ntype T {\n\tid String primary\n\t" + decl + "\n}\n"
	}
	for _, src := range []string{member("n Integer[5, 1]"), member("s String[3, 2]")} {
		if got := ParseErrors(src); len(got) != 0 {
			t.Errorf("ParseErrors(%q) = %q, want none", src, got)
		}
	}
	for _, src := range []string{
		member(`e Enum["a"]`),
		member("--> works_at T"),
		"schema \"Vehicle Management\"\n",
	} {
		if got := ParseErrors(src); len(got) != 1 {
			t.Errorf("ParseErrors(%q) = %q, want one error", src, got)
		}
	}

	// The two kinds come back in position order: the syntax error at column 1
	// comes before the Enum's at column 3.
	src := "schema \"s\"\ntype T {\n\tid String primary primary\n\te Enum[\"a\"]\n}\n"
	if got := ParseErrors(src); len(got) != 2 || !strings.HasPrefix(got[0], "line 4:1 ") || !strings.HasPrefix(got[1], "line 4:3 ") {
		t.Errorf("ParseErrors(%q) = %q, want the error at 4:1, then the one at 4:3", src, got)
	}
}

func TestAssertInvalid_ReportsABlockThatLoadsClean(t *testing.T) {
	t.Parallel()

	// The gate's whole purpose: an example labelled WRONG that the loader
	// accepts. If this stops failing, the corpus can drift back to teaching
	// mistakes that are not mistakes.
	var r recorder
	if n := AssertInvalid(&r, []Block{block(TagInvalid, "// WRONG: E_SYNTAX\nname String required\n")}); n != 1 {
		t.Errorf("checked %d blocks, want 1", n)
	}
	if len(r.msgs) != 1 {
		t.Errorf("AssertInvalid reported a block that loads clean %d times, want once: %v", len(r.msgs), r.msgs)
	}

	var r2 recorder
	AssertInvalid(&r2, []Block{block(TagInvalid, "// WRONG: E_SYNTAX\nid UUID primary required\n")})
	if r2.failed() {
		t.Errorf("AssertInvalid reported a genuinely invalid block: %v", r2.msgs)
	}
}

// A WRONG example that fails for a reason other than its lesson, such as a
// type it never declares, holds the lesson to nothing.
func TestAssertInvalid_ReportsAnErrorBesideTheNamedCode(t *testing.T) {
	t.Parallel()

	var r recorder
	AssertInvalid(&r, []Block{block(TagInvalid,
		"// WRONG: E_INVALID_COMPOSITION_TARGET\ntype Address {\n\tstreet String\n}\ntype P {\n\tid UUID primary\n\t*-> HOME (one) Address\n}\n")})
	if !r.failed() {
		t.Error("AssertInvalid did not report a block that also fails with E_NO_PRIMARY_KEY")
	}

	var r2 recorder
	AssertInvalid(&r2, []Block{block(TagInvalid,
		"// WRONG: E_INVALID_COMPOSITION_TARGET\ntype Address {\n\tid UUID primary\n}\ntype P {\n\tid UUID primary\n\t*-> HOME (one) Address\n}\n")})
	if r2.failed() {
		t.Errorf("AssertInvalid reported a block that fails with its named code alone: %v", r2.msgs)
	}

	// The named code is the first of the two the load draws.
	var r3 recorder
	AssertInvalid(&r3, []Block{block(TagInvalid,
		"// WRONG: E_NO_PRIMARY_KEY\ntype Address {\n\tstreet String\n}\ntype P {\n\tid UUID primary\n\t*-> HOME (one) Address\n}\n")})
	if !r3.failed() {
		t.Error("AssertInvalid did not report a block that also fails with E_INVALID_COMPOSITION_TARGET")
	}

	// The load fails with one code, and not the one the block names.
	var r4 recorder
	AssertInvalid(&r4, []Block{block(TagInvalid, "// WRONG: E_NO_PRIMARY_KEY\nid UUID primary required\n")})
	if !r4.failed() {
		t.Error("AssertInvalid did not report a block that fails with E_SYNTAX alone")
	}
}

func TestAssertInvalid_ReportsABlockThatNamesNoCode(t *testing.T) {
	t.Parallel()

	var r recorder
	AssertInvalid(&r, []Block{block(TagInvalid, "// WRONG\nid UUID primary required\n")})
	if len(r.msgs) != 1 || !strings.Contains(r.msgs[0], "names no diagnostic code") {
		t.Errorf("AssertInvalid did not report a WRONG example as naming no code: %v", r.msgs)
	}
}

// A block the parse gate skips cannot be skipped here: a WRONG example the gate
// does not load is one whose lesson nothing holds.
func TestAssertInvalid_RefusesABlockItWouldSkip(t *testing.T) {
	t.Parallel()

	for _, content := range []string{
		"// WRONG: E_SYNTAX\n$self.name\n",
		"// WRONG: E_SYNTAX\nschema \"a\"\nschema \"b\"\n",
	} {
		var r recorder
		if n := AssertInvalid(&r, []Block{block(TagInvalid, content)}); n != 1 {
			t.Errorf("checked %d blocks, want 1", n)
		}
		if !r.failed() {
			t.Errorf("AssertInvalid did not refuse a block SkipReason names: %q", content)
		}
	}
}

// Each import's stand-in is keyed as the loader keys it and named apart from
// every other schema of the load, the entry's own included.
func TestAssertLoads_GivesEachImportAStandInOfItsOwn(t *testing.T) {
	t.Parallel()

	for _, content := range []string{
		"schema \"S\"\nimport \"./imported2\" as a\nimport \"./9lib\" as b\ntype T {\n  id UUID primary\n}\n",
		"schema \"S\"\nimport \"./S\" as s\ntype T {\n  id UUID primary\n}\n",
	} {
		var r recorder
		if n := AssertLoads(&r, []Block{block(TagSchema, content)}); n != 1 {
			t.Errorf("checked %d blocks, want 1", n)
		}
		if r.failed() {
			t.Errorf("a block whose imports each name a schema of their own did not load clean: %q: %v", content, r.msgs)
		}
	}

	// NFC and NFD spell one key, so the block draws the loader's own answer.
	nfd := "// WRONG: E_DUPLICATE_IMPORT\nschema \"S\"\nimport \"./caf\u00e9\" as a\nimport \"./cafe\u0301\" as b\ntype T {\n  id UUID primary\n}\n"
	var r recorder
	AssertInvalid(&r, []Block{block(TagInvalid, nfd)})
	if r.failed() {
		t.Errorf("two spellings of one import did not draw E_DUPLICATE_IMPORT alone: %v", r.msgs)
	}
}

// Each import draws the loader's own answer for its path: a stand-in keyed as
// the loader keys it, named apart from every other schema, or none where the
// loader refuses the path.
func TestLoad_DrawsTheLoadersAnswerForEachImport(t *testing.T) {
	t.Parallel()

	use := "type T {\n  id UUID primary\n}\n"
	for imports, want := range map[string]string{
		"import \"C:/shared/types\" as t\n":                                               "E_PATH_ESCAPE",
		"import \"./shared\\\\types\" as t\n":                                             "E_IMPORT_RESOLVE",
		"import \"/abs/users\" as u\n":                                                    "E_PATH_ESCAPE",
		"import \"./users.yammm\" as u\n":                                                 "",
		"import \"./users\" as u\nimport \"./users\" as v\nimport \"./imported2\" as w\n": "E_DUPLICATE_IMPORT",
		"import \"./my-types\" as m\n":                                                    "",
		"import \"./a/users\" as a\nimport \"./b/users\" as b\n":                          "",
		"import \"./1x\" as a\nimport \"./2y\" as b\n":                                    "",
		"import \"./Test\" as t\n":                                                        "",
	} {
		src := "schema \"Test\"\n" + imports + use
		if got := strings.Join(distinctCodes(load(src).all), " "); got != want {
			t.Errorf("load(%q) draws [%s], want [%s]", imports, got, want)
		}
	}
}

// A multi-file example holds two schema declarations; the word in a comment or
// a string declares nothing.
func TestBlock_SkipReasonCountsSchemaDeclarations(t *testing.T) {
	t.Parallel()

	for content, want := range map[string]string{
		"schema \"a\"\nschema \"b\"\n":                                                                     "multi-file example",
		"schema \"a\"\n/* doc */ schema\n  // note\n  \"b\"\n":                                             "multi-file example",
		"// WRONG -- a schema name must be an identifier: E_INVALID_NAME\nschema \"Vehicle Management\"\n": "",
		"schema \"a\"\ntype T {\n  id String primary\n  note String = \"schema \\\"x\\\"\"\n}\n":           "",
		"schema \"a\"\ntype T {\n  id String primary\n}\nschema /* b */ \"b\"\n":                           "",
	} {
		if got := block(TagInvalid, content).SkipReason(); got != want {
			t.Errorf("SkipReason(%q) = %q, want %q", content, got, want)
		}
	}
}

// An import resolves to an empty schema, so a block that imports fails with
// the error of its own lines, not with the import's refusal.
func TestAssertInvalid_LoadsAnImportAsAnEmptySchema(t *testing.T) {
	t.Parallel()

	var r recorder
	AssertInvalid(&r, []Block{block(TagInvalid,
		"// WRONG -- User is not in scope without prefix: E_UNKNOWN_TYPE\nimport \"./users\" as users\n--> CREATED_BY (one) User\n")})
	if r.failed() {
		t.Errorf("AssertInvalid reported a block that fails with its named code alone: %v", r.msgs)
	}

	var r2 recorder
	AssertInvalid(&r2, []Block{block(TagInvalid,
		"// WRONG: E_UNKNOWN_TYPE\nimport \"./users\" as users\n--> CREATED_BY (one) users.User\n")})
	if r2.failed() {
		t.Errorf("AssertInvalid reported a reference into an empty imported schema: %v", r2.msgs)
	}

	var r3 recorder
	AssertInvalid(&r3, []Block{block(TagInvalid,
		"// WRONG: E_UNKNOWN_TYPE\nimport \"./users\" as users\nname String required\n")})
	if !slices.ContainsFunc(r3.msgs, func(m string) bool { return strings.Contains(m, "loads CLEAN") }) {
		t.Errorf("AssertInvalid read the import's refusal as the block's error: %v", r3.msgs)
	}
}

func TestAssertLoads_ReportsAFailingSchemaBlock(t *testing.T) {
	t.Parallel()

	var r recorder
	AssertLoads(&r, []Block{block(TagSchema, "state String @nosuchannotation\n")})
	if !r.failed() {
		t.Error("AssertLoads did not report a yammm-schema block that fails to load")
	}

	var r2 recorder
	if n := AssertLoads(&r2, []Block{block(TagSchema, "state String @index\n")}); n != 1 {
		t.Errorf("checked %d blocks, want 1", n)
	}
	if r2.failed() {
		t.Errorf("AssertLoads reported a clean block: %v", r2.msgs)
	}
}

// A complete model is held to load clean: a warning is a defect of the example.
func TestAssertLoads_ReportsAWarning(t *testing.T) {
	t.Parallel()

	var r recorder
	AssertLoads(&r, []Block{block(TagSchema,
		"schema \"main\"\nabstract type Tracked {\n\tfirst_seen Timestamp required @writeOnce\n}\ntype Shadowed extends Tracked {\n\tid String primary\n\tfirst_seen Timestamp required\n}\n")})
	if !r.failed() {
		t.Error("AssertLoads did not report a yammm-schema block that draws W_ANNOTATION_SHADOWED")
	}
}

// TestAssertDocumentedDiagnostics_ReadsAWarningCode pins that a block naming a
// warning code passes when the load raises that warning, which reaches the gate
// through the load's warning callback, not its error.
func TestAssertDocumentedDiagnostics_ReadsAWarningCode(t *testing.T) {
	t.Parallel()

	var r recorder
	AssertDocumentedDiagnostics(&r, []Block{
		block(TagSchema, "// drops it: W_ANNOTATION_SHADOWED\nschema \"main\"\nabstract type Tracked {\n\tfirst_seen Timestamp required @writeOnce\n}\ntype Shadowed extends Tracked {\n\tid String primary\n\tfirst_seen Timestamp required\n}\n"),
	})
	if r.failed() {
		t.Errorf("AssertDocumentedDiagnostics reported a block whose warning the load raises: %v", r.msgs)
	}
}

// AssertInvalid judges a TagInvalid block's code exactly, and a block the
// parse gate skips is no block of any gate here.
func TestAssertDocumentedDiagnostics_SkipsAnInvalidAndASkippedBlock(t *testing.T) {
	t.Parallel()

	for _, b := range []Block{
		block(TagInvalid, "// WRONG: E_NO_PRIMARY_KEY\nid UUID primary required\n"),
		block(TagSnippet, "// E_UNKNOWN_TYPE\n$self.name\n"),
	} {
		var r recorder
		if n := AssertDocumentedDiagnostics(&r, []Block{b}); n != 0 || r.failed() {
			t.Errorf("AssertDocumentedDiagnostics checked %q: n = %d, %v", b.Content, n, r.msgs)
		}
	}
}

func TestAssertDocumentedDiagnostics_ReportsAWrongCode(t *testing.T) {
	t.Parallel()

	var r recorder
	AssertDocumentedDiagnostics(&r, []Block{
		block(TagSnippet, "// claims the wrong code: E_NO_PRIMARY_KEY\nid UUID primary required\n"),
	})
	if !r.failed() {
		t.Error("AssertDocumentedDiagnostics did not report a block naming a code the loader never produced")
	}

	var r2 recorder
	AssertDocumentedDiagnostics(&r2, []Block{
		block(TagSnippet, "// parse error: E_SYNTAX\nid UUID primary required\n"),
	})
	if r2.failed() {
		t.Errorf("AssertDocumentedDiagnostics reported a correctly-coded block: %v", r2.msgs)
	}
}
