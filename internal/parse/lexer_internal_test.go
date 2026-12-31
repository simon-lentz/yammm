package parse

import (
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alecthomas/participle/v2/lexer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/gittree"
	"github.com/simon-lentz/yammm/internal/raceskip"
)

// lexers holds participle's stateful lexer over the rule table, the oracle, beside [definition].
type lexers struct {
	oracle *lexer.StatefulDefinition
	def    *definition
}

func newLexers(tb testing.TB) lexers {
	tb.Helper()
	oracle, err := lexer.New(rules)
	require.NoError(tb, err)
	def, err := newDefinition(rules)
	require.NoError(tb, err)
	return lexers{oracle, def}
}

// drain returns every token of lx, the end-of-input token last.
func drain(tb testing.TB, lx lexer.Lexer, err error) []lexer.Token {
	tb.Helper()
	require.NoError(tb, err)
	var out []lexer.Token
	for {
		tok, err := lx.Next()
		require.NoError(tb, err)
		out = append(out, tok)
		if tok.EOF() {
			return out
		}
	}
}

// assertSame holds both of the definition's entry points to participle's tokens for src.
func (l lexers) assertSame(tb testing.TB, src string) {
	tb.Helper()
	oracle, err := l.oracle.LexString("", src)
	want := drain(tb, oracle, err)
	fromString, err := l.def.LexString("", src)
	require.Equal(tb, want, drain(tb, fromString, err), "LexString(%q)", src)
	fromReader, err := l.def.Lex("", strings.NewReader(src))
	require.Equal(tb, want, drain(tb, fromReader, err), "Lex(%q)", src)
}

func TestDefinition_NumbersSymbolsAsParticiple(t *testing.T) {
	t.Parallel()
	l := newLexers(t)
	assert.Equal(t, l.oracle.Symbols(), l.def.Symbols())
}

// The alphabet holds every opener and closer of the unbounded rules, both line breaks, an escape's backslash,
// and bytes that are not valid UTF-8.
func TestDefinition_LexesRandomSourcesAsParticiple(t *testing.T) {
	t.Parallel()
	// The sources are lexed on one goroutine, and the detector multiplies each lex thirtyfold.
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
	t.Parallel()
	// The schemas are lexed on one goroutine, and the detector multiplies each lex.
	raceskip.Skip(t)
	const root = "../.."
	tracked, err := gittree.Files(root)
	require.NoError(t, err)
	l := newLexers(t)
	var schemas int
	for _, name := range tracked {
		if filepath.Ext(name) != ".yammm" {
			continue
		}
		schemas++
		src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		require.NoError(t, err)
		l.assertSame(t, string(src))
	}
	assert.Greater(t, schemas, 100)
}

func FuzzDefinition_LexesAsParticiple(f *testing.F) {
	for _, seed := range []string{"", "/*", "/* a */ b", `"\"`, `'\'`, `/\/`, "/a/ /b", "\"a\r\nb\"", "\xff/*\n*/"} {
		f.Add(seed)
	}
	l := newLexers(f)
	f.Fuzz(func(t *testing.T, src string) { l.assertSame(t, src) })
}

// A failed scan's bound depends on which bytes its escape set takes, and a later opener inside a bound too far
// out is skipped.
func TestDefinition_LexesEveryEscapeAsParticiple(t *testing.T) {
	t.Parallel()
	l := newLexers(t)
	for _, opener := range []string{`"`, "'", "/"} {
		for b := range 256 {
			l.assertSame(t, opener+`\`+string([]byte{byte(b)})+`\`+opener+"x"+opener)
		}
	}
}

func TestDefinition_RefusesATableParticipleLexesOtherwise(t *testing.T) {
	t.Parallel()
	word := lexer.Rule{Name: "Word", Pattern: `[a-z]+`}
	for name, table := range map[string]lexer.Rules{
		"two states":        {"Root": {word}, "Other": {word}},
		"no rule":           {"Root": {}},
		"a name twice":      {"Root": {word, word}},
		"an action":         {"Root": {{Name: "Word", Pattern: `[a-z]+`, Action: lexer.Push("Root")}}},
		"a lower-case name": {"Root": {{Name: "word", Pattern: `[a-z]+`}}},
		"a broken pattern":  {"Root": {{Name: "Word", Pattern: `[a-z`}}},
	} {
		_, err := newDefinition(table)
		require.Error(t, err, name)
	}
	// participle keeps the tokens of every name whose first byte it does not read as a lower-case letter.
	for _, name := range []string{"_Word", "1Word", "\u05d0Word"} {
		_, err := newDefinition(lexer.Rules{"Root": {{Name: name, Pattern: `[a-z]+`}}})
		require.NoError(t, err, name)
	}
}

// The table's last rule takes any rune, so only a defect in the table leaves text that no rule matches.
func TestDefinition_FailsWhereNoRuleTakesText(t *testing.T) {
	t.Parallel()
	for _, pattern := range []string{`[a-z]+`, `[a-z]*`} {
		def, err := newDefinition(lexer.Rules{"Root": {{Name: "Word", Pattern: pattern}}})
		require.NoError(t, err, pattern)
		lx, err := def.LexString("", "a1")
		require.NoError(t, err, pattern)
		_, err = lx.Next()
		require.NoError(t, err, pattern)
		_, err = lx.Next()
		require.Error(t, err, pattern)
	}
}

// A lex that rescans from every opener costs the square of the source's length, which at this size outlasts the
// test's timeout.
func TestLex_UnterminatedOpenersLexInLinearTime(t *testing.T) {
	t.Parallel()
	// Each source is lexed on one goroutine, and the detector multiplies each lex past CI's timeout.
	raceskip.Skip(t)
	const size = 1 << 20
	line := func(opener, step string) string { return opener + strings.Repeat(step, size/len(step)) }
	l := newLexers(t)
	for name, src := range map[string]string{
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
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			lx, err := l.def.LexString("", src)
			drain(t, lx, err)
			l.assertSame(t, src[:2048])
		})
	}
}
