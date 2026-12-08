package parse

import (
	"io/fs"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alecthomas/participle/v2/lexer"

	"github.com/simon-lentz/yammm/internal/raceskip"
)

// lexers holds the two definitions under comparison: participle's stateful
// lexer over the rule table, the oracle, and [definition].
type lexers struct {
	oracle *lexer.StatefulDefinition
	def    *definition
}

func newLexers(tb testing.TB) lexers {
	tb.Helper()
	oracle, err := lexer.New(rules)
	if err != nil {
		tb.Fatal(err)
	}
	def, err := newDefinition(rules)
	if err != nil {
		tb.Fatal(err)
	}
	return lexers{oracle, def}
}

func (l lexers) definitionTokens(tb testing.TB, src string) []lexer.Token {
	tb.Helper()
	lx, err := l.def.LexString("", src)
	if err != nil {
		tb.Fatal(err)
	}
	return drain(tb, lx)
}

func drain(tb testing.TB, lx lexer.Lexer) []lexer.Token {
	tb.Helper()
	var out []lexer.Token
	for {
		tok, err := lx.Next()
		if err != nil {
			tb.Fatal(err)
		}
		out = append(out, tok)
		if tok.EOF() {
			return out
		}
	}
}

// assertSame holds both of the definition's entry points to participle's
// tokens for src.
func (l lexers) assertSame(tb testing.TB, src string) {
	tb.Helper()
	lx, err := l.oracle.LexString("", src)
	if err != nil {
		tb.Fatal(err)
	}
	want := drain(tb, lx)
	fromReader, err := l.def.Lex("", strings.NewReader(src))
	if err != nil {
		tb.Fatal(err)
	}
	for entry, got := range map[string][]lexer.Token{
		"LexString": l.definitionTokens(tb, src),
		"Lex":       drain(tb, fromReader),
	} {
		if len(got) != len(want) {
			tb.Fatalf("%s(%q): %d tokens, participle lexes %d", entry, src, len(got), len(want))
		}
		for i := range want {
			if got[i] != want[i] {
				tb.Fatalf("%s(%q): token %d is %#v, participle lexes %#v", entry, src, i, got[i], want[i])
			}
		}
	}
}

func TestDefinition_NumbersSymbolsAsParticiple(t *testing.T) {
	l := newLexers(t)
	if !maps.Equal(l.def.Symbols(), l.oracle.Symbols()) {
		t.Fatalf("symbols %v, participle numbers %v", l.def.Symbols(), l.oracle.Symbols())
	}
}

// The alphabet holds every opener and closer of the unbounded rules, both
// line breaks, an escape's backslash, and bytes that are not valid UTF-8.
func TestDefinition_LexesRandomSourcesAsParticiple(t *testing.T) {
	// The sources are lexed on one goroutine, and the detector multiplies each
	// lex thirtyfold.
	raceskip.Skip(t)
	alphabet := []string{"/", "*", `\`, `"`, `'`, "\n", "\r", "a", " ", "0", ".", "b", "x", "\xff", "é", "-", ">", "$", "e"}
	l := newLexers(t)
	rng := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // a fixed seed makes the sources repeatable
	n := 30_000
	if testing.Short() {
		n = 3_000
	}
	for range n {
		var sb strings.Builder
		for range rng.IntN(24) {
			sb.WriteString(alphabet[rng.IntN(len(alphabet))])
		}
		l.assertSame(t, sb.String())
	}
}

func TestDefinition_LexesTheModulesSchemasAsParticiple(t *testing.T) {
	l := newLexers(t)
	var files int
	err := filepath.WalkDir("../..", func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.IsDir() && (e.Name() == "node_modules" || strings.HasPrefix(e.Name(), ".") && path != "../..") {
			return filepath.SkipDir
		}
		if e.IsDir() || filepath.Ext(path) != ".yammm" {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files++
		l.assertSame(t, string(b))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files < 100 {
		t.Fatalf("lexed %d schema files; the module holds hundreds", files)
	}
}

func FuzzDefinition_LexesAsParticiple(f *testing.F) {
	for _, seed := range []string{"", "/*", "/* a */ b", `"\"`, `'\'`, `/\/`, "/a/ /b", "\"a\r\nb\"", "\xff/*\n*/"} {
		f.Add(seed)
	}
	l := newLexers(f)
	f.Fuzz(func(t *testing.T, src string) {
		l.assertSame(t, src)
	})
}

// Each opener, a backslash, then every byte, then an escaped opener of the
// same kind: a failed scan's bound depends on which bytes its escape set
// takes, and a later opener inside a bound too far out is skipped.
func TestDefinition_LexesEveryEscapeAsParticiple(t *testing.T) {
	l := newLexers(t)
	for _, opener := range []string{`"`, "'", "/"} {
		for b := range 256 {
			l.assertSame(t, opener+`\`+string([]byte{byte(b)})+`\`+opener+"x"+opener)
		}
	}
}

func TestDefinition_RefusesATableParticipleLexesOtherwise(t *testing.T) {
	word := lexer.Rule{Name: "Word", Pattern: `[a-z]+`}
	for name, table := range map[string]lexer.Rules{
		"two states":        {"Root": {word}, "Other": {word}},
		"no rule":           {"Root": {}},
		"a name twice":      {"Root": {word, word}},
		"an action":         {"Root": {{Name: "Word", Pattern: `[a-z]+`, Action: lexer.Push("Root")}}},
		"a lower-case name": {"Root": {{Name: "word", Pattern: `[a-z]+`}}},
	} {
		if _, err := newDefinition(table); err == nil {
			t.Errorf("%s: newDefinition accepted the table", name)
		}
	}
	// participle keeps the tokens of every name whose first byte it does not
	// read as a lower-case letter.
	for _, name := range []string{"_Word", "1Word", "\u05d0Word"} {
		table := lexer.Rules{"Root": {{Name: name, Pattern: `[a-z]+`}}}
		if _, err := newDefinition(table); err != nil {
			t.Errorf("%q: %v", name, err)
		}
	}
}

// Each source opens an unbounded rule many times and never closes it. A lex
// that rescans from every opener costs the square of the source's length,
// which at this size outlasts the test's timeout; a lex that records what a
// failed scan proved costs its length.
func TestLex_UnterminatedOpenersLexInLinearTime(t *testing.T) {
	t.Parallel()
	// Each source is lexed on one goroutine, and the detector multiplies each
	// lex past the package's timeout on CI's runners.
	raceskip.Skip(t)
	const size = 1 << 20
	line := func(opener, step string) string { return opener + strings.Repeat(step, size/len(step)) }
	sources := map[string]string{
		"unterminated block comments":  strings.Repeat("/* a\n", size/5),
		"escaped quotes":               line(`"`, `\"`),
		"escaped singles":              line("'", `\'`),
		"escaped slashes":              line("/", `\/`),
		"escaped quotes after n":       line(`"`, `\n\"`),
		"escaped quotes after b":       line(`"`, `\b\"`),
		"escaped quotes after singles": line(`"`, `'\"`),
		"escaped singles after t":      line("'", `\t\'`),
		"a string opener per line":     strings.Repeat("\"a\n", size/3),
		"every opener on one line":     strings.Repeat(`/*"'/\"`, size/7),
		"each literal kind open":       line(`/"'`, `\"\'`),
	}
	l := newLexers(t)
	for name, src := range sources {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if toks := l.definitionTokens(t, src); !toks[len(toks)-1].EOF() {
				t.Fatal("the lex did not reach the end of the source")
			}
			l.assertSame(t, src[:2048])
		})
	}
}
