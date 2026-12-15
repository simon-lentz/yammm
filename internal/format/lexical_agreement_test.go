package format

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Phase 1 builds the record from the tokens it emits, and recordLines from a parse of the finished text, so a
// disagreement is a defect in one of them.
func TestLexicalRecordAgreesWithLexer(t *testing.T) {
	t.Parallel()

	fixtures := agreementCorpus(t)
	if len(fixtures) < 30 {
		t.Fatalf("agreement corpus is %d fixtures; the walk is not reaching testdata", len(fixtures))
	}

	for _, path := range fixtures {
		t.Run(path, func(t *testing.T) {
			t.Parallel()

			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read fixture: %v", err)
			}
			emitted, _, err := lexicalLines(string(src))
			if err != nil {
				t.Skipf("fixture does not parse: %v", err)
			}
			independent := recordLines(joinLines(emitted))

			if len(emitted) != len(independent) {
				t.Fatalf("phase 1 produced %d lines, the lexer sees %d", len(emitted), len(independent))
			}
			for i := range emitted {
				compareRecords(t, i, emitted[i], independent[i])
			}
		})
	}
}

// Each source is formatted twice, because phase 3 rebuilds a construct without changing it only over
// formatted text.
func TestPhaseRecordsAgreeWithLexer(t *testing.T) {
	t.Parallel()

	checked := 0
	for _, path := range agreementCorpus(t) {
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read fixture: %v", err)
		}
		ls, _, err := lexicalLines(string(src))
		if err != nil {
			continue
		}
		for pass, text := range []string{string(src), rewrite(ls)} {
			checked++
			t.Run(path+"#pass"+strconv.Itoa(pass+1), func(t *testing.T) {
				t.Parallel()
				lines, _, err := lexicalLines(text)
				if err != nil {
					t.Fatalf("formatted output does not parse: %v", err)
				}
				collapsed := collapseBlankLines(lines)
				agreeWithLexer(t, "phase 3 reads", collapsed)
				agreeWithLexer(t, "phase 4 reads", recordsAfterWrap(collapsed, wrapLongLines(collapsed)))
			})
		}
	}
	if checked < 60 {
		t.Fatalf("checked %d sources; the corpus walk is not reaching testdata", checked)
	}
}

func agreeWithLexer(t *testing.T, boundary string, ls []line) {
	t.Helper()
	independent := recordLines(joinLines(ls))
	if len(ls) != len(independent) {
		t.Fatalf("%s %d lines, the lexer sees %d", boundary, len(ls), len(independent))
	}
	for i := range ls {
		if ls[i].class != independent[i].class || ls[i].lex.commentAt != independent[i].lex.commentAt ||
			ls[i].lex.expr != independent[i].lex.expr || ls[i].lex.member != independent[i].lex.member ||
			ls[i].lex.enumAt != independent[i].lex.enumAt || ls[i].lex.extendsAt != independent[i].lex.extendsAt {
			t.Errorf("%s line %d %q: class %v commentAt %d expr %v member %+v enumAt %d extendsAt %d, the tree says class %v commentAt %d expr %v member %+v enumAt %d extendsAt %d",
				boundary, i, ls[i].text, ls[i].class, ls[i].lex.commentAt, ls[i].lex.expr, ls[i].lex.member, ls[i].lex.enumAt, ls[i].lex.extendsAt,
				independent[i].class, independent[i].lex.commentAt, independent[i].lex.expr, independent[i].lex.member, independent[i].lex.enumAt, independent[i].lex.extendsAt)
		}
	}
}

func compareRecords(t *testing.T, i int, emitted, independent line) {
	t.Helper()
	if emitted.text != independent.text {
		t.Errorf("line %d: text %q vs %q", i, emitted.text, independent.text)
		return
	}
	if emitted.class != independent.class {
		t.Errorf("line %d %q: class %v, lexer says %v", i, emitted.text, emitted.class, independent.class)
	}
	if emitted.lex.commentAt != independent.lex.commentAt {
		t.Errorf("line %d %q: commentAt %d, lexer says %d",
			i, emitted.text, emitted.lex.commentAt, independent.lex.commentAt)
	}
	if emitted.lex.expr != independent.lex.expr {
		t.Errorf("line %d %q: expr %v, the tree says %v", i, emitted.text, emitted.lex.expr, independent.lex.expr)
	}
	if emitted.lex.member != independent.lex.member {
		t.Errorf("line %d %q: member %+v, the tree says %+v", i, emitted.text, emitted.lex.member, independent.lex.member)
	}
	if emitted.lex.enumAt != independent.lex.enumAt {
		t.Errorf("line %d %q: enumAt %d, the tree says %d", i, emitted.text, emitted.lex.enumAt, independent.lex.enumAt)
	}
	if emitted.lex.extendsAt != independent.lex.extendsAt {
		t.Errorf("line %d %q: extendsAt %d, the tree says %d", i, emitted.text, emitted.lex.extendsAt, independent.lex.extendsAt)
	}
	if emitted.lex.endsHeader != independent.lex.endsHeader || emitted.lex.endsImport != independent.lex.endsImport {
		t.Errorf("line %d %q: ends header %v and import %v, the tree says %v and %v", i, emitted.text,
			emitted.lex.endsHeader, emitted.lex.endsImport, independent.lex.endsHeader, independent.lex.endsImport)
	}
	if len(emitted.lex.literals) != len(independent.lex.literals) {
		t.Errorf("line %d %q: %d literals, lexer says %d",
			i, emitted.text, len(emitted.lex.literals), len(independent.lex.literals))
		return
	}
	for j, lit := range emitted.lex.literals {
		if lit != independent.lex.literals[j] {
			t.Errorf("line %d %q: literal %d is %v, lexer says %v",
				i, emitted.text, j, lit, independent.lex.literals[j])
		}
	}
}

func agreementCorpus(t *testing.T) []string {
	t.Helper()
	var found []string
	err := filepath.WalkDir("testdata", func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(path, ".yammm") {
			found = append(found, filepath.ToSlash(path))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking testdata: %v", err)
	}
	return found
}
