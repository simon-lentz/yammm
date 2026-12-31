package format

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/simon-lentz/yammm/internal/gittree"
	"github.com/simon-lentz/yammm/internal/parse"
	"github.com/simon-lentz/yammm/internal/raceskip"
	"github.com/simon-lentz/yammm/location"
	"github.com/simon-lentz/yammm/schema"
)

// corpus returns the text of each schema under testdata by its path.
func corpus(t *testing.T) map[string]string {
	t.Helper()
	texts := map[string]string{}
	require.NoError(t, filepath.WalkDir("testdata", func(path string, _ fs.DirEntry, err error) error {
		if err != nil || !strings.HasSuffix(path, ".yammm") {
			return err
		}
		src, err := os.ReadFile(path)
		texts[path] = string(src)
		return err
	}))
	require.NotEmpty(t, texts)
	return texts
}

var (
	operators  = regexp.MustCompile("[ \t]*(&&|\\|\\|)[ \t]*")
	lineEnds   = regexp.MustCompile("(?m)([^\n])$")
	blockStart = regexp.MustCompile(`/\*`)
)

// variants returns src with changes that a formatter reading text in place of tokens mishandles. A variant
// need not parse.
func variants(src string) map[string]string {
	return map[string]string{
		"as it stands":                       src,
		"no space around operators":          operators.ReplaceAllString(src, "$1"),
		"a comment of brackets a line":       lineEnds.ReplaceAllString(src, "$1 // c ] { \"q\""),
		"a comment ending in a brace":        lineEnds.ReplaceAllString(src, "$1 // c {"),
		"a blank line in each block comment": blockStart.ReplaceAllString(src, "/*\n\n"),
	}
}

func TestSource_HoldsItsPropertiesOnEachVariant(t *testing.T) {
	t.Parallel()
	// Each variant is formatted on one goroutine, and the detector multiplies each lex.
	raceskip.Skip(t)
	for path, src := range corpus(t) {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			for name, variant := range variants(src) {
				err := checkSource(variant)
				if _, unparsed := errors.AsType[*SyntaxError](err); unparsed && variant != src {
					continue
				}
				assert.NoError(t, err, name)
			}
		})
	}
}

// FuzzSource also holds a source that loads to its structural hash. Its seeds are the module's schemas.
func FuzzSource(f *testing.F) {
	// The seeds are formatted on one goroutine, and the detector multiplies each pass.
	raceskip.Skip(f)
	const root = "../.."
	files, err := gittree.Files(root)
	require.NoError(f, err)
	seeds := 0
	for _, name := range files {
		if !strings.HasSuffix(name, ".yammm") {
			continue
		}
		src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		// The index can name a file that the work tree no longer holds.
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		require.NoError(f, err)
		f.Add(string(src))
		seeds++
	}
	require.Positive(f, seeds)
	f.Fuzz(func(t *testing.T, src string) {
		err := checkSource(src)
		if _, unparsed := errors.AsType[*SyntaxError](err); unparsed {
			return
		}
		require.NoError(t, err)
		before, err := schema.LoadString(t.Context(), src, "s.yammm")
		if err != nil {
			return
		}
		out, err := Source([]byte(src))
		require.NoError(t, err)
		after, err := schema.LoadString(t.Context(), string(out), "s.yammm")
		require.NoError(t, err)
		require.Equal(t, schema.StructuralHash(before), schema.StructuralHash(after), "%s", out)
	})
}

// checkSource formats src, and returns an error unless the output holds the tokens of src, is laid out as the
// package documents and formats to itself.
func checkSource(src string) error {
	out, err := Source([]byte(src))
	if err != nil {
		return err
	}
	normalized := lineEndingReplacer.Replace(src)
	if err := preservesTokens(normalized, parse.Lex(normalized), string(out)); err != nil {
		return err
	}
	again, err := Source(out)
	if err != nil {
		// Not wrapped, since a caller reads a [SyntaxError] as a fault of src.
		return errors.New("the output does not format: " + err.Error())
	}
	if string(again) != string(out) {
		return fmt.Errorf("the second pass changes\n%s\nto\n%s", out, again)
	}
	return checkLayout(string(out))
}

// checkLayout judges out from a parse of its own: a blank line follows the header and the last import, the
// types of a run of properties share a column and so do their first annotations, and a long invariant on one
// line has no operator to wrap at.
func checkLayout(out string) error {
	file, _, _ := parse.LexAndParse(out, location.SourceID{})
	lines := strings.Split(out, "\n")
	ends := []location.Span{file.Span}
	if len(file.Imports) > 0 {
		ends = append(ends, file.Imports[len(file.Imports)-1].Span)
	}
	for _, s := range ends {
		if after := s.End.Line; after < len(lines) && lines[after] != "" {
			return fmt.Errorf("no blank line before line %d:\n%s", after+1, out)
		}
	}
	for _, typ := range file.Types {
		bodies := [][]*parse.Property{typ.Properties}
		for _, r := range typ.Relations {
			bodies = append(bodies, r.Properties)
		}
		for _, body := range bodies {
			if line := unaligned(out, body); line != 0 {
				return fmt.Errorf("line %d is not aligned:\n%s", line, out)
			}
		}
		for _, inv := range typ.Invariants {
			at := inv.Span.Start.Line
			if at == inv.Span.End.Line && displayWidth(lines[at-1]) > lineWidthThreshold &&
				wrapsAt(out[inv.MessageSpan.End.Offset:inv.Span.End.Offset]) {
				return fmt.Errorf("the invariant on line %d is not wrapped:\n%s", at, out)
			}
		}
	}
	return nil
}

// unaligned returns the line of the first property whose type, or first annotation, starts in another column
// than its run's, or 0. A type that does not stand whole on its property's line is in no run.
func unaligned(out string, body []*parse.Property) int {
	line, column, annotated := 0, 0, 0
	for _, p := range body {
		at, typ := p.Span.Start, p.Constraint.Span
		if typ.Start.Line != at.Line || typ.End.Line != at.Line {
			continue
		}
		start := strings.LastIndexByte(out[:at.Offset], '\n') + 1
		c := displayWidth(out[start:typ.Start.Offset])
		if line != at.Line-1 {
			annotated = 0
		} else if column != c {
			return at.Line
		}
		line, column = at.Line, c
		if len(p.Annotations) == 0 || p.Annotations[0].Span.Start.Line != at.Line {
			continue
		}
		a := displayWidth(out[start:p.Annotations[0].Span.Start.Offset])
		if annotated != 0 && annotated != a {
			return at.Line
		}
		annotated = a
	}
	return 0
}

// wrapsAt reports whether expression holds a logical operator outside all brackets.
func wrapsAt(expression string) bool {
	depth := 0
	for _, tok := range parse.Lex(expression) {
		switch {
		case slices.Contains([]string{kindLPAR, kindLBRACK, kindLBRACE}, tok.Kind):
			depth++
		case slices.Contains([]string{kindRPAR, kindRBRACK, kindRBRACE}, tok.Kind):
			depth--
		case depth == 0 && (tok.Value == "&&" || tok.Value == "||"):
			return true
		}
	}
	return false
}
